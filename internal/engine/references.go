package engine

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/shutx-net/stumble/internal/baseline"
	"github.com/shutx-net/stumble/internal/config"
	"github.com/shutx-net/stumble/internal/diag"
	"github.com/shutx-net/stumble/internal/index"
	"github.com/shutx-net/stumble/internal/markdown"
	"github.com/shutx-net/stumble/internal/reference"
)

// Reference is one inferred reference of a document: the inline code spans
// of a document with the same normalized text and form, resolved once.
type Reference struct {
	Document string
	// Section is the ID of the section of the first occurrence.
	Section string
	// Line is the line of the first occurrence; Lines lists every
	// occurrence in ascending order, the first one included.
	Line  int
	Lines []int
	// Text is the span as written at the first occurrence; Normalized is the
	// key the occurrences share (see reference.Candidate).
	Text       string
	Normalized string
	Form       string
	State      string
	// Targets is the target of a resolved reference or the candidates of an
	// ambiguous one.
	Targets []reference.Target
	// Reported is false for a bare identifier that is ambiguous or
	// unresolved: it is only counted (init-plan section 7).
	Reported bool
	// Texts lists the distinct written texts of the occurrences, in first-seen
	// order. A record is made per written text.
	Texts []string
	// Unrecorded lists the texts that have no record in baseline.lock; it is
	// empty when the reference is fully recorded.
	Unrecorded []string
}

// refKey identifies the occurrences that make one Reference.
type refKey struct{ normalized, form string }

// checkReferences classifies and resolves the inline code of one document,
// appends its references to refs, counts the spans that are not checked and
// maps the resolution states to diagnostics (init-plan section 7.1).
func checkReferences(doc *markdown.Document, idx *index.Index, cfg *config.Config, recorded map[baseline.Key]*baseline.Reference, report *diag.Report, out *References, blocking brokenLines) {
	groups := map[refKey]*Reference{}
	var order []*Reference
	for _, sp := range doc.CodeSpans {
		c := reference.Classify(sp.Text, doc.Path, idx)
		if spanSuppressed(doc, cfg, sp) {
			// Dropped before resolution; counted when it would have been a
			// reference. It is not recorded and not an unreported identifier.
			if c.Skip == "" && c.Form != reference.FormNone {
				report.Suppressed++
			}
			continue
		}
		switch c.Skip {
		case reference.SkipURL:
			report.Skipped.URL++
			out.Skipped.URL++
		case reference.SkipOutside:
			report.Skipped.OutsideRepository++
			out.Skipped.OutsideRepository++
		case reference.SkipExcl:
			report.Skipped.Excluded++
			out.Skipped.Excluded++
		}
		if c.Skip != "" || c.Form == reference.FormNone {
			continue
		}
		k := refKey{c.Normalized, c.Form}
		g := groups[k]
		if g == nil {
			res := reference.Resolve(c, doc.Path, idx)
			g = &Reference{
				Document:   doc.Path,
				Section:    sp.Section,
				Text:       c.Text,
				Normalized: c.Normalized,
				Form:       c.Form,
				State:      res.State,
				Targets:    res.Targets,
				Reported:   true,
			}
			groups[k] = g
			order = append(order, g)
		}
		g.Lines = append(g.Lines, sp.Line)
		if !slices.Contains(g.Texts, sp.Text) {
			g.Texts = append(g.Texts, sp.Text)
		}
	}
	for _, g := range order {
		slices.Sort(g.Lines)
		g.Lines = slices.Compact(g.Lines)
		g.Line = g.Lines[0]
		for _, t := range g.Texts {
			if _, ok := recorded[baseline.Key{Document: doc.Path, Text: t}]; !ok {
				g.Unrecorded = append(g.Unrecorded, t)
			}
		}
		// A recorded text is judged by its record (judgeRecords), never by
		// re-resolving it.
		if len(g.Unrecorded) == 0 {
			out.All = append(out.All, *g)
			continue
		}
		if g.Form == reference.FormBare && (g.State == reference.StateAmbiguous || g.State == reference.StateUnresolved) {
			g.Reported = false
			if g.State == reference.StateAmbiguous {
				report.UnreportedBare.Ambiguous++
			} else {
				report.UnreportedBare.Unresolved++
			}
		}
		if g.Reported {
			if blocksAccept(g) {
				blocking.add(doc.Path, g.Lines...)
			}
			shown := *g
			shown.Text = g.Unrecorded[0]
			if d, ok := referenceDiagnostic(&shown, cfg); ok {
				report.Diagnostics = append(report.Diagnostics, d)
			}
		}
		out.All = append(out.All, *g)
	}
}

