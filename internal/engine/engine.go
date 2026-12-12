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
	for _, docPath := range tree.Documents {
		src, err := tree.ReadFile(docPath)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", docPath, err)
		}
		doc := markdown.Parse(docPath, src)
		checkLinks(doc, tree, cfg, report)
	}
	report.Sort()
	return report, nil
}

type linkOutcome int

const (
	linkIgnored linkOutcome = iota
	linkURL
	linkOutside
	linkExcluded
	linkOK
	linkBroken
)

// resolveLink classifies a link destination written in the document docPath.
func resolveLink(docPath, dest string, autoLink bool, tree *repo.Tree) linkOutcome {
	if autoLink || strings.HasPrefix(dest, "//") || schemeRe.MatchString(dest) {
		return linkURL
	}
	p := dest
	if i := strings.IndexByte(p, '#'); i >= 0 {
		p = p[:i]
	}
	if i := strings.IndexByte(p, '?'); i >= 0 {
		p = p[:i]
	}
	if p == "" {
		// Same-document anchor or empty destination (anchors: work item 2).
		return linkIgnored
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
			return linkOutside
		}
	}
	if target == "" {
		target = "."
	}
	if target != "." && tree.IsExcluded(target) {
		return linkExcluded
	}
	if target == "." || tree.HasFile(target) || tree.HasDir(target) {
		return linkOK
	}
	return linkBroken
}

func checkLinks(doc *markdown.Document, tree *repo.Tree, cfg *config.Config, report *diag.Report) {
	severity := cfg.Severity(diag.BrokenReference)
	// Identical broken destinations in one document become one diagnostic.
	byDest := map[string][]int{}
	var order []string
	for _, l := range doc.Links {
		switch resolveLink(doc.Path, l.Dest, l.IsAutoLink, tree) {
		case linkURL:
			report.Skipped.URL++
		case linkOutside:
			report.Skipped.OutsideRepository++
		case linkExcluded:
			report.Skipped.Excluded++
		case linkBroken:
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
		d := diag.Diagnostic{
			Rule:     diag.BrokenReference,
			Severity: severity,
			Message:  fmt.Sprintf("Link target `%s` does not exist.", dest),
			Document: &diag.Location{Path: doc.Path, Line: lines[0]},
		}
		if len(lines) > 1 {
			d.Occurrences = lines[1:]
		}
		report.Diagnostics = append(report.Diagnostics, d)
	}
}
