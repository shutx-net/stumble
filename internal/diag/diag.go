// Package diag defines the diagnostic model: rule IDs, severities, the report
// and the exit code policy. Rendering lives in render.go.
package diag

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
)

// Rule IDs (init-plan §10). Orphaned sections are Phase 2 and have no ID yet.
const (
	BrokenReference     = "BROKEN_REFERENCE"
	UnresolvedReference = "UNRESOLVED_REFERENCE"
	AmbiguousReference  = "AMBIGUOUS_REFERENCE"
	UnrecordedReference = "UNRECORDED_REFERENCE"
	StaleCode           = "STALE_CODE"
	StaleDocument       = "STALE_DOCUMENT"
	StaleBoth           = "STALE_BOTH"
	UnreviewedLink      = "UNREVIEWED_LINK"
	AnalysisIncomplete  = "ANALYSIS_INCOMPLETE"
)

// Rules lists every Phase 1 rule in the order of init-plan §10.
var Rules = []string{
	BrokenReference,
	UnresolvedReference,
	AmbiguousReference,
	UnrecordedReference,
	StaleCode,
	StaleDocument,
	StaleBoth,
	UnreviewedLink,
	AnalysisIncomplete,
}

// ConfigKey returns the key of a rule in the [checks] table.
func ConfigKey(rule string) string {
	return strings.ToLower(rule)
}

// DefaultSeverity returns the default severity of a rule (init-plan §10).
func DefaultSeverity(rule string) Severity {
	switch rule {
	case BrokenReference:
		return Error
	case StaleCode, StaleDocument, StaleBoth, AnalysisIncomplete:
		return Warning
	default:
		return Notice
	}
}

// Severity orders diagnostics: Off < Notice < Warning < Error.
// Off is a configuration value only; no diagnostic carries it.
type Severity int

// Severity values.
const (
	Off Severity = iota
	Notice
	Warning
	Error
)

// ParseSeverity parses error, warning, notice or off.
func ParseSeverity(s string) (Severity, bool) {
	switch s {
	case "error":
		return Error, true
	case "warning":
		return Warning, true
	case "notice":
		return Notice, true
	case "off":
		return Off, true
	}
	return Off, false
}

// String returns the configuration and JSON spelling.
func (s Severity) String() string {
	switch s {
	case Error:
		return "error"
	case Warning:
		return "warning"
	case Notice:
		return "notice"
	default:
		return "off"
	}
}

// Label returns the label of the human output.
func (s Severity) Label() string {
	switch s {
	case Error:
		return "ERROR"
	case Warning:
		return "WARN"
	default:
		return "NOTICE"
	}
}

// MarshalText implements encoding.TextMarshaler (used by encoding/json).
func (s Severity) MarshalText() ([]byte, error) {
	return []byte(s.String()), nil
}

// UnmarshalText implements encoding.TextUnmarshaler.
func (s *Severity) UnmarshalText(b []byte) error {
	v, ok := ParseSeverity(string(b))
	if !ok {
		return fmt.Errorf("unknown severity %q", b)
	}
	*s = v
	return nil
}

// Location is a position in a document.
type Location struct {
	Path    string `json:"path"`
	Line    int    `json:"line,omitempty"`
	Section string `json:"section,omitempty"`
}

// Reference describes the documentation reference behind a diagnostic.
type Reference struct {
	Text       string `json:"text,omitempty"`
	Form       string `json:"form,omitempty"`
	Provenance string `json:"provenance,omitempty"`
	Recorded   bool   `json:"recorded,omitempty"`
}

// Target is a resolved code or file target.
type Target struct {
	ID   string `json:"id,omitempty"`
	Path string `json:"path,omitempty"`
	Line int    `json:"line,omitempty"`
}

// Diagnostic is one finding. The JSON keys are the schema_version 1 keys of
// init-plan §13.1; Detail only feeds the human output.
type Diagnostic struct {
	Rule           string     `json:"rule"`
	Severity       Severity   `json:"severity"`
	Message        string     `json:"message"`
	Document       *Location  `json:"document,omitempty"`
	Analyzer       string     `json:"analyzer,omitempty"`
	Occurrences    []int      `json:"occurrences,omitempty"`
	Link           string     `json:"link,omitempty"`
	Reference      *Reference `json:"reference,omitempty"`
	Target         *Target    `json:"target,omitempty"`
	RecordedTarget string     `json:"recorded_target,omitempty"`
	Changed        []string   `json:"changed,omitempty"`
	Candidates     []string   `json:"candidates,omitempty"`
	Links          []string   `json:"links,omitempty"`
	Detail         []string   `json:"-"`
}

// Skipped counts references that were not checked, by reason.
type Skipped struct {
	OutsideRepository int
	URL               int
	Excluded          int
}

// Total returns the number of skipped references.
func (s Skipped) Total() int {
	return s.OutsideRepository + s.URL + s.Excluded
}

// UnreportedBare counts the bare identifiers that are not reported one by one
// because they did not resolve uniquely, once per document and text
// (init-plan section 7).
type UnreportedBare struct {
	Ambiguous  int
	Unresolved int
}

// Total returns the number of unreported bare identifiers.
func (u UnreportedBare) Total() int {
	return u.Ambiguous + u.Unresolved
}

// AnalyzerStatus reports one analyzer of the run.
type AnalyzerStatus struct {
	Name   string `json:"name"`
	Mode   string `json:"mode"`
	Status string `json:"status"`
}

// Report is the result of one run.
type Report struct {
	Diagnostics []Diagnostic
	Suppressed  int
	Skipped     Skipped
	// UnreportedBare counts bare identifiers that are ambiguous or unresolved.
	UnreportedBare UnreportedBare
	Analyzers      []AnalyzerStatus
}

func (d *Diagnostic) docPath() string {
	if d.Document == nil {
		return ""
	}
	return d.Document.Path
}

func (d *Diagnostic) docLine() int {
	if d.Document == nil {
		return 0
	}
	return d.Document.Line
}

func (d *Diagnostic) refText() string {
	if d.Reference == nil {
		return ""
	}
	return d.Reference.Text
}

func compare(a, b Diagnostic) int {
	return cmp.Or(
		cmp.Compare(a.docPath(), b.docPath()),
		cmp.Compare(a.docLine(), b.docLine()),
		cmp.Compare(a.Rule, b.Rule),
		cmp.Compare(a.Link, b.Link),
		cmp.Compare(a.refText(), b.refText()),
		cmp.Compare(a.Message, b.Message),
	)
}

// Sort orders the diagnostics by (document path, line, rule, link, reference
// text); the message is the last tie-breaker so the order is total.
func (r *Report) Sort() {
	slices.SortStableFunc(r.Diagnostics, compare)
	slices.SortStableFunc(r.Analyzers, func(a, b AnalyzerStatus) int {
		return cmp.Compare(a.Name, b.Name)
	})
}

// Counts returns the number of diagnostics per severity.
func (r *Report) Counts() (errors, warnings, notices int) {
	for _, d := range r.Diagnostics {
		switch d.Severity {
		case Error:
			errors++
		case Warning:
			warnings++
		case Notice:
			notices++
		}
	}
	return errors, warnings, notices
}

// ExitCode returns 2 for a run error, 1 when a diagnostic has a severity at or
// above failOn, and 0 otherwise.
func ExitCode(r *Report, failOn Severity, runError bool) int {
	if runError {
		return 2
	}
	if r != nil {
		for _, d := range r.Diagnostics {
			if d.Severity != Off && d.Severity >= failOn {
				return 1
			}
		}
	}
	return 0
}
