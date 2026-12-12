package engine

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/shutx-net/stumble/internal/analyzer"
	"github.com/shutx-net/stumble/internal/baseline"
	"github.com/shutx-net/stumble/internal/config"
	"github.com/shutx-net/stumble/internal/diag"
	"github.com/shutx-net/stumble/internal/fingerprint"
	"github.com/shutx-net/stumble/internal/links"
	"github.com/shutx-net/stumble/internal/markdown"
)

// Statuses of a link evaluation.
const (
	// LinkBroken: the section or the target does not exist (BROKEN_REFERENCE).
	LinkBroken = "broken"
	// LinkIncomplete: the link cannot be checked (ANALYSIS_INCOMPLETE).
	LinkIncomplete = "incomplete"
	// LinkUnreviewed: no accepted state fits the current definition
	// (UNREVIEWED_LINK).
	LinkUnreviewed = "unreviewed"
	// LinkCurrent: nothing changed since acceptance.
	LinkCurrent = "current"
	// LinkStaleCode: only the watched code changed (STALE_CODE).
	LinkStaleCode = "stale_code"
	// LinkStaleDocument: only the section changed (STALE_DOCUMENT).
	LinkStaleDocument = "stale_document"
	// LinkStaleBoth: both changed (STALE_BOTH).
	LinkStaleBoth = "stale_both"
)

// LinkEval is the judgment of one link of links.toml. It is computed
// whatever the severities are, so `accept` never depends on a rule being
// reported.
type LinkEval struct {
	Link   links.Link
	Status string
	// Reason says why a link is broken, incomplete or unreviewed.
	Reason string
	// SchemaMismatch marks an incomplete link whose baseline was written with
	// another fingerprint schema; one diagnostic covers all of them.
	SchemaMismatch bool
	// Section and Symbol are set once the checks of the section and the target
	// passed.
	Section *markdown.Section
	Symbol  *analyzer.Symbol
	// Digests holds the current digest of every watched kind.
	Digests map[string]string
	// Accepted is the stored state; nil when there is none.
	Accepted *baseline.Accepted
	// SectionChanged and ChangedKinds say what differs from the accepted
	// state (only for the stale statuses).
	SectionChanged bool
	ChangedKinds   []string
	// SectionBroken is true when a BROKEN_REFERENCE or ANALYSIS_INCOMPLETE of
	// a Markdown link or a reference lies within the lines of the section,
	// whatever the severities of those rules are.
	SectionBroken bool
}

// NewAccepted returns the accepted state of the link as it is now. It stores
// only the digests of the watched kinds.
func (e *LinkEval) NewAccepted() baseline.Accepted {
	a := baseline.Accepted{Link: e.Link.ID, SectionDigest: e.Section.Digest}
	if e.Link.Watches(links.WatchSignature) {
		a.SignatureDigest = e.Digests[links.WatchSignature]
	}
	if e.Link.Watches(links.WatchBody) {
		a.BodyDigest = e.Digests[links.WatchBody]
	}
	a.State = baseline.StateDigest(e.Link, a)
	return a
}

// DocumentPath returns the document of the link's section ID.
func DocumentPath(sectionID string) string {
	p, _, _ := strings.Cut(sectionID, "#")
	return p
}

// trackLinks judges every link and reports the problems of the explicit
// links (init-plan sections 9 and 10).
func trackLinks(out *Output, cfg *config.Config, ls []links.Link) {
	if len(ls) == 0 {
		return
	}
	schemaOK := out.Lock.FingerprintSchema == fingerprint.SchemaVersion
	accepted := map[string]*baseline.Accepted{}
	for i := range out.Lock.Accepted {
		a := &out.Lock.Accepted[i]
		if _, dup := accepted[a.Link]; !dup {
			accepted[a.Link] = a
		}
	}
	for _, l := range ls {
		ev := evaluate(out, l, accepted[l.ID], schemaOK)
		if ev.Section != nil {
			ev.SectionBroken = out.blocking.within(ev.Section)
		}
		out.Links = append(out.Links, ev)
	}
	if !schemaOK {
		report(out, cfg, diag.Diagnostic{
			Rule: diag.AnalysisIncomplete,
			Message: fmt.Sprintf("baseline.lock uses fingerprint schema %d, but this stumble computes schema %d; changes of links cannot be checked.",
				out.Lock.FingerprintSchema, fingerprint.SchemaVersion),
			Document: &diag.Location{Path: baseline.Path},
			Detail:   []string{"Run stumble migrate (Phase 2) or review and accept the links again."},
		})
	}
	reportLinks(out, cfg)
}

