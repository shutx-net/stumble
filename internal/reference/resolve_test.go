package reference_test

import (
	"slices"
	"testing"

	"github.com/shutx-net/stumble/internal/analyzer"
	"github.com/shutx-net/stumble/internal/reference"
)

func TestResolve(t *testing.T) {
	syms := []analyzer.Symbol{
		testSymbol("go:m/storage:ComputeHash().", analyzer.KindFunction, true, "storage/hash.go", 7, "ComputeHash", "storage.ComputeHash"),
		testSymbol("go:m/a:Put().", analyzer.KindFunction, true, "a/a.go", 3, "Put", "a.Put"),
		testSymbol("go:m/b:Put().", analyzer.KindFunction, true, "b/b.go", 4, "Put", "b.Put"),
		testSymbol("go:m/storage:Config#", analyzer.KindType, false, "storage/config.go", 9, "Config", "storage.Config"),
		testSymbol("go:m/other:Config#", analyzer.KindType, false, "other/config.go", 9, "Config", "other.Config"),
		testSymbol("go:m/storage:MaxSize.", analyzer.KindConstant, false, "storage/hash.go", 2, "MaxSize", "storage.MaxSize"),
	}
	files := []string{
		"storage/hash.go", "storage/config.go", "other/config.go", "a/a.go", "b/b.go",
		"docs/guide.md", "docs/storage/hash.go", "docs/notes.md", "notes.md", "dup/x.txt", "dup2/x.txt",
	}
	idx := newIndex(t, files, syms)
	ids := func(r reference.Resolution) []string {
		var out []string
		for _, t := range r.Targets {
			out = append(out, t.ID+"|"+t.Path)
		}
		return out
	}
	tests := []struct {
		name  string
		text  string
		doc   string
		state string
		want  []string
	}{
		{"qualified", "storage.ComputeHash", "README.md", reference.StateResolved, []string{"go:m/storage:ComputeHash().|storage/hash.go"}},
		{"call", "ComputeHash()", "README.md", reference.StateResolved, []string{"go:m/storage:ComputeHash().|storage/hash.go"}},
		{"call needs callable", "MaxSize()", "README.md", reference.StateUnresolved, nil},
		{"bare accepts non-callable", "MaxSize", "README.md", reference.StateResolved, []string{"go:m/storage:MaxSize.|storage/hash.go"}},
		{"call ambiguous", "Put()", "README.md", reference.StateAmbiguous, []string{"go:m/a:Put().|a/a.go", "go:m/b:Put().|b/b.go"}},
		{"qualified unique among duplicates", "a.Put", "README.md", reference.StateResolved, []string{"go:m/a:Put().|a/a.go"}},
		{"bare ambiguous", "Config", "README.md", reference.StateAmbiguous, []string{"go:m/other:Config#|other/config.go", "go:m/storage:Config#|storage/config.go"}},
		{"unresolved", "storage.Missing", "README.md", reference.StateUnresolved, nil},
		{"path from root", "storage/hash.go", "README.md", reference.StateResolved, []string{"|storage/hash.go"}},
		{"path from document", "storage/hash.go", "docs/guide.md", reference.StateAmbiguous, []string{"|storage/hash.go", "|docs/storage/hash.go"}},
		{"path relative to document", "../a/a.go", "docs/guide.md", reference.StateResolved, []string{"|a/a.go"}},
		{"path unresolved", "storage/gone.go", "README.md", reference.StateUnresolved, nil},
		{"filename ambiguous across directories", "config.go", "README.md", reference.StateAmbiguous, []string{"|other/config.go", "|storage/config.go"}},
		{"filename unique base", "a.go", "README.md", reference.StateResolved, []string{"|a/a.go"}},
		{"filename ambiguous", "x.txt", "README.md", reference.StateAmbiguous, []string{"|dup/x.txt", "|dup2/x.txt"}},
		{"filename prefers document directory", "notes.md", "docs/guide.md", reference.StateResolved, []string{"|docs/notes.md"}},
		{"filename unresolved", "missing.go", "README.md", reference.StateUnresolved, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := reference.Classify(tt.text, tt.doc, idx)
			if c.Form == reference.FormNone {
				t.Fatalf("Classify(%q) is not a reference", tt.text)
			}
			got := reference.Resolve(c, tt.doc, idx)
			if got.State != tt.state {
				t.Fatalf("state = %s (%v), want %s", got.State, ids(got), tt.state)
			}
			if tt.want != nil && !slices.Equal(ids(got), tt.want) {
				t.Errorf("targets = %v, want %v", ids(got), tt.want)
			}
		})
	}
	t.Run("lines", func(t *testing.T) {
		got := reference.Resolve(reference.Classify("storage.ComputeHash", "README.md", idx), "README.md", idx)
		if got.Targets[0].Line != 7 {
			t.Errorf("line = %d, want 7", got.Targets[0].Line)
		}
	})
}
