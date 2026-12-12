// Package acceptance holds the end-to-end tests for the acceptance criteria
// of init-plan §16 (TestACnn_*) and the extra checks of each work item of
// docs/phase1.md (TestWorkItemN_*). They drive the CLI in-process against
// small repositories written to temporary directories.
package acceptance

import (
	"fmt"
	"strings"
	"testing"

	"github.com/shutx-net/stumble/internal/config"
	"github.com/shutx-net/stumble/internal/diag"
	"github.com/shutx-net/stumble/internal/testkit"
)

func TestAC01_BrokenMarkdownLink(t *testing.T) {
	dir := testkit.NewRepo(t, map[string]string{
		"docs/guide.md": "# Guide\n\nSee the [setup notes](setup.md) first.\n",
		"docs/setup.md": "# Setup\n",
	})

	rep, code := testkit.CheckJSON(t, dir)
	if code != 0 || len(rep.Diagnostics) != 0 {
		t.Fatalf("clean repository: exit %d, diagnostics %v", code, rep.Diagnostics)
	}

	testkit.Remove(t, dir, "docs/setup.md")
	rep, code = testkit.CheckJSON(t, dir)
	if code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}
	found := rep.Find(diag.BrokenReference, "docs/guide.md", 3)
	if len(found) != 1 {
		t.Fatalf("want one BROKEN_REFERENCE at docs/guide.md:3, got %+v", rep.Diagnostics)
	}
	if found[0].Severity != diag.Error {
		t.Errorf("severity = %v, want error", found[0].Severity)
	}
	if want := "Link target `setup.md` does not exist."; found[0].Message != want {
		t.Errorf("message = %q, want %q", found[0].Message, want)
	}
	if len(rep.Diagnostics) != 1 {
		t.Errorf("unexpected extra diagnostics: %+v", rep.Diagnostics)
	}
}

func TestWorkItem1_InitCreatesConfig(t *testing.T) {
	dir := t.TempDir()
	res := testkit.Run(t, dir, "init")
	if res.Code != 0 {
		t.Fatalf("init exit %d: %s", res.Code, res.Stderr)
	}
	if strings.TrimSpace(res.Stdout) != "Created .stumble/config.toml" {
		t.Errorf("stdout = %q", res.Stdout)
	}
	if got := testkit.Read(t, dir, ".stumble/config.toml"); got != config.DefaultTemplate {
		t.Errorf("config.toml differs from the default template:\n%s", got)
	}
	for _, name := range []string{".stumble/links.toml", ".stumble/baseline.lock"} {
		if testkit.Exists(dir, name) {
			t.Errorf("init must not create %s", name)
		}
	}
	// The generated configuration is valid: check runs and finds nothing.
	if res := testkit.Run(t, dir, "check"); res.Code != 0 {
		t.Errorf("check after init: exit %d: %s%s", res.Code, res.Stdout, res.Stderr)
	}
}

func TestWorkItem1_InitRefusesExisting(t *testing.T) {
	const custom = "version = 1\n# my settings\n"
	dir := testkit.NewRepo(t, map[string]string{".stumble/config.toml": custom})
	res := testkit.Run(t, dir, "init")
	if res.Code != 2 {
		t.Fatalf("exit = %d, want 2", res.Code)
	}
	if !strings.Contains(res.Stderr, ".stumble/config.toml") || !strings.Contains(res.Stderr, "already exists") {
		t.Errorf("stderr = %q", res.Stderr)
	}
	if got := testkit.Read(t, dir, ".stumble/config.toml"); got != custom {
		t.Errorf("config.toml was modified: %q", got)
	}
}

func TestWorkItem1_InitCreatesInWorkingDirectory(t *testing.T) {
	dir := testkit.NewRepo(t, map[string]string{"sub/README.md": "x\n"})
	res := testkit.Run(t, dir+"/sub", "init")
	if res.Code != 0 {
		t.Fatalf("exit %d: %s", res.Code, res.Stderr)
	}
	if !testkit.Exists(dir, "sub/.stumble/config.toml") {
		t.Error("init must create .stumble/config.toml in the working directory")
	}
}

