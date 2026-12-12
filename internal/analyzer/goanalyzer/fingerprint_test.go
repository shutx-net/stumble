package goanalyzer_test

import (
	"encoding/json"
	"flag"
	"go/format"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/shutx-net/stumble/internal/analyzer"
	"github.com/shutx-net/stumble/internal/analyzer/goanalyzer"
)

var update = flag.Bool("update", false, "rewrite testdata/fingerprints/golden.json")

// prints maps a symbol ID to its fingerprints.
type prints map[string]map[string]string

// base is a one-file package that the tests change a little at a time. Every
// symbol kind appears at least once.
const base = `package p

// T is a type.
type T struct {
	A int ` + "`json:\"a\"`" + `
	b string
	C, D bool
}

// I is an interface.
type I interface {
	Do(x int) error
	hidden()
}

// Alias is an alias.
type Alias = T

// F does a thing.
func F(x int, y string) (int, error) {
	return x, nil
}

// M is a method.
func (t *T) M(n int) {}

// Level is a level.
type Level int

const (
	// L0 is the first level.
	L0 Level = iota
	L1
	L2
)

// Max is the limit.
const Max = 10

// V is a variable.
var V int = 1
`

// fingerprintsOf analyzes the single file p/p.go of a module "m".
func fingerprintsOf(t *testing.T, src string) prints {
	t.Helper()
	return fingerprintsOfFiles(t, map[string]string{"p/p.go": src})
}

func fingerprintsOfFiles(t *testing.T, files map[string]string) prints {
	t.Helper()
	fsys := fstest.MapFS{"go.mod": {Data: []byte("module m\n")}}
	var names []string
	for name, content := range files {
		fsys[name] = &fstest.MapFile{Data: []byte(content)}
		names = append(names, name)
	}
	res := analyzeFS(t, fsys, names...)
	if res.Status != analyzer.StatusComplete {
		t.Fatalf("status = %s: %v", res.Status, res.Diagnostics)
	}
	return printsOf(t, res)
}

func printsOf(t *testing.T, res analyzer.Result) prints {
	t.Helper()
	out := prints{}
	for _, s := range res.Symbols {
		if len(s.Fingerprints) != 2 {
			t.Fatalf("%s: fingerprints = %v, want signature and body", s.ID, s.Fingerprints)
		}
		out[s.ID] = s.Fingerprints
	}
	return out
}

// changes lists what differs between two analyses as "<id> <kind>" for a
// changed fingerprint and "<id> added|removed".
func changes(a, b prints) []string {
	var out []string
	for id, fa := range a {
		fb, ok := b[id]
		if !ok {
			out = append(out, id+" removed")
			continue
		}
		for _, kind := range []string{"signature", "body"} {
			if fa[kind] != fb[kind] {
				out = append(out, id+" "+kind)
			}
		}
	}
	for id := range b {
		if _, ok := a[id]; !ok {
			out = append(out, id+" added")
		}
	}
	slices.Sort(out)
	return out
}

// mutate replaces old by new in src and fails when old is not there once.
func mutate(t *testing.T, src, old, new string) string {
	t.Helper()
	if strings.Count(src, old) != 1 {
		t.Fatalf("%q occurs %d times in the source", old, strings.Count(src, old))
	}
	return strings.Replace(src, old, new, 1)
}

func wantChanges(t *testing.T, name string, before, after prints, want ...string) {
	t.Helper()
	slices.Sort(want)
	got := changes(before, after)
	if !slices.Equal(got, want) {
		t.Errorf("%s: changes\n got %q\nwant %q", name, got, want)
	}
}

const p = "go:m/p:"

func TestFingerprintDigestFormat(t *testing.T) {
	re := regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	got := fingerprintsOf(t, base)
	if len(got) < 10 {
		t.Fatalf("only %d symbols", len(got))
	}
	for id, f := range got {
		for kind, d := range f {
			if !re.MatchString(d) {
				t.Errorf("%s %s = %q", id, kind, d)
			}
		}
		if f["signature"] == f["body"] {
			t.Errorf("%s: signature and body digests are equal", id)
		}
	}
}

