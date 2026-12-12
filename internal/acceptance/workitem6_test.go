package acceptance

import (
	"slices"
	"strings"
	"testing"

	"github.com/shutx-net/stumble/internal/baseline"
	"github.com/shutx-net/stumble/internal/config"
	"github.com/shutx-net/stumble/internal/diag"
	"github.com/shutx-net/stumble/internal/testkit"
)

const storeNoHash = "package store\n\ntype Store struct{}\n\nfunc (s *Store) Put() {}\n"

func mustRecord(t *testing.T, dir string, args ...string) string {
	t.Helper()
	res := testkit.Run(t, dir, append([]string{"record"}, args...)...)
	if res.Code != 0 {
		t.Fatalf("record %v: exit %d\n%s%s", args, res.Code, res.Stdout, res.Stderr)
	}
	return res.Stdout
}

func lockBytes(t *testing.T, dir string) string {
	t.Helper()
	return testkit.Read(t, dir, baseline.Path)
}

func TestAC03_RecordedReferenceBroken(t *testing.T) {
	dir := testkit.NewRepo(t, goStore(map[string]string{
		"docs/guide.md": "# Guide\n\nThe hash is `store.ComputeHash`.\n",
	}))
	mustRecord(t, dir)
	rep, code := testkit.CheckJSON(t, dir)
	if code != 0 || len(rep.Diagnostics) != 0 {
		t.Fatalf("after record: exit %d, %+v", code, rep.Diagnostics)
	}
	testkit.Write(t, dir, "internal/store/store.go", storeNoHash)
	rep, code = testkit.CheckJSON(t, dir)
	got := rep.Find(diag.BrokenReference, "docs/guide.md", 3)
	if code != 1 || len(got) != 1 {
		t.Fatalf("exit %d, %+v", code, rep.Diagnostics)
	}
	d := got[0]
	if d.RecordedTarget != "go:example.org/fixture/internal/store:ComputeHash()." || d.Reference == nil || !d.Reference.Recorded {
		t.Errorf("diagnostic = %+v", d)
	}
	if d.Message != "Recorded reference `store.ComputeHash` no longer resolves." || len(d.Candidates) != 0 {
		t.Errorf("diagnostic = %+v", d)
	}
	res := testkit.Run(t, dir, "check")
	if !strings.Contains(res.Stdout, "Recorded target: go:example.org/fixture/internal/store:ComputeHash().") {
		t.Errorf("text output:\n%s", res.Stdout)
	}
}

func TestAC06_RecordKeepsBrokenRecord(t *testing.T) {
	dir := testkit.NewRepo(t, goStore(map[string]string{
		"docs/guide.md": "# Guide\n\nThe hash is `store.ComputeHash`.\n",
	}))
	mustRecord(t, dir)
	before := lockBytes(t, dir)
	testkit.Write(t, dir, "internal/store/store.go", storeNoHash)
	out := mustRecord(t, dir)
	if out != "Recorded 0 new references, removed 0, kept 1 (1 broken).\n" {
		t.Errorf("record output = %q", out)
	}
	if lockBytes(t, dir) != before {
		t.Errorf("record changed the baseline of a broken record:\n%s", lockBytes(t, dir))
	}
	rep, code := testkit.CheckJSON(t, dir)
	if code != 1 || len(rep.Find(diag.BrokenReference, "docs/guide.md", 3)) != 1 {
		t.Fatalf("exit %d, %+v", code, rep.Diagnostics)
	}
}

