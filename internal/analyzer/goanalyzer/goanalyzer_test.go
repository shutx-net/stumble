package goanalyzer_test

import (
	"context"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/shutx-net/stumble/internal/analyzer"
	"github.com/shutx-net/stumble/internal/analyzer/analyzertest"
	"github.com/shutx-net/stumble/internal/analyzer/goanalyzer"
)

// fixtureFiles lists the .go files of the fixture module, relative to its root.
func fixtureFiles(t *testing.T, fsys fs.FS) []string {
	t.Helper()
	var files []string
	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && strings.HasSuffix(p, ".go") {
			files = append(files, p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// The fixture module is rooted inside testdata: the analyzer itself skips
// directories named testdata, so rooting the FS higher up would test nothing.
func TestConformance(t *testing.T) {
	fsys := os.DirFS("testdata/mod")
	files := fixtureFiles(t, fsys)
	if len(files) < 8 {
		t.Fatalf("fixture files = %v", files)
	}
	analyzertest.Run(t, goanalyzer.New(), fsys, files)
}

func analyzeFS(t *testing.T, fsys fs.FS, files ...string) analyzer.Result {
	t.Helper()
	res, err := goanalyzer.New().Analyze(context.Background(), analyzer.Request{
		Files: files, Mode: analyzer.ModeSyntactic, FS: fsys,
	})
	if err != nil {
		t.Fatal(err)
	}
	if problems := analyzer.Validate(goanalyzer.New().Info(), analyzer.Request{Files: files}, res); len(problems) > 0 {
		t.Fatalf("invalid result: %v", problems)
	}
	return res
}

func symbolByID(res analyzer.Result, id string) (analyzer.Symbol, bool) {
	for _, s := range res.Symbols {
		if s.ID == id {
			return s, true
		}
	}
	return analyzer.Symbol{}, false
}

func ids(res analyzer.Result) []string {
	var out []string
	for _, s := range res.Symbols {
		out = append(out, s.ID)
	}
	return out
}

func TestFixtureSymbols(t *testing.T) {
	fsys := os.DirFS("testdata/mod")
	res := analyzeFS(t, fsys, fixtureFiles(t, fsys)...)
	if res.Status != analyzer.StatusComplete {
		t.Fatalf("status = %s, diagnostics %v", res.Status, res.Diagnostics)
	}
	const ns = "go:example.org/app/storage:"
	want := []string{
		"go:example.org/app:main().",
		"go:example.org/nested:Nested().",
		ns + "Alias#",
		ns + "ComputeHash().",
		ns + "Default.",
		ns + "MaxSize.",
		ns + "Open().",
		ns + "Reader#",
		ns + "Reader#Read().",
		ns + "Store#",
		ns + "Store#Blank().",
		ns + "Store#Get().",
		ns + "Store#Put().",
		ns + "Store#Reader.",
		ns + "Store#Root.",
		ns + "Store#size.",
	}
	slices.Sort(want)
	if got := ids(res); !slices.Equal(got, want) {
		t.Errorf("symbol IDs:\n got %q\nwant %q", got, want)
	}
	// Excluded: init, _, _test.go, the foreign package, vendor, _skip.
	for _, s := range res.Symbols {
		if strings.Contains(s.ID, "init") || strings.Contains(s.ID, "Vendored") || strings.Contains(s.ID, "Skipped") ||
			strings.Contains(s.ID, "TestStore") {
			t.Errorf("unexpected symbol %q", s.ID)
		}
	}
	wantSkipped := []analyzer.SkippedFile{{Path: "storage/gen.go", Reason: analyzer.SkipForeignPackage}}
	if !slices.Equal(res.Skipped, wantSkipped) {
		t.Errorf("skipped = %v, want %v", res.Skipped, wantSkipped)
	}
}

// AC-23: functions defined per build constraint form one symbol.
func TestBuildConstraintVariants(t *testing.T) {
	fsys := os.DirFS("testdata/mod")
	res := analyzeFS(t, fsys, "storage/hash_linux.go", "storage/hash_windows.go", "storage/store.go")
	s, ok := symbolByID(res, "go:example.org/app/storage:ComputeHash().")
	if !ok {
		t.Fatalf("symbol missing: %v", ids(res))
	}
	want := []analyzer.Definition{
		{Path: "storage/hash_linux.go", Range: analyzer.Range{StartLine: 6, EndLine: 8}},
		{Path: "storage/hash_windows.go", Range: analyzer.Range{StartLine: 6, EndLine: 8}},
	}
	if !slices.Equal(s.Definitions, want) {
		t.Errorf("definitions = %+v, want %+v", s.Definitions, want)
	}
	n := 0
	for _, s := range res.Symbols {
		if s.Name == "ComputeHash" {
			n++
		}
	}
	if n != 1 {
		t.Errorf("%d ComputeHash symbols, want 1", n)
	}
}

func TestSymbolAttributes(t *testing.T) {
	fsys := os.DirFS("testdata/mod")
	res := analyzeFS(t, fsys, "storage/store.go")
	const ns = "go:example.org/app/storage:"
	tests := []struct {
		id        string
		kind      string
		container string
		exported  bool
		callable  bool
		lookup    []string
		lines     [2]int
	}{
		{ns + "Store#", analyzer.KindType, "", true, false, []string{"Store", "storage.Store"}, [2]int{7, 11}},
		{ns + "Store#Put().", analyzer.KindMethod, "Store", true, true, []string{"Put", "Store.Put", "storage.Store.Put"}, [2]int{34, 36}},
		{ns + "Store#Get().", analyzer.KindMethod, "Store", true, true, []string{"Get", "Store.Get", "storage.Store.Get"}, [2]int{39, 39}},
		{ns + "Store#Root.", analyzer.KindField, "Store", true, false, []string{"Store.Root", "storage.Store.Root"}, [2]int{8, 8}},
		{ns + "Store#size.", analyzer.KindField, "Store", false, false, []string{"Store.size", "storage.Store.size"}, [2]int{9, 9}},
		{ns + "Store#Reader.", analyzer.KindField, "Store", true, false, []string{"Store.Reader", "storage.Store.Reader"}, [2]int{10, 10}},
		{ns + "Reader#Read().", analyzer.KindMethod, "Reader", true, true, []string{"Reader.Read", "storage.Reader.Read"}, [2]int{15, 15}},
		{ns + "Alias#", analyzer.KindType, "", true, false, []string{"Alias", "storage.Alias"}, [2]int{20, 20}},
		{ns + "MaxSize.", analyzer.KindConstant, "", true, false, []string{"MaxSize", "storage.MaxSize"}, [2]int{23, 23}},
		{ns + "Default.", analyzer.KindVariable, "", true, false, []string{"Default", "storage.Default"}, [2]int{27, 27}},
		{ns + "Open().", analyzer.KindFunction, "", true, true, []string{"Open", "storage.Open"}, [2]int{44, 44}},
	}
	for _, tt := range tests {
		s, ok := symbolByID(res, tt.id)
		if !ok {
			t.Errorf("%s: missing", tt.id)
			continue
		}
		if s.Kind != tt.kind || s.Container != tt.container || s.Exported != tt.exported || s.Callable != tt.callable {
			t.Errorf("%s: kind=%s container=%q exported=%v callable=%v", tt.id, s.Kind, s.Container, s.Exported, s.Callable)
		}
		if !slices.Equal(s.LookupNames, tt.lookup) {
			t.Errorf("%s: lookup names = %q, want %q", tt.id, s.LookupNames, tt.lookup)
		}
		if len(s.Definitions) != 1 || s.Definitions[0].Range != (analyzer.Range{StartLine: tt.lines[0], EndLine: tt.lines[1]}) {
			t.Errorf("%s: definitions = %+v, want lines %v", tt.id, s.Definitions, tt.lines)
		}
		if s.Namespace != "example.org/app/storage" || s.PackageName != "storage" {
			t.Errorf("%s: namespace=%q package=%q", tt.id, s.Namespace, s.PackageName)
		}
		if len(s.Fingerprints) != 2 {
			t.Errorf("%s: fingerprints = %v, want signature and body", tt.id, s.Fingerprints)
		}
	}
}

func TestInfo(t *testing.T) {
	info := goanalyzer.New().Info()
	if problems := analyzer.ValidateInfo(info); len(problems) > 0 {
		t.Errorf("invalid info: %v", problems)
	}
	if !info.Capabilities.SymbolIndex || !info.Capabilities.SignatureFingerprint || !info.Capabilities.BodyFingerprint ||
		info.Capabilities.DependencyGraph || info.Capabilities.TypeResolution || info.FingerprintSchemaVersion != 1 {
		t.Errorf("capabilities = %+v, schema %d", info.Capabilities, info.FingerprintSchemaVersion)
	}
	if info.Name != "go" || !slices.Equal(info.Modes, []string{analyzer.ModeSyntactic}) {
		t.Errorf("info = %+v", info)
	}
}

func TestMethodReceiverForms(t *testing.T) {
	fsys := fstest.MapFS{
		"go.mod": {Data: []byte("module m\n")},
		"p/p.go": {Data: []byte(`package p

type T[K comparable, V any] struct{ a, b int }

func (t *T[K, V]) Ptr()   {}
func (t T[K, V]) Val()    {}
func (t (*T[K, V])) Par() {}
func (*T[K, V]) Anon()    {}

type U interface {
	M1()
	M2() error
	T
}

func init()  {}
func init()  {}
func _()     {}
var _ = 1
const _ = 2
type _ int
`)},
	}
	res := analyzeFS(t, fsys, "p/p.go")
	if res.Status != analyzer.StatusComplete {
		t.Fatalf("status = %s: %v", res.Status, res.Diagnostics)
	}
	want := []string{
		"go:m/p:T#", "go:m/p:T#Anon().", "go:m/p:T#Par().", "go:m/p:T#Ptr().", "go:m/p:T#Val().",
		"go:m/p:T#a.", "go:m/p:T#b.", "go:m/p:U#", "go:m/p:U#M1().", "go:m/p:U#M2().",
	}
	if got := ids(res); !slices.Equal(got, want) {
		t.Errorf("IDs:\n got %q\nwant %q", got, want)
	}
	a, _ := symbolByID(res, "go:m/p:T#a.")
	b, _ := symbolByID(res, "go:m/p:T#b.")
	if a.Definitions[0].Range != b.Definitions[0].Range {
		t.Errorf("fields declared together differ: %v %v", a.Definitions, b.Definitions)
	}
}

func TestGroupedDeclarationRanges(t *testing.T) {
	fsys := fstest.MapFS{
		"go.mod": {Data: []byte("module m\n")},
		"p/p.go": {Data: []byte(`package p

// Doc comment, not part of the range.
const (
	A = 1 // one
	B = iota

	C, D = 3, 4
)

type (
	// X is a type.
	X struct {
		F int
	}
	Y int
)

// Z is declared alone.
var Z = []int{
	1,
	2,
}
`)},
	}
	res := analyzeFS(t, fsys, "p/p.go")
	want := map[string][2]int{
		"go:m/p:A.": {5, 5}, "go:m/p:B.": {6, 6}, "go:m/p:C.": {8, 8}, "go:m/p:D.": {8, 8},
		"go:m/p:X#": {13, 15}, "go:m/p:X#F.": {14, 14}, "go:m/p:Y#": {16, 16},
		"go:m/p:Z.": {20, 23},
	}
	for id, lines := range want {
		s, ok := symbolByID(res, id)
		if !ok {
			t.Errorf("%s missing", id)
			continue
		}
		if r := s.Definitions[0].Range; r.StartLine != lines[0] || r.EndLine != lines[1] {
			t.Errorf("%s range = %+v, want %v", id, r, lines)
		}
	}
	if len(res.Symbols) != len(want) {
		t.Errorf("IDs = %q", ids(res))
	}
}

func TestDescriptorEscaping(t *testing.T) {
	fsys := fstest.MapFS{
		"go.mod": {Data: []byte("module m\n")},
		"p/p.go": {Data: []byte("package p\n\nfunc \u65e5\u672c() {}\n\nvar Caf\u00e9 = 1\n\nfunc A_b$() {}\n")},
	}
	res := analyzeFS(t, fsys, "p/p.go")
	// "$" is not a Go identifier character, so the last function does not parse.
	if res.Status != analyzer.StatusPartial {
		t.Fatalf("status = %s", res.Status)
	}
	fsys["p/p.go"] = &fstest.MapFile{Data: []byte("package p\n\nfunc \u65e5\u672c() {}\n\nvar Caf\u00e9 = 1\n\nfunc A_b() {}\n")}
	res = analyzeFS(t, fsys, "p/p.go")
	want := []string{"go:m/p:A_b().", "go:m/p:`Caf\u00e9`.", "go:m/p:`\u65e5\u672c`()."}
	if got := ids(res); !slices.Equal(got, want) {
		t.Errorf("IDs = %q, want %q", got, want)
	}
}

func TestNestedModule(t *testing.T) {
	fsys := fstest.MapFS{
		"go.mod":            {Data: []byte("module example.org/outer\n")},
		"a.go":              {Data: []byte("package outer\n\nfunc A() {}\n")},
		"sub/b.go":          {Data: []byte("package sub\n\nfunc B() {}\n")},
		"inner/go.mod":      {Data: []byte("module example.org/inner\n")},
		"inner/c.go":        {Data: []byte("package inner\n\nfunc C() {}\n")},
		"inner/deep/d.go":   {Data: []byte("package deep\n\nfunc D() {}\n")},
		"inner/deep/go.mod": {Data: []byte("module example.org/deepest\n")},
		"inner/deep/e/e.go": {Data: []byte("package e\n\nfunc E() {}\n")},
		"other/go.mod":      {Data: []byte("module (\n\texample.org/block\n)\n")},
		"other/f.go":        {Data: []byte("package other\n\nfunc F() {}\n")},
		"quoted/go.mod":     {Data: []byte("require (\n\tx.org/y v1.0.0\n)\n\nmodule `example.org/quoted` // c\n")},
		"quoted/g.go":       {Data: []byte("package quoted\n\nfunc G() {}\n")},
		"quoted/sub/h/h.go": {Data: []byte("package h\n\nfunc H() {}\n")},
		"windows/go.mod":    {Data: []byte("module example.org/win\r\n\r\ngo 1.27\r\n")},
		"windows/i.go":      {Data: []byte("package win\r\n\r\nfunc I() {}\r\n")},
	}
	var files []string
	for name := range fsys {
		if strings.HasSuffix(name, ".go") {
			files = append(files, name)
		}
	}
	res := analyzeFS(t, fsys, files...)
	if res.Status != analyzer.StatusComplete {
		t.Fatalf("status = %s: %v", res.Status, res.Diagnostics)
	}
	want := []string{
		"go:example.org/block:F().",
		"go:example.org/deepest:E().",
		"go:example.org/deepest:D().",
		"go:example.org/inner:C().",
		"go:example.org/outer/sub:B().",
		"go:example.org/outer:A().",
		"go:example.org/quoted/sub/h:H().",
		"go:example.org/quoted:G().",
		"go:example.org/win:I().",
	}
	slices.Sort(want)
	// E lives in a directory below the deepest module root.
	want[slices.Index(want, "go:example.org/deepest:E().")] = "go:example.org/deepest/e:E()."
	slices.Sort(want)
	if got := ids(res); !slices.Equal(got, want) {
		t.Errorf("IDs:\n got %q\nwant %q", got, want)
	}
}

func TestOutsideAnyModule(t *testing.T) {
	fsys := fstest.MapFS{
		"go.mod":            {Data: []byte("module m\n")},
		"in/a.go":           {Data: []byte("package in\n\nfunc A() {}\n")},
		"tools/x.go":        {Data: []byte("package main\n\nfunc main() {}\n")},
		"tools/y.go":        {Data: []byte("package main\n")},
		"scripts/z_test.go": {Data: []byte("package scripts\n")},
	}
	// Remove the root go.mod so that no file belongs to a module.
	delete(fsys, "go.mod")
	res := analyzeFS(t, fsys, "in/a.go", "tools/x.go", "tools/y.go", "scripts/z_test.go")
	if res.Status != analyzer.StatusPartial || len(res.Symbols) != 0 {
		t.Fatalf("status = %s, symbols %v", res.Status, ids(res))
	}
	if len(res.Diagnostics) != 2 {
		t.Fatalf("want one diagnostic per directory, got %+v", res.Diagnostics)
	}
	if res.Diagnostics[0].Path != "in" || res.Diagnostics[1].Path != "tools" {
		t.Errorf("diagnostics = %+v", res.Diagnostics)
	}
	if !strings.Contains(res.Diagnostics[1].Message, "2 Go file(s) are outside any Go module") {
		t.Errorf("message = %q", res.Diagnostics[1].Message)
	}
}

func TestBrokenGoMod(t *testing.T) {
	fsys := fstest.MapFS{
		"go.mod": {Data: []byte("go 1.27\n")},
		"a.go":   {Data: []byte("package a\n")},
		"b/b.go": {Data: []byte("package b\n")},
	}
	res := analyzeFS(t, fsys, "a.go", "b/b.go")
	if res.Status != analyzer.StatusPartial || len(res.Diagnostics) != 1 || res.Diagnostics[0].Path != "go.mod" {
		t.Errorf("result = %+v", res)
	}
}

func TestParseErrorIsPartial(t *testing.T) {
	fsys := fstest.MapFS{
		"go.mod":  {Data: []byte("module m\n")},
		"good.go": {Data: []byte("package m\n\nfunc Good() {}\n")},
		"bad.go":  {Data: []byte("package m\n\nfunc Bad( {\n")},
	}
	res := analyzeFS(t, fsys, "good.go", "bad.go")
	if res.Status != analyzer.StatusPartial {
		t.Fatalf("status = %s", res.Status)
	}
	if got := ids(res); !slices.Equal(got, []string{"go:m:Good()."}) {
		t.Errorf("IDs = %q", got)
	}
	if len(res.Diagnostics) != 1 || res.Diagnostics[0].Path != "bad.go" || strings.Contains(res.Diagnostics[0].Message, "\n") {
		t.Errorf("diagnostics = %+v", res.Diagnostics)
	}
}

func TestPackageSelection(t *testing.T) {
	fsys := fstest.MapFS{
		"go.mod": {Data: []byte("module m\n")},
		"a.go":   {Data: []byte("package alpha\n\nfunc A() {}\n")},
		"b.go":   {Data: []byte("package beta\n\nfunc B() {}\n")},
		"c.go":   {Data: []byte("package beta\n\nfunc C() {}\n")},
		"d.go":   {Data: []byte("package gamma\n\nfunc D() {}\n")},
	}
	res := analyzeFS(t, fsys, "a.go", "b.go", "c.go", "d.go")
	if res.Status != analyzer.StatusComplete {
		t.Fatalf("a foreign package is not a problem: %s %v", res.Status, res.Diagnostics)
	}
	if got := ids(res); !slices.Equal(got, []string{"go:m:B().", "go:m:C()."}) {
		t.Errorf("IDs = %q", got)
	}
	if len(res.Skipped) != 2 {
		t.Errorf("skipped = %+v", res.Skipped)
	}
	// With one file each, the smallest name wins.
	res = analyzeFS(t, fsys, "a.go", "d.go")
	if got := ids(res); !slices.Equal(got, []string{"go:m:A()."}) {
		t.Errorf("tie: IDs = %q", got)
	}
}

func TestSkippedDirectories(t *testing.T) {
	src := []byte("package p\n\nfunc F() {}\n")
	fsys := fstest.MapFS{
		"go.mod":           {Data: []byte("module m\n")},
		"ok/f.go":          {Data: src},
		"testdata/f.go":    {Data: src},
		"ok/testdata/f.go": {Data: src},
		"vendor/x/f.go":    {Data: src},
		"ok/vendor/f.go":   {Data: src},
		".hidden/f.go":     {Data: src},
		"ok/_private/f.go": {Data: src},
		"ok/x_test.go":     {Data: src},
		"ok/notgo.txt":     {Data: src},
	}
	var files []string
	for name := range fsys {
		files = append(files, name)
	}
	res := analyzeFS(t, fsys, files...)
	if res.Status != analyzer.StatusComplete {
		t.Fatalf("status = %s: %v", res.Status, res.Diagnostics)
	}
	if got := ids(res); !slices.Equal(got, []string{"go:m/ok:F()."}) {
		t.Errorf("IDs = %q", got)
	}
}

// The analyzer must not be able to start a process, use the network or read
// anything but the io/fs.FS it is given (AC-25).
func TestNoForbiddenImports(t *testing.T) {
	forbidden := map[string]bool{
		"os": true, "os/exec": true, "os/user": true, "os/signal": true,
		"net": true, "syscall": true, "plugin": true, "unsafe": true,
		"go/build": true, "go/types": true, "go/importer": true,
		"go/printer": true, "go/format": true, "go/doc": true,
		"path/filepath": true, "runtime/debug": true,
	}
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		checked++
		for _, imp := range f.Imports {
			p, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				t.Fatal(err)
			}
			if forbidden[p] || strings.HasPrefix(p, "net/") || strings.HasPrefix(p, "golang.org/x/tools") {
				t.Errorf("%s imports %q", name, p)
			}
		}
	}
	if checked < 3 {
		t.Errorf("only %d source files checked", checked)
	}
}
