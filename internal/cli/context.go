package cli

import (
	"bytes"
	"cmp"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/shutx-net/stumble/internal/analyzer"
	"github.com/shutx-net/stumble/internal/config"
	"github.com/shutx-net/stumble/internal/diag"
	"github.com/shutx-net/stumble/internal/engine"
	"github.com/shutx-net/stumble/internal/markdown"
	"github.com/shutx-net/stumble/internal/reference"
)

const contextUsage = "stumble context <path-or-symbol-id>... [--format text|json]"

// Relation kinds of `context` (init-plan section 13.2).
const (
	relDescribes  = "describes"
	relReferences = "references"
	relLink       = "link"
)

// ctxRelation is how a section relates to the queried code.
type ctxRelation struct {
	Kind   string   `json:"kind"`
	Link   string   `json:"link,omitempty"`
	Text   string   `json:"text,omitempty"`
	Line   int      `json:"line"`
	Target string   `json:"target"`
	Watch  []string `json:"watch,omitempty"`
}

type ctxSection struct {
	ID        string        `json:"id"`
	Path      string        `json:"path"`
	StartLine int           `json:"start_line"`
	EndLine   int           `json:"end_line"`
	Relations []ctxRelation `json:"relations"`
}

type ctxResult struct {
	SchemaVersion int               `json:"schema_version"`
	Query         []string          `json:"query"`
	Sections      []*ctxSection     `json:"sections"`
	Diagnostics   []diag.Diagnostic `json:"diagnostics"`
}

// runContext prints the sections and diagnostics related to files or symbols.
// It writes no file.
func runContext(env Env, root string, args []string) int {
	flags := flag.NewFlagSet("context", flag.ContinueOnError)
	format := flags.String("format", "text", "output format: text or json")
	pos, code, done := parseFlags(env, flags, contextUsage, args)
	if done {
		return code
	}
	if len(pos) == 0 {
		return usageError(env, contextUsage, "name at least one source file or symbol ID")
	}
	if *format != "text" && *format != "json" {
		return usageError(env, contextUsage, "unknown format \""+*format+"\" (want text or json)")
	}
	cfg, err := config.Load(root)
	if err != nil {
		return fail(env, "%v", err)
	}
	reg, err := env.registry()
	if err != nil {
		return fail(env, "%v", err)
	}
	out, err := engine.Execute(root, cfg, engine.WithRegistry(reg))
	if err != nil {
		return fail(env, "%v", err)
	}
	q, err := resolveQuery(root, out, pos)
	if err != nil {
		return fail(env, "%v", err)
	}
	res := buildContext(out, cfg, q)
	var buf bytes.Buffer
	if *format == "json" {
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		enc.SetIndent("", "  ")
		err = enc.Encode(res)
	} else {
		err = renderContext(&buf, res)
	}
	if err == nil {
		_, err = env.Stdout.Write(buf.Bytes())
	}
	if err != nil {
		return fail(env, "write output: %v", err)
	}
	return 0
}

// ctxQuery is the code a context run asks about.
type ctxQuery struct {
	args  []string
	files map[string]bool
	syms  map[string]bool
}

func (q *ctxQuery) matches(target string) bool {
	return q.files[target] || q.syms[target]
}

// resolveQuery turns the arguments into scanned files and known symbols. A
// file also brings the symbols defined in it.
func resolveQuery(root string, out *engine.Output, args []string) (*ctxQuery, error) {
	q := &ctxQuery{files: map[string]bool{}, syms: map[string]bool{}}
	for _, arg := range args {
		p := arg
		if filepath.IsAbs(p) {
			if rel, err := filepath.Rel(root, p); err == nil {
				p = rel
			}
		}
		p = path.Clean(filepath.ToSlash(p))
		switch {
		case out.Index.HasFile(p):
			arg = p
			q.files[p] = true
			for i := range out.Analysis.Symbols {
				s := &out.Analysis.Symbols[i]
				if slices.ContainsFunc(s.Definitions, func(d analyzer.Definition) bool { return d.Path == p }) {
					q.syms[s.ID] = true
				}
			}
		default:
			if _, ok := out.Index.Symbol(arg); !ok {
				return nil, fmt.Errorf("%q is neither a scanned file of the repository nor a known symbol ID", arg)
			}
			q.syms[arg] = true
		}
		if !slices.Contains(q.args, arg) {
			q.args = append(q.args, arg)
		}
	}
	return q, nil
}

