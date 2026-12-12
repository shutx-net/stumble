package acceptance

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/shutx-net/stumble/internal/diag"
	"github.com/shutx-net/stumble/internal/testkit"
)

const w9Doc = `# Storage

## Hash Algorithm

The hash is made by ` + "`ComputeHash()`" + `. Read [the code](../internal/store/store.go) too.
The helper ` + "`Mystery`" + ` is not known.

## Other

Nothing about hashes here, only ` + "`Unrelated()`" + `.

## Gone

See ` + "`internal/store/missing.go`" + `.
`

// w9Repo has an unrecorded reference, an unresolved bare identifier, an
// unreviewed link and a Python file no analyzer covers.
func w9Repo(t *testing.T) string {
	t.Helper()
	return testkit.NewRepo(t, map[string]string{
		"go.mod":                  "module example.org/fixture\n",
		"internal/store/store.go": hashGo,
		"scripts/tool.py":         "print(1)\n",
		"scripts/other.py":        "print(2)\n",
		"Makefile":                "all:\n",
		"docs/storage.md":         w9Doc,
		linksPath:                 tomlLink("hash-algo", hashSection, hashTarget, "signature"),
	})
}

// statusValues parses `label: value` lines; indented labels are keyed as
// "group/label".
func statusValues(out string) map[string]string {
	vals := map[string]string{}
	group := ""
	for _, line := range strings.Split(out, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		label, val, _ := strings.Cut(strings.TrimSpace(line), ":")
		key := label
		if strings.HasPrefix(line, "  ") {
			key = group + "/" + label
		} else {
			group = label
		}
		vals[key] = strings.TrimSpace(val)
	}
	return vals
}

func TestWorkItem9_StatusCounts(t *testing.T) {
	dir := w9Repo(t)
	before := treeHash(t, dir)
	res := testkit.Run(t, dir, "status")
	if res.Code != 0 {
		t.Fatalf("status: exit %d\n%s%s", res.Code, res.Stdout, res.Stderr)
	}
	v := statusValues(res.Stdout)
	want := map[string]string{
		"documents":                              "1",
		"sections":                               "5",
		"sections/trackable":                     "5",
		"sections/untrackable":                   "0",
		"references/recorded":                    "0",
		"references/unrecorded":                  "2",
		"references/unresolved":                  "1",
		"references/ambiguous":                   "0",
		"references/broken":                      "0",
		"unreported bare identifiers":            "1",
		"unreported bare identifiers/unresolved": "1",
		"unreported bare identifiers/ambiguous":  "0",
		"links":                                  "1",
		"links/unreviewed":                       "1",
		"links/accepted":                         "0",
		"files without analyzer":                 "4",
		"files without analyzer/.mod":            "1",
		"files without analyzer/.py":             "2",
		"files without analyzer/(none)":          "1",
	}
	for k, w := range want {
		if v[k] != w {
			t.Errorf("%s = %q, want %q\n%s", k, v[k], w, res.Stdout)
		}
	}
	if !strings.Contains(v["analyzers/go"], "status=complete") {
		t.Errorf("analyzer line: %q", v["analyzers/go"])
	}
	// Sorted by count desc: .py (2) before (none) (1).
	if strings.Index(res.Stdout, ".py") > strings.Index(res.Stdout, "(none)") {
		t.Errorf("extensions not sorted by count:\n%s", res.Stdout)
	}
	if treeHash(t, dir) != before {
		t.Error("status changed the tree")
	}
}

func TestWorkItem9_StatusAfterRecordAndAccept(t *testing.T) {
	dir := w9Repo(t)
	if res := testkit.Run(t, dir, "record"); res.Code != 0 {
		t.Fatalf("record: %s%s", res.Stdout, res.Stderr)
	}
	mustAccept(t, dir, "hash-algo")
	v := statusValues(testkit.Run(t, dir, "status").Stdout)
	if v["references/recorded"] != "2" || v["references/unrecorded"] != "0" || v["links/accepted"] != "1" || v["links/unreviewed"] != "0" {
		t.Errorf("status after record and accept: %v", v)
	}
}

type w9Context struct {
	SchemaVersion int      `json:"schema_version"`
	Query         []string `json:"query"`
	Sections      []struct {
		ID        string `json:"id"`
		Path      string `json:"path"`
		StartLine int    `json:"start_line"`
		EndLine   int    `json:"end_line"`
		Relations []struct {
			Kind   string   `json:"kind"`
			Link   string   `json:"link"`
			Text   string   `json:"text"`
			Line   int      `json:"line"`
			Target string   `json:"target"`
			Watch  []string `json:"watch"`
		} `json:"relations"`
	} `json:"sections"`
	Diagnostics []diag.Diagnostic `json:"diagnostics"`
}