// evaluate applies the checks of init-plan section 9.2 in order; the first
// one that fails decides.
func evaluate(out *Output, l links.Link, acc *baseline.Accepted, schemaOK bool) *LinkEval {
	ev := &LinkEval{Link: l}
	stop := func(status, format string, a ...any) *LinkEval {
		ev.Status, ev.Reason = status, fmt.Sprintf(format, a...)
		return ev
	}

	// 1. The section.
	doc := out.Documents[DocumentPath(l.Section)]
	if doc == nil {
		return stop(LinkBroken, "Section `%s` does not exist.", l.Section)
	}
	sec, err := doc.FindSection(l.Section)
	switch {
	case errors.Is(err, markdown.ErrUntrackable):
		return stop(LinkBroken, "Section `%s` is not unique.", l.Section)
	case err != nil:
		return stop(LinkBroken, "Section `%s` does not exist.", l.Section)
	}
	ev.Section = sec

	// 2. The target.
	lang, _, _ := strings.Cut(l.Target, ":")
	switch out.Index.Status(lang) {
	case "":
		return stop(LinkIncomplete, "Target `%s` cannot be checked: no analyzer serves %s code.", l.Target, lang)
	case analyzer.StatusComplete:
	default:
		return stop(LinkIncomplete, "Target `%s` cannot be checked: the analysis of %s code is incomplete.", l.Target, lang)
	}
	sym, ok := out.Index.Symbol(l.Target)
	if !ok {
		return stop(LinkBroken, "Target `%s` does not exist.", l.Target)
	}
	ev.Symbol = sym
	ev.Digests = map[string]string{}
	for _, kind := range l.Watch {
		d := sym.Fingerprints[kind]
		if d == "" {
			return stop(LinkIncomplete, "Target `%s` cannot be checked: the analyzer provides no %s fingerprint.", l.Target, kind)
		}
		ev.Digests[kind] = d
	}
	if !schemaOK {
		ev.SchemaMismatch = true
		return stop(LinkIncomplete, "baseline.lock was written with another fingerprint schema.")
	}

	// 3. The accepted state.
	if acc == nil {
		return stop(LinkUnreviewed, "Link has no accepted state.")
	}
	ev.Accepted = acc
	complete := acc.SectionDigest != ""
	for _, kind := range l.Watch {
		complete = complete && acc.KindDigest(kind) != ""
	}
	if !complete || baseline.StateDigest(l, *acc) != acc.State {
		return stop(LinkUnreviewed, "Link definition changed since acceptance.")
	}

	// 4. The change since acceptance.
	ev.SectionChanged = acc.SectionDigest != sec.Digest
	for _, kind := range l.Watch {
		if acc.KindDigest(kind) != ev.Digests[kind] {
			ev.ChangedKinds = append(ev.ChangedKinds, kind)
		}
	}
	switch {
	case ev.SectionChanged && len(ev.ChangedKinds) > 0:
		ev.Status = LinkStaleBoth
	case ev.SectionChanged:
		ev.Status = LinkStaleDocument
	case len(ev.ChangedKinds) > 0:
		ev.Status = LinkStaleCode
	default:
		ev.Status = LinkCurrent
	}
	return ev
}

// brokenLines holds, per document, the lines of references that are broken
// or cannot be checked (BROKEN_REFERENCE and ANALYSIS_INCOMPLETE of Markdown
// links, inferred references and records). The lines are collected while the
// references are judged, before severities are applied, so `accept` does not
// depend on a rule being reported. Suppressed references are not collected.
type brokenLines map[string][]int

func (b brokenLines) add(doc string, lines ...int) {
	b[doc] = append(b[doc], lines...)
}

func (b brokenLines) within(s *markdown.Section) bool {
	return slices.ContainsFunc(b[s.Path], func(line int) bool { return line >= s.StartLine && line <= s.EndLine })
}

func report(out *Output, cfg *config.Config, d diag.Diagnostic) {
	d.Severity = cfg.Severity(d.Rule)
	if d.Severity == diag.Off {
		return
	}
	out.Report.Diagnostics = append(out.Report.Diagnostics, d)
}