// sectionAtLine returns the section of the document that contains the line.
func sectionAtLine(doc *markdown.Document, line int) *markdown.Section {
	var found *markdown.Section
	for _, s := range doc.Sections() {
		if s.StartLine > line {
			break
		}
		found = s
	}
	return found
}

func buildContext(out *engine.Output, cfg *config.Config, q *ctxQuery) *ctxResult {
	byKey := map[string]*ctxSection{}
	seen := map[string]bool{}
	add := func(sec *markdown.Section, rel ctxRelation) {
		if sec == nil {
			return
		}
		key := fmt.Sprintf("%s\x00%s\x00%s\x00%s\x00%s", sec.Path, sec.ID, rel.Kind, rel.Text+"\x00"+rel.Link, rel.Target)
		if seen[key+fmt.Sprint(rel.Line)] {
			return
		}
		seen[key+fmt.Sprint(rel.Line)] = true
		skey := fmt.Sprintf("%s\x00%d", sec.ID, sec.StartLine)
		cs := byKey[skey]
		if cs == nil {
			cs = &ctxSection{ID: sec.ID, Path: sec.Path, StartLine: sec.StartLine, EndLine: sec.EndLine, Relations: []ctxRelation{}}
			byKey[skey] = cs
		}
		cs.Relations = append(cs.Relations, rel)
	}

	// Inline references that resolve to the queried code now.
	for _, r := range out.References.All {
		if r.State != reference.StateResolved || len(r.Targets) == 0 {
			continue
		}
		target := candidateTarget(r.Targets[0])
		if !q.matches(target) {
			continue
		}
		doc := out.Documents[r.Document]
		for _, line := range r.Lines {
			add(sectionAtLine(doc, line), ctxRelation{Kind: relReferences, Text: r.Text, Line: line, Target: target})
		}
	}
	// Recorded references, wherever the text resolves now.
	for _, st := range out.Records {
		if !st.Appears || !q.matches(st.Record.Target) {
			continue
		}
		doc := out.Documents[st.Record.Document]
		if doc == nil {
			// Kept record of a document that is not scanned.
			continue
		}
		for _, sp := range doc.CodeSpans {
			if sp.Text != st.Record.Text || doc.IgnoreFile || sp.Suppressed || cfg.Ignored(doc.Path, sp.Text) {
				continue
			}
			add(sectionAtLine(doc, sp.Line), ctxRelation{Kind: relReferences, Text: sp.Text, Line: sp.Line, Target: st.Record.Target})
		}
	}
	// Markdown links to a queried file.
	for _, doc := range out.Documents {
		if doc.IgnoreFile {
			continue
		}
		for _, l := range doc.Links {
			if l.Suppressed || cfg.Ignored(doc.Path, l.Dest) {
				continue
			}
			target, ok := engine.LinkTargetPath(doc.Path, l.Dest)
			if !ok || !q.files[target] {
				continue
			}
			add(sectionAtLine(doc, l.Line), ctxRelation{Kind: relLink, Text: l.Dest, Line: l.Line, Target: target})
		}
	}
	// links.toml links to a queried symbol.
	linkIDs := map[string]bool{}
	for _, ev := range out.Links {
		if ev.Section == nil || !q.matches(ev.Link.Target) {
			continue
		}
		linkIDs[ev.Link.ID] = true
		add(ev.Section, ctxRelation{Kind: relDescribes, Link: ev.Link.ID, Line: ev.Section.StartLine, Target: ev.Link.Target, Watch: ev.Link.Watch})
	}

	res := &ctxResult{SchemaVersion: diag.SchemaVersion, Query: q.args, Sections: []*ctxSection{}, Diagnostics: []diag.Diagnostic{}}
	sectionIDs := map[string]bool{}
	for _, cs := range byKey {
		slices.SortFunc(cs.Relations, func(a, b ctxRelation) int {
			return cmp.Or(cmp.Compare(a.Line, b.Line), cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.Text, b.Text),
				cmp.Compare(a.Link, b.Link), cmp.Compare(a.Target, b.Target))
		})
		res.Sections = append(res.Sections, cs)
		sectionIDs[cs.ID] = true
	}
	slices.SortFunc(res.Sections, func(a, b *ctxSection) int {
		return cmp.Or(cmp.Compare(a.Path, b.Path), cmp.Compare(a.StartLine, b.StartLine), cmp.Compare(a.ID, b.ID))
	})
	for i := range out.Report.Diagnostics {
		if d := &out.Report.Diagnostics[i]; diagnosticRelated(d, q, res.Sections, sectionIDs, linkIDs) {
			res.Diagnostics = append(res.Diagnostics, *d)
		}
	}
	return res
}

