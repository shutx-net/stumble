package acceptance

import (
	"crypto/sha256"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shutx-net/stumble/internal/diag"
	"github.com/shutx-net/stumble/internal/testkit"
)

// goStore is a small Go module with a store package, so documents can
// reference real symbols and paths.
func goStore(extra map[string]string) map[string]string {
	files := map[string]string{
		"go.mod":                  "module example.org/fixture\n",
		"internal/store/store.go": "package store\n\ntype Store struct{}\n\nfunc (s *Store) Put() {}\n\nfunc ComputeHash(data []byte) string { return \"\" }\n",
		"internal/store/hash.go":  "package store\n\nconst MaxSize2 = 10\n",
	}
	for k, v := range extra {
		files[k] = v
	}
	return files
}

// treeHash hashes every file below dir, to show a command wrote nothing.
func treeHash(t *testing.T, dir string) string {
	t.Helper()
	h := sha256.New()
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		_, _ = fmt.Fprintln(h, rel, d.IsDir())
		if !d.IsDir() {
			data, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			h.Write(data)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

func TestAC02_BrokenInlinePath(t *testing.T) {
	dir := testkit.NewRepo(t, goStore(map[string]string{
		"docs/guide.md": "# Guide\n\nThe hash lives in `internal/store/hash.go`.\n",
	}))
	rep, code := testkit.CheckJSON(t, dir)
	if code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	if got := rep.Find(diag.UnrecordedReference, "docs/guide.md", 3); len(got) != 1 {
		t.Fatalf("before deletion: %+v", rep.Diagnostics)
	}
	// Nothing was ever recorded; deleting the target still breaks the path.
	testkit.Remove(t, dir, "internal/store/hash.go")
	rep, code = testkit.CheckJSON(t, dir)
	if code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}
	got := rep.Find(diag.BrokenReference, "docs/guide.md", 3)
	if len(got) != 1 || got[0].Message != "Path `internal/store/hash.go` does not exist." {
		t.Fatalf("after deletion: %+v", rep.Diagnostics)
	}
	if got[0].Severity != diag.Error || got[0].Reference == nil || got[0].Reference.Form != "path" {
		t.Errorf("diagnostic = %+v", got[0])
	}
}

func TestAC04_UnresolvedSymbolStaysNotice(t *testing.T) {
	dir := testkit.NewRepo(t, goStore(map[string]string{
		"docs/guide.md": "# Guide\n\nCall `store.Missing` or `Missing()` or `hash.go` or `nothing.go`.\n",
	}))
	rep, code := testkit.CheckJSON(t, dir)
	if code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	for _, d := range rep.Diagnostics {
		if d.Rule == diag.BrokenReference {
			t.Fatalf("unexpected BROKEN_REFERENCE: %+v", d)
		}
	}
	texts := map[string]bool{}
	for _, d := range rep.Find(diag.UnresolvedReference, "docs/guide.md", 3) {
		if d.Severity != diag.Notice {
			t.Errorf("severity = %v, want notice", d.Severity)
		}
		texts[d.Reference.Text] = true
		if want := "`" + d.Reference.Text + "` does not resolve to any symbol or file."; d.Message != want {
			t.Errorf("message = %q, want %q", d.Message, want)
		}
	}
	if len(texts) != 3 || !texts["store.Missing"] || !texts["Missing()"] || !texts["nothing.go"] {
		t.Errorf("unresolved texts = %v, want the qualified, call and filename forms", texts)
	}
	// hash.go is a unique file name and resolves.
	if got := rep.Find(diag.UnrecordedReference, "docs/guide.md", 3); len(got) != 1 || got[0].Reference.Text != "hash.go" {
		t.Errorf("hash.go: %+v", got)
	}
}

func TestAC05_NonPathSeparators(t *testing.T) {
	dir := testkit.NewRepo(t, goStore(map[string]string{
		"docs/guide.md": "# Guide\n\nSend `application/json` to `owner/repo` with `GET /api/users` and `text/html`.\n" +
			"Use `internal and/or store` and `and/or`.\n",
	}))
	rep, code := testkit.CheckJSON(t, dir)
	if code != 0 || len(rep.Diagnostics) != 0 {
		t.Fatalf("exit %d, diagnostics %+v", code, rep.Diagnostics)
	}
	if s := rep.Summary.Skipped; s.URL+s.OutsideRepository+s.Excluded != 0 {
		t.Errorf("skipped = %+v, want none", s)
	}
}

const twoStores = "package %s\n\ntype Store struct{}\n\nfunc (s *Store) Put() {}\n"

func TestAC19_AmbiguousSymbol(t *testing.T) {
	dir := testkit.NewRepo(t, map[string]string{
		"go.mod":        "module example.org/fixture\n",
		"a/a.go":        fmt.Sprintf(twoStores, "a"),
		"b/b.go":        fmt.Sprintf(twoStores, "b"),
		"docs/guide.md": "# Guide\n\nUse `Put()` and `Store.Put`, or `a.Store.Put`.\n",
	})
	rep, code := testkit.CheckJSON(t, dir)
	if code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	amb := rep.Find(diag.AmbiguousReference, "docs/guide.md", 3)
	if len(amb) != 2 {
		t.Fatalf("want two AMBIGUOUS_REFERENCE, got %+v", rep.Diagnostics)
	}
	for _, d := range amb {
		if len(d.Candidates) != 2 || !strings.HasPrefix(d.Candidates[0], "go:example.org/fixture/a:") ||
			!strings.HasPrefix(d.Candidates[1], "go:example.org/fixture/b:") {
			t.Errorf("%s: candidates = %v", d.Reference.Text, d.Candidates)
		}
		if d.Target != nil {
			t.Errorf("%s: an ambiguous reference must not carry a target: %+v", d.Reference.Text, d.Target)
		}
	}
	// The unambiguous qualified name is not confirmed on behalf of the others.
	one := rep.Find(diag.UnrecordedReference, "docs/guide.md", 3)
	if len(one) != 1 || one[0].Reference.Text != "a.Store.Put" || one[0].Target == nil || one[0].Target.Path != "a/a.go" || one[0].Target.Line != 5 {
		t.Errorf("a.Store.Put: %+v", one)
	}
}

func TestWorkItem5_BareIdentifiers(t *testing.T) {
	dir := testkit.NewRepo(t, map[string]string{
		"go.mod":      "module example.org/fixture\n",
		"a/a.go":      fmt.Sprintf(twoStores, "a") + "\nfunc ComputeHash() {}\n",
		"b/b.go":      fmt.Sprintf(twoStores, "b"),
		"docs/one.md": "# One\n\n`Missing` and `Put` and `ComputeHash` and `Missing` again.\n",
		"docs/two.md": "# Two\n\n`Missing`\n",
	})
	rep, code := testkit.CheckJSON(t, dir)
	if code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	if len(rep.Diagnostics) != 1 || rep.Diagnostics[0].Rule != diag.UnrecordedReference || rep.Diagnostics[0].Reference.Text != "ComputeHash" {
		t.Fatalf("want only the unique ComputeHash, got %+v", rep.Diagnostics)
	}
	// Counted once per (document, text): Missing in two documents, Put once.
	if got := rep.Summary.UnreportedBareIdentifiers; got.Ambiguous != 1 || got.Unresolved != 2 {
		t.Errorf("unreported = %+v, want ambiguous 1, unresolved 2", got)
	}
	res := testkit.Run(t, dir, "check")
	if !strings.Contains(res.Stdout, "0 suppressed, 0 skipped, 3 unreported bare identifiers\n") {
		t.Errorf("summary line: %q", res.Stdout)
	}
	raw := testkit.Run(t, dir, "check", "--format", "json").Stdout
	if !strings.Contains(raw, "\"unreported_bare_identifiers\": {\n      \"ambiguous\": 1,\n      \"unresolved\": 2\n    }") {
		t.Errorf("JSON summary: %s", raw)
	}
}

func TestWorkItem5_NotExtracted(t *testing.T) {
	dir := testkit.NewRepo(t, goStore(map[string]string{
		"internal/store/legacy.go": "package store\n\nfunc legacy() {}\n\nfunc noindex() {}\n",
		"docs/guide.md": "# Guide\n\n" +
			"Run `go test ./internal/store/...` or `./internal/store/...` or `internal/store/...`.\n" +
			"The `legacy` flag, `seo.noindex`, `x`, `X` and `e.g.` and `Printf(format, args...)`.\n" +
			"ComputeHash and Store.Put in prose, and legacy() too? No: ComputeHash is only prose.\n" +
			"A [link to `Missing()`](../internal/store/hash.go) holds code in its text.\n" +
			"日本語の説明に ComputeHash を含む。\n",
	}))
	rep, code := testkit.CheckJSON(t, dir)
	if code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	if len(rep.Diagnostics) != 0 {
		t.Fatalf("want no diagnostics, got %+v", rep.Diagnostics)
	}
	if got := rep.Summary.UnreportedBareIdentifiers; got.Ambiguous != 0 || got.Unresolved != 0 {
		t.Errorf("unreported = %+v, want none", got)
	}
	res := testkit.Run(t, dir, "discover")
	if res.Code != 0 || !strings.Contains(res.Stdout, "0 references: 0 resolved, 0 ambiguous, 0 unresolved; 0 skipped") {
		t.Errorf("discover: exit %d\n%s", res.Code, res.Stdout)
	}
}

func TestWorkItem5_UniqueBareIsUnrecorded(t *testing.T) {
	dir := testkit.NewRepo(t, goStore(map[string]string{
		"docs/guide.md": "# Guide\n\nSee `ComputeHash`, `MaxSize2` and `(*Store).Put`.\n",
	}))
	rep, _ := testkit.CheckJSON(t, dir)
	if got := rep.Find(diag.UnrecordedReference, "docs/guide.md", 3); len(got) != 3 {
		t.Fatalf("want three UNRECORDED_REFERENCE, got %+v", rep.Diagnostics)
	}
	for _, d := range rep.Diagnostics {
		if d.Reference.Text == "ComputeHash" {
			want := "`ComputeHash` resolves to internal/store/store.go:7 but is not recorded."
			if d.Message != want {
				t.Errorf("message = %q, want %q", d.Message, want)
			}
			if d.Target == nil || !strings.HasPrefix(d.Target.ID, "go:example.org/fixture/internal/store:") {
				t.Errorf("target = %+v", d.Target)
			}
		}
	}
}

func TestWorkItem5_RepeatedReferenceAggregated(t *testing.T) {
	dir := testkit.NewRepo(t, goStore(map[string]string{
		"docs/guide.md": "# Guide\n\n`Missing()` first.\n\nThen `Missing()` and `Missing(x)`.\n\n## Later\n\n`store.Missing` and `store.Missing`.\n\n`Missing()` last.\n",
	}))
	rep, _ := testkit.CheckJSON(t, dir)
	got := rep.Find(diag.UnresolvedReference, "docs/guide.md", 0)
	if len(got) != 2 {
		t.Fatalf("want two aggregated diagnostics, got %+v", rep.Diagnostics)
	}
	call := rep.Find(diag.UnresolvedReference, "docs/guide.md", 3)
	if len(call) != 1 || len(call[0].Occurrences) != 2 || call[0].Occurrences[0] != 5 || call[0].Occurrences[1] != 11 {
		t.Errorf("call form: %+v", call)
	}
	qual := rep.Find(diag.UnresolvedReference, "docs/guide.md", 9)
	if len(qual) != 1 || len(qual[0].Occurrences) != 0 {
		t.Errorf("qualified form: %+v", qual)
	}
	text := testkit.Run(t, dir, "check").Stdout
	if !strings.Contains(text, "Also at lines 5, 11.") {
		t.Errorf("text output lacks the occurrences:\n%s", text)
	}
}

func TestWorkItem5_Skipped(t *testing.T) {
	cfg := strings.Replace(configWithExclude, "EXCLUDE", `"**/generated/**"`, 1)
	dir := testkit.NewRepo(t, goStore(map[string]string{
		".stumble/config.toml": cfg,
		"generated/out.go":     "package generated\n",
		"docs/guide.md": "# Guide\n\n" +
			"See `https://example.com/a`, `mailto:a@example.org`, `/srv/data`, `../../outside/x.go`, `generated/out.go` and `~/notes`.\n",
	}))
	rep, code := testkit.CheckJSON(t, dir)
	if code != 0 || len(rep.Diagnostics) != 0 {
		t.Fatalf("exit %d, diagnostics %+v", code, rep.Diagnostics)
	}
	if s := rep.Summary.Skipped; s.URL != 2 || s.OutsideRepository != 3 || s.Excluded != 1 {
		t.Errorf("skipped = %+v, want url 2, outside_repository 3, excluded 1", s)
	}
}

const configWithExclude = `version = 1

[scan]
documents = ["docs/**/*.md", "README.md"]
exclude = ["**/.*/**", EXCLUDE]

[analyzers.go]
mode = "syntactic"
required = true
`

func TestWorkItem5_DiscoverIsReadOnly(t *testing.T) {
	dir := testkit.NewRepo(t, map[string]string{
		"go.mod": "module example.org/fixture\n",
		"a/a.go": fmt.Sprintf(twoStores, "a") + "\nfunc ComputeHash() {}\n",
		"b/b.go": fmt.Sprintf(twoStores, "b"),
		"docs/guide.md": "# Guide\n\nSee `a/a.go:3`, `a.Store.Put` and `Put()`.\n\n## Details\n\n" +
			"`Missing`, `ComputeHash`, `Put`, `https://example.com`, `/srv/x`.\n\nAgain `Put` and `a.Store.Put`.\n",
	})
	before := treeHash(t, dir)
	res := testkit.Run(t, dir, "discover")
	if res.Code != 0 || res.Stderr != "" {
		t.Fatalf("exit %d, stderr %q", res.Code, res.Stderr)
	}
	if after := treeHash(t, dir); after != before {
		t.Fatal("discover changed files")
	}
	out := res.Stdout
	for _, want := range []string{
		"  docs/guide.md#guide\n",
		"docs/guide.md:3  qualified  resolved  `a.Store.Put` -> go:example.org/fixture/a:Store#Put().  a/a.go:5 (also line 9)\n",
		"docs/guide.md:3  call  ambiguous  `Put()`\n        go:example.org/fixture/a:Store#Put().  a/a.go:5\n        go:example.org/fixture/b:Store#Put().  b/b.go:5\n",
		"    docs/guide.md:3  path  resolved  `a/a.go:3` -> a/a.go\n",
		"  docs/guide.md#guide/details\n",
		"docs/guide.md:7  bare  unresolved  `Missing` (not reported)\n",
		"docs/guide.md:7  bare  resolved  `ComputeHash` -> go:example.org/fixture/a:ComputeHash().  a/a.go:7\n",
		"docs/guide.md:7  bare  ambiguous  `Put` (not reported) (also line 9)\n",
		"6 references: 3 resolved, 2 ambiguous, 1 unresolved; 2 skipped (1 outside repository, 1 URLs, 0 excluded)\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("discover output lacks %q:\n%s", want, out)
		}
	}
	if res := testkit.Run(t, dir, "discover", "extra"); res.Code != 2 {
		t.Errorf("discover with an argument: exit %d, want 2", res.Code)
	}
	if after := treeHash(t, dir); after != before {
		t.Fatal("a discover run changed files")
	}
}