func TestWorkItem1_SeverityAndFailOn(t *testing.T) {
	const doc = "# T\n\n[x](gone.md)\n"
	tests := []struct {
		name     string
		config   string
		wantCode int
		wantDiag bool
		wantSev  diag.Severity
	}{
		{"default", config.DefaultTemplate, 1, true, diag.Error},
		{"warning does not fail", "version = 1\n[checks]\nbroken_reference = \"warning\"\n", 0, true, diag.Warning},
		{"fail_on warning", "version = 1\n[checks]\nbroken_reference = \"warning\"\n[policy]\nfail_on = \"warning\"\n", 1, true, diag.Warning},
		{"notice with fail_on notice", "version = 1\n[checks]\nbroken_reference = \"notice\"\n[policy]\nfail_on = \"notice\"\n", 1, true, diag.Notice},
		{"notice with fail_on warning", "version = 1\n[checks]\nbroken_reference = \"notice\"\n[policy]\nfail_on = \"warning\"\n", 0, true, diag.Notice},
		{"off drops the rule", "version = 1\n[checks]\nbroken_reference = \"off\"\n[policy]\nfail_on = \"notice\"\n", 0, false, 0},
		{"minimal config", "version = 1\n", 1, true, diag.Error},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := testkit.NewRepo(t, map[string]string{
				".stumble/config.toml": tt.config,
				"docs/a.md":            doc,
			})
			rep, code := testkit.CheckJSON(t, dir)
			if code != tt.wantCode {
				t.Errorf("exit = %d, want %d", code, tt.wantCode)
			}
			found := rep.Find(diag.BrokenReference, "docs/a.md", 3)
			if tt.wantDiag != (len(found) == 1) {
				t.Fatalf("diagnostics = %+v, want present = %v", rep.Diagnostics, tt.wantDiag)
			}
			if tt.wantDiag && found[0].Severity != tt.wantSev {
				t.Errorf("severity = %v, want %v", found[0].Severity, tt.wantSev)
			}
		})
	}
}

func TestWorkItem1_ConfigErrors(t *testing.T) {
	tests := map[string]string{
		"malformed TOML":   "version = \n",
		"unknown key":      "version = 1\nsurprise = true\n",
		"unknown scan key": "version = 1\n[scan]\ninclude = [\"x\"]\n",
		"wrong type":       "version = 1\n[scan]\ndocuments = \"README.md\"\n",
		"unknown rule":     "version = 1\n[checks]\nbroken_link = \"error\"\n",
		"unknown severity": "version = 1\n[checks]\nbroken_reference = \"fatal\"\n",
		"version 2":        "version = 2\n",
		"no version":       "[policy]\nfail_on = \"error\"\n",
		"bad fail_on":      "version = 1\n[policy]\nfail_on = \"off\"\n",
		"bad glob":         "version = 1\n[scan]\nexclude = [\"a/[\"]\n",
	}
	for name, cfg := range tests {
		t.Run(name, func(t *testing.T) {
			dir := testkit.NewRepo(t, map[string]string{
				".stumble/config.toml": cfg,
				"docs/a.md":            "[x](gone.md)\n",
			})
			for _, args := range [][]string{{"check"}, {"check", "--format", "json"}} {
				res := testkit.Run(t, dir, args...)
				if res.Code != 2 {
					t.Errorf("%v: exit = %d, want 2", args, res.Code)
				}
				if !strings.Contains(res.Stderr, ".stumble/config.toml") {
					t.Errorf("%v: stderr does not name the file: %q", args, res.Stderr)
				}
				if res.Stdout != "" {
					t.Errorf("%v: unexpected stdout %q", args, res.Stdout)
				}
			}
		})
	}
}

func TestWorkItem1_NoStumbleDirectory(t *testing.T) {
	dir := t.TempDir()
	testkit.Write(t, dir, "README.md", "[x](gone.md)\n")
	res := testkit.Run(t, dir, "check")
	if res.Code != 2 {
		t.Fatalf("exit = %d, want 2", res.Code)
	}
	if !strings.Contains(res.Stderr, "stumble init") || !strings.Contains(res.Stderr, "no .stumble directory") {
		t.Errorf("stderr = %q", res.Stderr)
	}
}

