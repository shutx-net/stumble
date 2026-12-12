package acceptance

import (
	"strings"
	"testing"

	"github.com/shutx-net/stumble/internal/baseline"
	"github.com/shutx-net/stumble/internal/diag"
	"github.com/shutx-net/stumble/internal/testkit"
)

const w8Config = "version = 1\n"

func w8Repo(t *testing.T, files map[string]string) string {
	t.Helper()
	if _, ok := files[".stumble/config.toml"]; !ok {
		files[".stumble/config.toml"] = w8Config
	}
	files["go.mod"] = "module example.org/fixture\n"
	files["internal/keep.go"] = "package internal\n"
	files["main.go"] = "package main\n\nfunc Present() {}\n"
	return testkit.NewRepo(t, files)
}

func TestAC08_SuppressionMarker(t *testing.T) {
	dir := w8Repo(t, map[string]string{
		"docs/tutorial.md": "# Tutorial\n\n<!-- stumble-ignore -->\nCreate `internal/plugins/my_plugin.py` now.\n\nThen edit `internal/other.py`.\n",
	})
	rep, _ := testkit.CheckJSON(t, dir)
	if len(rep.Find(diag.BrokenReference, "docs/tutorial.md", 4)) != 0 {
		t.Errorf("suppressed reference was diagnosed: %+v", rep.Diagnostics)
	}
	if len(rep.Find(diag.BrokenReference, "docs/tutorial.md", 6)) != 1 {
		t.Errorf("the block after the next must still be checked: %+v", rep.Diagnostics)
	}
	if rep.Summary.Suppressed != 1 {
		t.Errorf("suppressed = %d, want 1", rep.Summary.Suppressed)
	}
	if res := testkit.Run(t, dir, "check"); !strings.Contains(res.Stdout, "1 suppressed,") {
		t.Errorf("summary line: %q", res.Stdout)
	}
}

func TestWorkItem8_IgnoreFile(t *testing.T) {
	dir := w8Repo(t, map[string]string{
		"docs/a.md": "# A\n\nText `internal/gone/x.py` and [l](gone.md).\n\n<!-- stumble-ignore-file -->\n\nMore `internal/gone/y.py`.\n",
	})
	rep, _ := testkit.CheckJSON(t, dir)
	if len(rep.Diagnostics) != 0 {
		t.Errorf("diagnostics: %+v", rep.Diagnostics)
	}
	if rep.Summary.Suppressed != 3 {
		t.Errorf("suppressed = %d, want 3", rep.Summary.Suppressed)
	}
}

func TestWorkItem8_IgnoreRule(t *testing.T) {
	dir := w8Repo(t, map[string]string{
		".stumble/config.toml": w8Config + "\n[[ignore]]\ndocument = \"docs/tutorial.md\"\nreference = \"internal/plugins/my_plugin.py\"\n\n[[ignore]]\ndocument = \"docs/**\"\nreference = \"missing.md\"\n",
		"docs/tutorial.md":     "# T\n\n`internal/plugins/my_plugin.py` twice `internal/plugins/my_plugin.py` and [x](missing.md) and `internal/other.py`.\n",
		"docs/other.md":        "# O\n\n`internal/plugins/my_plugin.py`\n",
	})
	rep, _ := testkit.CheckJSON(t, dir)
	if rep.Summary.Suppressed != 3 {
		t.Errorf("suppressed = %d, want 3 (per occurrence)", rep.Summary.Suppressed)
	}
	if len(rep.Find(diag.BrokenReference, "docs/tutorial.md", 0)) != 1 || len(rep.Find(diag.BrokenReference, "docs/other.md", 0)) != 1 {
		t.Errorf("diagnostics: %+v", rep.Diagnostics)
	}
}

func TestWorkItem8_IgnoreRuleErrors(t *testing.T) {
	for _, body := range []string{
		"[[ignore]]\ndocument = \"a.md\"\n",
		"[[ignore]]\ndocument = \"a.md\"\nreference = \"x\"\nextra = 1\n",
		"[[overrides]]\ndocuments = [\"a.md\"]\n",
		"[[overrides]]\ndocuments = [\"a.md\"]\ninline_references = \"maybe\"\n",
		"[[overrides]]\ninline_references = \"off\"\n",
	} {
		dir := w8Repo(t, map[string]string{".stumble/config.toml": w8Config + body})
		if res := testkit.Run(t, dir, "check"); res.Code != 2 || !strings.Contains(res.Stderr, ".stumble/config.toml") {
			t.Errorf("%q: code %d stderr %q", body, res.Code, res.Stderr)
		}
	}
}

