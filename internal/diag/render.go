package diag

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/shutx-net/stumble/internal/version"
)

// SchemaVersion is the schema_version of the JSON output (init-plan §13.1).
const SchemaVersion = 1

func plural(n int, singular string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, singular)
	}
	return fmt.Sprintf("%d %ss", n, singular)
}

func location(d *Diagnostic) string {
	if d.Link != "" {
		return d.Link
	}
	if d.Document == nil {
		if d.Analyzer != "" {
			return "analyzer " + d.Analyzer
		}
		return ""
	}
	if d.Document.Section != "" {
		// A diagnostic of a section (a group of links) has no single line.
		return d.Document.Section
	}
	if d.Document.Line > 0 {
		return fmt.Sprintf("%s:%d", d.Document.Path, d.Document.Line)
	}
	return d.Document.Path
}

func lineList(lines []int) string {
	parts := make([]string, len(lines))
	for i, l := range lines {
		parts[i] = fmt.Sprint(l)
	}
	return strings.Join(parts, ", ")
}

// Summary returns the summary line of the human output.
func (r *Report) Summary() string {
	e, w, n := r.Counts()
	return fmt.Sprintf("%s, %s, %s; %d suppressed, %d skipped, %s",
		plural(e, "error"), plural(w, "warning"), plural(n, "notice"),
		r.Suppressed, r.Skipped.Total(), plural(r.UnreportedBare.Total(), "unreported bare identifier"))
}

// RenderText writes the human output (init-plan §12.1).
func RenderText(w io.Writer, r *Report) error {
	var b strings.Builder
	writeDiagnostics(&b, r.Diagnostics)
	if len(r.Diagnostics) == 0 {
		b.WriteString("No problems found.\n\n")
	}
	b.WriteString(r.Summary())
	b.WriteByte('\n')
	_, err := io.WriteString(w, b.String())
	return err
}

// RenderDiagnostics writes the diagnostics in the form of RenderText, without
// the summary line, each followed by a blank line.
func RenderDiagnostics(w io.Writer, ds []Diagnostic) error {
	var b strings.Builder
	writeDiagnostics(&b, ds)
	_, err := io.WriteString(w, b.String())
	return err
}

func writeDiagnostics(b *strings.Builder, ds []Diagnostic) {
	for i := range ds {
		d := &ds[i]
		line := fmt.Sprintf("%-8s%-16s  %s", d.Severity.Label(), d.Rule, location(d))
		b.WriteString(strings.TrimRight(line, " "))
		b.WriteByte('\n')
		details := []string{d.Message}
		details = append(details, d.Detail...)
		if len(d.Occurrences) > 0 {
			word := "lines"
			if len(d.Occurrences) == 1 {
				word = "line"
			}
			details = append(details, "Also at "+word+" "+lineList(d.Occurrences)+".")
		}
		for _, text := range details {
			b.WriteString("        ")
			b.WriteString(text)
			b.WriteByte('\n')
		}
		b.WriteByte('\n')
	}
}

type jsonTool struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

type jsonSkipped struct {
	OutsideRepository int `json:"outside_repository"`
	URL               int `json:"url"`
	Excluded          int `json:"excluded"`
}

type jsonUnreportedBare struct {
	Ambiguous  int `json:"ambiguous"`
	Unresolved int `json:"unresolved"`
}

type jsonSummary struct {
	Errors                    int                `json:"errors"`
	Warnings                  int                `json:"warnings"`
	Notices                   int                `json:"notices"`
	Suppressed                int                `json:"suppressed"`
	Skipped                   jsonSkipped        `json:"skipped"`
	UnreportedBareIdentifiers jsonUnreportedBare `json:"unreported_bare_identifiers"`
}

type jsonReport struct {
	SchemaVersion int              `json:"schema_version"`
	Tool          jsonTool         `json:"tool"`
	Summary       jsonSummary      `json:"summary"`
	Analyzers     []AnalyzerStatus `json:"analyzers"`
	Diagnostics   []Diagnostic     `json:"diagnostics"`
}

// RenderJSON writes the JSON output of schema_version 1 (init-plan §13.1).
func RenderJSON(w io.Writer, r *Report) error {
	e, wn, n := r.Counts()
	out := jsonReport{
		SchemaVersion: SchemaVersion,
		Tool:          jsonTool{Name: "stumble", Version: version.Version},
		Summary: jsonSummary{
			Errors:     e,
			Warnings:   wn,
			Notices:    n,
			Suppressed: r.Suppressed,
			Skipped: jsonSkipped{
				OutsideRepository: r.Skipped.OutsideRepository,
				URL:               r.Skipped.URL,
				Excluded:          r.Skipped.Excluded,
			},
			UnreportedBareIdentifiers: jsonUnreportedBare{
				Ambiguous:  r.UnreportedBare.Ambiguous,
				Unresolved: r.UnreportedBare.Unresolved,
			},
		},
		Analyzers:   r.Analyzers,
		Diagnostics: r.Diagnostics,
	}
	if out.Analyzers == nil {
		out.Analyzers = []AnalyzerStatus{}
	}
	if out.Diagnostics == nil {
		out.Diagnostics = []Diagnostic{}
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(out); err != nil {
		return err
	}
	_, err := w.Write(buf.Bytes())
	return err
}
