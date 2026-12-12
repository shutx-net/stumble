// Package stubanalyzer is a test analyzer for a toy language. It exists to
// check that the analyzer contract holds for a second, very different
// implementation and that a new analyzer plugs in through the registry alone.
// It is not registered in the stumble binary.
//
// A ".stub" file has one declaration per non-empty line:
//
//	<kind> <Name> sig=<token> body=<token>
//
// where kind is func, type or value. Two special lines make the analyzer
// misbehave on purpose: "!fail" fails the whole analysis and "!partial"
// reports partial results.
package stubanalyzer

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"

	"github.com/shutx-net/stumble/internal/analyzer"
)

// Language is the language ID of the toy language.
const Language = "stub"

// Analyzer is the stub analyzer.
type Analyzer struct{}

// New returns the stub analyzer.
func New() *Analyzer { return &Analyzer{} }

// Info implements analyzer.Analyzer.
func (*Analyzer) Info() analyzer.Info {
	return analyzer.Info{
		Name:       "stub",
		Version:    "0.0.1",
		Languages:  []string{Language},
		Extensions: []string{".stub"},
		Modes:      []string{analyzer.ModeSyntactic},
		Capabilities: analyzer.Capabilities{
			SymbolIndex:          true,
			SignatureFingerprint: true,
			BodyFingerprint:      true,
		},
		FingerprintSchemaVersion: 1,
		ProtocolVersion:          analyzer.ProtocolVersion,
	}
}

type declaration struct {
	id, name, kind string
	lookup         []string
	def            analyzer.Definition
	sig, body      string
}

// Analyze implements analyzer.Analyzer.
func (*Analyzer) Analyze(ctx context.Context, req analyzer.Request) (analyzer.Result, error) {
	files := slices.Clone(req.Files)
	slices.Sort(files)
	res := analyzer.Result{Status: analyzer.StatusComplete, Mode: analyzer.ModeSyntactic}
	byID := map[string][]declaration{}
	for _, file := range files {
		if err := ctx.Err(); err != nil {
			return analyzer.Result{}, err
		}
		src, err := fs.ReadFile(req.FS, file)
		if err != nil {
			res.Diagnostics = append(res.Diagnostics, analyzer.Diagnostic{Path: file, Message: err.Error()})
			res.Status = analyzer.StatusPartial
			continue
		}
		dir := path.Dir(file)
		sc := bufio.NewScanner(bytes.NewReader(src))
		for n := 1; sc.Scan(); n++ {
			line := strings.TrimSpace(sc.Text())
			switch line {
			case "":
				continue
			case "!fail":
				return analyzer.Result{
					Status:      analyzer.StatusFailed,
					Mode:        analyzer.ModeSyntactic,
					Diagnostics: []analyzer.Diagnostic{{Path: file, Message: "the stub analyzer was told to fail"}},
				}, nil
			case "!partial":
				res.Status = analyzer.StatusPartial
				res.Diagnostics = append(res.Diagnostics, analyzer.Diagnostic{Path: file, Message: "the stub analyzer was told to report partial results"})
				continue
			}
			d, err := parseLine(line)
			if err != nil {
				res.Status = analyzer.StatusPartial
				res.Diagnostics = append(res.Diagnostics, analyzer.Diagnostic{Path: file, Message: fmt.Sprintf("line %d: %v", n, err)})
				continue
			}
			d.id = Language + ":" + dir + ":" + d.id
			if base := path.Base(dir); dir != "." {
				d.lookup = append(d.lookup, base+"."+d.name)
			}
			d.def = analyzer.Definition{Path: file, Range: analyzer.Range{StartLine: n, EndLine: n}}
			byID[d.id] = append(byID[d.id], d)
		}
	}
	for id, decls := range byID {
		first := decls[0]
		sym := analyzer.Symbol{
			ID:          id,
			Name:        first.name,
			Kind:        first.kind,
			Namespace:   path.Dir(first.def.Path),
			Exported:    true,
			Callable:    first.kind == analyzer.KindFunction,
			LookupNames: first.lookup,
			Fingerprints: map[string]string{
				analyzer.FingerprintSignature: combine(decls, func(d declaration) string { return d.sig }),
				analyzer.FingerprintBody:      combine(decls, func(d declaration) string { return d.body }),
			},
		}
		for _, d := range decls {
			sym.Definitions = append(sym.Definitions, d.def)
		}
		res.Symbols = append(res.Symbols, sym)
	}
	slices.SortFunc(res.Symbols, func(a, b analyzer.Symbol) int { return strings.Compare(a.ID, b.ID) })
	slices.SortFunc(res.Diagnostics, func(a, b analyzer.Diagnostic) int {
		return strings.Compare(a.Path+"\x00"+a.Message, b.Path+"\x00"+b.Message)
	})
	return res, nil
}

func parseLine(line string) (declaration, error) {
	fields := strings.Fields(line)
	if len(fields) != 4 || !strings.HasPrefix(fields[2], "sig=") || !strings.HasPrefix(fields[3], "body=") {
		return declaration{}, fmt.Errorf("want \"<kind> <Name> sig=<token> body=<token>\", got %q", line)
	}
	d := declaration{
		name:   fields[1],
		lookup: []string{fields[1]},
		sig:    strings.TrimPrefix(fields[2], "sig="),
		body:   strings.TrimPrefix(fields[3], "body="),
	}
	switch fields[0] {
	case "func":
		d.kind, d.id = analyzer.KindFunction, fields[1]+"()."
	case "type":
		d.kind, d.id = analyzer.KindType, fields[1]+"#"
	case "value":
		d.kind, d.id = analyzer.KindVariable, fields[1]+"."
	default:
		return declaration{}, fmt.Errorf("unknown kind %q", fields[0])
	}
	return d, nil
}

// combine digests the tokens of all variants of a symbol, independent of the
// order of the files.
func combine(decls []declaration, token func(declaration) string) string {
	tokens := make([]string, len(decls))
	for i, d := range decls {
		tokens[i] = token(d)
	}
	slices.Sort(tokens)
	sum := sha256.Sum256([]byte(strings.Join(tokens, "\n")))
	return "sha256:" + hex.EncodeToString(sum[:])
}