func TestWorkItem8_OverridesOff(t *testing.T) {
	dir := w8Repo(t, map[string]string{
		".stumble/config.toml": w8Config + "\n[scan]\ndocuments = [\"CHANGELOG.md\", \"README.md\"]\n\n[[overrides]]\ndocuments = [\"CHANGELOG.md\"]\ninline_references = \"off\"\n",
		"CHANGELOG.md":         "# Changes\n\nRemoved `internal/old/file.go` and `Present`; see [x](gone.md).\n",
		"README.md":            "# R\n\nSee `internal/old/file.go`.\n",
	})
	rep, _ := testkit.CheckJSON(t, dir)
	if got := rep.Find(diag.BrokenReference, "CHANGELOG.md", 0); len(got) != 1 || got[0].Reference != nil {
		t.Errorf("CHANGELOG diagnostics: %+v", got)
	}
	if len(rep.Find(diag.BrokenReference, "README.md", 0)) != 1 {
		t.Errorf("README must still be checked: %+v", rep.Diagnostics)
	}
	if rep.Summary.Suppressed != 0 {
		t.Errorf("inline off must not count as suppressed: %d", rep.Summary.Suppressed)
	}
	if len(rep.Find(diag.UnrecordedReference, "CHANGELOG.md", 0)) != 0 {
		t.Errorf("inline code extracted from CHANGELOG: %+v", rep.Diagnostics)
	}
}

func TestWorkItem8_OverridesLastWins(t *testing.T) {
	dir := w8Repo(t, map[string]string{
		".stumble/config.toml": w8Config + "\n[[overrides]]\ndocuments = [\"docs/**\"]\ninline_references = \"off\"\n\n[[overrides]]\ndocuments = [\"docs/a.md\"]\ninline_references = \"on\"\n",
		"docs/a.md":            "# A\n\n`internal/gone/x.py`\n",
		"docs/b.md":            "# B\n\n`internal/gone/x.py`\n",
	})
	rep, _ := testkit.CheckJSON(t, dir)
	if len(rep.Find(diag.BrokenReference, "docs/a.md", 0)) != 1 || len(rep.Find(diag.BrokenReference, "docs/b.md", 0)) != 0 {
		t.Errorf("diagnostics: %+v", rep.Diagnostics)
	}
}

func TestWorkItem8_RecordSkipsSuppressed(t *testing.T) {
	dir := w8Repo(t, map[string]string{
		"docs/a.md": "# A\n\n<!-- stumble-ignore -->\nUse `Present` here.\n\nAlso `main.go`.\n",
	})
	if res := testkit.Run(t, dir, "record"); res.Code != 0 {
		t.Fatalf("record: %s%s", res.Stdout, res.Stderr)
	}
	lock, err := baseline.Read(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(lock.References) != 1 || lock.References[0].Text != "main.go" {
		t.Errorf("records: %+v", lock.References)
	}
}

func TestWorkItem8_RecordedBehindMarker(t *testing.T) {
	dir := w8Repo(t, map[string]string{
		"docs/a.md": "# A\n\nSee `main.go`.\n",
	})
	if res := testkit.Run(t, dir, "record"); res.Code != 0 {
		t.Fatalf("record: %s%s", res.Stdout, res.Stderr)
	}
	testkit.Remove(t, dir, "main.go")
	testkit.Write(t, dir, "docs/a.md", "# A\n\n<!-- stumble-ignore -->\nSee `main.go`.\n")
	rep, _ := testkit.CheckJSON(t, dir)
	if len(rep.Diagnostics) != 0 {
		t.Errorf("diagnostics: %+v", rep.Diagnostics)
	}
	if rep.Summary.Suppressed != 1 {
		t.Errorf("suppressed = %d, want 1", rep.Summary.Suppressed)
	}
	// record neither diagnoses nor removes the record.
	if res := testkit.Run(t, dir, "record"); res.Code != 0 || !strings.Contains(res.Stdout, "removed 0, kept 1") {
		t.Errorf("record: %q", res.Stdout)
	}
	lock, err := baseline.Read(dir)
	if err != nil || len(lock.References) != 1 {
		t.Errorf("lock: %+v %v", lock, err)
	}
}

func TestWorkItem8_SuppressedBareIdentifier(t *testing.T) {
	dir := w8Repo(t, map[string]string{
		"docs/a.md": "# A\n\n<!-- stumble-ignore -->\nThe `Missing` thing.\n\nThe `Absent` thing.\n",
	})
	rep, _ := testkit.CheckJSON(t, dir)
	if rep.Summary.Suppressed != 1 {
		t.Errorf("suppressed = %d, want 1", rep.Summary.Suppressed)
	}
	if got := rep.Summary.UnreportedBareIdentifiers; got.Unresolved != 1 || got.Ambiguous != 0 {
		t.Errorf("unreported = %+v, want only Absent", got)
	}
}