func TestFingerprintInfo(t *testing.T) {
	info := goanalyzer.New().Info()
	if !info.Capabilities.SignatureFingerprint || !info.Capabilities.BodyFingerprint || info.FingerprintSchemaVersion != 1 {
		t.Errorf("info = %+v", info)
	}
}

// AC-14: formatting and comments do not change a fingerprint.
func TestFingerprintFormattingOnly(t *testing.T) {
	want := fingerprintsOf(t, base)

	// Hand-mangled spacing and line breaks; the same tokens.
	mangled := `package p
type T struct{A int ` + "`json:\"a\"`" + `;
b string; C,
D bool}
type I interface{ Do(x int)error; hidden() }
type Alias=T
func F(x int,
		y string)(int,error){ return x,nil }
func (t*T)M(n int){}
type Level int
const (
L0 Level=iota; L1
L2 )
const Max=10
var V int=1
`
	if got := fingerprintsOf(t, mangled); !maps.EqualFunc(got, want, maps.Equal) {
		t.Errorf("mangled formatting changed fingerprints: %v", changes(want, got))
	}
	formatted, err := format.Source([]byte(mangled))
	if err != nil {
		t.Fatal(err)
	}
	if got := fingerprintsOf(t, string(formatted)); !maps.EqualFunc(got, want, maps.Equal) {
		t.Errorf("gofmt output changed fingerprints: %v", changes(want, got))
	}
}

// AC-14: comments, including doc comments, do not change a fingerprint.
func TestFingerprintCommentOnly(t *testing.T) {
	before := fingerprintsOf(t, base)
	src := base
	src = mutate(t, src, "// F does a thing.", "// F does a different thing.\n//\n// It has a longer description. //nolint:all\n// +build ignored text")
	src = mutate(t, src, "return x, nil", "// explain\n\treturn x, nil // trailing")
	src = mutate(t, src, "\tb string\n", "\tb string // note\n\t/* block */\n")
	src = mutate(t, src, "// L0 is the first level.", "// L0 starts at zero.\n//lint:ignore U1000 reason\n//nolint")
	src = mutate(t, src, "const Max = 10", "const Max = 10 // limit")
	src += "\n// trailing file comment\n/* and a block comment */\n"
	wantChanges(t, "comments", before, fingerprintsOf(t, src))
}

func TestFingerprintBodyOnly(t *testing.T) {
	before := fingerprintsOf(t, base)
	after := fingerprintsOf(t, mutate(t, base, "return x, nil", "return x + 1, nil"))
	wantChanges(t, "body", before, after, p+"F(). body")

	// A method body; the type stays.
	after = fingerprintsOf(t, mutate(t, base, "func (t *T) M(n int) {}", "func (t *T) M(n int) { _ = n }"))
	wantChanges(t, "method body", before, after, p+"T#M(). body")
}

func TestFingerprintParameterRename(t *testing.T) {
	before := fingerprintsOf(t, base)
	// The parameter and result names are not part of the signature; renaming an
	// unused parameter changes neither fingerprint.
	after := fingerprintsOf(t, mutate(t, base, "func (t *T) M(n int) {}", "func (recv *T) M(count int) {}"))
	wantChanges(t, "rename", before, after)
	after = fingerprintsOf(t, mutate(t, base, "Do(x int) error", "Do(renamed int) error"))
	wantChanges(t, "interface parameter rename", before, after)
}

