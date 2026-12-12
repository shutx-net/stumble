package repo

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/shutx-net/stumble/internal/config"
)

func write(t *testing.T, root, rel string) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestScan(t *testing.T) {
	root := t.TempDir()
	for _, f := range []string{
		"README.md", "docs/a.md", "docs/sub/b.md", "docs/sub/c.txt", "src/main.go", "other/README.md",
		".git/config", ".stumble/config.toml", "sub/.git", "vendor/x/y.go", "docs/testdata/t.md", ".claude/w/README.md",
	} {
		write(t, root, f)
	}
	cfg, err := config.Parse([]byte("version = 1\n"))
	if err != nil {
		t.Fatal(err)
	}
	tree, err := Scan(root, cfg)
	if err != nil {
		t.Fatal(err)
	}
	wantFiles := []string{"README.md", "docs/a.md", "docs/sub/b.md", "docs/sub/c.txt", "other/README.md", "src/main.go"}
	if !slices.Equal(tree.Files, wantFiles) {
		t.Errorf("Files = %v, want %v", tree.Files, wantFiles)
	}
	wantDirs := []string{".", "docs", "docs/sub", "other", "src", "sub"}
	if !slices.Equal(tree.Dirs, wantDirs) {
		t.Errorf("Dirs = %v, want %v", tree.Dirs, wantDirs)
	}
	wantDocs := []string{"README.md", "docs/a.md", "docs/sub/b.md"}
	if !slices.Equal(tree.Documents, wantDocs) {
		t.Errorf("Documents = %v, want %v", tree.Documents, wantDocs)
	}
	if !tree.HasFile("docs/a.md") || tree.HasFile("docs/A.md") || !tree.HasDir("docs") || tree.HasDir("Docs") || !tree.HasDir(".") {
		t.Error("HasFile/HasDir must be exact and case-sensitive")
	}
	for _, p := range []string{".git/config", "vendor/x/y.go", ".claude/w/README.md", "docs/testdata/t.md", "a/.stumble/x", "never/walked/vendor/z"} {
		if !tree.IsExcluded(p) {
			t.Errorf("IsExcluded(%q) = false", p)
		}
	}
	if tree.IsExcluded("docs/a.md") {
		t.Error("docs/a.md must not be excluded")
	}
	if b, err := tree.ReadFile("docs/a.md"); err != nil || string(b) != "x\n" {
		t.Errorf("ReadFile = %q, %v", b, err)
	}
}

func TestScanDoesNotFollowSymlinkedDirectories(t *testing.T) {
	root := t.TempDir()
	write(t, root, "real/a.md")
	if err := os.Symlink(filepath.Join(root, "real"), filepath.Join(root, "link")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	cfg, err := config.Parse([]byte("version = 1\n[scan]\ndocuments = [\"**/*.md\"]\n"))
	if err != nil {
		t.Fatal(err)
	}
	tree, err := Scan(root, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(tree.Documents, []string{"real/a.md"}) || tree.HasFile("link/a.md") || !tree.HasDir("link") {
		t.Errorf("Documents = %v, Files = %v, Dirs = %v", tree.Documents, tree.Files, tree.Dirs)
	}
}