func TestWorkItem1_RootIsNearestAncestorWithStumble(t *testing.T) {
	dir := testkit.NewRepo(t, map[string]string{
		"docs/a.md":       "[x](gone.md)\n",
		"docs/deep/.keep": "",
	})
	rep, code := testkit.CheckJSON(t, dir+"/docs/deep")
	if code != 1 || len(rep.Find(diag.BrokenReference, "docs/a.md", 1)) != 1 {
		t.Errorf("running from a subdirectory: exit %d, %+v", code, rep.Diagnostics)
	}
}

func TestWorkItem1_UnknownCommandAndFormat(t *testing.T) {
	dir := testkit.NewRepo(t, nil)
	if res := testkit.Run(t, dir); res.Code != 2 || !strings.Contains(res.Stderr, "usage") {
		t.Errorf("no arguments: %+v", res)
	}
	if res := testkit.Run(t, dir, "frobnicate"); res.Code != 2 {
		t.Errorf("unknown command: %+v", res)
	}
	if res := testkit.Run(t, dir, "check", "--format", "xml"); res.Code != 2 || !strings.Contains(res.Stderr, "xml") {
		t.Errorf("unknown format: %+v", res)
	}
	if res := testkit.Run(t, dir, "check", "extra"); res.Code != 2 {
		t.Errorf("positional argument: %+v", res)
	}
	if res := testkit.Run(t, dir, "check", "--format=json"); res.Code != 0 || !strings.HasPrefix(res.Stdout, "{") {
		t.Errorf("--format=json: %+v", res)
	}
	if res := testkit.Run(t, dir, "check", "-format", "json"); res.Code != 0 || !strings.HasPrefix(res.Stdout, "{") {
		t.Errorf("-format json: %+v", res)
	}
}

func TestWorkItem1_SkippedLinks(t *testing.T) {
	dir := testkit.NewRepo(t, map[string]string{
		"docs/a.md": strings.Join([]string{
			"[web](https://example.com/x) [mail](mailto:a@example.com) [net](//cdn.example.com/x.js)",
			"<https://example.com/auto>",
			"[up](../../outside.md)",
			"[vendored](../vendor/lib/README.md)",
			"[hidden](../.claude/worktrees/x/README.md)",
			"[fixture](../internal/testdata/case.md)",
			"[anchor only](#top) <a id=\"top\"></a>",
			"[missing](missing.md)",
			"",
		}, "\n"),
	})
	rep, code := testkit.CheckJSON(t, dir)
	if code != 1 || len(rep.Diagnostics) != 1 || rep.Diagnostics[0].Document.Line != 8 {
		t.Fatalf("exit %d, diagnostics %+v", code, rep.Diagnostics)
	}
	sk := rep.Summary.Skipped
	if sk.URL != 4 || sk.OutsideRepository != 1 || sk.Excluded != 3 {
		t.Errorf("skipped = %+v, want url 4, outside_repository 1, excluded 3", sk)
	}
	text := testkit.Run(t, dir, "check").Stdout
	if !strings.Contains(text, "1 error, 0 warnings, 0 notices; 0 suppressed, 8 skipped") {
		t.Errorf("text summary = %q", text)
	}
}

func TestWorkItem1_ExcludedAndHiddenDocumentsAreNotChecked(t *testing.T) {
	dir := testkit.NewRepo(t, map[string]string{
		"docs/vendor/x.md":              "[x](gone.md)\n",
		"docs/testdata/x.md":            "[x](gone.md)\n",
		"docs/.hidden/x.md":             "[x](gone.md)\n",
		".claude/worktrees/w/docs/x.md": "[x](gone.md)\n",
		"node_modules/pkg/README.md":    "[x](gone.md)\n",
		"docs/ok.md":                    "# fine\n",
	})
	rep, code := testkit.CheckJSON(t, dir)
	if code != 0 || len(rep.Diagnostics) != 0 {
		t.Errorf("exit %d, diagnostics %+v", code, rep.Diagnostics)
	}
}