func linkLocation(ev *LinkEval) *diag.Location {
	loc := &diag.Location{Path: DocumentPath(ev.Link.Section), Section: ev.Link.Section}
	if ev.Section != nil {
		loc.Line = ev.Section.StartLine
	}
	return loc
}

// TargetLocation returns the first definition of the symbol as "path:line".
func TargetLocation(s *analyzer.Symbol) (path string, line int) {
	if len(s.Definitions) == 0 {
		return "", 0
	}
	return s.Definitions[0].Path, s.Definitions[0].Range.StartLine
}

func linkTarget(ev *LinkEval) *diag.Target {
	t := &diag.Target{ID: ev.Link.Target}
	if ev.Symbol != nil {
		t.Path, t.Line = TargetLocation(ev.Symbol)
	}
	return t
}

func sectionTargetLines(ev *LinkEval) []string {
	lines := []string{"Section: " + ev.Link.Section}
	if ev.Symbol != nil {
		p, l := TargetLocation(ev.Symbol)
		lines = append(lines, fmt.Sprintf("Target: %s:%d", p, l))
	}
	return lines
}

// kindsText renders changed kinds: "body fingerprint", "signature and body
// fingerprints".
func kindsText(kinds []string) string {
	if len(kinds) == 1 {
		return kinds[0] + " fingerprint"
	}
	return strings.Join(kinds, " and ") + " fingerprints"
}

// reportLinks turns the evaluations into diagnostics. STALE_DOCUMENT is
// merged into one diagnostic per section.
func reportLinks(out *Output, cfg *config.Config) {
	staleDocs := map[string][]*LinkEval{}
	var sections []string
	for _, ev := range out.Links {
		d := diag.Diagnostic{Link: ev.Link.ID, Document: linkLocation(ev), Target: linkTarget(ev)}
		switch ev.Status {
		case LinkBroken:
			d.Rule, d.Message = diag.BrokenReference, ev.Reason
			if ev.Section == nil {
				d.Target = nil
			}
		case LinkIncomplete:
			if ev.SchemaMismatch {
				continue
			}
			d.Rule, d.Message = diag.AnalysisIncomplete, ev.Reason
		case LinkUnreviewed:
			d.Rule, d.Message = diag.UnreviewedLink, ev.Reason
			d.Detail = append(sectionTargetLines(ev), "Review the section and the code, then run stumble accept "+ev.Link.ID+".")
		case LinkStaleCode:
			d.Rule = diag.StaleCode
			d.Message = fmt.Sprintf("%s: %s changed since acceptance.", ev.Symbol.Name, kindsText(ev.ChangedKinds))
			d.Changed = ev.ChangedKinds
			d.Detail = sectionTargetLines(ev)
		case LinkStaleBoth:
			d.Rule = diag.StaleBoth
			d.Message = fmt.Sprintf("The section and %s: %s changed since acceptance; nothing is accepted implicitly.", ev.Symbol.Name, kindsText(ev.ChangedKinds))
			d.Changed = ev.ChangedKinds
			d.Detail = sectionTargetLines(ev)
		case LinkStaleDocument:
			if _, ok := staleDocs[ev.Link.Section]; !ok {
				sections = append(sections, ev.Link.Section)
			}
			staleDocs[ev.Link.Section] = append(staleDocs[ev.Link.Section], ev)
			continue
		default:
			continue
		}
		report(out, cfg, d)
	}
	for _, id := range sections {
		group := staleDocs[id]
		ids := make([]string, len(group))
		for i, ev := range group {
			ids[i] = ev.Link.ID
		}
		slices.Sort(ids)
		d := diag.Diagnostic{
			Rule:     diag.StaleDocument,
			Message:  "Section changed since acceptance.",
			Document: linkLocation(group[0]),
			Links:    ids,
			Detail:   []string{"Section: " + id},
		}
		if len(ids) == 1 {
			d.Link = ids[0]
			d.Detail = append(d.Detail, "Review the section, then run stumble accept "+ids[0]+".")
		} else {
			d.Detail = append(d.Detail, "Links: "+strings.Join(ids, ", "),
				"Review the section, then run stumble accept --section '"+id+"'.")
		}
		report(out, cfg, d)
	}
}
