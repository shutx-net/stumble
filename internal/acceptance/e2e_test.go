package acceptance

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shutx-net/stumble/internal/config"
	"github.com/shutx-net/stumble/internal/diag"
	"github.com/shutx-net/stumble/internal/testkit"
)

var update = flag.Bool("update", false, "regenerate the golden files")

const goldenPath = "testdata/json/golden.json"

const goldenDesign = `# Design

## Alpha

Alpha text.

## Beta

Beta text.

## Gamma

Gamma text.

## Delta

Delta text.

## Omega

Omega text.
`

const goldenStore = `package store

func ComputeHash(data []byte) string {
	return "v1"
}

func Unrelated() int {
	return 1
}

func Third() int {
	return 3
}

func Fourth() int {
	return 4
}

func Retired() {}
`

const goldenGuideV1 = "# Guide\n\nHash with `store.ComputeHash` and `store.Retired`.\n"

const goldenGuide = `# Guide

Hash with ` + "`store.ComputeHash`" + ` and ` + "`store.Retired`" + `.

See [missing](missing.md).

Also [missing again](missing.md).

Use ` + "`store.Gone`" + `, ` + "`Store.Put`" + ` and ` + "`a.Store.Put`" + `.
The bare ` + "`Nothing`" + ` and ` + "`Put`" + ` are only counted.

Read [the site](https://example.com), [outside](../../outside.md) and [a fixture](../internal/testdata/case.md).

<!-- stumble-ignore -->
A draft mentions ` + "`internal/plugins/new.py`" + `.
`

func goldenLinks(withDelta bool) string {
	id := func(name string) string { return "go:example.org/fixture/internal/store:" + name + "()." }
	s := tomlLink("alpha", "docs/design.md#design/alpha", id("ComputeHash"), "body") +
		tomlLink("beta", "docs/design.md#design/beta", id("Unrelated"), "body") +
		tomlLink("gamma", "docs/design.md#design/gamma", id("Third"), "body") +
		tomlLink("omega", "docs/design.md#design/omega", "ada:pkg:Proc().")
	if withDelta {
		s += tomlLink("delta", "docs/design.md#design/delta", id("Fourth"), "body")
	}
	return s
}

// goldenRepo builds a repository whose check reports every Phase 1 rule at
// least once, with suppressed and skipped references and unreported bare
// identifiers. It records and accepts first, then drifts.
func goldenRepo(t *testing.T) string {
	t.Helper()
	dir := testkit.NewRepo(t, map[string]string{
		config.Path:               configWith("[analyzers.stub]\n"),
		"go.mod":                  "module example.org/fixture\n",
		"internal/store/store.go": goldenStore,
		"a/a.go":                  fmt.Sprintf(twoStores, "a"),
		"b/b.go":                  fmt.Sprintf(twoStores, "b"),
		"x/a.stub":                "func Toy sig=1 body=1\n",
		"docs/design.md":          goldenDesign,
		"docs/guide.md":           goldenGuideV1,
		linksPath:                 goldenLinks(false),
	})
	for _, args := range [][]string{{"record"}, {"accept", "alpha"}, {"accept", "beta"}, {"accept", "gamma"}} {
		if res := testkit.RunWith(t, dir, withStub(), args...); res.Code != 0 {
			t.Fatalf("%v: exit %d\n%s%s", args, res.Code, res.Stdout, res.Stderr)
		}
	}
	replaceIn(t, dir, "internal/store/store.go", `"v1"`, `"v2"`)
	replaceIn(t, dir, "internal/store/store.go", "return 3", "return 33")
	replaceIn(t, dir, "internal/store/store.go", "func Retired() {}\n", "")
	replaceIn(t, dir, "docs/design.md", "Beta text.", "Beta text, revised.")
	replaceIn(t, dir, "docs/design.md", "Gamma text.", "Gamma text, revised.")
	testkit.Write(t, dir, linksPath, goldenLinks(true))
	testkit.Write(t, dir, "docs/guide.md", goldenGuide)
	testkit.Write(t, dir, "x/b.stub", "!fail\n")
	return dir
}

func checkOf(t *testing.T, dir string, args ...string) testkit.Result {
	t.Helper()
	return testkit.RunWith(t, dir, withStub(), append([]string{"check"}, args...)...)
}

