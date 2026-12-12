package acceptance

import (
	"encoding/json"
	"maps"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/shutx-net/stumble/internal/analyzer"
	"github.com/shutx-net/stumble/internal/analyzer/analyzertest"
	"github.com/shutx-net/stumble/internal/analyzer/builtin"
	"github.com/shutx-net/stumble/internal/analyzer/goanalyzer"
	"github.com/shutx-net/stumble/internal/analyzer/stubanalyzer"
	"github.com/shutx-net/stumble/internal/config"
	"github.com/shutx-net/stumble/internal/diag"
	"github.com/shutx-net/stumble/internal/engine"
	"github.com/shutx-net/stumble/internal/testkit"
)

// configWith appends tables to the default configuration.
func configWith(extra string) string {
	return config.DefaultTemplate + "\n" + extra
}

// withStub returns the built-in analyzers plus the test analyzer.
func withStub() []analyzer.Analyzer {
	return append(builtin.Analyzers(), stubanalyzer.New())
}

// execute runs the engine on dir with the given analyzers.
func execute(t *testing.T, dir string, analyzers []analyzer.Analyzer) *engine.Output {
	t.Helper()
	cfg, err := config.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	reg, err := analyzer.New(analyzers...)
	if err != nil {
		t.Fatal(err)
	}
	out, err := engine.Execute(dir, cfg, engine.WithRegistry(reg))
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func statusOf(rep testkit.Report, name string) (diag.AnalyzerStatus, bool) {
	for _, a := range rep.Analyzers {
		if a.Name == name {
			return a, true
		}
	}
	return diag.AnalyzerStatus{}, false
}

func TestAC21_AnalysisIncomplete(t *testing.T) {
	t.Run("unknown analyzer", func(t *testing.T) {
		dir := testkit.NewRepo(t, map[string]string{
			config.Path:     configWith("[analyzers.ada]\nmode = \"syntactic\"\n"),
			"docs/guide.md": "# Guide\n\n[setup](setup.md)\n",
			"docs/setup.md": "# Setup\n",
		})
		rep, code := testkit.CheckJSON(t, dir)
		var incomplete []diag.Diagnostic
		for _, d := range rep.Diagnostics {
			if d.Rule == diag.AnalysisIncomplete {
				incomplete = append(incomplete, d)
			}
			if d.Rule == diag.BrokenReference {
				t.Errorf("unexpected BROKEN_REFERENCE: %+v", d)
			}
		}
		if len(incomplete) != 1 || incomplete[0].Analyzer != "ada" ||
			incomplete[0].Message != `Analyzer "ada" is not available in this build.` {
			t.Fatalf("diagnostics = %+v", rep.Diagnostics)
		}
		if st, ok := statusOf(rep, "ada"); !ok || st.Status != analyzer.StatusUnavailable {
			t.Errorf("ada status = %+v", st)
		}
		if rep.Summary.Warnings != 1 {
			t.Errorf("summary = %+v, want the incomplete analysis counted", rep.Summary)
		}
		if code != 0 {
			t.Errorf("exit code = %d, want 0 (a warning does not fail the default policy)", code)
		}
		// The policy decides whether an incomplete analysis fails the run.
		strict := strings.Replace(configWith("[analyzers.ada]\n"), `fail_on = "error"`, `fail_on = "warning"`, 1)
		testkit.Write(t, dir, config.Path, strict)
		if _, code := testkit.CheckJSON(t, dir); code != 1 {
			t.Errorf("fail_on = warning: exit code = %d, want 1", code)
		}
		// The text output says so, too.
		res := testkit.Run(t, dir, "check")
		if !strings.Contains(res.Stdout, "WARN    ANALYSIS_INCOMPLETE  analyzer ada\n") {
			t.Errorf("text output:\n%s", res.Stdout)
		}
	})

	t.Run("failing analyzer", func(t *testing.T) {
		dir := testkit.NewRepo(t, map[string]string{
			config.Path:     configWith("[analyzers.stub]\n"),
			"docs/guide.md": "# Guide\n\n[setup](setup.md)\n",
			"docs/setup.md": "# Setup\n",
			"x/a.stub":      "func A sig=1 body=1\n",
			"x/b.stub":      "!fail\n",
		})
		rep, code := testkit.CheckJSONWith(t, dir, withStub())
		if code != 0 {
			t.Errorf("exit code = %d", code)
		}
		if got := rep.Rules(); !slices.Equal(got, []string{diag.AnalysisIncomplete}) {
			t.Fatalf("rules = %v, want only ANALYSIS_INCOMPLETE", got)
		}
		if st, _ := statusOf(rep, "stub"); st.Status != analyzer.StatusFailed {
			t.Errorf("stub status = %+v", st)
		}
		if st, _ := statusOf(rep, "go"); st.Status != analyzer.StatusComplete {
			t.Errorf("go status = %+v: a failing analyzer must not affect the others", st)
		}
		res := testkit.RunWith(t, dir, withStub(), "check")
		if !strings.Contains(res.Stdout, "x/b.stub: the stub analyzer was told to fail") {
			t.Errorf("the affected path is missing:\n%s", res.Stdout)
		}
	})

	t.Run("not a clean success", func(t *testing.T) {
		clean := testkit.NewRepo(t, map[string]string{"docs/a.md": "# A\n"})
		rep, _ := testkit.CheckJSON(t, clean)
		if len(rep.Diagnostics) != 0 {
			t.Fatalf("a repository without Go files is clean: %+v", rep.Diagnostics)
		}
		dir := testkit.NewRepo(t, map[string]string{
			config.Path: configWith("[analyzers.ada]\n"),
			"docs/a.md": "# A\n",
		})
		rep, _ = testkit.CheckJSON(t, dir)
		if len(rep.Diagnostics) == 0 {
			t.Error("an unknown analyzer must not look like a clean run")
		}
	})
}

// AC-23: a function defined once per build constraint is one symbol with two
// definitions, and the result does not depend on the OS running the check.
func TestAC23_BuildConstraintVariants(t *testing.T) {
	dir := testkit.NewRepo(t, map[string]string{
		"go.mod":                 "module example.org/app\n",
		"internal/hash_linux.go": "//go:build linux\n\npackage internal\n\nfunc ComputeHash() {}\n",
		"internal/hash_win.go":   "//go:build windows\n\npackage internal\n\nfunc ComputeHash() {\n}\n",
	})
	out := execute(t, dir, builtin.Analyzers())
	if len(out.Analysis.Symbols) != 1 {
		t.Fatalf("symbols = %+v, want one", out.Analysis.Symbols)
	}
	sym := out.Analysis.Symbols[0]
	// Both variants feed the fingerprints (work item 4 checks their values).
	if len(sym.Fingerprints) != 2 {
		t.Errorf("fingerprints = %v, want signature and body", sym.Fingerprints)
	}
	sym.Fingerprints = nil
	got, err := json.Marshal(sym)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"id":"go:example.org/app/internal:ComputeHash().","name":"ComputeHash","kind":"function",` +
		`"namespace":"example.org/app/internal","package_name":"internal","exported":true,"callable":true,` +
		`"lookup_names":["ComputeHash","internal.ComputeHash"],` +
		`"definitions":[{"path":"internal/hash_linux.go","range":{"start_line":5,"end_line":5}},` +
		`{"path":"internal/hash_win.go","range":{"start_line":5,"end_line":6}}]}`
	if string(got) != want {
		t.Errorf("symbol JSON:\n got %s\nwant %s", got, want)
	}
	rep, code := testkit.CheckJSON(t, dir)
	if code != 0 || len(rep.Diagnostics) != 0 {
		t.Errorf("exit %d, diagnostics %+v", code, rep.Diagnostics)
	}
}

// AC-25: analysis works without a go command and the Go analyzer cannot start
// processes (the import check is TestNoForbiddenImports in goanalyzer).
func TestAC25_NoGoCommand(t *testing.T) {
	dir := testkit.NewRepo(t, map[string]string{
		"go.mod":     "module example.org/app\n",
		"app/app.go": "package app\n\nfunc Run() {}\n",
	})
	t.Setenv("PATH", t.TempDir())
	if _, err := exec.LookPath("go"); err == nil {
		t.Fatal("a go command is still on PATH")
	}
	rep, code := testkit.CheckJSON(t, dir)
	if code != 0 {
		t.Fatalf("exit code = %d, diagnostics %+v", code, rep.Diagnostics)
	}
	if st, _ := statusOf(rep, "go"); st.Status != analyzer.StatusComplete || st.Mode != analyzer.ModeSyntactic {
		t.Errorf("go status = %+v", st)
	}
	out := execute(t, dir, builtin.Analyzers())
	if len(out.Analysis.Symbols) != 1 || out.Analysis.Symbols[0].ID != "go:example.org/app/app:Run()." {
		t.Errorf("symbols = %+v", out.Analysis.Symbols)
	}
}

// AC-26: a test analyzer takes part in the same run through the registry
// alone. This test compiles against internal/engine without any change to it;
// TestEngineImportsNoConcreteAnalyzer keeps the engine free of analyzers.
func TestAC26_AddTestAnalyzer(t *testing.T) {
	dir := testkit.NewRepo(t, map[string]string{
		"go.mod":     "module example.org/app\n",
		"app/app.go": "package app\n\nfunc Run() {}\n",
		"toy/x.stub": "func Toy sig=1 body=1\ntype Shape sig=2 body=2\n",
	})
	rep, code := testkit.CheckJSONWith(t, dir, withStub())
	if code != 0 || len(rep.Diagnostics) != 0 {
		t.Fatalf("exit %d, diagnostics %+v", code, rep.Diagnostics)
	}
	var names []string
	for _, a := range rep.Analyzers {
		if a.Status != analyzer.StatusComplete {
			t.Errorf("analyzer %+v is not complete", a)
		}
		names = append(names, a.Name)
	}
	if !slices.Equal(names, []string{"go", "stub"}) {
		t.Errorf("analyzers = %v", names)
	}
	out := execute(t, dir, withStub())
	var ids []string
	for _, s := range out.Analysis.Symbols {
		ids = append(ids, s.ID)
	}
	want := []string{"go:example.org/app/app:Run().", "stub:toy:Shape#", "stub:toy:Toy()."}
	if !slices.Equal(ids, want) {
		t.Errorf("symbols = %q, want %q", ids, want)
	}
	// Without the test analyzer its files are simply not analyzed.
	rep, _ = testkit.CheckJSON(t, dir)
	if len(rep.Analyzers) != 1 || rep.Analyzers[0].Name != "go" {
		t.Errorf("built-in analyzers = %+v", rep.Analyzers)
	}

	// The stub symbols go through the same diagnostics as the Go ones, with no
	// engine change: a document reference (record) and a links.toml target
	// (accept).
	const goID, stubID = "go:example.org/app/app:Run().", "stub:toy:Toy()."
	testkit.Write(t, dir, "docs/guide.md",
		"# Guide\n\n## Go\n\nThe `app.Run` function.\n\n## Stub\n\nThe `toy.Toy` function.\n")
	testkit.Write(t, dir, linksPath,
		tomlLink("go-link", "docs/guide.md#guide/go", goID)+tomlLink("stub-link", "docs/guide.md#guide/stub", stubID))
	byText := func(rep testkit.Report, rule string) map[string]string {
		m := map[string]string{}
		for _, d := range ofRule(rep, rule) {
			switch {
			case d.Reference != nil && d.Target != nil:
				m[d.Reference.Text] = d.Target.ID
			case d.Link != "":
				m[d.Link] = d.Target.ID
			}
		}
		return m
	}
	rep, _ = testkit.CheckJSONWith(t, dir, withStub())
	if got, want := byText(rep, diag.UnrecordedReference), map[string]string{"app.Run": goID, "toy.Toy": stubID}; !maps.Equal(got, want) {
		t.Errorf("UNRECORDED_REFERENCE = %v, want %v", got, want)
	}
	if got, want := byText(rep, diag.UnreviewedLink), map[string]string{"go-link": goID, "stub-link": stubID}; !maps.Equal(got, want) {
		t.Errorf("UNREVIEWED_LINK = %v, want %v", got, want)
	}
	if res := testkit.RunWith(t, dir, withStub(), "record"); res.Code != 0 || !strings.Contains(res.Stdout, "Recorded 2 new references") {
		t.Fatalf("record: exit %d\n%s%s", res.Code, res.Stdout, res.Stderr)
	}
	if res := testkit.RunWith(t, dir, withStub(), "accept", "go-link", "stub-link"); res.Code != 0 {
		t.Fatalf("accept: exit %d\n%s%s", res.Code, res.Stdout, res.Stderr)
	}
	rep, code = testkit.CheckJSONWith(t, dir, withStub())
	if code != 0 || len(rep.Diagnostics) != 0 {
		t.Fatalf("after record and accept: exit %d, %+v", code, rep.Diagnostics)
	}

	// A change of the code is STALE_CODE for both languages; a removed stub
	// symbol is a BROKEN_REFERENCE for its record and its link.
	testkit.Write(t, dir, "app/app.go", "package app\n\nfunc Run(x int) {}\n")
	testkit.Write(t, dir, "toy/x.stub", "func Toy sig=9 body=9\ntype Shape sig=2 body=2\n")
	rep, _ = testkit.CheckJSONWith(t, dir, withStub())
	if got, want := byText(rep, diag.StaleCode), map[string]string{"go-link": goID, "stub-link": stubID}; !maps.Equal(got, want) {
		t.Errorf("STALE_CODE = %v, want %v", got, want)
	}
	testkit.Write(t, dir, "toy/x.stub", "type Shape sig=2 body=2\n")
	rep, _ = testkit.CheckJSONWith(t, dir, withStub())
	broken := rep.Find(diag.BrokenReference, "docs/guide.md", 0)
	if len(broken) != 2 {
		t.Errorf("want BROKEN_REFERENCE for the stub record and the stub link, got %+v", rep.Diagnostics)
	}
}

func TestWorkItem3_AnalyzersList(t *testing.T) {
	dir := testkit.NewRepo(t, nil)
	res := testkit.Run(t, dir, "analyzers", "list")
	want := "go  0.1.0  mode=syntactic  required=true\n" +
		"  languages=go  extensions=.go  fingerprint_schema=1\n" +
		"  symbol_index=true signature_fingerprint=true body_fingerprint=true dependency_graph=false type_resolution=false\n"
	if res.Code != 0 || res.Stdout != want {
		t.Errorf("exit %d, output:\n%s\nwant:\n%s", res.Code, res.Stdout, want)
	}

	testkit.Write(t, dir, config.Path, configWith("[analyzers.stub]\nrequired = true\n\n[analyzers.ada]\n"))
	res = testkit.RunWith(t, dir, withStub(), "analyzers", "list")
	for _, line := range []string{
		"go  0.1.0  mode=syntactic  required=true\n",
		"stub  0.0.1  mode=syntactic  required=true\n",
		"  languages=stub  extensions=.stub  fingerprint_schema=1\n",
		"  symbol_index=true signature_fingerprint=true body_fingerprint=true dependency_graph=false type_resolution=false\n",
		"ada  (not available)\n",
	} {
		if !strings.Contains(res.Stdout, line) {
			t.Errorf("output lacks %q:\n%s", line, res.Stdout)
		}
	}
	if strings.Index(res.Stdout, "go  0.1.0") > strings.Index(res.Stdout, "stub  0.0.1") {
		t.Errorf("analyzers are not sorted by name:\n%s", res.Stdout)
	}

	precise := strings.Replace(config.DefaultTemplate, `mode = "syntactic"`, `mode = "precise"`, 1)
	testkit.Write(t, dir, config.Path, precise)
	res = testkit.Run(t, dir, "analyzers", "list")
	if !strings.Contains(res.Stdout, "go  0.1.0  mode=syntactic  required=true  (precise requested; using syntactic)\n") {
		t.Errorf("precise: %s", res.Stdout)
	}

	for _, args := range [][]string{{"analyzers"}, {"analyzers", "show"}, {"analyzers", "list", "x"}} {
		if res := testkit.Run(t, dir, args...); res.Code != 2 {
			t.Errorf("%v: exit %d, want 2", args, res.Code)
		}
	}
	testkit.Write(t, dir, config.Path, "version = 2\n")
	if res := testkit.Run(t, dir, "analyzers", "list"); res.Code != 2 || !strings.Contains(res.Stderr, ".stumble/config.toml") {
		t.Errorf("config error: exit %d, stderr %q", res.Code, res.Stderr)
	}
}

func TestWorkItem3_RequiredAnalyzerFailure(t *testing.T) {
	files := map[string]string{
		"docs/a.md": "# A\n",
		"x/a.stub":  "!fail\n",
	}
	run := func(extra string) (int, string) {
		files[config.Path] = configWith(extra)
		dir := testkit.NewRepo(t, files)
		res := testkit.RunWith(t, dir, withStub(), "check")
		return res.Code, res.Stderr
	}
	code, stderr := run("[analyzers.stub]\nrequired = true\n")
	if code != 2 || !strings.Contains(stderr, `required analyzer "stub" failed: the stub analyzer was told to fail`) {
		t.Errorf("required + failed: exit %d, stderr %q", code, stderr)
	}
	// Whatever the severity says.
	off := strings.Replace(configWith("[analyzers.stub]\nrequired = true\n"), `analysis_incomplete = "warning"`, `analysis_incomplete = "off"`, 1)
	files[config.Path] = off
	dir := testkit.NewRepo(t, files)
	if res := testkit.RunWith(t, dir, withStub(), "check"); res.Code != 2 {
		t.Errorf("required + failed + severity off: exit %d, want 2", res.Code)
	}
	if code, _ := run("[analyzers.stub]\nrequired = false\n"); code != 0 {
		t.Errorf("not required + failed: exit %d, want 0", code)
	}
	// Only a failure counts: partial results stay a diagnostic.
	files["x/a.stub"] = "!partial\n"
	if code, _ := run("[analyzers.stub]\nrequired = true\n"); code != 0 {
		t.Errorf("required + partial: exit %d, want 0", code)
	}
}

func TestWorkItem3_PreciseModeFallsBack(t *testing.T) {
	dir := testkit.NewRepo(t, map[string]string{
		config.Path:  strings.Replace(config.DefaultTemplate, `mode = "syntactic"`, `mode = "precise"`, 1),
		"go.mod":     "module example.org/app\n",
		"app/app.go": "package app\n\nfunc Run() {}\n",
	})
	rep, code := testkit.CheckJSON(t, dir)
	if code != 0 {
		t.Errorf("exit code = %d", code)
	}
	if len(rep.Diagnostics) != 1 || rep.Diagnostics[0].Rule != diag.AnalysisIncomplete ||
		!strings.Contains(rep.Diagnostics[0].Message, "precise mode is not enabled; analyzed in syntactic mode") {
		t.Fatalf("diagnostics = %+v", rep.Diagnostics)
	}
	if st, _ := statusOf(rep, "go"); st.Mode != analyzer.ModeSyntactic || st.Status != analyzer.StatusComplete {
		t.Errorf("go status = %+v", st)
	}
	if out := execute(t, dir, builtin.Analyzers()); len(out.Analysis.Symbols) != 1 {
		t.Errorf("the syntactic analysis found %d symbols, want 1", len(out.Analysis.Symbols))
	}
}

func TestWorkItem3_GoFilesOutsideAnyModule(t *testing.T) {
	dir := testkit.NewRepo(t, map[string]string{
		"tools/gen.go": "package main\n\nfunc main() {}\n",
		"docs/a.md":    "# A\n",
	})
	res := testkit.Run(t, dir, "check")
	if res.Code != 0 {
		t.Errorf("exit code = %d", res.Code)
	}
	for _, want := range []string{
		"WARN    ANALYSIS_INCOMPLETE  analyzer go\n",
		`Analyzer "go" returned partial results; some code is missing from the index.`,
		"tools: 1 Go file(s) are outside any Go module",
	} {
		if !strings.Contains(res.Stdout, want) {
			t.Errorf("output lacks %q:\n%s", want, res.Stdout)
		}
	}
	rep, _ := testkit.CheckJSON(t, dir)
	if st, _ := statusOf(rep, "go"); st.Status != analyzer.StatusPartial {
		t.Errorf("go status = %+v", st)
	}
	// A go.mod above the files makes the analysis complete.
	testkit.Write(t, dir, "go.mod", "module example.org/tools\n")
	rep, _ = testkit.CheckJSON(t, dir)
	if len(rep.Diagnostics) != 0 {
		t.Errorf("diagnostics = %+v", rep.Diagnostics)
	}
}

func TestWorkItem3_ManyAffectedPathsAreCapped(t *testing.T) {
	files := map[string]string{"docs/a.md": "# A\n"}
	for _, d := range []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j", "k", "l"} {
		files[d+"/x.go"] = "package " + d + "\n"
	}
	dir := testkit.NewRepo(t, files)
	res := testkit.Run(t, dir, "check")
	if got := strings.Count(res.Stdout, "Go file(s) are outside any Go module"); got != 10 {
		t.Errorf("%d paths listed, want 10:\n%s", got, res.Stdout)
	}
	if !strings.Contains(res.Stdout, "... and 2 more.") {
		t.Errorf("the overflow line is missing:\n%s", res.Stdout)
	}
	if strings.Count(res.Stdout, "ANALYSIS_INCOMPLETE") != 1 {
		t.Errorf("want one diagnostic for the analyzer:\n%s", res.Stdout)
	}
}

// Both analyzers pass the same conformance suite (the packages run it on
// their own fixtures too).
func TestWorkItem3_BothAnalyzersConform(t *testing.T) {
	goFS := fstest.MapFS{
		"go.mod":   {Data: []byte("module example.org/app\n")},
		"a/a.go":   {Data: []byte("package a\n\ntype T struct{ F int }\n\nfunc (T) M() {}\n\nfunc F() {}\n")},
		"a/a_b.go": {Data: []byte("package a\n\nfunc F() {}\n")},
	}
	analyzertest.Run(t, goanalyzer.New(), goFS, []string{"a/a.go", "a/a_b.go"})
	stubFS := fstest.MapFS{
		"x/a.stub": {Data: []byte("func A sig=1 body=1\ntype B sig=2 body=2\n")},
		"y/a.stub": {Data: []byte("value C sig=3 body=3\n")},
	}
	analyzertest.Run(t, stubanalyzer.New(), stubFS, []string{"x/a.stub", "y/a.stub"})
}
