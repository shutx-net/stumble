package engine

import (
	"fmt"
	"strings"

	"github.com/shutx-net/stumble/internal/analyzer"
	"github.com/shutx-net/stumble/internal/baseline"
	"github.com/shutx-net/stumble/internal/config"
	"github.com/shutx-net/stumble/internal/diag"
	"github.com/shutx-net/stumble/internal/reference"
)

// RecordStatus is the judgment of one record of baseline.lock in this run.
type RecordStatus struct {
	Record baseline.Reference
	// Appears is false when the record is stale: its document no longer
	// exists on disk, no code span of the scanned document has the record's
	// text, or it repeats the key of an earlier record. `record` removes such
	// records.
	Appears bool
	// Line is the line of the first code span with the record's text.
	Line int
	// Suppressed is true when the record is kept but not judged: every span
	// with the record's text is suppressed, the inline references of the
	// document are off, or the document still exists on disk but is not
	// scanned.
	Suppressed bool
	// Gone is true when the recorded target no longer exists. Incomplete is
	// true when that cannot be told because the analysis of the target's
	// language is missing, partial or failed.
	Gone       bool
	Incomplete bool
	// Candidate is the unique target the text resolves to now when it differs
	// from the recorded one and the record's target is gone.
	Candidate *reference.Target
}

// judgeRecords judges every record by the existence of its recorded target
// (init-plan section 7.2) and reports the records whose target is gone. A
// record is judged whenever its text still appears in its document as a code
// span, even when the span no longer classifies as a reference. A record of a
// document whose inline references are off, or that exists but is not
// scanned, is kept and not judged, so a change of configuration cannot clear a
// BROKEN_REFERENCE.
func judgeRecords(out *Output, cfg *config.Config) {
	seen := map[baseline.Key]bool{}
	for _, rec := range out.Lock.References {
		st := RecordStatus{Record: rec}
		key := baseline.Key{Document: rec.Document, Text: rec.Text}
		doc := out.Documents[rec.Document]
		switch {
		case seen[key]:
		case doc == nil:
			seen[key] = true
			if out.tree != nil && out.tree.ExistsOnDisk(rec.Document) {
				st.Appears, st.Suppressed = true, true
			}
		case !cfg.InlineReferences(rec.Document):
			seen[key] = true
			st.Appears, st.Suppressed = true, true
		default:
			seen[key] = true
			for _, sp := range doc.CodeSpans {
				if sp.Text != rec.Text {
					continue
				}
				st.Appears = true
				if spanSuppressed(doc, cfg, sp) {
					st.Suppressed = true
					continue
				}
				st.Suppressed, st.Line = false, sp.Line
				break
			}
		}
		if st.Appears && !st.Suppressed {
			st.Gone, st.Incomplete = targetGone(out, rec)
			if st.Gone {
				st.Candidate = candidateFor(out, rec)
			}
			reportRecord(out, cfg, &st)
		}
		out.Records = append(out.Records, st)
	}
}

// targetGone reports whether the recorded target is missing. A target that is
// now excluded from the scan is not missing; a symbol whose analyzer did not
// complete is neither missing nor present.
func targetGone(out *Output, rec baseline.Reference) (gone, incomplete bool) {
	if rec.Kind == baseline.KindPath {
		if out.Index.HasPath(rec.Target) || out.Index.IsExcluded(rec.Target) {
			return false, false
		}
		return true, false
	}
	if _, ok := out.Index.Symbol(rec.Target); ok {
		return false, false
	}
	lang, _, _ := strings.Cut(rec.Target, ":")
	if out.Index.Status(lang) != analyzer.StatusComplete {
		return false, true
	}
	return true, false
}

// candidateFor returns the unique target the text of a record resolves to
// now, when it is of the record's kind and differs from the recorded target.
func candidateFor(out *Output, rec baseline.Reference) *reference.Target {
	c := reference.Classify(rec.Text, rec.Document, out.Index)
	if c.Form == reference.FormNone || c.Skip != "" {
		return nil
	}
	res := reference.Resolve(c, rec.Document, out.Index)
	if res.State != reference.StateResolved {
		return nil
	}
	t := res.Targets[0]
	if (t.ID != "") != (rec.Kind == baseline.KindSymbol) || candidateName(t) == rec.Target {
		return nil
	}
	return &t
}

func reportRecord(out *Output, cfg *config.Config, st *RecordStatus) {
	if !st.Gone && !st.Incomplete {
		return
	}
	rec := st.Record
	out.blocking.add(rec.Document, st.Line)
	form := ""
	if c := reference.Classify(rec.Text, rec.Document, out.Index); c.Skip == "" {
		form = c.Form
	}
	if form == reference.FormNone || form == "" {
		form = ""
		if rec.Kind == baseline.KindPath {
			form = reference.FormPath
		}
	}
	d := diag.Diagnostic{
		Document:       &diag.Location{Path: rec.Document, Line: st.Line},
		Reference:      &diag.Reference{Text: rec.Text, Form: form, Provenance: "discovered", Recorded: true},
		RecordedTarget: rec.Target,
		Detail:         []string{"Recorded target: " + rec.Target},
	}
	if st.Incomplete {
		d.Rule = diag.AnalysisIncomplete
		lang, _, _ := strings.Cut(rec.Target, ":")
		d.Message = fmt.Sprintf("Recorded reference `%s` cannot be checked: the analysis of %s code is incomplete.", rec.Text, lang)
	} else {
		d.Rule = diag.BrokenReference
		d.Message = fmt.Sprintf("Recorded reference `%s` no longer resolves.", rec.Text)
		if st.Candidate != nil {
			d.Candidates = []string{candidateName(*st.Candidate)}
			d.Detail = append(d.Detail, fmt.Sprintf("Candidate: %s; run stumble record --update %s to retarget.",
				candidateLabel(*st.Candidate), rec.Document))
		}
	}
	d.Severity = cfg.Severity(d.Rule)
	if d.Severity == diag.Off {
		return
	}
	out.Report.Diagnostics = append(out.Report.Diagnostics, d)
}
