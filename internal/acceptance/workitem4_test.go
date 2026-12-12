package acceptance

import (
	"context"
	"encoding/json"
	"io/fs"
	"maps"
	"math/rand/v2"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/shutx-net/stumble/internal/analyzer"
	"github.com/shutx-net/stumble/internal/analyzer/builtin"
	"github.com/shutx-net/stumble/internal/analyzer/goanalyzer"
	"github.com/shutx-net/stumble/internal/config"
	"github.com/shutx-net/stumble/internal/testkit"
)

// The fingerprint fixture and its golden file belong to the Go analyzer; the
// acceptance tests run the whole engine over copies of them.
const (
	fixtureModule = "../analyzer/goanalyzer/testdata/fingerprints/module"
	fixtureGolden = "../analyzer/goanalyzer/testdata/fingerprints/golden.json"
)

// fingerprintsOf returns the fingerprints of every symbol of the repository,
// found by running the engine; nil analyzers means the built-in ones.
func fingerprintsOf(t *testing.T, dir string, analyzers []analyzer.Analyzer) map[string]map[string]string {
	t.Helper()
	if analyzers == nil {
		analyzers = builtin.Analyzers()
	}
	out := execute(t, dir, analyzers)
	got := map[string]map[string]string{}
	for _, s := range out.Analysis.Symbols {
		if len(s.Fingerprints) != 2 {
			t.Fatalf("%s: fingerprints = %v", s.ID, s.Fingerprints)
		}
		got[s.ID] = s.Fingerprints
	}
	return got
}

