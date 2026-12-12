// Package engine turns analysis into diagnostics. It is the single place
// every command goes through, so a run means the same everywhere. It must not
// import a concrete analyzer package.
package engine

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/shutx-net/stumble/internal/analyzer"
	"github.com/shutx-net/stumble/internal/baseline"
	"github.com/shutx-net/stumble/internal/config"
	"github.com/shutx-net/stumble/internal/diag"
	"github.com/shutx-net/stumble/internal/index"
	"github.com/shutx-net/stumble/internal/links"
	"github.com/shutx-net/stumble/internal/markdown"
	"github.com/shutx-net/stumble/internal/repo"
)

var schemeRe = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9+.-]*:`)

// Option configures a run.
type Option func(*options)

type options struct {
	registry *analyzer.Registry
}

// WithRegistry sets the analyzers of the run. Without it no analyzer runs.
// The engine knows analyzers only through the registry, never by package.
func WithRegistry(r *analyzer.Registry) Option {
	return func(o *options) { o.registry = r }
}

// Analysis is the outcome of the analyzers of one run. Later work items build
// the symbol index and the reference resolution on it.
type Analysis struct {
	Outcome analyzer.Outcome
	// Symbols holds the symbols of every analyzer that did not fail, sorted
	// by ID.
	Symbols []analyzer.Symbol
}

// Output is everything one run produces.
type Output struct {
	Report   *diag.Report
	Analysis Analysis
	// Index is the symbol and path index of the run.
	Index *index.Index
	// Documents holds the parsed documents by path.
	Documents map[string]*markdown.Document
	// References is the inline-code reference pass: every extracted
	// reference with its resolution, and the spans that were not checked.
	References References
	// Lock is the baseline.lock of the run, as read; the engine never writes it.
	Lock *baseline.Lock
	// Records is the judgment of every record of Lock, in file order.
	Records []RecordStatus
	// Links is the evaluation of every link of links.toml, in file order.
	Links []*LinkEval
	// Files lists the scanned files of the repository, sorted.
	Files []string

	tree *repo.Tree
	// blocking holds the lines of references that are broken or cannot be
	// checked, collected before severities are applied.
	blocking brokenLines
}

// Run scans the repository under root and checks the relative links of every
// document. It never writes a file.
func Run(root string, cfg *config.Config, opts ...Option) (*diag.Report, error) {
	out, err := Execute(root, cfg, opts...)
	if err != nil {
		return nil, err
	}
	return out.Report, nil
}

// Execute is Run that also returns the analysis. A failed analyzer configured
// with required = true is a run error, whatever the severities say.
func Execute(root string, cfg *config.Config, opts ...Option) (*Output, error) {
	var o options
	for _, opt := range opts {
		opt(&o)
	}
	tree, err := repo.Scan(root, cfg)
	if err != nil {
		return nil, fmt.Errorf("scan repository: %w", err)
	}
	lock, err := baseline.Read(root)
	if err != nil {
		return nil, err
	}
	recorded := lock.Index()
	explicit, err := links.Load(root)
	if err != nil {
		return nil, err
	}
	report := &diag.Report{}
	out := &Output{Report: report, Lock: lock, Files: tree.Files, tree: tree, blocking: brokenLines{}}
	if o.registry != nil {
		settings := make(map[string]analyzer.Setting, len(cfg.Analyzers))
		for name, a := range cfg.Analyzers {
			settings[name] = analyzer.Setting{Mode: a.Mode, Required: a.Required}
		}
		out.Analysis.Outcome = o.registry.Run(context.Background(), os.DirFS(root), tree.Files, settings)
		if err := requiredFailure(out.Analysis.Outcome); err != nil {
			return nil, err
		}
		reportAnalysis(&out.Analysis, cfg, report)
	}
	out.Index = index.Build(tree, languageResults(out.Analysis.Outcome))
	docs := &docCache{tree: tree, parsed: map[string]*markdown.Document{}}
	out.Documents = map[string]*markdown.Document{}
	for _, docPath := range tree.Documents {
		src, err := tree.ReadFile(docPath)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", docPath, err)
		}
		doc := markdown.Parse(docPath, src)
		if !cfg.InlineReferences(docPath) {
			// Inline code is not extracted: it is neither checked nor counted.
			doc.CodeSpans = nil
		}
		docs.parsed[docPath] = doc
		out.Documents[docPath] = doc
		checkLinks(doc, docs, cfg, report, out.blocking)
		checkReferences(doc, out.Index, cfg, recorded, report, &out.References, out.blocking)
	}
	sortReferences(out.References.All)
	judgeRecords(out, cfg)
	trackLinks(out, cfg, explicit)
	report.Sort()
	return out, nil
}

// languageResults keys the analyzer results by language scheme, the form the
// index takes them in.
func languageResults(out analyzer.Outcome) map[string]analyzer.Result {
	results := map[string]analyzer.Result{}
	for _, r := range out.Runs {
		for _, lang := range r.Info.Languages {
			results[lang] = r.Result
		}
	}
	return results
}

// requiredFailure returns an error for the first analyzer that is configured
// as required and failed.
func requiredFailure(out analyzer.Outcome) error {
	for _, r := range out.Runs {
		if r.Required && r.Status == analyzer.StatusFailed {
			reason := "no reason given"
			if len(r.Result.Diagnostics) > 0 {
				reason = r.Result.Diagnostics[0].Message
			}
			return fmt.Errorf("required analyzer %q failed: %s", r.Info.Name, reason)
		}
	}
	return nil
}

// maxListedPaths is the number of affected paths an ANALYSIS_INCOMPLETE
// diagnostic lists.
const maxListedPaths = 10

// reportAnalysis records the status of every analyzer, collects the symbols
// and turns every analysis that is not complete into ANALYSIS_INCOMPLETE. It
// never produces BROKEN_REFERENCE: an analysis that did not finish says
// nothing about whether a reference is broken.
func reportAnalysis(a *Analysis, cfg *config.Config, report *diag.Report) {
	severity := cfg.Severity(diag.AnalysisIncomplete)
	incomplete := func(name, message string, detail []string) {
		if severity == diag.Off {
			return
		}
		report.Diagnostics = append(report.Diagnostics, diag.Diagnostic{
			Rule:     diag.AnalysisIncomplete,
			Severity: severity,
			Message:  message,
			Analyzer: name,
			Detail:   detail,
		})
	}
	for _, r := range a.Outcome.Runs {
		name := r.Info.Name
		report.Analyzers = append(report.Analyzers, diag.AnalyzerStatus{Name: name, Mode: r.Mode, Status: r.Status})
		if r.PreciseFallback {
			incomplete(name, fmt.Sprintf("Analyzer %q: precise mode is not enabled; analyzed in syntactic mode.", name), nil)
		}
		switch r.Status {
		case analyzer.StatusPartial:
			incomplete(name, fmt.Sprintf("Analyzer %q returned partial results; some code is missing from the index.", name),
				problemLines(r.Result.Diagnostics))
		case analyzer.StatusFailed:
			incomplete(name, fmt.Sprintf("Analyzer %q failed; its code is missing from the index.", name),
				problemLines(r.Result.Diagnostics))
		}
		if r.Status != analyzer.StatusFailed {
			a.Symbols = append(a.Symbols, r.Result.Symbols...)
		}
	}
	for _, u := range a.Outcome.Unavailable {
		report.Analyzers = append(report.Analyzers, diag.AnalyzerStatus{Name: u.Name, Mode: u.Mode, Status: analyzer.StatusUnavailable})
		incomplete(u.Name, fmt.Sprintf("Analyzer %q is not available in this build.", u.Name), nil)
	}
	slices.SortFunc(a.Symbols, func(x, y analyzer.Symbol) int { return strings.Compare(x.ID, y.ID) })
}

// problemLines renders up to maxListedPaths analyzer diagnostics as detail
// lines.
func problemLines(ds []analyzer.Diagnostic) []string {
	var lines []string
	for i, d := range ds {
		if i == maxListedPaths {
			lines = append(lines, fmt.Sprintf("... and %d more.", len(ds)-maxListedPaths))
			break
		}
		if d.Path == "" {
			lines = append(lines, d.Message)
		} else {
			lines = append(lines, d.Path+": "+d.Message)
		}
	}
	return lines
}

// docCache parses link targets on demand so each Markdown file is parsed once.
type docCache struct {
	tree   *repo.Tree
	parsed map[string]*markdown.Document
}

func (c *docCache) get(p string) *markdown.Document {
	if d, ok := c.parsed[p]; ok {
		return d
	}
	var d *markdown.Document
	if src, err := c.tree.ReadFile(p); err == nil {
		d = markdown.Parse(p, src)
	}
	c.parsed[p] = d
	return d
}

type linkOutcome int

const (
	linkIgnored linkOutcome = iota
	linkURL
	linkOutside
	linkExcluded
	linkOK
	linkBroken
	linkBrokenAnchor
)

// resolveLink classifies a link destination written in the document docPath.
// For linkBrokenAnchor it also returns the file the anchor was looked up in.
func resolveLink(docPath, dest string, autoLink bool, docs *docCache) (linkOutcome, string) {
	tree := docs.tree
	if autoLink || strings.HasPrefix(dest, "//") || schemeRe.MatchString(dest) {
		return linkURL, ""
	}
	p := dest
	frag := ""
	if i := strings.IndexByte(p, '#'); i >= 0 {
		p, frag = p[:i], p[i+1:]
	}
	if i := strings.IndexByte(p, '?'); i >= 0 {
		p = p[:i]
	}
	if p == "" {
		// Same-document anchor, or an empty destination.
		if frag != "" {
			if d := docs.get(docPath); d != nil && !d.HasAnchor(frag) {
				return linkBrokenAnchor, docPath
			}
		}
		return linkIgnored, ""
	}
	if decoded, err := url.PathUnescape(p); err == nil {
		p = decoded
	}
	var target string
	if strings.HasPrefix(p, "/") {
		// Repository-root-relative; ".." cannot climb above the root.
		target = strings.TrimPrefix(path.Clean(p), "/")
	} else {
		target = path.Join(path.Dir(docPath), p)
		if target == ".." || strings.HasPrefix(target, "../") {
			return linkOutside, ""
		}
	}
	if target == "" {
		target = "."
	}
	if target != "." && tree.IsExcluded(target) {
		return linkExcluded, ""
	}
	if frag != "" && strings.EqualFold(path.Ext(target), ".md") && tree.HasFile(target) {
		if d := docs.get(target); d != nil && !d.HasAnchor(frag) {
			return linkBrokenAnchor, target
		}
	}
	if target == "." || tree.HasFile(target) || tree.HasDir(target) {
		return linkOK, ""
	}
	return linkBroken, ""
}

func checkLinks(doc *markdown.Document, docs *docCache, cfg *config.Config, report *diag.Report, blocking brokenLines) {
	severity := cfg.Severity(diag.BrokenReference)
	// Identical broken destinations in one document become one diagnostic.
	byDest := map[string][]int{}
	anchorIn := map[string]string{} // broken-anchor destination -> file searched
	var order []string
	for _, l := range doc.Links {
		outcome, anchorFile := resolveLink(doc.Path, l.Dest, l.IsAutoLink, docs)
		if doc.IgnoreFile || l.Suppressed || cfg.Ignored(doc.Path, l.Dest) {
			// A suppressed link is counted when it would have been checked;
			// URLs and skipped paths are dropped silently.
			if outcome == linkOK || outcome == linkBroken || outcome == linkBrokenAnchor {
				report.Suppressed++
			}
			continue
		}
		switch outcome {
		case linkURL:
			report.Skipped.URL++
		case linkOutside:
			report.Skipped.OutsideRepository++
		case linkExcluded:
			report.Skipped.Excluded++
		case linkBroken, linkBrokenAnchor:
			if outcome == linkBrokenAnchor {
				anchorIn[l.Dest] = anchorFile
			}
			if _, seen := byDest[l.Dest]; !seen {
				order = append(order, l.Dest)
			}
			byDest[l.Dest] = append(byDest[l.Dest], l.Line)
		}
	}
	for _, dest := range order {
		blocking.add(doc.Path, byDest[dest]...)
	}
	if severity == diag.Off {
		return
	}
	for _, dest := range order {
		lines := byDest[dest]
		slices.Sort(lines)
		lines = slices.Compact(lines)
		message := fmt.Sprintf("Link target `%s` does not exist.", dest)
		if file, ok := anchorIn[dest]; ok {
			_, frag, _ := strings.Cut(dest, "#")
			message = fmt.Sprintf("Anchor `#%s` not found in %s.", frag, file)
		}
		d := diag.Diagnostic{
			Rule:     diag.BrokenReference,
			Severity: severity,
			Message:  message,
			Document: &diag.Location{Path: doc.Path, Line: lines[0]},
		}
		if len(lines) > 1 {
			d.Occurrences = lines[1:]
		}
		report.Diagnostics = append(report.Diagnostics, d)
	}
}

