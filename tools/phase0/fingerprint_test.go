package main

import (
	"strings"
	"testing"
)

// digests parses src as file path and returns the signature and body digests of desc.
func digests(t *testing.T, path, src, desc string) (sig, body string) {
	t.Helper()
	sym := symbols(t, map[string]string{path: src})[desc]
	if sym == nil {
		t.Fatalf("symbol %q not found", desc)
	}
	return sym.Sig, sym.Body
}

// symbols parses the files of one directory and aggregates them.
func symbols(t *testing.T, files map[string]string) map[string]*Symbol {
	t.Helper()
	var list []*ParsedFile
	for path, src := range files {
		pf, err := ParseGoFile(path, []byte(src))
		if err != nil {
			t.Fatalf("parse %s: %v", path, err)
		}
		list = append(list, pf)
	}
	m, _ := AggregateDir(".", list)
	return m
}

const baseFunc = `package p

// Sum adds numbers.
func Sum(a, b int) int {
	return a + b
}
`

func TestFingerprintChanges(t *testing.T) {
	baseSig, baseBody := digests(t, "a.go", baseFunc, "Sum().")
	tests := []struct {
		name     string
		src      string
		sameSig  bool
		sameBody bool
	}{
		{"formatting only", "package p\nfunc Sum( a,b int )int{\nreturn a+b}\n", true, true},
		{"comment only", "package p\n\n// Different doc.\nfunc Sum(a, b int) int {\n\t// a comment\n\treturn a + b /* x */\n}\n", true, true},
		{"body only", strings.Replace(baseFunc, "a + b", "b + a", 1), true, false},
		{"parameter type", strings.Replace(baseFunc, "a, b int", "a, b int64", 1), false, true},
		{"result type", strings.Replace(baseFunc, ") int {", ") int64 {", 1), false, true},
		{"parameter rename keeps signature", "package p\nfunc Sum(x, y int) int {\n\treturn x + y\n}\n", true, false},
		{"go directive", strings.Replace(baseFunc, "func Sum", "//go:noinline\nfunc Sum", 1), false, true},
		{"export directive", strings.Replace(baseFunc, "func Sum", "//export Sum\nfunc Sum", 1), false, true},
		{"build constraint", "//go:build linux\n\n" + baseFunc, false, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			sig, body := digests(t, "a.go", tc.src, "Sum().")
			if (sig == baseSig) != tc.sameSig {
				t.Errorf("signature digest same=%v, want %v", sig == baseSig, tc.sameSig)
			}
			if (body == baseBody) != tc.sameBody {
				t.Errorf("body digest same=%v, want %v", body == baseBody, tc.sameBody)
			}
		})
	}
}

func TestDirectiveChangeAltersSignature(t *testing.T) {
	plain := "package p\n//go:noinline\nfunc F() {}\n"
	other := "package p\n//go:nosplit\nfunc F() {}\n"
	s1, b1 := digests(t, "a.go", plain, "F().")
	s2, b2 := digests(t, "a.go", other, "F().")
	if s1 == s2 {
		t.Error("changing the //go: directive must change the signature digest")
	}
	if b1 != b2 {
		t.Error("changing the //go: directive must keep the body digest")
	}
}

func TestLineEndings(t *testing.T) {
	lf := "package p\n\nfunc F() string {\n\treturn `a\nb`\n}\n"
	crlf := strings.ReplaceAll(lf, "\n", "\r\n")
	s1, b1 := digests(t, "a.go", lf, "F().")
	s2, b2 := digests(t, "a.go", crlf, "F().")
	if s1 != s2 || b1 != b2 {
		t.Error("LF and CRLF sources must give identical digests")
	}
}

func TestTypeAndMembers(t *testing.T) {
	base := "package p\ntype T struct {\n\tA int\n}\n"
	sym := symbols(t, map[string]string{"a.go": base})
	baseSig, baseBody := sym["T#"].Sig, sym["T#"].Body
	if sym["T#A."] == nil || sym["T#A."].Kind != kindField {
		t.Fatal("field T#A. not found")
	}

	unexp := symbols(t, map[string]string{"a.go": "package p\ntype T struct {\n\tA int\n\ta string `json:\"a\"`\n}\n"})
	if unexp["T#"].Sig != baseSig {
		t.Error("adding an unexported field must keep the type signature")
	}
	if unexp["T#"].Body == baseBody {
		t.Error("adding an unexported field must change the type body")
	}
	exp := symbols(t, map[string]string{"a.go": "package p\ntype T struct {\n\tA int\n\tB string\n}\n"})
	if exp["T#"].Sig == baseSig || exp["T#"].Body == baseBody {
		t.Error("adding an exported field must change both digests")
	}
	if exp["T#B."] == nil {
		t.Error("exported field B must be a symbol")
	}
}

