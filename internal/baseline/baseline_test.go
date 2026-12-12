package baseline

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/shutx-net/stumble/internal/fingerprint"
	"github.com/shutx-net/stumble/internal/links"
)

func sample() *Lock {
	l := New()
	l.References = []Reference{
		{Document: "docs/b.md", Text: "Put", Kind: KindSymbol, Target: "go:m/p:Put()."},
		{Document: "docs/a.md", Text: "z/y.go", Kind: KindPath, Target: "z/y.go"},
		{Document: "docs/a.md", Text: "Alpha", Kind: KindSymbol, Target: "go:m/p:Alpha()."},
	}
	l.Accepted = []Accepted{
		{Link: "b", State: "sha256:2", SectionDigest: "sha256:s"},
		{Link: "a", State: "sha256:1", SectionDigest: "sha256:s", SignatureDigest: "sha256:g", BodyDigest: "sha256:d"},
	}
	return l
}

func TestBaselineFormatLayout(t *testing.T) {
	got := string(Format(sample()))
	want := `version = 1
fingerprint_schema = 1

[[references]]
document = "docs/a.md"
text = "Alpha"
kind = "symbol"
target = "go:m/p:Alpha()."

[[references]]
document = "docs/a.md"
text = "z/y.go"
kind = "path"
target = "z/y.go"

[[references]]
document = "docs/b.md"
text = "Put"
kind = "symbol"
target = "go:m/p:Put()."

[[accepted]]
link = "a"
state = "sha256:1"
section_digest = "sha256:s"
signature_digest = "sha256:g"
body_digest = "sha256:d"

[[accepted]]
link = "b"
state = "sha256:2"
section_digest = "sha256:s"
`
	if got != want {
		t.Errorf("layout:\n%s\nwant:\n%s", got, want)
	}
}

func TestBaselineByteStableAcrossInputOrder(t *testing.T) {
	a := sample()
	b := sample()
	slices.Reverse(b.References)
	slices.Reverse(b.Accepted)
	if !bytes.Equal(Format(a), Format(b)) {
		t.Errorf("order changed the bytes:\n%s\n%s", Format(a), Format(b))
	}
}

func TestBaselineRoundTripEscaping(t *testing.T) {
	l := New()
	l.References = []Reference{
		{Document: "docs/日本語.md", Text: `say "hi" \ back` + "\t", Kind: KindSymbol, Target: "go:m/p:Ünï()."},
		{Document: "docs/a.md", Text: "ctl\x01\x7f", Kind: KindPath, Target: "a b/c.go"},
	}
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".stumble"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := Write(dir, l); err != nil {
		t.Fatal(err)
	}
	got, err := Read(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got.References, sortedRefs(l.References)) {
		t.Errorf("round trip: %+v", got.References)
	}
	first, _ := os.ReadFile(filepath.Join(dir, Path))
	if !strings.Contains(string(first), "日本語") || !strings.Contains(string(first), `\"hi\" \\ back\t`) {
		t.Errorf("escaping:\n%s", first)
	}
	if err := Write(dir, got); err != nil {
		t.Fatal(err)
	}
	second, _ := os.ReadFile(filepath.Join(dir, Path))
	if !bytes.Equal(first, second) {
		t.Errorf("rewrite changed the bytes")
	}
	if !bytes.HasSuffix(first, []byte("\n")) || bytes.HasSuffix(first, []byte("\n\n")) || bytes.Contains(first, []byte("\r")) {
		t.Errorf("line endings: %q", first)
	}
}

func sortedRefs(in []Reference) []Reference {
	l := &Lock{References: in}
	p, _ := Parse(Format(l))
	return p.References
}

func TestBaselineRejectsUnknownKeyAndVersion(t *testing.T) {
	for name, src := range map[string]string{
		"unknown top-level key": "version = 1\nfingerprint_schema = 1\nextra = 1\n",
		"unknown table key":     "version = 1\nfingerprint_schema = 1\n\n[[references]]\ndocument = \"a\"\ntext = \"b\"\nkind = \"path\"\ntarget = \"c\"\nbogus = \"x\"\n",
		"wrong version":         "version = 2\nfingerprint_schema = 1\n",
		"unknown kind":          "version = 1\nfingerprint_schema = 1\n\n[[references]]\ndocument = \"a\"\ntext = \"b\"\nkind = \"x\"\ntarget = \"c\"\n",
	} {
		if _, err := Parse([]byte(src)); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestBaselineMissingFileIsEmpty(t *testing.T) {
	l, err := Read(t.TempDir())
	if err != nil || l.Version != Version || len(l.References) != 0 {
		t.Errorf("Read = %+v, %v", l, err)
	}
}

func TestStateDigest(t *testing.T) {
	link := links.Link{ID: "l", Section: "docs/a.md#x", Target: "go:m/p:F().", Relation: "describes", Watch: []string{"body", "signature"}}
	acc := Accepted{Link: "l", SectionDigest: "sha256:s", SignatureDigest: "sha256:g", BodyDigest: "sha256:b"}
	want := fingerprint.Digest("stumble-state-v1", []byte("section=docs/a.md#x\ntarget=go:m/p:F().\nwatch=body,signature\nsection_digest=sha256:s\nbody_digest=sha256:b\nsignature_digest=sha256:g\n"))
	if got := StateDigest(link, acc); got != want {
		t.Errorf("StateDigest = %s, want %s", got, want)
	}
	for name, mutate := range map[string]func(*links.Link, *Accepted){
		"section": func(l *links.Link, _ *Accepted) { l.Section = "docs/a.md#y" },
		"target":  func(l *links.Link, _ *Accepted) { l.Target = "go:m/p:G()." },
		"watch":   func(l *links.Link, _ *Accepted) { l.Watch = []string{"signature"} },
		"digest":  func(_ *links.Link, a *Accepted) { a.BodyDigest = "sha256:c" },
	} {
		l, a := link, acc
		mutate(&l, &a)
		if StateDigest(l, a) == want {
			t.Errorf("changing the %s did not change the state digest", name)
		}
	}
	// An unwatched digest is not part of the state.
	l := link
	l.Watch = []string{"signature"}
	a := acc
	a.BodyDigest = "sha256:other"
	if StateDigest(l, a) != StateDigest(l, acc) {
		t.Error("an unwatched digest changed the state digest")
	}
}
