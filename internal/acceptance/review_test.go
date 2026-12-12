package acceptance

import (
	"strings"
	"testing"

	"github.com/shutx-net/stumble/internal/baseline"
	"github.com/shutx-net/stumble/internal/config"
	"github.com/shutx-net/stumble/internal/diag"
	"github.com/shutx-net/stumble/internal/testkit"
)

// Regression tests for the two bypasses of init-plan sections 7.2 and 9.3
// found by the final review of Phase 1.

const reviewDoc = "# Notes\n\nThe store has `store.Gone` and `store.Kept`.\n"

const reviewGo = "package store\n\nfunc Gone() {}\n\nfunc Kept() {}\n"

func reviewRepo(t *testing.T, extraConfig string) string {
	t.Helper()
	return testkit.NewRepo(t, map[string]string{
		"go.mod":                  "module example.org/review\n",
		"internal/store/store.go": reviewGo,
		"docs/notes.md":           reviewDoc,
		config.Path:               configWith(extraConfig),
	})
}

// recordThenBreak records the references of docs/notes.md and then deletes the
// function store.Gone, so that its record is a BROKEN_REFERENCE.
func recordThenBreak(t *testing.T, dir string) {
	t.Helper()
	if res := testkit.Run(t, dir, "record"); res.Code != 0 {
		t.Fatalf("record: exit %d\n%s%s", res.Code, res.Stdout, res.Stderr)
	}
	testkit.Write(t, dir, "internal/store/store.go", "package store\n\nfunc Kept() {}\n")
}

func wantBroken(t *testing.T, dir, text string) {
	t.Helper()
	rep, code := testkit.CheckJSON(t, dir)
	got := rep.Find(diag.BrokenReference, "docs/notes.md", 0)
	if code != 1 || len(got) != 1 || got[0].Reference == nil || got[0].Reference.Text != text {
		t.Fatalf("want one BROKEN_REFERENCE for %q (exit 1), got exit %d: %+v", text, code, rep.Diagnostics)
	}
}

func wantNotJudged(t *testing.T, dir string) {
	t.Helper()
	rep, code := testkit.CheckJSON(t, dir)
	if code != 0 || len(rep.Diagnostics) != 0 {
		t.Fatalf("the records must not be judged: exit %d, %+v", code, rep.Diagnostics)
	}
}

func wantRecord(t *testing.T, dir, wantOut string) {
	t.Helper()
	before := testkit.Read(t, dir, baseline.Path)
	res := testkit.Run(t, dir, "record")
	if res.Code != 0 || !strings.Contains(res.Stdout, wantOut) {
		t.Fatalf("record: exit %d, stdout %q, want %q", res.Code, res.Stdout, wantOut)
	}
	if after := testkit.Read(t, dir, baseline.Path); after != before {
		t.Fatalf("record changed baseline.lock:\n%s\n--- before ---\n%s", after, before)
	}
}

// A record of a document whose inline references are off is kept and not
// judged; turning the override off again brings the BROKEN_REFERENCE back.
func TestReview_OverrideOffKeepsRecords(t *testing.T) {
	dir := reviewRepo(t, "")
	recordThenBreak(t, dir)
	wantBroken(t, dir, "store.Gone")

	off := configWith("[[overrides]]\ndocuments = [\"docs/notes.md\"]\ninline_references = \"off\"\n")
	testkit.Write(t, dir, config.Path, off)
	wantNotJudged(t, dir)
	wantRecord(t, dir, "removed 0, kept 2")

	testkit.Write(t, dir, config.Path, configWith(""))
	wantBroken(t, dir, "store.Gone")
}