func TestSymbolSelection(t *testing.T) {
	src := `package p

import "fmt"

type Store struct{ items map[string]int; _ int }
type I interface {
	Get(key string) int
	fmt.Stringer
}

func init() {}
func _() {}
var _ = 1
var x, Y = 1, 2
const (
	A = iota
	B
)
func (s *Store) Put(k string) {}
func (Store) Len() int { return 0 }
`
	got := symbols(t, map[string]string{"a.go": src})
	want := []string{"Store#", "Store#items.", "Store#Put().", "Store#Len().", "I#", "I#Get().", "x.", "Y.", "A.", "B."}
	for _, d := range want {
		if got[d] == nil {
			t.Errorf("missing symbol %q", d)
		}
	}
	for _, d := range []string{"init().", "_().", "_.", "Store#_."} {
		if got[d] != nil {
			t.Errorf("unexpected symbol %q", d)
		}
	}
	if len(got) != len(want) {
		t.Errorf("got %d symbols, want %d", len(got), len(want))
	}
	if !got["Store#Put()."].Exported || got["Store#items."].Exported || got["x."].Exported {
		t.Error("unexpected exported flags")
	}
	if got["A."].Body == got["B."].Body {
		t.Error("iota constants A and B must have different bodies")
	}
}

func TestConstAndVarSplit(t *testing.T) {
	s1, b1 := digests(t, "a.go", "package p\nconst C int = 1\n", "C.")
	s2, b2 := digests(t, "a.go", "package p\nconst C int = 2\n", "C.")
	s3, _ := digests(t, "a.go", "package p\nconst C int64 = 1\n", "C.")
	if s1 != s2 || b1 == b2 {
		t.Error("a changed initializer must change the body only")
	}
	if s1 == s3 {
		t.Error("a changed declared type must change the signature")
	}
}

func TestVariants(t *testing.T) {
	linux := "//go:build linux\n\npackage p\n\nfunc Hash() int { return 1 }\n"
	windows := "//go:build windows\n\npackage p\n\nfunc Hash() int { return 2 }\n"
	a := symbols(t, map[string]string{"hash_linux.go": linux, "hash_windows.go": windows})
	b := symbols(t, map[string]string{"x.go": windows, "y.go": linux})
	if len(a) != 1 || a["Hash()."].Variants != 2 {
		t.Fatalf("want one symbol with two variants, got %d symbols", len(a))
	}
	if a["Hash()."].Sig != b["Hash()."].Sig || a["Hash()."].Body != b["Hash()."].Body {
		t.Error("variant digests must not depend on file order or file names")
	}
	single := symbols(t, map[string]string{"hash_linux.go": linux})
	if single["Hash()."].Body == a["Hash()."].Body {
		t.Error("adding a variant must change the body digest")
	}
}

func TestForeignPackageSkipped(t *testing.T) {
	var list []*ParsedFile
	for path, src := range map[string]string{
		"a.go":   "package p\nfunc A() {}\n",
		"b.go":   "package p\nfunc B() {}\n",
		"gen.go": "//go:build ignore\n\npackage main\nfunc Main() {}\n",
	} {
		pf, err := ParseGoFile(path, []byte(src))
		if err != nil {
			t.Fatal(err)
		}
		list = append(list, pf)
	}
	m, skipped := AggregateDir(".", list)
	if skipped != 1 || m["Main()."] != nil || m["A()."] == nil {
		t.Errorf("skipped=%d, symbols=%d", skipped, len(m))
	}
}

func TestParseError(t *testing.T) {
	if _, err := ParseGoFile("a.go", []byte("package p\nfunc (")); err == nil {
		t.Error("want a parse error")
	}
}
