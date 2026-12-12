// Package analyzer defines the boundary between the Stumble core and the
// language analyzers (init-plan section 6).
//
// Only the types in this file cross the boundary: a Request in, a Result out,
// and an Info that declares what the analyzer can do. Every type is plain data
// that encodes to JSON, so a later phase can move an analyzer into a child
// process without changing the model. The core never sees an AST or any other
// language-specific structure.
package analyzer

import (
	"context"
	"fmt"
	"io/fs"
	"regexp"
	"slices"
	"strings"
)

// ProtocolVersion is the version of the analyzer contract.
const ProtocolVersion = 1

// Analyzer modes (init-plan section 6.1).
const (
	ModeSyntactic = "syntactic"
	ModePrecise   = "precise"
)

// Result statuses.
const (
	StatusComplete = "complete"
	StatusPartial  = "partial"
	StatusFailed   = "failed"
	// StatusUnavailable is never returned by an analyzer. The registry uses it
	// for an analyzer named in the configuration that is not registered.
	StatusUnavailable = "unavailable"
)

// Symbol kinds.
const (
	KindFunction = "function"
	KindMethod   = "method"
	KindType     = "type"
	KindConstant = "constant"
	KindVariable = "variable"
	KindField    = "field"
)

// Reasons for a skipped file that are not a problem.
const (
	// SkipForeignPackage marks a file whose package clause differs from the
	// package of its directory.
	SkipForeignPackage = "foreign_package"
)

// Fingerprint keys of Symbol.Fingerprints.
const (
	FingerprintSignature = "signature"
	FingerprintBody      = "body"
)

// Capabilities declares what an analyzer supports (init-plan section 6.4). The
// core never treats an unsupported analysis as a normal result.
type Capabilities struct {
	SymbolIndex          bool `json:"symbol_index"`
	SignatureFingerprint bool `json:"signature_fingerprint"`
	BodyFingerprint      bool `json:"body_fingerprint"`
	DependencyGraph      bool `json:"dependency_graph"`
	TypeResolution       bool `json:"type_resolution"`
}

// Info is the capability declaration of an analyzer.
type Info struct {
	Name                     string       `json:"analyzer"`
	Version                  string       `json:"analyzer_version"`
	Languages                []string     `json:"languages"`
	Extensions               []string     `json:"extensions"`
	Modes                    []string     `json:"modes"`
	Capabilities             Capabilities `json:"capabilities"`
	FingerprintSchemaVersion int          `json:"fingerprint_schema_version"`
	ProtocolVersion          int          `json:"protocol_version"`
}

// SupportsMode reports whether the analyzer can run in the mode.
func (i Info) SupportsMode(mode string) bool {
	return slices.Contains(i.Modes, mode)
}

// Request asks an analyzer to analyze files.
type Request struct {
	// Files are the repository-relative, "/"-separated paths to analyze. They
	// are sorted, match the analyzer's extensions and are not excluded by the
	// configuration. An analyzer must not depend on their order.
	Files []string `json:"files"`
	// Mode is one of the analyzer's modes.
	Mode string `json:"mode"`
	// Options are analyzer-specific settings.
	Options map[string]string `json:"options,omitempty"`
	// FS is rooted at the repository. It is the only way an analyzer reads
	// files, so it never needs an absolute path or the process environment.
	// It is not part of the serialized request: a child process would read
	// the repository itself.
	FS fs.FS `json:"-"`
}

// Range is a 1-based, inclusive line range.
type Range struct {
	StartLine int `json:"start_line"`
	EndLine   int `json:"end_line"`
}

// Definition is one place that defines a symbol.
type Definition struct {
	Path  string `json:"path"`
	Range Range  `json:"range"`
}

// Symbol is a code symbol in the normalized model (init-plan section 5.2).
type Symbol struct {
	// ID is "<language>:<namespace>:<descriptors>". It is opaque to the core.
	ID   string `json:"id"`
	Name string `json:"name"`
	// Kind is one of the Kind constants.
	Kind        string `json:"kind"`
	Namespace   string `json:"namespace,omitempty"`
	PackageName string `json:"package_name,omitempty"`
	// Container is the receiver type or owning type of a method or field.
	Container string `json:"container,omitempty"`
	Exported  bool   `json:"exported"`
	Callable  bool   `json:"callable"`
	// LookupNames are the exact texts a documentation reference is matched
	// against. They are language-neutral; the core never parses an ID.
	LookupNames []string `json:"lookup_names"`
	// Definitions lists every definition. More than one means the symbol has
	// variants, for example one per build constraint.
	Definitions []Definition `json:"definitions"`
	// Fingerprints maps "signature" and "body" to "sha256:<hex>" digests, for
	// the capabilities the analyzer declares.
	Fingerprints map[string]string `json:"fingerprints,omitempty"`
}

// Diagnostic describes something an analyzer could not analyze.
type Diagnostic struct {
	// Path is a repository-relative file or directory; it may be empty.
	Path    string `json:"path,omitempty"`
	Message string `json:"message"`
}

// SkippedFile is a file the analyzer deliberately did not analyze.
type SkippedFile struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// Result is the output of one analysis. Every slice is nil when empty.
type Result struct {
	// Status is complete, partial or failed.
	Status string `json:"status"`
	// Mode is the mode the analysis ran in.
	Mode        string        `json:"mode"`
	Symbols     []Symbol      `json:"symbols"`
	Diagnostics []Diagnostic  `json:"diagnostics"`
	Skipped     []SkippedFile `json:"skipped"`
}