// A record of a document that exists but is not scanned is kept and not
// judged; the records of a deleted document are removed.
func TestReview_UnscannedDocumentKeepsRecords(t *testing.T) {
	dir := reviewRepo(t, "")
	recordThenBreak(t, dir)
	wantBroken(t, dir, "store.Gone")

	for name, extra := range map[string]string{
		"excluded":    "[scan]\nexclude = [\"docs/notes.md\"]\n",
		"not matched": "[scan]\ndocuments = [\"README.md\"]\n",
	} {
		t.Run(name, func(t *testing.T) {
			testkit.Write(t, dir, config.Path, "version = 1\n"+extra)
			wantNotJudged(t, dir)
			wantRecord(t, dir, "removed 0, kept 2")
		})
	}

	testkit.Write(t, dir, config.Path, configWith(""))
	wantBroken(t, dir, "store.Gone")

	// Once the document is gone from the disk, its records are removed.
	testkit.Remove(t, dir, "docs/notes.md")
	res := testkit.Run(t, dir, "record")
	if res.Code != 0 || !strings.Contains(res.Stdout, "removed 2, kept 0") {
		t.Fatalf("record after deleting the document: exit %d, stdout %q", res.Code, res.Stdout)
	}
	if strings.Contains(testkit.Read(t, dir, baseline.Path), "docs/notes.md") {
		t.Error("the records of the deleted document are still in baseline.lock")
	}
}

const sectionDoc = "# Storage\n\n## Hash Algorithm\n\nThe hash uses SHA-256.\n\n%s\n\n## Other\n\nUnrelated text.\n"

// accept refuses a section with a broken or incomplete reference whatever the
// severities are; a suppressed reference does not block it.
func TestReview_AcceptRefusesBrokenSectionWhenSeverityOff(t *testing.T) {
	const off = "[checks]\nbroken_reference = \"off\"\nanalysis_incomplete = \"off\"\n"
	cases := []struct {
		name, body string
		// prepare changes the repository after record.
		prepare func(t *testing.T, dir string)
		// ignore is the body with the broken reference suppressed.
		ignore string
	}{
		{
			name:   "markdown link",
			body:   "See [the page](missing.md).",
			ignore: "<!-- stumble-ignore -->\nSee [the page](missing.md).",
		},
		{
			name:   "path in inline code",
			body:   "See `docs/missing.md`.",
			ignore: "<!-- stumble-ignore -->\nSee `docs/missing.md`.",
		},
		{
			name: "recorded reference",
			body: "See `store.Unrelated`.",
			prepare: func(t *testing.T, dir string) {
				if res := testkit.Run(t, dir, "record"); res.Code != 0 {
					t.Fatalf("record: exit %d\n%s", res.Code, res.Stderr)
				}
				replaceIn(t, dir, "internal/store/store.go", "func Unrelated() int {\n\treturn 1\n}\n", "")
			},
			ignore: "<!-- stumble-ignore -->\nSee `store.Unrelated`.",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := trackedRepo(t)
			testkit.Write(t, dir, "docs/storage.md", strings.Replace(sectionDoc, "%s", tc.body, 1))
			if tc.prepare != nil {
				tc.prepare(t, dir)
			}
			testkit.Write(t, dir, config.Path, "version = 1\n"+off)
			if rep, _ := testkit.CheckJSON(t, dir); len(ofRule(rep, diag.BrokenReference)) != 0 {
				t.Fatalf("the rule is off, but check reports %+v", rep.Diagnostics)
			}
			lockBefore := lockOrEmpty(t, dir)
			res := testkit.Run(t, dir, "accept", "hash-algo")
			if res.Code != 1 || !strings.Contains(res.Stderr, "broken references") {
				t.Fatalf("accept: exit %d, stderr %q; want exit 1 (broken section)", res.Code, res.Stderr)
			}
			if got := lockOrEmpty(t, dir); got != lockBefore {
				t.Errorf("a refused accept changed baseline.lock:\n%s", got)
			}

			// A suppressed reference does not block accept.
			testkit.Write(t, dir, "docs/storage.md", strings.Replace(sectionDoc, "%s", tc.ignore, 1))
			if res := testkit.Run(t, dir, "accept", "hash-algo"); res.Code != 0 {
				t.Errorf("accept with the reference suppressed: exit %d\n%s%s", res.Code, res.Stdout, res.Stderr)
			}
		})
	}
}

// lockOrEmpty returns baseline.lock, or "" when it does not exist.
func lockOrEmpty(t *testing.T, dir string) string {
	t.Helper()
	if !testkit.Exists(dir, baseline.Path) {
		return ""
	}
	return testkit.Read(t, dir, baseline.Path)
}