func TestAC07_UnrecordedThenRecorded(t *testing.T) {
	dir := testkit.NewRepo(t, goStore(map[string]string{
		"docs/guide.md": "# Guide\n\nPath `internal/store/hash.go`, qualified `store.ComputeHash`, bare `MaxSize2`.\n",
	}))
	rep, code := testkit.CheckJSON(t, dir)
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	got := rep.Find(diag.UnrecordedReference, "docs/guide.md", 3)
	if len(got) != 3 {
		t.Fatalf("before record: %+v", rep.Diagnostics)
	}
	if out := mustRecord(t, dir); out != "Recorded 3 new references, removed 0, kept 0 (0 broken).\n" {
		t.Errorf("record output = %q", out)
	}
	rep, _ = testkit.CheckJSON(t, dir)
	if len(rep.Diagnostics) != 0 {
		t.Errorf("after record: %+v", rep.Diagnostics)
	}
	lock := lockBytes(t, dir)
	for _, want := range []string{
		"text = \"MaxSize2\"\nkind = \"symbol\"",
		"text = \"internal/store/hash.go\"\nkind = \"path\"\ntarget = \"internal/store/hash.go\"",
		"text = \"store.ComputeHash\"\nkind = \"symbol\"",
	} {
		if !strings.Contains(lock, want) {
			t.Errorf("baseline lacks %q:\n%s", want, lock)
		}
	}
}

func TestAC21_RecordedTargetAnalyzerFailed(t *testing.T) {
	files := map[string]string{
		config.Path:     configWith("[analyzers.stub]\n"),
		"docs/guide.md": "# Guide\n\nUse `Toy`.\n",
		"x/a.stub":      "func Toy sig=1 body=1\n",
	}
	dir := testkit.NewRepo(t, files)
	if res := testkit.RunWith(t, dir, withStub(), "record"); res.Code != 0 || !strings.HasPrefix(res.Stdout, "Recorded 1 new") {
		t.Fatalf("record: %+v", res)
	}
	for name, content := range map[string]string{"failed": "!fail\n", "partial": "!partial\n"} {
		testkit.Write(t, dir, "x/a.stub", content)
		rep, _ := testkit.CheckJSONWith(t, dir, withStub())
		for _, d := range rep.Diagnostics {
			if d.Rule == diag.BrokenReference {
				t.Errorf("%s: unexpected BROKEN_REFERENCE %+v", name, d)
			}
		}
		got := rep.Find(diag.AnalysisIncomplete, "docs/guide.md", 3)
		if len(got) != 1 || got[0].RecordedTarget != "stub:x:Toy()." {
			t.Errorf("%s: %+v", name, rep.Diagnostics)
		}
	}
	// A complete analysis that lacks the symbol is a broken reference again.
	testkit.Write(t, dir, "x/a.stub", "func Other sig=1 body=1\n")
	rep, _ := testkit.CheckJSONWith(t, dir, withStub())
	if len(rep.Find(diag.BrokenReference, "docs/guide.md", 3)) != 1 {
		t.Errorf("complete analysis: %+v", rep.Diagnostics)
	}
}

func TestWorkItem6_CheckLeavesBaselineAlone(t *testing.T) {
	dir := testkit.NewRepo(t, goStore(map[string]string{
		"docs/guide.md": "# Guide\n\nThe hash is `store.ComputeHash`.\n",
	}))
	// A hand-written, non-canonical but valid baseline must stay as it is.
	custom := "version = 1\nfingerprint_schema = 1\n\n\n[[references]]\ndocument = \"docs/gone.md\"\ntext = \"X\"\nkind = \"path\"\ntarget = \"x\"\n"
	testkit.Write(t, dir, baseline.Path, custom)
	for i := 0; i < 2; i++ {
		testkit.Run(t, dir, "check")
		testkit.Run(t, dir, "discover")
	}
	if got := lockBytes(t, dir); got != custom {
		t.Errorf("check rewrote the baseline:\n%s", got)
	}
	// Without a baseline, check creates none.
	dir2 := testkit.NewRepo(t, goStore(map[string]string{"docs/guide.md": "# G\n\n`store.ComputeHash`\n"}))
	testkit.Run(t, dir2, "check")
	if testkit.Exists(dir2, baseline.Path) {
		t.Errorf("check created a baseline")
	}
}