func TestWorkItem9_ContextFile(t *testing.T) {
	dir := w9Repo(t)
	before := treeHash(t, dir)
	res := testkit.Run(t, dir, "context", "internal/store/store.go")
	if res.Code != 0 {
		t.Fatalf("context: exit %d\n%s%s", res.Code, res.Stdout, res.Stderr)
	}
	for _, want := range []string{
		hashSection + "  (docs/storage.md:3-7)",
		"  describes via link hash-algo (watch: signature)",
		"  references `ComputeHash()` at line 5",
		"  links to internal/store/store.go at line 5",
		"Diagnostics:",
		"UNREVIEWED_LINK   hash-algo",
		"UNRECORDED_REFERENCE  docs/storage.md:5",
	} {
		if !strings.Contains(res.Stdout, want) {
			t.Errorf("text output lacks %q:\n%s", want, res.Stdout)
		}
	}
	// Every symbol of the file counts, so the Other section is related too.
	for _, want := range []string{"storage/other  (docs/storage.md:8-11)", "references `Unrelated()` at line 10"} {
		if !strings.Contains(res.Stdout, want) {
			t.Errorf("text output lacks %q:\n%s", want, res.Stdout)
		}
	}
	for _, unwanted := range []string{"storage/gone", "missing.go", "Mystery"} {
		if strings.Contains(res.Stdout, unwanted) {
			t.Errorf("text output has unrelated %q:\n%s", unwanted, res.Stdout)
		}
	}

	js := testkit.Run(t, dir, "context", "internal/store/store.go", "--format", "json")
	if js.Code != 0 {
		t.Fatalf("context json: exit %d\n%s", js.Code, js.Stderr)
	}
	var got w9Context
	if err := json.Unmarshal([]byte(js.Stdout), &got); err != nil {
		t.Fatalf("decode: %v\n%s", err, js.Stdout)
	}
	if got.SchemaVersion != 1 || len(got.Query) != 1 || len(got.Sections) != 2 {
		t.Fatalf("context JSON: %+v", got)
	}
	s := got.Sections[0]
	if s.ID != hashSection || s.Path != "docs/storage.md" || s.StartLine != 3 || s.EndLine != 7 {
		t.Errorf("section: %+v", s)
	}
	kinds := map[string]bool{}
	for _, r := range s.Relations {
		kinds[r.Kind] = true
	}
	if len(s.Relations) != 3 || !kinds["describes"] || !kinds["references"] || !kinds["link"] {
		t.Errorf("relations: %+v", s.Relations)
	}
	rules := map[string]bool{}
	for _, d := range got.Diagnostics {
		rules[d.Rule] = true
	}
	if !rules[diag.UnreviewedLink] || !rules[diag.UnrecordedReference] || rules[diag.BrokenReference] || len(got.Diagnostics) != 3 {
		t.Errorf("diagnostics: %+v", got.Diagnostics)
	}
	if treeHash(t, dir) != before {
		t.Error("context changed the tree")
	}
}

func TestWorkItem9_ContextSymbolAndRecorded(t *testing.T) {
	dir := w9Repo(t)
	if res := testkit.Run(t, dir, "record"); res.Code != 0 {
		t.Fatalf("record: %s%s", res.Stdout, res.Stderr)
	}
	res := testkit.Run(t, dir, "context", hashTarget, "--format", "json")
	if res.Code != 0 {
		t.Fatalf("context: exit %d\n%s", res.Code, res.Stderr)
	}
	var got w9Context
	if err := json.Unmarshal([]byte(res.Stdout), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Sections) != 1 || got.Sections[0].ID != hashSection {
		t.Fatalf("sections: %+v", got.Sections)
	}
	refs := 0
	for _, r := range got.Sections[0].Relations {
		switch r.Kind {
		case "references":
			refs++
		case "link":
			t.Errorf("a symbol query must not list Markdown links to its file: %+v", r)
		}
	}
	if refs != 1 {
		t.Errorf("references = %d, want 1 (recorded and resolved must not repeat): %+v", refs, got.Sections[0].Relations)
	}
	if got.Query[0] != hashTarget {
		t.Errorf("query: %v", got.Query)
	}

	// The other function has an unrelated section only.
	other := testkit.Run(t, dir, "context", otherTarget)
	if !strings.Contains(other.Stdout, "references `Unrelated()` at line 10") || strings.Contains(other.Stdout, "ComputeHash") {
		t.Errorf("context for Unrelated:\n%s", other.Stdout)
	}
}

func TestWorkItem9_ContextNoMatch(t *testing.T) {
	dir := w9Repo(t)
	res := testkit.Run(t, dir, "context", "scripts/tool.py")
	if res.Code != 0 || !strings.Contains(res.Stdout, "No related sections.") {
		t.Errorf("exit %d\n%s%s", res.Code, res.Stdout, res.Stderr)
	}
	js := testkit.Run(t, dir, "context", "scripts/tool.py", "--format", "json")
	if !strings.Contains(js.Stdout, `"sections": []`) || !strings.Contains(js.Stdout, `"diagnostics": []`) {
		t.Errorf("empty arrays expected:\n%s", js.Stdout)
	}
}

func TestWorkItem9_ContextUsageErrors(t *testing.T) {
	dir := w9Repo(t)
	for _, args := range [][]string{
		{"context"},
		{"context", "no/such/file.go"},
		{"context", "go:example.org/fixture/internal/store:Nope()."},
		{"context", "internal/store/store.go", "--format", "yaml"},
		{"status", "extra"},
	} {
		before := treeHash(t, dir)
		if res := testkit.Run(t, dir, args...); res.Code != 2 || res.Stderr == "" {
			t.Errorf("%v: exit %d, stderr %q", args, res.Code, res.Stderr)
		}
		if treeHash(t, dir) != before {
			t.Errorf("%v changed the tree", args)
		}
	}
}