// spanSuppressed reports whether a code span is suppressed by a marker, an
// ignore-file marker or an [[ignore]] rule.
func spanSuppressed(doc *markdown.Document, cfg *config.Config, sp markdown.CodeSpan) bool {
	return doc.IgnoreFile || sp.Suppressed || cfg.Ignored(doc.Path, sp.Text)
}

// LinkTargetPath returns the repository path a Markdown link written in the
// document docPath points to, without fragment and query. ok is false for
// URLs, same-document anchors, empty destinations and paths outside the
// repository.
func LinkTargetPath(docPath, dest string) (target string, ok bool) {
	if strings.HasPrefix(dest, "//") || schemeRe.MatchString(dest) {
		return "", false
	}
	p := dest
	if i := strings.IndexByte(p, '#'); i >= 0 {
		p = p[:i]
	}
	if i := strings.IndexByte(p, '?'); i >= 0 {
		p = p[:i]
	}
	if p == "" {
		return "", false
	}
	if decoded, err := url.PathUnescape(p); err == nil {
		p = decoded
	}
	if strings.HasPrefix(p, "/") {
		target = strings.TrimPrefix(path.Clean(p), "/")
	} else {
		target = path.Join(path.Dir(docPath), p)
		if target == ".." || strings.HasPrefix(target, "../") {
			return "", false
		}
	}
	return target, target != "" && target != "."
}