// References is the outcome of the inline-code reference pass of one run.
type References struct {
	// All lists every reference in document, line order, including the bare
	// identifiers that are not reported.
	All []Reference
	// Skipped counts the inline code spans that were not checked.
	Skipped diag.Skipped
}

func sortReferences(refs []Reference) {
	slices.SortStableFunc(refs, func(a, b Reference) int {
		return cmp.Or(cmp.Compare(a.Document, b.Document), cmp.Compare(a.Line, b.Line), cmp.Compare(a.Text, b.Text))
	})
}

// blocksAccept reports whether a reported reference is a BROKEN_REFERENCE or
// an ANALYSIS_INCOMPLETE finding, whatever the severity of the rule is.
func blocksAccept(g *Reference) bool {
	return g.State == reference.StateUnsupported || (g.State == reference.StateUnresolved && g.Form == reference.FormPath)
}

// referenceDiagnostic maps a reported reference to its diagnostic. ok is
// false when the rule is off.
func referenceDiagnostic(g *Reference, cfg *config.Config) (diag.Diagnostic, bool) {
	var rule, message string
	switch g.State {
	case reference.StateResolved:
		rule = diag.UnrecordedReference
		message = fmt.Sprintf("`%s` resolves to %s but is not recorded.", g.Text, targetLabel(g.Targets[0]))
	case reference.StateAmbiguous:
		rule = diag.AmbiguousReference
		message = fmt.Sprintf("`%s` matches %d candidates.", g.Text, len(g.Targets))
	case reference.StateUnsupported:
		rule = diag.AnalysisIncomplete
		message = fmt.Sprintf("`%s` cannot be resolved: no analyzer supports it.", g.Text)
	case reference.StateUnresolved:
		if g.Form == reference.FormPath {
			rule = diag.BrokenReference
			message = fmt.Sprintf("Path `%s` does not exist.", g.Text)
		} else {
			rule = diag.UnresolvedReference
			message = fmt.Sprintf("`%s` does not resolve to any symbol or file.", g.Text)
		}
	}
	severity := cfg.Severity(rule)
	if severity == diag.Off {
		return diag.Diagnostic{}, false
	}
	d := diag.Diagnostic{
		Rule:      rule,
		Severity:  severity,
		Message:   message,
		Document:  &diag.Location{Path: g.Document, Line: g.Line},
		Reference: &diag.Reference{Text: g.Text, Form: g.Form, Provenance: "discovered"},
	}
	if len(g.Lines) > 1 {
		d.Occurrences = g.Lines[1:]
	}
	switch g.State {
	case reference.StateResolved:
		t := g.Targets[0]
		d.Target = &diag.Target{ID: t.ID, Path: t.Path, Line: t.Line}
	case reference.StateAmbiguous:
		for _, t := range g.Targets {
			d.Candidates = append(d.Candidates, candidateName(t))
			d.Detail = append(d.Detail, "Candidate: "+candidateLabel(t))
		}
	}
	return d, true
}

// targetLabel renders a target as path:line, or the path of a file.
func targetLabel(t reference.Target) string {
	if t.Line > 0 {
		return fmt.Sprintf("%s:%d", t.Path, t.Line)
	}
	return t.Path
}

// candidateName is the machine-readable name of a candidate: the symbol ID,
// or the path of a file.
func candidateName(t reference.Target) string {
	if t.ID != "" {
		return t.ID
	}
	return t.Path
}

func candidateLabel(t reference.Target) string {
	if t.ID == "" {
		return t.Path
	}
	return strings.TrimSpace(fmt.Sprintf("%s (%s)", t.ID, targetLabel(t)))
}
