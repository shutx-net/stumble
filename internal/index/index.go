// Package index is the in-memory index of one run: the paths of the scanned
// repository and the symbols the analyzers returned. It is rebuilt on every
// run and never cached.
package index

import (
	"path"
	"slices"
	"strings"

	"github.com/shutx-net/stumble/internal/analyzer"
	"github.com/shutx-net/stumble/internal/repo"
)

// Index answers the lookups of the reference resolver. It is language-neutral:
// symbols are found by their lookup names and by their opaque IDs only.
type Index struct {
	tree   *repo.Tree
	exts   map[string]bool
	byBase map[string][]string
	lookup map[string][]*analyzer.Symbol
	byID   map[string]*analyzer.Symbol
	status map[string]string
}

// Build indexes the scanned tree and the analyzer results. results is keyed by
// language scheme (the language names of analyzer.Info.Languages, which are
// also the prefix of symbol IDs); an analyzer that serves several languages
// appears under each of them. Symbols of a failed result are not indexed.
func Build(tree *repo.Tree, results map[string]analyzer.Result) *Index {
	idx := &Index{
		tree:   tree,
		exts:   map[string]bool{},
		byBase: map[string][]string{},
		lookup: map[string][]*analyzer.Symbol{},
		byID:   map[string]*analyzer.Symbol{},
		status: map[string]string{},
	}
	for _, f := range tree.Files {
		base := path.Base(f)
		idx.byBase[base] = append(idx.byBase[base], f)
		if i := strings.LastIndexByte(base, '.'); i > 0 {
			idx.exts[base[i+1:]] = true
		}
	}
	// Tree.Files is sorted, so every byBase list is sorted too.
	langs := make([]string, 0, len(results))
	for l := range results {
		langs = append(langs, l)
	}
	slices.Sort(langs)
	for _, lang := range langs {
		res := results[lang]
		idx.status[lang] = res.Status
		if res.Status == analyzer.StatusFailed {
			continue
		}
		for i := range res.Symbols {
			s := &res.Symbols[i]
			if _, dup := idx.byID[s.ID]; dup {
				continue
			}
			idx.byID[s.ID] = s
			for _, name := range s.LookupNames {
				idx.lookup[name] = append(idx.lookup[name], s)
			}
		}
	}
	for name, list := range idx.lookup {
		slices.SortFunc(list, func(a, b *analyzer.Symbol) int { return strings.Compare(a.ID, b.ID) })
		// A symbol may list one lookup name twice.
		idx.lookup[name] = slices.CompactFunc(list, func(a, b *analyzer.Symbol) bool { return a.ID == b.ID })
	}
	return idx
}

// HasPath reports whether the scanned repository has a file or directory.
// The root is ".".
func (x *Index) HasPath(p string) bool {
	return x.tree.HasFile(p) || x.tree.HasDir(p)
}

// HasFile reports whether the scanned repository has the file.
func (x *Index) HasFile(p string) bool { return x.tree.HasFile(p) }

// IsExcluded reports whether a path is outside the scan (see repo.Tree).
func (x *Index) IsExcluded(p string) bool { return x.tree.IsExcluded(p) }

// HasExtension reports whether some file has the extension ext, written
// without the dot.
func (x *Index) HasExtension(ext string) bool { return x.exts[ext] }

// FilesByBase returns the sorted paths of the files with the base name.
func (x *Index) FilesByBase(base string) []string { return x.byBase[base] }

// Lookup returns the symbols with the lookup name, sorted by ID.
func (x *Index) Lookup(name string) []*analyzer.Symbol { return x.lookup[name] }

// Symbol returns the symbol with the ID.
func (x *Index) Symbol(id string) (*analyzer.Symbol, bool) {
	s, ok := x.byID[id]
	return s, ok
}

// Status returns the result status of the analyzer for a language scheme, or
// "" when no analyzer serves it.
func (x *Index) Status(language string) string { return x.status[language] }
