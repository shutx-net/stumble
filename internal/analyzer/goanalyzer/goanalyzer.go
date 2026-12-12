// Package goanalyzer is the syntactic Go analyzer (init-plan section 6.7). It
// extracts symbols with go/parser and go/ast only: it never starts the go
// command, never resolves imports or types, and reads files only through the
// io/fs.FS the core passes in. A test checks that the package imports nothing
// that could start a process, use the network or touch the process
// environment.
package goanalyzer

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path"
	"slices"
	"strings"

	"github.com/shutx-net/stumble/internal/analyzer"
	"github.com/shutx-net/stumble/internal/fingerprint"
)

// Name is the analyzer name and the language ID of its symbol IDs.
const Name = "go"

// Analyzer is the syntactic Go analyzer.
type Analyzer struct{}

// New returns the Go analyzer.
func New() *Analyzer { return &Analyzer{} }

// Info implements analyzer.Analyzer.
func (*Analyzer) Info() analyzer.Info {
	return analyzer.Info{
		Name:       Name,
		Version:    "0.1.0",
		Languages:  []string{"go"},
		Extensions: []string{".go"},
		Modes:      []string{analyzer.ModeSyntactic},
		Capabilities: analyzer.Capabilities{
			SymbolIndex:          true,
			SignatureFingerprint: true,
			BodyFingerprint:      true,
		},
		FingerprintSchemaVersion: fingerprint.SchemaVersion,
		ProtocolVersion:          analyzer.ProtocolVersion,
	}
}

// Analyze implements analyzer.Analyzer.
func (*Analyzer) Analyze(ctx context.Context, req analyzer.Request) (analyzer.Result, error) {
	files := slices.Clone(req.Files)
	slices.Sort(files)
	a := &run{
		ctx:     ctx,
		fsys:    req.FS,
		fset:    token.NewFileSet(),
		modules: map[string]*module{},
		symbols: map[string]*analyzer.Symbol{},
		digests: map[string]*variantDigests{},
		broken:  map[string]bool{},
	}
	if err := a.analyze(files); err != nil {
		return analyzer.Result{}, err
	}
	return a.result(), nil
}

// run is the state of one Analyze call.
type run struct {
	ctx     context.Context
	fsys    fs.FS
	fset    *token.FileSet
	modules map[string]*module // directory -> nearest module (nil: none)
	broken  map[string]bool    // go.mod paths already reported

	symbols     map[string]*analyzer.Symbol
	digests     map[string]*variantDigests // symbol ID -> digests of its definitions
	diagnostics []analyzer.Diagnostic
	skipped     []analyzer.SkippedFile
}

// variantDigests collects the fingerprints of every definition of one symbol.
type variantDigests struct {
	signature, body []string
}

// module is a Go module root found through its go.mod.
type module struct {
	dir  string // repository-relative directory of go.mod; "." for the root
	path string // the module path
	err  error  // the go.mod could not be read or has no module directive
}

// importPath returns the import path of a directory of the module.
func (m *module) importPath(dir string) string {
	if dir == m.dir {
		return m.path
	}
	if m.dir == "." {
		return m.path + "/" + dir
	}
	return m.path + "/" + strings.TrimPrefix(dir, m.dir+"/")
}

// skippedDir reports whether a directory is never analyzed: testdata and
// vendor, and directories whose name starts with "." or "_".
func skippedDir(dir string) bool {
	if dir == "." {
		return false
	}
	for seg := range strings.SplitSeq(dir, "/") {
		if seg == "testdata" || seg == "vendor" || strings.HasPrefix(seg, ".") || strings.HasPrefix(seg, "_") {
			return true
		}
	}
	return false
}

func (a *run) analyze(files []string) error {
	// Group the candidate files by directory.
	byDir := map[string][]string{}
	for _, f := range files {
		if !strings.HasSuffix(f, ".go") || strings.HasSuffix(f, "_test.go") {
			continue
		}
		dir := path.Dir(f)
		if skippedDir(dir) {
			continue
		}
		byDir[dir] = append(byDir[dir], f)
	}
	dirs := make([]string, 0, len(byDir))
	for d := range byDir {
		dirs = append(dirs, d)
	}
	slices.Sort(dirs)

	for _, dir := range dirs {
		if err := a.ctx.Err(); err != nil {
			return err
		}
		mod := a.findModule(dir)
		switch {
		case mod == nil:
			a.diagnostics = append(a.diagnostics, analyzer.Diagnostic{
				Path: dir,
				Message: fmt.Sprintf("%d Go file(s) are outside any Go module (no go.mod in this directory or a parent); not analyzed.",
					len(byDir[dir])),
			})
		case mod.err != nil:
			gomod := path.Join(mod.dir, "go.mod")
			if !a.broken[gomod] {
				a.broken[gomod] = true
				a.diagnostics = append(a.diagnostics, analyzer.Diagnostic{
					Path:    gomod,
					Message: fmt.Sprintf("cannot determine the module path: %v; Go files below it are not analyzed.", mod.err),
				})
			}
		default:
			if err := a.analyzeDir(dir, byDir[dir], mod); err != nil {
				return err
			}
		}
	}
	return nil
}

