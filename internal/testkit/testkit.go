// Package testkit is the harness shared by tests that run stumble against
// small repositories written to a temporary directory.
package testkit

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/shutx-net/stumble/internal/analyzer"
	"github.com/shutx-net/stumble/internal/cli"
	"github.com/shutx-net/stumble/internal/config"
	"github.com/shutx-net/stumble/internal/diag"
)

// NewRepo creates a temporary repository containing files (keys are
// "/"-separated relative paths) and returns its directory. Unless files holds
// .stumble/config.toml, the default template is written.
func NewRepo(t testing.TB, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	if _, ok := files[config.Path]; !ok {
		Write(t, dir, config.Path, config.DefaultTemplate)
	}
	for name, content := range files {
		Write(t, dir, name, content)
	}
	return dir
}

// Write writes a file, creating its directories.
func Write(t testing.TB, dir, rel, content string) {
	t.Helper()
	full := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// Read returns the content of a file.
func Read(t testing.TB, dir, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// Exists reports whether a path exists.
func Exists(dir, rel string) bool {
	_, err := os.Stat(filepath.Join(dir, filepath.FromSlash(rel)))
	return err == nil
}

// Remove deletes a file or directory tree.
func Remove(t testing.TB, dir, rel string) {
	t.Helper()
	if err := os.RemoveAll(filepath.Join(dir, filepath.FromSlash(rel))); err != nil {
		t.Fatal(err)
	}
}

// Result is the outcome of one in-process command.
type Result struct {
	Code           int
	Stdout, Stderr string
}

// Run runs `stumble args...` in dir without starting a process, with the
// built-in analyzers.
func Run(t testing.TB, dir string, args ...string) Result {
	t.Helper()
	return RunWith(t, dir, nil, args...)
}

// RunWith is Run with the given analyzers instead of the built-in ones (nil
// keeps the built-in ones). It is how tests plug in a test analyzer.
func RunWith(t testing.TB, dir string, analyzers []analyzer.Analyzer, args ...string) Result {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := cli.Run(cli.Env{Dir: dir, Stdout: &stdout, Stderr: &stderr, Analyzers: analyzers}, args)
	return Result{Code: code, Stdout: stdout.String(), Stderr: stderr.String()}
}

// Report is the decoded `check --format json` output (schema_version 1).
type Report struct {
	SchemaVersion int `json:"schema_version"`
	Tool          struct {
		Name    string `json:"name"`
		Version string `json:"version"`
	} `json:"tool"`
	Summary struct {
		Errors     int `json:"errors"`
		Warnings   int `json:"warnings"`
		Notices    int `json:"notices"`
		Suppressed int `json:"suppressed"`
		Skipped    struct {
			OutsideRepository int `json:"outside_repository"`
			URL               int `json:"url"`
			Excluded          int `json:"excluded"`
		} `json:"skipped"`
		UnreportedBareIdentifiers struct {
			Ambiguous  int `json:"ambiguous"`
			Unresolved int `json:"unresolved"`
		} `json:"unreported_bare_identifiers"`
	} `json:"summary"`
	Analyzers   []diag.AnalyzerStatus `json:"analyzers"`
	Diagnostics []diag.Diagnostic     `json:"diagnostics"`
}

// CheckJSON runs `check --format json` and decodes the output.
func CheckJSON(t testing.TB, dir string) (Report, int) {
	t.Helper()
	return CheckJSONWith(t, dir, nil)
}

// CheckJSONWith is CheckJSON with the given analyzers (see RunWith).
func CheckJSONWith(t testing.TB, dir string, analyzers []analyzer.Analyzer) (Report, int) {
	t.Helper()
	res := RunWith(t, dir, analyzers, "check", "--format", "json")
	var rep Report
	if res.Stdout != "" {
		if err := json.Unmarshal([]byte(res.Stdout), &rep); err != nil {
			t.Fatalf("decode JSON output: %v\n%s", err, res.Stdout)
		}
	}
	return rep, res.Code
}

// Find returns the diagnostics of rule in document path. A line of 0 matches
// every line.
func (r Report) Find(rule, path string, line int) []diag.Diagnostic {
	var out []diag.Diagnostic
	for _, d := range r.Diagnostics {
		if d.Rule != rule || d.Document == nil || d.Document.Path != path {
			continue
		}
		if line != 0 && d.Document.Line != line {
			continue
		}
		out = append(out, d)
	}
	return out
}

// Rules returns the rule IDs of all diagnostics, in report order.
func (r Report) Rules() []string {
	var out []string
	for _, d := range r.Diagnostics {
		out = append(out, d.Rule)
	}
	return slices.Clone(out)
}