func TestFingerprintSignatureChanges(t *testing.T) {
	before := fingerprintsOf(t, base)
	tests := []struct {
		name     string
		old, new string
		want     []string
	}{
		{"parameter type", "func F(x int, y string)", "func F(x int64, y string)", []string{p + "F(). signature"}},
		{"result type", "(int, error) {", "(int64, error) {", []string{p + "F(). signature"}},
		{"added parameter", "func (t *T) M(n int) {}", "func (t *T) M(n int, extra bool) {}", []string{p + "T#M(). signature"}},
		{"variadic", "func (t *T) M(n int) {}", "func (t *T) M(n ...int) {}", []string{p + "T#M(). signature"}},
		{"receiver pointer", "func (t *T) M(n int) {}", "func (t T) M(n int) {}", []string{p + "T#M(). signature"}},
		{"type parameters", "func F(x int, y string)", "func F[S any](x int, y string)", []string{p + "F(). signature"}},
		{"type parameters of a type", "type Level int", "type Level[X any] int", []string{p + "Level# signature", p + "Level# body"}},
		{"interface method type", "Do(x int) error", "Do(x int) bool", []string{p + "I#Do(). signature", p + "I#Do(). body", p + "I# signature", p + "I# body"}},
		{"alias target", "type Alias = T", "type Alias = I", []string{p + "Alias# signature", p + "Alias# body"}},
		{"variable type", "var V int = 1", "var V int64 = 1", []string{p + "V. signature"}},
		{"constant type", "L0 Level = iota", "L0 int = iota", []string{p + "L0. signature", p + "L1. signature", p + "L2. signature"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			after := fingerprintsOf(t, mutate(t, base, tt.old, tt.new))
			wantChanges(t, tt.name, before, after, tt.want...)
		})
	}
}

func TestFingerprintValueIsBody(t *testing.T) {
	before := fingerprintsOf(t, base)
	after := fingerprintsOf(t, mutate(t, base, "const Max = 10", "const Max = 20"))
	wantChanges(t, "constant value", before, after, p+"Max. body")
	after = fingerprintsOf(t, mutate(t, base, "var V int = 1", "var V int = 2"))
	wantChanges(t, "variable value", before, after, p+"V. body")
}

func TestFingerprintStructFields(t *testing.T) {
	before := fingerprintsOf(t, base)

	// Unexported field: the type body and the field change; the type signature
	// does not.
	after := fingerprintsOf(t, mutate(t, base, "\tb string\n", "\tb []byte\n"))
	wantChanges(t, "unexported field type", before, after, p+"T# body", p+"T#b. signature", p+"T#b. body")

	// Renaming an unexported field is a different symbol, not a signature change.
	after = fingerprintsOf(t, mutate(t, base, "\tb string\n", "\tz string\n"))
	wantChanges(t, "unexported field rename", before, after, p+"T# body", p+"T#b. removed", p+"T#z. added")

	// An unexported field's tag is not part of the signature either.
	after = fingerprintsOf(t, mutate(t, base, "\tb string\n", "\tb string `json:\"-\"`\n"))
	wantChanges(t, "unexported field tag", before, after, p+"T# body", p+"T#b. signature", p+"T#b. body")

	// Exported field: the type signature changes too.
	after = fingerprintsOf(t, mutate(t, base, "\tA int `", "\tA int64 `"))
	wantChanges(t, "exported field type", before, after, p+"T# signature", p+"T# body", p+"T#A. signature", p+"T#A. body")

	// An exported field's tag.
	after = fingerprintsOf(t, mutate(t, base, "`json:\"a\"`", "`json:\"alpha\"`"))
	wantChanges(t, "exported field tag", before, after, p+"T# signature", p+"T# body", p+"T#A. signature", p+"T#A. body")

	// Adding an exported field.
	after = fingerprintsOf(t, mutate(t, base, "\tb string\n", "\tb string\n\tE int\n"))
	wantChanges(t, "added exported field", before, after, p+"T# signature", p+"T# body", p+"T#E. added")

	// "C, D bool" and two lines are the same declaration.
	after = fingerprintsOf(t, mutate(t, base, "\tC, D bool\n", "\tC bool\n\tD bool\n"))
	wantChanges(t, "split field declaration", before, after)
}

func TestFingerprintConstIotaInsertion(t *testing.T) {
	before := fingerprintsOf(t, base)
	// Inserting a constant before L1 shifts the iota of L1 and L2, which repeat
	// the expression; L0 is untouched and no signature changes.
	after := fingerprintsOf(t, mutate(t, base, "\tL1\n", "\tLNew\n\tL1\n"))
	wantChanges(t, "iota insertion", before, after,
		p+"L1. body", p+"L2. body", p+"LNew. added")
	// Appending a constant leaves the others alone.
	after = fingerprintsOf(t, mutate(t, base, "\tL2\n", "\tL2\n\tL3\n"))
	wantChanges(t, "iota append", before, after, p+"L3. added")
}