// Analyzer is a language analyzer.
type Analyzer interface {
	// Info returns the capability declaration.
	Info() Info
	// Analyze analyzes req.Files. A returned error means the analysis failed
	// as a whole; problems with single files belong in Result.Diagnostics.
	Analyze(ctx context.Context, req Request) (Result, error)
}

var (
	fingerprintRe = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	validKinds    = []string{KindFunction, KindMethod, KindType, KindConstant, KindVariable, KindField}
)

// ValidateInfo returns the problems of a capability declaration.
func ValidateInfo(info Info) []string {
	var p []string
	if info.Name == "" {
		p = append(p, "analyzer name is empty")
	}
	if info.Version == "" {
		p = append(p, "analyzer version is empty")
	}
	if len(info.Languages) == 0 {
		p = append(p, "no language declared")
	}
	for _, l := range info.Languages {
		if l == "" || strings.ContainsAny(l, ": ") {
			p = append(p, fmt.Sprintf("invalid language %q", l))
		}
	}
	if len(info.Extensions) == 0 {
		p = append(p, "no extension declared")
	}
	for _, e := range info.Extensions {
		if len(e) < 2 || e[0] != '.' || strings.ContainsAny(e, "/ ") {
			p = append(p, fmt.Sprintf("invalid extension %q (want a leading dot)", e))
		}
	}
	if len(info.Modes) == 0 {
		p = append(p, "no mode declared")
	}
	for _, m := range info.Modes {
		if m != ModeSyntactic && m != ModePrecise {
			p = append(p, fmt.Sprintf("unknown mode %q", m))
		}
	}
	if info.ProtocolVersion != ProtocolVersion {
		p = append(p, fmt.Sprintf("protocol version %d, want %d", info.ProtocolVersion, ProtocolVersion))
	}
	if info.FingerprintSchemaVersion < 1 {
		p = append(p, "fingerprint schema version must be at least 1")
	}
	return p
}

// Validate returns the structural problems of a result: a valid status, unique
// IDs that start with a declared language, definitions that point at requested
// files with sane ranges, and fingerprints that match the declared
// capabilities. It does not read files; the conformance suite also checks the
// ranges against the line counts. The registry calls it on every result, so an
// analyzer cannot feed the core a malformed model.
func Validate(info Info, req Request, res Result) []string {
	var p []string
	switch res.Status {
	case StatusComplete, StatusPartial, StatusFailed:
	default:
		return []string{fmt.Sprintf("invalid status %q", res.Status)}
	}
	if res.Status != StatusFailed && !info.SupportsMode(res.Mode) {
		p = append(p, fmt.Sprintf("result mode %q is not a mode of the analyzer", res.Mode))
	}
	requested := make(map[string]struct{}, len(req.Files))
	for _, f := range req.Files {
		requested[f] = struct{}{}
	}
	seen := map[string]struct{}{}
	for i := range res.Symbols {
		s := &res.Symbols[i]
		if s.ID == "" {
			p = append(p, fmt.Sprintf("symbol %d has an empty ID", i))
			continue
		}
		if _, dup := seen[s.ID]; dup {
			p = append(p, fmt.Sprintf("duplicate symbol ID %q", s.ID))
		}
		seen[s.ID] = struct{}{}
		lang, _, ok := strings.Cut(s.ID, ":")
		if !ok || !slices.Contains(info.Languages, lang) {
			p = append(p, fmt.Sprintf("symbol ID %q does not start with a declared language", s.ID))
		}
		if s.Name == "" {
			p = append(p, fmt.Sprintf("symbol %q has no name", s.ID))
		}
		if !slices.Contains(validKinds, s.Kind) {
			p = append(p, fmt.Sprintf("symbol %q has unknown kind %q", s.ID, s.Kind))
		}
		if slices.Contains(s.LookupNames, "") {
			p = append(p, fmt.Sprintf("symbol %q has an empty lookup name", s.ID))
		}
		if len(s.Definitions) == 0 {
			p = append(p, fmt.Sprintf("symbol %q has no definition", s.ID))
		}
		for _, d := range s.Definitions {
			if _, ok := requested[d.Path]; !ok {
				p = append(p, fmt.Sprintf("symbol %q is defined in %q, which was not requested", s.ID, d.Path))
			}
			if d.Range.StartLine < 1 || d.Range.EndLine < d.Range.StartLine {
				p = append(p, fmt.Sprintf("symbol %q has an invalid range %d-%d in %s",
					s.ID, d.Range.StartLine, d.Range.EndLine, d.Path))
			}
		}
		for key, val := range s.Fingerprints {
			switch {
			case key == FingerprintSignature && info.Capabilities.SignatureFingerprint:
			case key == FingerprintBody && info.Capabilities.BodyFingerprint:
			default:
				p = append(p, fmt.Sprintf("symbol %q has fingerprint %q, which the analyzer does not declare", s.ID, key))
			}
			if !fingerprintRe.MatchString(val) {
				p = append(p, fmt.Sprintf("symbol %q has a malformed %s fingerprint", s.ID, key))
			}
		}
	}
	if len(res.Symbols) > 0 && !info.Capabilities.SymbolIndex {
		p = append(p, "symbols returned without the symbol_index capability")
	}
	return p
}