// TestWorkItem10_JSONGolden pins the complete JSON output of the fixture.
func TestWorkItem10_JSONGolden(t *testing.T) {
	dir := goldenRepo(t)
	res := checkOf(t, dir, "--format", "json")
	if res.Code != 1 {
		t.Fatalf("exit %d\n%s%s", res.Code, res.Stdout, res.Stderr)
	}
	if *update {
		if err := os.MkdirAll(filepath.Dir(goldenPath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(goldenPath, []byte(res.Stdout), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(goldenPath)
	if err != nil {
		t.Fatal(err)
	}
	if res.Stdout != string(want) {
		t.Errorf("JSON output differs from %s (run with -update to regenerate):\n%s", goldenPath, res.Stdout)
	}

	// The fixture exercises every rule and every field of the schema.
	rep, _ := testkit.CheckJSONWith(t, dir, withStub())
	if rep.SchemaVersion != 1 {
		t.Errorf("schema_version = %d, want 1", rep.SchemaVersion)
	}
	seen := map[string]bool{}
	for _, d := range rep.Diagnostics {
		seen[d.Rule] = true
		for field, ok := range map[string]bool{
			"document": d.Document != nil, "section": d.Document != nil && d.Document.Section != "",
			"analyzer": d.Analyzer != "", "occurrences": len(d.Occurrences) > 0, "link": d.Link != "",
			"reference": d.Reference != nil, "target": d.Target != nil, "recorded_target": d.RecordedTarget != "",
			"changed": len(d.Changed) > 0, "candidates": len(d.Candidates) > 0, "links": len(d.Links) > 0,
		} {
			if ok {
				seen["field:"+field] = true
			}
		}
	}
	for _, rule := range diag.Rules {
		if !seen[rule] {
			t.Errorf("fixture does not produce %s", rule)
		}
	}
	for _, f := range []string{"document", "section", "analyzer", "occurrences", "link", "reference", "target", "recorded_target", "changed", "candidates", "links"} {
		if !seen["field:"+f] {
			t.Errorf("fixture never populates %q", f)
		}
	}
	s := rep.Summary
	if s.Suppressed == 0 || s.Skipped.URL == 0 || s.Skipped.OutsideRepository == 0 || s.Skipped.Excluded == 0 ||
		s.UnreportedBareIdentifiers.Ambiguous == 0 || s.UnreportedBareIdentifiers.Unresolved == 0 || len(rep.Analyzers) == 0 {
		t.Errorf("summary is not fully populated: %+v", s)
	}
}

// headerOf formats the position of a diagnostic like the human output.
func headerOf(d diag.Diagnostic) string {
	switch {
	case d.Link != "":
		return d.Link
	case d.Document == nil:
		return "analyzer " + d.Analyzer
	case d.Document.Section != "":
		return d.Document.Section
	case d.Document.Line > 0:
		return fmt.Sprintf("%s:%d", d.Document.Path, d.Document.Line)
	}
	return d.Document.Path
}

// TestWorkItem10_TextJSONParity: the header lines of the human output name the
// same diagnostics, in the same order, as the JSON output.
func TestWorkItem10_TextJSONParity(t *testing.T) {
	dir := goldenRepo(t)
	text := checkOf(t, dir)
	rep, code := testkit.CheckJSONWith(t, dir, withStub())
	if text.Code != code {
		t.Errorf("exit codes differ: text %d, json %d", text.Code, code)
	}
	var got []string
	for _, line := range strings.Split(text.Stdout, "\n") {
		if strings.HasPrefix(line, "ERROR ") || strings.HasPrefix(line, "WARN ") || strings.HasPrefix(line, "NOTICE ") {
			fields := strings.Fields(line)
			got = append(got, fields[1]+" "+strings.Join(fields[2:], " "))
		}
	}
	var want []string
	for _, d := range rep.Diagnostics {
		want = append(want, d.Rule+" "+headerOf(d))
	}
	if len(want) < 9 {
		t.Fatalf("fixture too small: %v", want)
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("text headers:\n%s\nJSON diagnostics:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	e, w, n := rep.Summary.Errors, rep.Summary.Warnings, rep.Summary.Notices
	if !strings.Contains(text.Stdout, fmt.Sprintf("%d errors, %d warnings, %d notices; %d suppressed, %d skipped,", e, w, n, rep.Summary.Suppressed,
		rep.Summary.Skipped.URL+rep.Summary.Skipped.OutsideRepository+rep.Summary.Skipped.Excluded)) {
		t.Errorf("text summary does not match JSON %+v:\n%s", rep.Summary, text.Stdout)
	}
}

// TestWorkItem10_Repeatable: check has no cache and no hidden state.
func TestWorkItem10_Repeatable(t *testing.T) {
	dir := goldenRepo(t)
	for _, args := range [][]string{{"--format", "json"}, {}} {
		first := checkOf(t, dir, args...)
		for i := 0; i < 2; i++ {
			again := checkOf(t, dir, args...)
			if again.Code != first.Code || !bytes.Equal([]byte(again.Stdout), []byte(first.Stdout)) || again.Stderr != first.Stderr {
				t.Errorf("run %d of check %v differs from the first", i+2, args)
			}
		}
	}
}

// TestWorkItem10_BareIdentifiersCountOnly: the text summary, the JSON summary
// and status agree on the bare identifiers that are counted but not reported.
func TestWorkItem10_BareIdentifiersCountOnly(t *testing.T) {
	dir := goldenRepo(t)
	rep, _ := testkit.CheckJSONWith(t, dir, withStub())
	u := rep.Summary.UnreportedBareIdentifiers
	if u.Ambiguous != 1 || u.Unresolved != 1 {
		t.Fatalf("unreported = %+v, want ambiguous 1, unresolved 1", u)
	}
	for _, d := range rep.Diagnostics {
		if d.Reference != nil && (d.Reference.Text == "Nothing" || d.Reference.Text == "Put") {
			t.Errorf("bare identifier was reported: %+v", d)
		}
	}
	text := checkOf(t, dir).Stdout
	if !strings.Contains(text, ", 2 unreported bare identifiers\n") {
		t.Errorf("text summary:\n%s", text)
	}
	st := testkit.RunWith(t, dir, withStub(), "status")
	v := statusValues(st.Stdout)
	if v["unreported bare identifiers"] != "2" || v["unreported bare identifiers/ambiguous"] != "1" || v["unreported bare identifiers/unresolved"] != "1" {
		t.Errorf("status:\n%s", st.Stdout)
	}
}