func TestFingerprintDirectives(t *testing.T) {
	before := fingerprintsOf(t, base)
	tests := []struct {
		name string
		doc  string
		want bool // whether the signature changes
	}{
		{"go:noinline", "//go:noinline", true},
		{"go:linkname", "//go:linkname F runtime.f", true},
		{"go:nosplit", "//go:nosplit", true},
		{"export", "//export F", true},
		{"extern", "//extern f", true},
		{"nolint", "//nolint:all", false},
		{"lint:ignore", "//lint:ignore U1000 x", false},
		{"plain comment", "// go:noinline", false},
		{"line directive text", "// +build linux", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			after := fingerprintsOf(t, mutate(t, base, "// F does a thing.\n", "// F does a thing.\n"+tt.doc+"\n"))
			if tt.want {
				wantChanges(t, tt.name, before, after, p+"F(). signature")
			} else {
				wantChanges(t, tt.name, before, after)
			}
		})
	}

	// Directives of a declaration inside a group and of a type.
	after := fingerprintsOf(t, mutate(t, base, "// Level is a level.\n", "// Level is a level.\n//go:notinheap\n"))
	wantChanges(t, "type directive", before, after, p+"Level# signature")
	after = fingerprintsOf(t, mutate(t, base, "\t// L0 is the first level.\n", "\t// L0 is the first level.\n\t//go:embed x\n"))
	wantChanges(t, "grouped spec directive", before, after, p+"L0. signature")
}

func TestFingerprintBuildConstraint(t *testing.T) {
	plain := fingerprintsOf(t, base)
	linux := fingerprintsOf(t, "//go:build linux\n\n"+base)
	windows := fingerprintsOf(t, "//go:build windows\n\n"+base)

	// The expression is part of every symbol's signature and nothing else.
	for id, f := range plain {
		if f["body"] != linux[id]["body"] || f["signature"] == linux[id]["signature"] {
			t.Errorf("%s: adding //go:build linux: body changed or signature stayed", id)
		}
		if linux[id]["signature"] == windows[id]["signature"] || linux[id]["body"] != windows[id]["body"] {
			t.Errorf("%s: //go:build linux and windows must differ in the signature only", id)
		}
	}
	// The expression is normalized: spacing does not matter.
	spaced := fingerprintsOf(t, "//go:build   (linux&&amd64)||darwin\n\n"+base)
	normal := fingerprintsOf(t, "//go:build (linux && amd64) || darwin\n\n"+base)
	wantChanges(t, "constraint spacing", normal, spaced)
	other := fingerprintsOf(t, "//go:build (linux && arm64) || darwin\n\n"+base)
	if len(changes(normal, other)) == 0 {
		t.Error("a different build expression did not change any fingerprint")
	}
	// A package comment above the constraint does not matter.
	withDoc := fingerprintsOf(t, "//go:build linux\n\n// Package p is documented.\n"+base)
	wantChanges(t, "package comment", linux, withDoc)
}

func TestFingerprintVariants(t *testing.T) {
	linux := "//go:build linux\n\npackage p\n\nfunc H() string { return \"a\" }\n"
	windows := "//go:build windows\n\npackage p\n\nfunc H() string { return \"b\" }\n"
	both := fingerprintsOfFiles(t, map[string]string{"p/h_linux.go": linux, "p/h_windows.go": windows})
	id := p + "H()."

	// One definition alone differs from the combination of both.
	alone := fingerprintsOfFiles(t, map[string]string{"p/h_linux.go": linux})
	if alone[id]["body"] == both[id]["body"] || alone[id]["signature"] == both[id]["signature"] {
		t.Error("the fingerprint ignores the second variant")
	}
	// Moving the definitions to other file names changes nothing.
	moved := fingerprintsOfFiles(t, map[string]string{"p/z.go": linux, "p/a.go": windows})
	wantChanges(t, "renamed files", both, moved)
	swapped := fingerprintsOfFiles(t, map[string]string{"p/h_linux.go": windows, "p/h_windows.go": linux})
	wantChanges(t, "swapped files", both, swapped)
	// Changing either variant's body changes the body fingerprint.
	changed := fingerprintsOfFiles(t, map[string]string{
		"p/h_linux.go":   linux,
		"p/h_windows.go": strings.Replace(windows, `"b"`, `"c"`, 1),
	})
	wantChanges(t, "second variant body", both, changed, id+" body")
	// Changing a variant's constraint changes the signature fingerprint.
	retagged := fingerprintsOfFiles(t, map[string]string{
		"p/h_linux.go":   strings.Replace(linux, "linux", "linux && amd64", 1),
		"p/h_windows.go": windows,
	})
	wantChanges(t, "variant constraint", both, retagged, id+" signature")
}

