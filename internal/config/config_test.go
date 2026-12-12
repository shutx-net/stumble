package config

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/shutx-net/stumble/internal/diag"
)

func TestTemplateEqualsDefaults(t *testing.T) {
	tpl, err := Parse([]byte(DefaultTemplate))
	if err != nil {
		t.Fatal(err)
	}
	minimal, err := Parse([]byte("version = 1\n"))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(tpl.Scan.Documents, minimal.Scan.Documents) || !slices.Equal(tpl.Scan.Exclude, minimal.Scan.Exclude) {
		t.Errorf("scan defaults differ: %+v vs %+v", tpl.Scan, minimal.Scan)
	}
	for _, rule := range diag.Rules {
		if tpl.Severity(rule) != minimal.Severity(rule) {
			t.Errorf("%s: template %v, default %v", rule, tpl.Severity(rule), minimal.Severity(rule))
		}
	}
	if tpl.FailOn != diag.Error || minimal.FailOn != diag.Error {
		t.Errorf("fail_on defaults: %v %v", tpl.FailOn, minimal.FailOn)
	}
	if got := tpl.Analyzers["go"]; got.Mode != ModeSyntactic || !got.Required {
		t.Errorf("analyzers.go = %+v", got)
	}
	if tpl.Severity(diag.BrokenReference) != diag.Error || tpl.Severity(diag.StaleCode) != diag.Warning || tpl.Severity(diag.UnrecordedReference) != diag.Notice {
		t.Error("unexpected default severities")
	}
}

func TestParseValues(t *testing.T) {
	cfg, err := Parse([]byte(`
version = 1
[scan]
documents = ["a.md"]
exclude = []
[analyzers.go]
mode = "precise"
[checks]
broken_reference = "warning"
unrecorded_reference = "off"
[policy]
fail_on = "notice"
`))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(cfg.Scan.Documents, []string{"a.md"}) || len(cfg.Scan.Exclude) != 0 {
		t.Errorf("scan = %+v", cfg.Scan)
	}
	if cfg.Analyzers["go"].Mode != ModePrecise || cfg.Analyzers["go"].Required {
		t.Errorf("analyzer = %+v", cfg.Analyzers["go"])
	}
	if cfg.Severity(diag.BrokenReference) != diag.Warning || cfg.Severity(diag.UnrecordedReference) != diag.Off {
		t.Error("severities not applied")
	}
	if cfg.FailOn != diag.Notice {
		t.Errorf("fail_on = %v", cfg.FailOn)
	}
	if got := cfg.AnalyzerNames(); !slices.Equal(got, []string{"go"}) {
		t.Errorf("names = %v", got)
	}
}

func TestParseErrors(t *testing.T) {
	tests := map[string]string{
		"malformed":          "version = \n",
		"missing version":    "[scan]\n",
		"version 2":          "version = 2\n",
		"version type":       "version = \"1\"\n",
		"unknown top key":    "version = 1\nfoo = 1\n",
		"unknown scan key":   "version = 1\n[scan]\nincludes = []\n",
		"unknown rule":       "version = 1\n[checks]\nnope = \"error\"\n",
		"severity value":     "version = 1\n[checks]\nbroken_reference = \"fatal\"\n",
		"severity type":      "version = 1\n[checks]\nbroken_reference = 3\n",
		"fail_on off":        "version = 1\n[policy]\nfail_on = \"off\"\n",
		"fail_on value":      "version = 1\n[policy]\nfail_on = \"x\"\n",
		"mode value":         "version = 1\n[analyzers.go]\nmode = \"deep\"\n",
		"unknown analyzer k": "version = 1\n[analyzers.go]\nflavor = \"x\"\n",
		"documents type":     "version = 1\n[scan]\ndocuments = \"a.md\"\n",
		"documents empty":    "version = 1\n[scan]\ndocuments = []\n",
		"bad glob":           "version = 1\n[scan]\nexclude = [\"a/[\"]\n",
		"rooted glob":        "version = 1\n[scan]\nexclude = [\"/vendor/**\"]\n",
	}
	for name, text := range tests {
		_, err := Parse([]byte(text))
		if err == nil {
			t.Errorf("%s: want an error", name)
			continue
		}
		if !strings.HasPrefix(err.Error(), ".stumble/config.toml: ") {
			t.Errorf("%s: error does not name the file: %v", name, err)
		}
	}
}

func TestLoad(t *testing.T) {
	dir := t.TempDir()
	if _, err := Load(dir); !errors.Is(err, ErrNotFound) || !strings.Contains(err.Error(), ".stumble/config.toml") {
		t.Errorf("missing file: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(dir, ".stumble"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".stumble", "config.toml"), []byte(DefaultTemplate), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(dir); err != nil {
		t.Error(err)
	}
}

func TestScanConfig(t *testing.T) {
	cfg, err := Parse([]byte("version = 1\n"))
	if err != nil {
		t.Fatal(err)
	}
	s := cfg.Scan
	if !s.IsDocument("docs/a/b.md") || !s.IsDocument("README.md") || s.IsDocument("sub/README.md") {
		t.Error("IsDocument")
	}
	if !s.Excluded("vendor/x.md") || !s.Excluded(".claude/worktrees/x/README.md") || !s.Excluded("a/testdata/b") || s.Excluded("docs/a.md") {
		t.Error("Excluded")
	}
	if !s.PrunesDir("node_modules") || !s.PrunesDir("a/.hidden") || s.PrunesDir("docs") {
		t.Error("PrunesDir")
	}
}
