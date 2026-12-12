package analyzer_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/shutx-net/stumble/internal/analyzer"
)

// fake is an analyzer whose behaviour a test controls.
type fake struct {
	info analyzer.Info
	fn   func(analyzer.Request) (analyzer.Result, error)
}

func (f *fake) Info() analyzer.Info { return f.info }
func (f *fake) Analyze(_ context.Context, req analyzer.Request) (analyzer.Result, error) {
	return f.fn(req)
}

func fakeInfo(name, ext string) analyzer.Info {
	return analyzer.Info{
		Name: name, Version: "1", Languages: []string{name}, Extensions: []string{ext},
		Modes:                    []string{analyzer.ModeSyntactic},
		Capabilities:             analyzer.Capabilities{SymbolIndex: true},
		FingerprintSchemaVersion: 1, ProtocolVersion: analyzer.ProtocolVersion,
	}
}

func okSymbol(id, path string) analyzer.Symbol {
	return analyzer.Symbol{
		ID: id, Name: "n", Kind: analyzer.KindFunction, LookupNames: []string{"n"},
		Definitions: []analyzer.Definition{{Path: path, Range: analyzer.Range{StartLine: 1, EndLine: 1}}},
	}
}

func TestValidate(t *testing.T) {
	info := fakeInfo("x", ".x")
	req := analyzer.Request{Files: []string{"a.x"}}
	good := analyzer.Result{Status: analyzer.StatusComplete, Mode: analyzer.ModeSyntactic, Symbols: []analyzer.Symbol{okSymbol("x:p:F().", "a.x")}}
	if p := analyzer.Validate(info, req, good); len(p) != 0 {
		t.Fatalf("valid result rejected: %v", p)
	}
	mutate := func(f func(*analyzer.Result)) analyzer.Result {
		r := good
		r.Symbols = append([]analyzer.Symbol(nil), good.Symbols...)
		f(&r)
		return r
	}
	tests := []struct {
		name string
		res  analyzer.Result
		want string
	}{
		{"status", mutate(func(r *analyzer.Result) { r.Status = "ok" }), "invalid status"},
		{"mode", mutate(func(r *analyzer.Result) { r.Mode = analyzer.ModePrecise }), "mode"},
		{"empty id", mutate(func(r *analyzer.Result) { r.Symbols[0].ID = "" }), "empty ID"},
		{"language", mutate(func(r *analyzer.Result) { r.Symbols[0].ID = "y:p:F()." }), "declared language"},
		{"duplicate", mutate(func(r *analyzer.Result) { r.Symbols = append(r.Symbols, r.Symbols[0]) }), "duplicate"},
		{"kind", mutate(func(r *analyzer.Result) { r.Symbols[0].Kind = "thing" }), "unknown kind"},
		{"path", mutate(func(r *analyzer.Result) { r.Symbols[0].Definitions[0].Path = "other.x" }), "not requested"},
		{"range", mutate(func(r *analyzer.Result) { r.Symbols[0].Definitions[0].Range.StartLine = 0 }), "invalid range"},
		{"no definition", mutate(func(r *analyzer.Result) { r.Symbols[0].Definitions = nil }), "no definition"},
		{"fingerprint", mutate(func(r *analyzer.Result) {
			r.Symbols[0].Fingerprints = map[string]string{"body": "sha256:" + strings.Repeat("0", 64)}
		}), "does not declare"},
	}
	for _, tt := range tests {
		problems := analyzer.Validate(info, req, tt.res)
		if len(problems) == 0 || !strings.Contains(strings.Join(problems, "\n"), tt.want) {
			t.Errorf("%s: problems = %v, want one containing %q", tt.name, problems, tt.want)
		}
	}
}

func TestRegistryRejectsConflicts(t *testing.T) {
	noop := func(analyzer.Request) (analyzer.Result, error) { return analyzer.Result{}, nil }
	if _, err := analyzer.New(&fake{fakeInfo("a", ".a"), noop}, &fake{fakeInfo("b", ".a"), noop}); err == nil {
		t.Error("two analyzers on one extension were accepted")
	}
	if _, err := analyzer.New(&fake{fakeInfo("a", ".a"), noop}, &fake{fakeInfo("a", ".b"), noop}); err == nil {
		t.Error("two analyzers with one name were accepted")
	}
	bad := fakeInfo("c", "c")
	if _, err := analyzer.New(&fake{bad, noop}); err == nil {
		t.Error("an extension without a dot was accepted")
	}
}

func TestRegistryRun(t *testing.T) {
	fsys := fstest.MapFS{}
	var seen analyzer.Request
	good := &fake{fakeInfo("good", ".g"), func(req analyzer.Request) (analyzer.Result, error) {
		seen = req
		return analyzer.Result{Status: analyzer.StatusComplete, Mode: req.Mode}, nil
	}}
	erring := &fake{fakeInfo("erring", ".e"), func(analyzer.Request) (analyzer.Result, error) {
		return analyzer.Result{}, errors.New("boom")
	}}
	panicking := &fake{fakeInfo("panicking", ".p"), func(analyzer.Request) (analyzer.Result, error) { panic("oops") }}
	invalid := &fake{fakeInfo("invalid", ".i"), func(req analyzer.Request) (analyzer.Result, error) {
		return analyzer.Result{Status: analyzer.StatusComplete, Mode: req.Mode, Symbols: []analyzer.Symbol{okSymbol("other:x", "z.i")}}, nil
	}}
	reg, err := analyzer.New(panicking, invalid, good, erring)
	if err != nil {
		t.Fatal(err)
	}
	out := reg.Run(context.Background(), fsys, []string{"z.i", "b.g", "a.g", "c.e", "d.txt"}, map[string]analyzer.Setting{
		"good":    {Mode: analyzer.ModePrecise, Required: true},
		"missing": {Mode: analyzer.ModeSyntactic},
	})
	if len(out.Runs) != 4 {
		t.Fatalf("runs = %d", len(out.Runs))
	}
	byName := map[string]analyzer.Run{}
	for i, r := range out.Runs {
		byName[r.Info.Name] = r
		if i > 0 && out.Runs[i-1].Info.Name >= r.Info.Name {
			t.Errorf("runs are not sorted by name")
		}
	}
	if r := byName["good"]; r.Status != analyzer.StatusComplete || r.Mode != analyzer.ModeSyntactic || !r.PreciseFallback || !r.Required || r.FileCount != 2 {
		t.Errorf("good = %+v", r)
	}
	if got := strings.Join(seen.Files, ","); got != "a.g,b.g" {
		t.Errorf("the analyzer got files %q, want a.g,b.g", got)
	}
	for _, name := range []string{"erring", "panicking", "invalid"} {
		if r := byName[name]; r.Status != analyzer.StatusFailed || len(r.Result.Diagnostics) == 0 {
			t.Errorf("%s = %+v, want failed with a diagnostic", name, r)
		}
	}
	if len(out.Unavailable) != 1 || out.Unavailable[0].Name != "missing" {
		t.Errorf("unavailable = %+v", out.Unavailable)
	}
}