// candidateTarget is the symbol ID of a resolved target, or its path.
func candidateTarget(t reference.Target) string {
	if t.ID != "" {
		return t.ID
	}
	return t.Path
}

// diagnosticRelated reports whether a diagnostic concerns the queried code or
// one of the related sections or links.
func diagnosticRelated(d *diag.Diagnostic, q *ctxQuery, sections []*ctxSection, sectionIDs, linkIDs map[string]bool) bool {
	if d.Link != "" && linkIDs[d.Link] || slices.ContainsFunc(d.Links, func(id string) bool { return linkIDs[id] }) {
		return true
	}
	if d.Target != nil && (q.syms[d.Target.ID] || d.Target.ID == "" && q.files[d.Target.Path]) {
		return true
	}
	if d.RecordedTarget != "" && q.matches(d.RecordedTarget) {
		return true
	}
	if slices.ContainsFunc(d.Candidates, q.matches) {
		return true
	}
	loc := d.Document
	if loc == nil {
		return false
	}
	if q.files[loc.Path] || loc.Section != "" && sectionIDs[loc.Section] {
		return true
	}
	lines := append([]int{loc.Line}, d.Occurrences...)
	return slices.ContainsFunc(sections, func(s *ctxSection) bool {
		return s.Path == loc.Path && slices.ContainsFunc(lines, func(l int) bool { return l >= s.StartLine && l <= s.EndLine })
	})
}

func renderContext(w io.Writer, res *ctxResult) error {
	var b bytes.Buffer
	if len(res.Sections) == 0 {
		b.WriteString("No related sections.\n\n")
	}
	for _, s := range res.Sections {
		fmt.Fprintf(&b, "%s  (%s:%d-%d)\n", s.ID, s.Path, s.StartLine, s.EndLine)
		for _, r := range s.Relations {
			switch r.Kind {
			case relDescribes:
				fmt.Fprintf(&b, "  describes via link %s", r.Link)
				if len(r.Watch) > 0 {
					fmt.Fprintf(&b, " (watch: %s)", strings.Join(r.Watch, ", "))
				}
				b.WriteByte('\n')
			case relReferences:
				fmt.Fprintf(&b, "  references `%s` at line %d\n", r.Text, r.Line)
			default:
				fmt.Fprintf(&b, "  links to %s at line %d\n", r.Target, r.Line)
			}
		}
		b.WriteByte('\n')
	}
	b.WriteString("Diagnostics:\n")
	if len(res.Diagnostics) == 0 {
		b.WriteString("  none\n")
	} else if err := diag.RenderDiagnostics(&b, res.Diagnostics); err != nil {
		return err
	}
	_, err := w.Write(b.Bytes())
	return err
}