// fixtureRepo returns the files of a repository made of the fingerprint
// fixture module and a document, with line endings converted when crlf is set.
func fixtureRepo(t *testing.T, crlf bool) map[string]string {
	t.Helper()
	files := map[string]string{
		config.Path: config.DefaultTemplate,
		"docs/guide.md": "# Guide\n\nSee [the types](../types.go) and [the missing page](missing.md).\n\n" +
			"## Hashing\n\nSee [back](#guide).\n",
	}
	src := os.DirFS(fixtureModule)
	err := fs.WalkDir(src, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := fs.ReadFile(src, p)
		if err != nil {
			return err
		}
		files[p] = string(data)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if crlf {
		for name, content := range files {
			files[name] = strings.ReplaceAll(strings.ReplaceAll(content, "\r\n", "\n"), "\n", "\r\n")
		}
	}
	return files
}

func readGolden(t *testing.T) map[string]map[string]string {
	t.Helper()
	data, err := os.ReadFile(fixtureGolden)
	if err != nil {
		t.Fatal(err)
	}
	var golden map[string]map[string]string
	if err := json.Unmarshal(data, &golden); err != nil {
		t.Fatal(err)
	}
	return golden
}

// AC-14: a formatting-only or comment-only change of a Go file leaves both
// fingerprints of every symbol unchanged. The end-to-end STALE check follows
// with the baseline (work item 7).
func TestAC14_FormattingOnly(t *testing.T) {
	const original = `package p

// Add adds two numbers.
func Add(a int, b int) int {
	return a + b
}

type Point struct {
	X, Y int
}

const Limit = 10
`
	const reformatted = `package p

/* Add
adds two numbers, differently described. */
func   Add( a int,
	b int )   int { // trailing comment
	// inner comment
	return a+b }

type Point struct { X,
Y int }  // the point

const (
	Limit = 10 // the limit
)
`
	repo := func(src string) string {
		return testkit.NewRepo(t, map[string]string{"go.mod": "module example.org/p\n", "p.go": src})
	}
	before := fingerprintsOf(t, repo(original), nil)
	after := fingerprintsOf(t, repo(reformatted), nil)
	if len(before) != 5 {
		t.Fatalf("symbols = %v, want 5", slices.Sorted(maps.Keys(before)))
	}
	if !maps.EqualFunc(before, after, maps.Equal) {
		t.Errorf("formatting or comments changed the fingerprints:\nbefore %v\nafter  %v", before, after)
	}

	// Control: a change of the code does change them.
	changed := fingerprintsOf(t, repo(strings.Replace(original, "a + b", "a - b", 1)), nil)
	id := "go:example.org/p:Add()."
	if changed[id]["body"] == before[id]["body"] || changed[id]["signature"] != before[id]["signature"] {
		t.Errorf("a body change must change the body fingerprint only: %v vs %v", changed[id], before[id])
	}
}

// AC-22: the fingerprints and the report of a repository do not depend on the
// line endings of its files, and the fixture's fingerprints equal the committed
// golden file. The test runs on every CI operating system, so the golden
// comparison also shows that the operating system does not matter.
func TestAC22_LineEndingsAndOS(t *testing.T) {
	golden := readGolden(t)
	lf := testkit.NewRepo(t, fixtureRepo(t, false))
	crlf := testkit.NewRepo(t, fixtureRepo(t, true))

	if got := fingerprintsOf(t, lf, nil); !maps.EqualFunc(got, golden, maps.Equal) {
		t.Errorf("LF repository differs from the golden file: %d symbols, golden has %d", len(got), len(golden))
	}
	if got := fingerprintsOf(t, crlf, nil); !maps.EqualFunc(got, golden, maps.Equal) {
		t.Errorf("CRLF repository differs from the golden file: %d symbols, golden has %d", len(got), len(golden))
	}

	// The report is byte-identical, and it is not empty: the missing page is
	// reported.
	a := testkit.Run(t, lf, "check", "--format", "json")
	b := testkit.Run(t, crlf, "check", "--format", "json")
	if a.Code != b.Code || a.Stdout != b.Stdout || a.Stderr != b.Stderr {
		t.Errorf("check output differs between LF and CRLF:\nLF   (exit %d) %s\nCRLF (exit %d) %s", a.Code, a.Stdout, b.Code, b.Stdout)
	}
	if !strings.Contains(a.Stdout, "missing.md") {
		t.Errorf("the report does not mention the broken link:\n%s", a.Stdout)
	}
}

// AC-22 (accepted state): a link accepted on LF files is still current after
// the document and the Go source are converted to CRLF, and the report is
// byte-identical.
func TestAC22_AcceptedLinkSurvivesCRLF(t *testing.T) {
	dir := trackedRepo(t)
	// A broken link outside the linked section keeps the report non-empty.
	replaceIn(t, dir, "docs/storage.md", "Unrelated text.", "Unrelated text, see [the missing page](missing.md).")
	mustAccept(t, dir, "hash-algo")
	wantNoChange(t, dir)
	lf := testkit.Run(t, dir, "check", "--format", "json")
	if !strings.Contains(lf.Stdout, "missing.md") || strings.Contains(lf.Stdout, "STALE_") {
		t.Fatalf("unexpected LF report:\n%s", lf.Stdout)
	}

	for _, rel := range []string{"docs/storage.md", "internal/store/store.go"} {
		src := testkit.Read(t, dir, rel)
		if strings.Contains(src, "\r") {
			t.Fatalf("%s already has CR", rel)
		}
		testkit.Write(t, dir, rel, strings.ReplaceAll(src, "\n", "\r\n"))
	}
	crlf := testkit.Run(t, dir, "check", "--format", "json")
	if strings.Contains(crlf.Stdout, "STALE_") || strings.Contains(crlf.Stdout, "UNREVIEWED_LINK") {
		t.Errorf("CRLF conversion produced a change diagnostic:\n%s", crlf.Stdout)
	}
	if lf.Code != crlf.Code || lf.Stdout != crlf.Stdout || lf.Stderr != crlf.Stderr {
		t.Errorf("report differs between LF and CRLF:\nLF   (exit %d) %s\nCRLF (exit %d) %s", lf.Code, lf.Stdout, crlf.Code, crlf.Stdout)
	}
	wantNoChange(t, dir)
}

// shuffled passes the files to the Go analyzer in a random order.
type shuffled struct {
	*goanalyzer.Analyzer
	rng *rand.Rand
}

func (s shuffled) Analyze(ctx context.Context, req analyzer.Request) (analyzer.Result, error) {
	files := slices.Clone(req.Files)
	s.rng.Shuffle(len(files), func(i, j int) { files[i], files[j] = files[j], files[i] })
	req.Files = files
	return s.Analyzer.Analyze(ctx, req)
}

// The order of the files the core hands to an analyzer does not matter.
func TestWorkItem4_FileOrder(t *testing.T) {
	dir := testkit.NewRepo(t, fixtureRepo(t, false))
	want := fingerprintsOf(t, dir, nil)
	rng := rand.New(rand.NewPCG(7, 11))
	for range 4 {
		got := fingerprintsOf(t, dir, []analyzer.Analyzer{shuffled{goanalyzer.New(), rng}})
		if !maps.EqualFunc(got, want, maps.Equal) {
			t.Fatalf("a different file order changed the fingerprints")
		}
	}
}
