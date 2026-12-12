package reference

import (
	"path"

	"github.com/shutx-net/stumble/internal/index"
)

// Resolution states (init-plan section 7.1).
const (
	StateResolved   = "resolved"
	StateAmbiguous  = "ambiguous"
	StateUnresolved = "unresolved"
	// StateUnsupported is for a reference no analyzer can answer. No inline
	// code form produces it yet; the mapping to ANALYSIS_INCOMPLETE exists
	// for the day an analyzer lacks a capability.
	StateUnsupported = "unsupported"
)

// Target is what a reference resolved to: a symbol (ID set) or a file or
// directory. Path and Line locate it; Line is 0 for files and directories.
type Target struct {
	ID   string
	Path string
	Line int
}

// Resolution is the outcome of resolving a candidate.
type Resolution struct {
	State string
	// Targets holds the single target of a resolved reference, or every
	// candidate of an ambiguous one, in a stable order.
	Targets []Target
}

// Resolve resolves a candidate of the document docPath. A candidate that is
// not a reference resolves to nothing (StateUnresolved with no targets).
func Resolve(c Candidate, docPath string, idx *index.Index) Resolution {
	var targets []Target
	switch c.Form {
	case FormPath:
		for _, p := range PathCandidates(c.Normalized, docPath) {
			if idx.HasPath(p) {
				targets = append(targets, Target{Path: p})
			}
		}
	case FormFilename:
		if own := path.Join(path.Dir(docPath), c.Normalized); idx.HasFile(own) {
			targets = []Target{{Path: own}}
			break
		}
		for _, p := range idx.FilesByBase(c.Normalized) {
			targets = append(targets, Target{Path: p})
		}
	case FormQualified, FormCall, FormBare:
		for _, s := range idx.Lookup(c.Normalized) {
			if c.Form == FormCall && !s.Callable {
				continue
			}
			t := Target{ID: s.ID}
			if len(s.Definitions) > 0 {
				t.Path, t.Line = s.Definitions[0].Path, s.Definitions[0].Range.StartLine
			}
			targets = append(targets, t)
		}
	}
	switch len(targets) {
	case 0:
		return Resolution{State: StateUnresolved}
	case 1:
		return Resolution{State: StateResolved, Targets: targets}
	}
	return Resolution{State: StateAmbiguous, Targets: targets}
}
