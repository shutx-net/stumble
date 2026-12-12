// Package repo scans the repository tree once per run and answers existence
// questions about it. All paths are repository-relative, use "/" on every OS
// and are compared exactly (case-sensitively).
package repo

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/shutx-net/stumble/internal/config"
)

// Tree is the scanned repository.
type Tree struct {
	// Files, Dirs and Documents are sorted. Excluded paths are not listed.
	Files     []string
	Dirs      []string
	Documents []string

	root  string
	scan  config.ScanConfig
	files map[string]struct{}
	dirs  map[string]struct{}
}

// alwaysSkipped reports paths below a .git or .stumble entry at any depth.
func alwaysSkipped(p string) bool {
	for _, seg := range strings.Split(p, "/") {
		if seg == ".git" || seg == ".stumble" {
			return true
		}
	}
	return false
}

// Scan walks root without consulting Git or .gitignore. .git and .stumble are
// skipped, excluded directories are pruned and symlinked directories are not
// followed.
func Scan(root string, cfg *config.Config) (*Tree, error) {
	t := &Tree{
		root:  root,
		scan:  cfg.Scan,
		files: map[string]struct{}{},
		dirs:  map[string]struct{}{".": {}},
	}
	err := filepath.WalkDir(root, func(abs string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, abs)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if alwaysSkipped(rel) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		isDir := d.IsDir()
		regular := d.Type().IsRegular()
		if d.Type()&fs.ModeSymlink != 0 {
			// Not followed, but the link itself is a path that exists.
			if info, statErr := os.Stat(abs); statErr == nil {
				isDir = info.IsDir()
				regular = info.Mode().IsRegular()
			}
		}
		if isDir {
			if t.scan.PrunesDir(rel) {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if !t.scan.Excluded(rel) {
				t.dirs[rel] = struct{}{}
			}
			return nil
		}
		if t.scan.Excluded(rel) {
			return nil
		}
		t.files[rel] = struct{}{}
		if regular && t.scan.IsDocument(rel) {
			t.Documents = append(t.Documents, rel)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	for f := range t.files {
		t.Files = append(t.Files, f)
	}
	for d := range t.dirs {
		t.Dirs = append(t.Dirs, d)
	}
	slices.Sort(t.Files)
	slices.Sort(t.Dirs)
	slices.Sort(t.Documents)
	return t, nil
}

// HasFile reports whether the scan found the file (exact, case-sensitive).
func (t *Tree) HasFile(p string) bool {
	_, ok := t.files[p]
	return ok
}

// HasDir reports whether the scan found the directory. The root is ".".
func (t *Tree) HasDir(p string) bool {
	_, ok := t.dirs[p]
	return ok
}

// IsExcluded reports whether a path is outside the scan: below .git or
// .stumble, or matching an exclude pattern. It also answers for paths that
// were never walked.
func (t *Tree) IsExcluded(p string) bool {
	return alwaysSkipped(p) || t.scan.Excluded(p)
}

// ExistsOnDisk reports whether a repository-relative path is a file on disk,
// whether or not the scan lists it (an excluded file exists but is not
// scanned).
func (t *Tree) ExistsOnDisk(rel string) bool {
	info, err := os.Stat(filepath.Join(t.root, filepath.FromSlash(rel)))
	return err == nil && !info.IsDir()
}

// ReadFile reads a repository-relative file.
func (t *Tree) ReadFile(rel string) ([]byte, error) {
	return os.ReadFile(filepath.Join(t.root, filepath.FromSlash(rel)))
}
