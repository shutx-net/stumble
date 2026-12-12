package reference_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/shutx-net/stumble/internal/analyzer"
	"github.com/shutx-net/stumble/internal/config"
	"github.com/shutx-net/stumble/internal/index"
	"github.com/shutx-net/stumble/internal/reference"
	"github.com/shutx-net/stumble/internal/repo"
)

// testSymbol returns a symbol with the lookup names of a Go-like analyzer.
func testSymbol(id, kind string, callable bool, path string, line int, names ...string) analyzer.Symbol {
	return analyzer.Symbol{
		ID: id, Name: names[0], Kind: kind, Callable: callable, LookupNames: names,
		Definitions: []analyzer.Definition{{Path: path, Range: analyzer.Range{StartLine: line, EndLine: line}}},
	}
}

// newIndex builds an index over a temporary repository with the files and
// the symbols.
func newIndex(t *testing.T, files []string, syms []analyzer.Symbol) *index.Index {
	t.Helper()
	root := t.TempDir()
	for _, f := range files {
		full := filepath.Join(root, filepath.FromSlash(f))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cfg, err := config.Parse([]byte(config.DefaultTemplate))
	if err != nil {
		t.Fatal(err)
	}
	tree, err := repo.Scan(root, cfg)
	if err != nil {
		t.Fatal(err)
	}
	return index.Build(tree, map[string]analyzer.Result{"go": {Status: analyzer.StatusComplete, Symbols: syms}})
}

var repoFiles = []string{
	"internal/store/store.go", "internal/x.go", "internal/storage/hash.go", "docs/guide.md", "docs/files/a.txt",
	"config.toml", "Makefile", "files/a/b", "node_modules/pkg/index.js", "README.md",
}

func TestClassify(t *testing.T) {
	idx := newIndex(t, repoFiles, nil)
	tests := []struct {
		text       string
		doc        string
		form, norm string
		skip       string
	}{
		// AC-05: separators that are not paths.
		{text: "application/json", form: reference.FormNone},
		{text: "owner/repo", form: reference.FormNone},
		{text: "GET /api/users", form: reference.FormNone},
		{text: "text/html", form: reference.FormNone},
		{text: "files/<hex>/<hex>", form: reference.FormNone},
		{text: "and/or", form: reference.FormNone},
		// The document's own directory ("docs") must not make these paths.
		{text: "application/json", doc: "docs/guide.md", form: reference.FormNone},
		{text: "owner/repo", doc: "docs/guide.md", form: reference.FormNone},
		// Paths.
		{text: "internal/store", form: reference.FormPath, norm: "internal/store"},
		{text: "internal/store/", form: reference.FormPath, norm: "internal/store"},
		{text: "internal/x.go:12", form: reference.FormPath, norm: "internal/x.go"},
		{text: "internal/x.go:12-20", form: reference.FormPath, norm: "internal/x.go"},
		{text: "internal/x.go#L12-L20", form: reference.FormPath, norm: "internal/x.go"},
		{text: "internal/missing.go", form: reference.FormPath, norm: "internal/missing.go"},
		{text: "files/a/b", form: reference.FormPath, norm: "files/a/b"},
		{text: "./internal/x.go", form: reference.FormPath, norm: "internal/x.go"},
		{text: "../internal/x.go", doc: "docs/guide.md", form: reference.FormPath, norm: "../internal/x.go"},
		{text: "files/a.txt", doc: "docs/guide.md", form: reference.FormPath, norm: "files/a.txt"},
		{text: "./gone/x.go", form: reference.FormPath, norm: "gone/x.go"},
		// Placeholders are not references.
		{text: "./internal/store/...", form: reference.FormNone},
		{text: "internal/store/...", form: reference.FormNone},
		{text: "internal/*.go", form: reference.FormNone},
		{text: "internal/{a,b}", form: reference.FormNone},
		// Skipped.
		{text: "https://example.com/a", form: reference.FormNone, skip: reference.SkipURL},
		{text: "mailto:a@example.org", form: reference.FormNone, skip: reference.SkipURL},
		{text: "/srv/data", form: reference.FormNone, skip: reference.SkipOutside},
		{text: "~/work/x", form: reference.FormNone, skip: reference.SkipOutside},
		{text: "../outside/x.go", form: reference.FormNone, skip: reference.SkipOutside},
		{text: "../../outside/x.go", doc: "docs/guide.md", form: reference.FormNone, skip: reference.SkipOutside},
		{text: "node_modules/pkg/index.js", form: reference.FormNone, skip: reference.SkipExcl},
		{text: "node_modules/other/x.js", form: reference.FormNone, skip: reference.SkipExcl},
		{text: "/", form: reference.FormNone},
		// File names.
		{text: "hash.go", form: reference.FormFilename, norm: "hash.go"},
		{text: "config.toml", form: reference.FormFilename, norm: "config.toml"},
		{text: "hash.go:12", form: reference.FormFilename, norm: "hash.go"},
		{text: "Makefile", form: reference.FormFilename, norm: "Makefile"},
		{text: "nothing.zzz", form: reference.FormNone},
		// Qualified names.
		{text: "storage.ComputeHash", form: reference.FormQualified, norm: "storage.ComputeHash"},
		{text: "Store.Put", form: reference.FormQualified, norm: "Store.Put"},
		{text: "x.y.Z", form: reference.FormQualified, norm: "x.y.Z"},
		{text: "seo.noindex", form: reference.FormNone},
		{text: "e.g.", form: reference.FormNone},
		{text: "v1.2", form: reference.FormNone},
		// Call forms.
		{text: "ComputeHash()", form: reference.FormCall, norm: "ComputeHash"},
		{text: "ComputeHash(data)", form: reference.FormCall, norm: "ComputeHash"},
		{text: "ComputeHash(a, f(b))", form: reference.FormCall, norm: "ComputeHash"},
		{text: "(*Store).Put", form: reference.FormCall, norm: "Store.Put"},
		{text: "(*Store).Put(k, v)", form: reference.FormCall, norm: "Store.Put"},
		{text: "(Store).Put", form: reference.FormCall, norm: "Store.Put"},
		{text: "store.create()", form: reference.FormCall, norm: "store.create"},
		{text: "storage.ComputeHash(x)", form: reference.FormCall, norm: "storage.ComputeHash"},
		{text: "ComputeHash(a", form: reference.FormNone},
		{text: "ComputeHash(a)b", form: reference.FormNone},
		{text: "Printf(format, args...)", form: reference.FormNone},
		{text: "F()", form: reference.FormNone},
		{text: "()", form: reference.FormNone},
		// Bare identifiers.
		{text: "ComputeHash", form: reference.FormBare, norm: "ComputeHash"},
		{text: "Commit", form: reference.FormBare, norm: "Commit"},
		{text: "SITE", form: reference.FormBare, norm: "SITE"},
		{text: "MaxSize2", form: reference.FormBare, norm: "MaxSize2"},
		{text: "max_size", form: reference.FormBare, norm: "max_size"},
		{text: "legacy", form: reference.FormNone},
		{text: "x", form: reference.FormNone},
		{text: "X", form: reference.FormNone},
		{text: "_", form: reference.FormNone},
		{text: "  ComputeHash  ", form: reference.FormBare, norm: "ComputeHash"},
		// Anything else.
		{text: "", form: reference.FormNone},
		{text: "ストアの設計", form: reference.FormNone},
		{text: "internal/ストア", form: reference.FormPath, norm: "internal/ストア"},
		{text: "a b", form: reference.FormNone},
		{text: "-v", form: reference.FormNone},
		{text: "$HOME/x", form: reference.FormNone},
	}
	for _, tt := range tests {
		doc := tt.doc
		if doc == "" {
			doc = "README.md"
		}
		t.Run(tt.text, func(t *testing.T) {
			got := reference.Classify(tt.text, doc, idx)
			if got.Form != tt.form || got.Skip != tt.skip || (tt.norm != "" && got.Normalized != tt.norm) {
				t.Errorf("Classify(%q) = {form %s, norm %q, skip %q}, want {form %s, norm %q, skip %q}",
					tt.text, got.Form, got.Normalized, got.Skip, tt.form, tt.norm, tt.skip)
			}
		})
	}
}