func TestWorkItem6_RecordRemovesRecordsOfDeletedText(t *testing.T) {
	dir := testkit.NewRepo(t, goStore(map[string]string{
		"docs/guide.md": "# Guide\n\n`store.ComputeHash` and `internal/store/hash.go`.\n",
		"docs/old.md":   "# Old\n\n`store.ComputeHash`\n",
	}))
	mustRecord(t, dir)
	if n := strings.Count(lockBytes(t, dir), "[[references]]"); n != 3 {
		t.Fatalf("records = %d\n%s", n, lockBytes(t, dir))
	}
	testkit.Write(t, dir, "docs/guide.md", "# Guide\n\n`internal/store/hash.go` only.\n")
	testkit.Remove(t, dir, "docs/old.md")
	if out := mustRecord(t, dir); out != "Recorded 0 new references, removed 2, kept 1 (0 broken).\n" {
		t.Errorf("record output = %q", out)
	}
	lock := lockBytes(t, dir)
	if strings.Contains(lock, "ComputeHash") || !strings.Contains(lock, "internal/store/hash.go") {
		t.Errorf("baseline:\n%s", lock)
	}
}

func TestWorkItem6_CandidateAndUpdate(t *testing.T) {
	dir := testkit.NewRepo(t, goStore(map[string]string{
		"docs/guide.md": "# Guide\n\nThe hash is `ComputeHash()`.\n",
	}))
	mustRecord(t, dir)
	// Move the function to another package.
	testkit.Write(t, dir, "internal/store/store.go", storeNoHash)
	testkit.Write(t, dir, "internal/hashing/hashing.go", "package hashing\n\nfunc ComputeHash(data []byte) string { return \"\" }\n")
	rep, code := testkit.CheckJSON(t, dir)
	got := rep.Find(diag.BrokenReference, "docs/guide.md", 3)
	if code != 1 || len(got) != 1 {
		t.Fatalf("exit %d, %+v", code, rep.Diagnostics)
	}
	const newID = "go:example.org/fixture/internal/hashing:ComputeHash()."
	if !slices.Equal(got[0].Candidates, []string{newID}) {
		t.Errorf("candidates = %v", got[0].Candidates)
	}
	res := testkit.Run(t, dir, "check")
	if !strings.Contains(res.Stdout, "Candidate: "+newID+" (internal/hashing/hashing.go:3); run stumble record --update docs/guide.md to retarget.") {
		t.Errorf("text output:\n%s", res.Stdout)
	}
	// Plain record does not retarget.
	mustRecord(t, dir)
	if rep, _ := testkit.CheckJSON(t, dir); len(rep.Find(diag.BrokenReference, "docs/guide.md", 3)) != 1 {
		t.Fatalf("record retargeted: %+v", rep.Diagnostics)
	}
	if res := testkit.Run(t, dir, "record", "--update"); res.Code != 2 {
		t.Errorf("--update without a document: exit %d", res.Code)
	}
	out := mustRecord(t, dir, "--update", "docs/guide.md")
	want := "docs/guide.md: ComputeHash(): go:example.org/fixture/internal/store:ComputeHash(). -> " + newID + "\n"
	if out != want {
		t.Errorf("update output = %q, want %q", out, want)
	}
	rep, code = testkit.CheckJSON(t, dir)
	if code != 0 || len(rep.Diagnostics) != 0 {
		t.Errorf("after update: exit %d, %+v", code, rep.Diagnostics)
	}
}

func TestWorkItem6_WriteIsByteStable(t *testing.T) {
	files := goStore(map[string]string{
		"docs/b.md": "# B\n\n`store.ComputeHash` `internal/store/hash.go`\n",
		"docs/a.md": "# A\n\n`MaxSize2` `Store.Put`\n",
	})
	dir1 := testkit.NewRepo(t, files)
	dir2 := testkit.NewRepo(t, files)
	mustRecord(t, dir1)
	mustRecord(t, dir2)
	first := lockBytes(t, dir1)
	if first != lockBytes(t, dir2) {
		t.Errorf("two repositories differ")
	}
	// Rewriting after a change that nets out gives the same bytes.
	testkit.Write(t, dir1, "docs/c.md", "# C\n\n`Store.Put`\n")
	mustRecord(t, dir1)
	testkit.Remove(t, dir1, "docs/c.md")
	mustRecord(t, dir1)
	if lockBytes(t, dir1) != first {
		t.Errorf("bytes changed:\n%s\nwant:\n%s", lockBytes(t, dir1), first)
	}
	if !strings.HasPrefix(first, "version = 1\nfingerprint_schema = 1\n\n[[references]]\ndocument = \"docs/a.md\"\n") {
		t.Errorf("layout:\n%s", first)
	}
}