// findModule returns the nearest module that contains dir, or nil. Every
// go.mod is a module root, so a nested module hides the outer one.
func (a *run) findModule(dir string) *module {
	if m, ok := a.modules[dir]; ok {
		return m
	}
	var m *module
	data, err := fs.ReadFile(a.fsys, path.Join(dir, "go.mod"))
	switch {
	case err == nil:
		m = &module{dir: dir}
		m.path, m.err = parseModulePath(data)
	case errors.Is(err, fs.ErrNotExist):
		if dir != "." {
			m = a.findModule(path.Dir(dir))
		}
	default:
		m = &module{dir: dir, err: err}
	}
	a.modules[dir] = m
	return m
}

// analyzeDir parses the files of one directory and records their symbols.
func (a *run) analyzeDir(dir string, files []string, mod *module) error {
	type parsedFile struct {
		path string
		file *ast.File
	}
	var parsed []parsedFile
	counts := map[string]int{}
	for _, f := range files {
		if err := a.ctx.Err(); err != nil {
			return err
		}
		src, err := fs.ReadFile(a.fsys, f)
		if err != nil {
			a.diagnostics = append(a.diagnostics, analyzer.Diagnostic{Path: f, Message: err.Error()})
			continue
		}
		file, err := parser.ParseFile(a.fset, f, normalizeNewlines(src), parser.ParseComments|parser.SkipObjectResolution)
		if err != nil {
			a.diagnostics = append(a.diagnostics, analyzer.Diagnostic{Path: f, Message: firstLine(err.Error())})
			continue
		}
		parsed = append(parsed, parsedFile{f, file})
		counts[file.Name.Name]++
	}
	// The package is the name declared by the most files; ties go to the
	// smallest name. Files of another package (a "//go:build ignore" script
	// with "package main") are not part of it.
	pkg := ""
	for name, n := range counts {
		if pkg == "" || n > counts[pkg] || (n == counts[pkg] && name < pkg) {
			pkg = name
		}
	}
	namespace := mod.importPath(dir)
	for _, pf := range parsed {
		if pf.file.Name.Name != pkg {
			a.skipped = append(a.skipped, analyzer.SkippedFile{Path: pf.path, Reason: analyzer.SkipForeignPackage})
			continue
		}
		decls, err := collect(a.fset, pf.file)
		if err != nil {
			// Never record a digest computed from a tree the serialization
			// does not fully cover.
			a.diagnostics = append(a.diagnostics, analyzer.Diagnostic{Path: pf.path, Message: err.Error()})
			continue
		}
		for _, d := range decls {
			a.add(d, pf.path, namespace, pkg)
		}
	}
	return nil
}

// firstLine returns the first line of an error message.
func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return line
}

// add records one declaration as a definition of its symbol.
func (a *run) add(d decl, file, namespace, pkg string) {
	id := Name + ":" + namespace + ":" + d.desc
	def := analyzer.Definition{Path: file, Range: analyzer.Range{StartLine: d.start, EndLine: d.end}}
	v := a.digests[id]
	if v == nil {
		v = &variantDigests{}
		a.digests[id] = v
	}
	v.signature = append(v.signature, d.sig)
	v.body = append(v.body, d.body)
	if s, ok := a.symbols[id]; ok {
		s.Definitions = append(s.Definitions, def)
		return
	}
	a.symbols[id] = &analyzer.Symbol{
		ID:          id,
		Name:        d.name,
		Kind:        d.kind,
		Namespace:   namespace,
		PackageName: pkg,
		Container:   d.container,
		Exported:    d.exported,
		Callable:    d.kind == analyzer.KindFunction || d.kind == analyzer.KindMethod,
		LookupNames: d.lookupNames(pkg),
		Definitions: []analyzer.Definition{def},
	}
}

// result assembles the sorted result.
func (a *run) result() analyzer.Result {
	res := analyzer.Result{
		Status:      analyzer.StatusComplete,
		Mode:        analyzer.ModeSyntactic,
		Diagnostics: a.diagnostics,
		Skipped:     a.skipped,
	}
	if len(a.diagnostics) > 0 {
		res.Status = analyzer.StatusPartial
	}
	for id, s := range a.symbols {
		// One digest per kind over all definitions, so the result does not
		// depend on which build variant the environment would select.
		v := a.digests[id]
		s.Fingerprints = map[string]string{
			analyzer.FingerprintSignature: combineVariants(analyzer.FingerprintSignature, v.signature),
			analyzer.FingerprintBody:      combineVariants(analyzer.FingerprintBody, v.body),
		}
		slices.SortFunc(s.Definitions, func(x, y analyzer.Definition) int {
			if c := strings.Compare(x.Path, y.Path); c != 0 {
				return c
			}
			return x.Range.StartLine - y.Range.StartLine
		})
		res.Symbols = append(res.Symbols, *s)
	}
	slices.SortFunc(res.Symbols, func(x, y analyzer.Symbol) int { return strings.Compare(x.ID, y.ID) })
	slices.SortFunc(res.Diagnostics, func(x, y analyzer.Diagnostic) int {
		return strings.Compare(x.Path+"\x00"+x.Message, y.Path+"\x00"+y.Message)
	})
	slices.SortFunc(res.Skipped, func(x, y analyzer.SkippedFile) int { return strings.Compare(x.Path, y.Path) })
	return res
}