func TestWorkItem1_CustomScan(t *testing.T) {
	dir := testkit.NewRepo(t, map[string]string{
		".stumble/config.toml": "version = 1\n[scan]\ndocuments = [\"notes/**/*.md\"]\nexclude = [\"notes/private/**\"]\n",
		"notes/a.md":           "[x](gone.md)\n[y](private/p.md)\n",
		"notes/private/p.md":   "[z](gone.md)\n",
		"docs/a.md":            "[x](gone.md)\n",
	})
	rep, code := testkit.CheckJSON(t, dir)
	if code != 1 || len(rep.Diagnostics) != 1 || rep.Diagnostics[0].Document.Path != "notes/a.md" {
		t.Fatalf("exit %d, %+v", code, rep.Diagnostics)
	}
	if rep.Summary.Skipped.Excluded != 1 {
		t.Errorf("excluded = %d, want 1", rep.Summary.Skipped.Excluded)
	}
}

func TestWorkItem1_JSONAndTextShowTheSameDiagnostics(t *testing.T) {
	dir := testkit.NewRepo(t, map[string]string{
		"README.md":     "# Project\n\n![logo](assets/logo.png)\n\n[guide](docs/guide.md)\n",
		"docs/b.md":     "[again](../nope.md)\n\n[web](http://example.com)\n\n[also](../nope.md) [and](../nope.md)\n",
		"docs/a.md":     "# A\n\n[one](one.md)\n\n[two](two.md)\n\n[one again](one.md)\n",
		"docs/guide.md": "ok\n",
	})
	rep, code := testkit.CheckJSON(t, dir)
	if code != 1 {
		t.Fatalf("exit = %d", code)
	}
	if rep.SchemaVersion != 1 || rep.Tool.Name != "stumble" || rep.Tool.Version == "" {
		t.Errorf("header = %+v %+v", rep.SchemaVersion, rep.Tool)
	}
	// Sorted by path, line, rule; repeats are one diagnostic with occurrences.
	type pos struct {
		path string
		line int
	}
	var got []pos
	for _, d := range rep.Diagnostics {
		got = append(got, pos{d.Document.Path, d.Document.Line})
	}
	want := []pos{{"README.md", 3}, {"docs/a.md", 3}, {"docs/a.md", 5}, {"docs/b.md", 1}}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("diagnostics at %v, want %v", got, want)
	}
	if occ := rep.Diagnostics[1].Occurrences; fmt.Sprint(occ) != "[7]" {
		t.Errorf("occurrences of one.md = %v, want [7]", occ)
	}
	if occ := rep.Diagnostics[3].Occurrences; fmt.Sprint(occ) != "[5]" {
		t.Errorf("occurrences of ../nope.md = %v, want [5]", occ)
	}
	if rep.Summary.Errors != 4 || rep.Summary.Skipped.URL != 1 {
		t.Errorf("summary = %+v", rep.Summary)
	}

	const wantText = "" +
		"ERROR   BROKEN_REFERENCE  README.md:3\n" +
		"        Link target `assets/logo.png` does not exist.\n" +
		"\n" +
		"ERROR   BROKEN_REFERENCE  docs/a.md:3\n" +
		"        Link target `one.md` does not exist.\n" +
		"        Also at line 7.\n" +
		"\n" +
		"ERROR   BROKEN_REFERENCE  docs/a.md:5\n" +
		"        Link target `two.md` does not exist.\n" +
		"\n" +
		"ERROR   BROKEN_REFERENCE  docs/b.md:1\n" +
		"        Link target `../nope.md` does not exist.\n" +
		"        Also at line 5.\n" +
		"\n" +
		"4 errors, 0 warnings, 0 notices; 0 suppressed, 1 skipped, 0 unreported bare identifiers\n"
	if text := testkit.Run(t, dir, "check"); text.Code != 1 || text.Stdout != wantText {
		t.Errorf("text output (exit %d):\n%s\nwant:\n%s", text.Code, text.Stdout, wantText)
	}
}

