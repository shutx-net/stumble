package diag

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func broken(path string, line int, msg string) Diagnostic {
	return Diagnostic{
		Rule:     BrokenReference,
		Severity: Error,
		Message:  msg,
		Document: &Location{Path: path, Line: line},
	}
}

func TestRenderText(t *testing.T) {
	d := broken("docs/a.md", 3, "Link target `x.md` does not exist.")
	d.Occurrences = []int{9, 12}
	r := &Report{Diagnostics: []Diagnostic{d}, Skipped: Skipped{URL: 2, Excluded: 1}}
	var b bytes.Buffer
	if err := RenderText(&b, r); err != nil {
		t.Fatal(err)
	}
	want := "ERROR   BROKEN_REFERENCE  docs/a.md:3\n" +
		"        Link target `x.md` does not exist.\n" +
		"        Also at lines 9, 12.\n" +
		"\n" +
		"1 error, 0 warnings, 0 notices; 0 suppressed, 3 skipped, 0 unreported bare identifiers\n"
	if b.String() != want {
		t.Errorf("got:\n%s\nwant:\n%s", b.String(), want)
	}
}

func TestRenderTextEmptyAndLinkLocation(t *testing.T) {
	var b bytes.Buffer
	if err := RenderText(&b, &Report{}); err != nil {
		t.Fatal(err)
	}
	want := "No problems found.\n\n0 errors, 0 warnings, 0 notices; 0 suppressed, 0 skipped, 0 unreported bare identifiers\n"
	if b.String() != want {
		t.Errorf("got %q want %q", b.String(), want)
	}
	b.Reset()
	r := &Report{Diagnostics: []Diagnostic{{
		Rule: UnrecordedReference, Severity: Notice, Message: "m", Link: "my-link",
		Document: &Location{Path: "docs/a.md", Line: 1},
	}}}
	if err := RenderText(&b, r); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(b.String(), "NOTICE  UNRECORDED_REFERENCE  my-link\n") {
		t.Errorf("unexpected output %q", b.String())
	}
}

func TestRenderJSON(t *testing.T) {
	r := &Report{Diagnostics: []Diagnostic{broken("docs/a.md", 3, "m")}, Skipped: Skipped{URL: 1}}
	var b bytes.Buffer
	if err := RenderJSON(&b, r); err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(b.String(), "}\n") || !strings.Contains(b.String(), "\n  \"schema_version\": 1,") {
		t.Errorf("not indented JSON: %q", b.String())
	}
	var got map[string]any
	if err := json.Unmarshal(b.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if _, ok := got["analyzers"].([]any); !ok {
		t.Errorf("analyzers must be an array: %v", got["analyzers"])
	}
	diags := got["diagnostics"].([]any)
	first := diags[0].(map[string]any)
	if first["severity"] != "error" || first["rule"] != BrokenReference {
		t.Errorf("unexpected diagnostic %v", first)
	}
	for _, key := range []string{"link", "occurrences", "reference", "target", "recorded_target", "changed", "candidates", "links", "detail", "Detail"} {
		if _, ok := first[key]; ok {
			t.Errorf("empty optional field %q must be omitted", key)
		}
	}

	b.Reset()
	if err := RenderJSON(&b, &Report{}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), `"diagnostics": []`) {
		t.Errorf("empty diagnostics must be []: %s", b.String())
	}
}

func TestSortAndExitCode(t *testing.T) {
	r := &Report{Diagnostics: []Diagnostic{
		broken("b.md", 1, "x"),
		broken("a.md", 5, "x"),
		broken("a.md", 2, "x"),
	}}
	r.Sort()
	got := []string{r.Diagnostics[0].Document.Path, r.Diagnostics[1].Document.Path, r.Diagnostics[2].Document.Path}
	if strings.Join(got, ",") != "a.md,a.md,b.md" || r.Diagnostics[0].Document.Line != 2 {
		t.Errorf("unexpected order %v", r.Diagnostics)
	}
	if c := ExitCode(r, Error, false); c != 1 {
		t.Errorf("error diagnostics: exit %d", c)
	}
	if c := ExitCode(&Report{}, Error, false); c != 0 {
		t.Errorf("no diagnostics: exit %d", c)
	}
	warn := &Report{Diagnostics: []Diagnostic{{Rule: StaleCode, Severity: Warning}}}
	if ExitCode(warn, Error, false) != 0 || ExitCode(warn, Warning, false) != 1 {
		t.Error("fail_on threshold not applied")
	}
	if ExitCode(r, Error, true) != 2 {
		t.Error("run error must exit 2")
	}
}

func TestSeverityRoundTrip(t *testing.T) {
	for _, s := range []string{"error", "warning", "notice", "off"} {
		v, ok := ParseSeverity(s)
		if !ok || v.String() != s {
			t.Errorf("%s: got %v %v", s, v, ok)
		}
	}
	if _, ok := ParseSeverity("fatal"); ok {
		t.Error("fatal must not parse")
	}
}