func TestFingerprintLineEndings(t *testing.T) {
	lf := fingerprintsOf(t, base+"\nconst Raw = `a\nb`\n")
	crlf := fingerprintsOf(t, strings.ReplaceAll(base+"\nconst Raw = `a\nb`\n", "\n", "\r\n"))
	if !maps.EqualFunc(lf, crlf, maps.Equal) {
		t.Errorf("CRLF changed fingerprints: %v", changes(lf, crlf))
	}
	if len(lf) == 0 {
		t.Fatal("no symbols")
	}
}

// The order in which the core lists the files must not matter.
func TestFingerprintFileOrder(t *testing.T) {
	fsys := os.DirFS("testdata/fingerprints/module")
	files := fixtureFiles(t, fsys)
	req := func(order []string) analyzer.Result {
		res, err := goanalyzer.New().Analyze(t.Context(), analyzer.Request{Files: order, Mode: analyzer.ModeSyntactic, FS: fsys})
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	want := printsOf(t, req(files))
	reversed := slices.Clone(files)
	slices.Reverse(reversed)
	rotated := append(slices.Clone(files[2:]), files[:2]...)
	for _, order := range [][]string{reversed, rotated} {
		if got := printsOf(t, req(order)); !maps.EqualFunc(got, want, maps.Equal) {
			t.Errorf("order %v changed fingerprints: %v", order, changes(want, got))
		}
	}
}

// goldenPath is the committed expectation for the fixture module. The same
// file is compared on every CI operating system.
const goldenPath = "testdata/fingerprints/golden.json"

func analyzeFixture(t *testing.T, dir string) prints {
	t.Helper()
	fsys := os.DirFS(dir)
	res := analyzeFS(t, fsys, fixtureFiles(t, fsys)...)
	if res.Status != analyzer.StatusComplete {
		t.Fatalf("status = %s: %v", res.Status, res.Diagnostics)
	}
	return printsOf(t, res)
}

func readGolden(t *testing.T) prints {
	t.Helper()
	data, err := os.ReadFile(goldenPath)
	if err != nil {
		t.Fatal(err)
	}
	var golden prints
	if err := json.Unmarshal(data, &golden); err != nil {
		t.Fatal(err)
	}
	return golden
}

func TestFingerprintGolden(t *testing.T) {
	got := analyzeFixture(t, "testdata/fingerprints/module")
	if *update {
		data, err := json.MarshalIndent(got, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(goldenPath, append(data, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	golden := readGolden(t)
	if !maps.EqualFunc(got, golden, maps.Equal) {
		t.Errorf("fingerprints differ from %s (run with -update after an intended rule change, and bump the schema version): %v",
			goldenPath, changes(golden, got))
	}
	if len(golden) < 30 {
		t.Errorf("the golden file has only %d symbols", len(golden))
	}
}

// The fixture copied with CRLF line endings gives the same golden result.
func TestFingerprintGoldenCRLF(t *testing.T) {
	src := "testdata/fingerprints/module"
	dst := t.TempDir()
	err := filepath.WalkDir(src, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		crlf := strings.ReplaceAll(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n", "\r\n")
		out := filepath.Join(dst, rel)
		if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
			return err
		}
		return os.WriteFile(out, []byte(crlf), 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
	if got, golden := analyzeFixture(t, dst), readGolden(t); !maps.EqualFunc(got, golden, maps.Equal) {
		t.Errorf("the CRLF copy differs from the golden file: %v", changes(golden, got))
	}
}