func TestWorkItem1_NoProblemsOutput(t *testing.T) {
	dir := testkit.NewRepo(t, map[string]string{"README.md": "[docs](docs)\n", "docs/a.md": "# A\n"})
	res := testkit.Run(t, dir, "check")
	want := "No problems found.\n\n0 errors, 0 warnings, 0 notices; 0 suppressed, 0 skipped, 0 unreported bare identifiers\n"
	if res.Code != 0 || res.Stdout != want {
		t.Errorf("exit %d, output %q", res.Code, res.Stdout)
	}
}

func TestWorkItem1_LinkTargetResolution(t *testing.T) {
	dir := testkit.NewRepo(t, map[string]string{
		"README.md": "# Readme\n",
		"docs/a.md": strings.Join([]string{
			"[dir](../src) [dir slash](../src/) [root](../) [self](a.md#heading) [anchor query](a.md?x=1#y) <a id=\"heading\"></a><a name=\"y\"></a>", // 1
			"[abs](/README.md) [abs escape](/../README.md) [encoded](my%20file.md) [angle](<my file.md>)",                                             // 2
			"[ref][r]",               // 3
			"",                       // 4
			"[r]: ../README.md",      // 5
			"[case](../Readme.md)",   // 6
			"[bad case dir](../SRC)", // 7
			"[img](../logo.png)",     // 8
			"",
		}, "\n"),
		"docs/my file.md": "x\n",
		"src/main.go":     "package main\n",
		"go.mod":          "module example.org/fixture\n", // keeps the Go analyzer complete
	})
	rep, _ := testkit.CheckJSON(t, dir)
	var lines []int
	for _, d := range rep.Diagnostics {
		lines = append(lines, d.Document.Line)
	}
	if fmt.Sprint(lines) != "[6 7 8]" {
		t.Errorf("broken lines = %v, want [6 7 8]: %+v", lines, rep.Diagnostics)
	}
	if rep.Summary.Skipped.OutsideRepository != 0 {
		t.Errorf("skipped = %+v", rep.Summary.Skipped)
	}
}

func TestWorkItem1_CaseMismatchIsBrokenOnEveryOS(t *testing.T) {
	dir := testkit.NewRepo(t, map[string]string{
		"README.md":  "# Readme\n",
		"docs/a.md":  "[x](../Readme.md)\n",
		"docs/ok.md": "[x](../README.md)\n",
	})
	rep, code := testkit.CheckJSON(t, dir)
	if code != 1 || len(rep.Find(diag.BrokenReference, "docs/a.md", 1)) != 1 || len(rep.Diagnostics) != 1 {
		t.Errorf("exit %d, diagnostics %+v", code, rep.Diagnostics)
	}
}

func TestWorkItem1_FrontMatterKeepsLineNumbers(t *testing.T) {
	dir := testkit.NewRepo(t, map[string]string{
		"docs/a.md": "---\ntitle: Hello\nlink: [not, a, link](x.md)\n---\n# Title\n\n[x](gone.md)\n",
	})
	rep, _ := testkit.CheckJSON(t, dir)
	if len(rep.Diagnostics) != 1 || rep.Diagnostics[0].Document.Line != 7 {
		t.Errorf("diagnostics = %+v, want one at line 7", rep.Diagnostics)
	}
}

func TestWorkItem1_CheckWritesNothing(t *testing.T) {
	dir := testkit.NewRepo(t, map[string]string{"docs/a.md": "[x](gone.md)\n"})
	before := testkit.Read(t, dir, ".stumble/config.toml")
	testkit.Run(t, dir, "check")
	testkit.Run(t, dir, "check", "--format", "json")
	if testkit.Read(t, dir, ".stumble/config.toml") != before {
		t.Error("config.toml changed")
	}
	for _, name := range []string{".stumble/links.toml", ".stumble/baseline.lock"} {
		if testkit.Exists(dir, name) {
			t.Errorf("check created %s", name)
		}
	}
}
