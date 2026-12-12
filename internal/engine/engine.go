// Package engine turns analysis into diagnostics. It is the single place
// every command goes through, so a run means the same everywhere. It must not
// import a concrete analyzer package.
package engine

import (
	"fmt"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/shutx-net/stumble/internal/config"
	"github.com/shutx-net/stumble/internal/diag"
	"github.com/shutx-net/stumble/internal/markdown"
	"github.com/shutx-net/stumble/internal/repo"
)

var schemeRe = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9+.-]*:`)

// Run scans the repository under root and checks the relative links of every
// document. It never writes a file.
func Run(root string, cfg *config.Config) (*diag.Report, error) {
	tree, err := repo.Scan(root, cfg)
	if err != nil {
		return nil, fmt.Errorf("scan repository: %w", err)
	}
	report := &diag.Report{}
	docs := &docCache{tree: tree, parsed: map[string]*markdown.Document{}}
	for _, docPath := range tree.Documents {
		src, err := tree.ReadFile(docPath)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", docPath, err)
		}
		doc := markdown.Parse(docPath, src)
		docs.parsed[docPath] = doc
		checkLinks(doc, docs, cfg, report)
	}
	report.Sort()
	return report, nil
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

func checkLinks(doc *markdown.Document, docs *docCache, cfg *config.Config, report *diag.Report) {
	severity := cfg.Severity(diag.BrokenReference)
	// Identical broken destinations in one document become one diagnostic.
	byDest := map[string][]int{}
	anchorIn := map[string]string{} // broken-anchor destination -> file searched
	var order []string
	for _, l := range doc.Links {
		outcome, anchorFile := resolveLink(doc.Path, l.Dest, l.IsAutoLink, docs)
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
