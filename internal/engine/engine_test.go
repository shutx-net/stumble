package engine_test

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// The engine must work with any analyzer through the registry alone, so it
// must not import a concrete analyzer. Concrete analyzers are wired in
// internal/analyzer/builtin and in tests.
func TestEngineImportsNoConcreteAnalyzer(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("no source files found")
	}
	for _, name := range files {
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		f, err := parser.ParseFile(token.NewFileSet(), name, src, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range f.Imports {
			p, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(p, "/analyzer/goanalyzer") || strings.Contains(p, "/analyzer/stubanalyzer") ||
				strings.Contains(p, "/analyzer/builtin") {
				t.Errorf("%s imports %q", name, p)
			}
		}
	}
}