func TestWorkItem6_AmbiguousIsNotRecorded(t *testing.T) {
	dir := testkit.NewRepo(t, goStore(map[string]string{
		"internal/other/other.go": "package other\n\nfunc ComputeHash() {}\n",
		"docs/guide.md":           "# Guide\n\nCall `ComputeHash()` and `store.ComputeHash`.\n",
	}))
	rep, _ := testkit.CheckJSON(t, dir)
	if len(rep.Find(diag.AmbiguousReference, "docs/guide.md", 3)) != 1 {
		t.Fatalf("setup: %+v", rep.Diagnostics)
	}
	out := mustRecord(t, dir)
	if out != "Recorded 1 new references, removed 0, kept 0 (0 broken).\n" {
		t.Errorf("record output = %q", out)
	}
	if strings.Contains(lockBytes(t, dir), `text = "ComputeHash()"`) {
		t.Errorf("an ambiguous reference was recorded:\n%s", lockBytes(t, dir))
	}
	rep, _ = testkit.CheckJSON(t, dir)
	if len(rep.Find(diag.AmbiguousReference, "docs/guide.md", 3)) != 1 {
		t.Errorf("after record: %+v", rep.Diagnostics)
	}
}

func TestWorkItem6_RecordedPathFirstDirDeleted(t *testing.T) {
	dir := testkit.NewRepo(t, map[string]string{
		"internal/store/x.go": "package store\n",
		"docs/guide.md":       "# Guide\n\nSee `internal/store/x.go`.\n",
	})
	mustRecord(t, dir)
	testkit.Remove(t, dir, "internal")
	rep, code := testkit.CheckJSON(t, dir)
	got := rep.Find(diag.BrokenReference, "docs/guide.md", 3)
	if code != 1 || len(got) != 1 || got[0].RecordedTarget != "internal/store/x.go" {
		t.Fatalf("exit %d, %+v", code, rep.Diagnostics)
	}
	res := testkit.Run(t, dir, "check")
	if !strings.Contains(res.Stdout, "Recorded target: internal/store/x.go") {
		t.Errorf("text output:\n%s", res.Stdout)
	}
	if out := mustRecord(t, dir); out != "Recorded 0 new references, removed 0, kept 1 (1 broken).\n" {
		t.Errorf("record output = %q", out)
	}
	if rep, _ := testkit.CheckJSON(t, dir); len(rep.Find(diag.BrokenReference, "docs/guide.md", 3)) != 1 {
		t.Errorf("after record: %+v", rep.Diagnostics)
	}
}

func TestWorkItem6_RecordedBareIdentifier(t *testing.T) {
	dir := testkit.NewRepo(t, goStore(map[string]string{
		"docs/guide.md": "# Guide\n\nUse `ComputeHash` here.\n",
	}))
	rep, _ := testkit.CheckJSON(t, dir)
	if len(rep.Find(diag.UnrecordedReference, "docs/guide.md", 3)) != 1 {
		t.Fatalf("before record: %+v", rep.Diagnostics)
	}
	mustRecord(t, dir)
	rep, code := testkit.CheckJSON(t, dir)
	if code != 0 || len(rep.Diagnostics) != 0 || rep.Summary.UnreportedBareIdentifiers.Unresolved != 0 {
		t.Fatalf("after record: exit %d, %+v, %+v", code, rep.Diagnostics, rep.Summary)
	}
	testkit.Write(t, dir, "internal/store/store.go", storeNoHash)
	rep, code = testkit.CheckJSON(t, dir)
	if code != 1 || len(rep.Find(diag.BrokenReference, "docs/guide.md", 3)) != 1 {
		t.Errorf("after deletion: exit %d, %+v", code, rep.Diagnostics)
	}
}
