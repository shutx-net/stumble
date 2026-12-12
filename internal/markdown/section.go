package markdown

import (
	"errors"
	"regexp"
	"strconv"
	"strings"

	"github.com/yuin/goldmark/ast"
	"golang.org/x/text/unicode/norm"

	"github.com/shutx-net/stumble/internal/fingerprint"
)

// Section is a heading-based part of a document. Its text runs from its
// heading line to the line before the next heading of any level, so child
// sections are not part of their parent.
type Section struct {
	// ID is Path + "#" + the slugs of the heading and its ancestors joined
	// by "/". The preamble (text before the first heading) has ID == Path.
	ID   string
	Path string
	// Slugs holds the slugs from the top-level ancestor down to this heading.
	Slugs []string
	Title string
	// Level is the heading level (1-6); 0 for the preamble.
	Level int
	// StartLine and EndLine are 1-based and inclusive. A section with no
	// lines (an empty preamble) has EndLine == StartLine-1.
	StartLine, EndLine int
	// Trackable is false when the section cannot be told apart reliably: its
	// slug is empty, a sibling has the same slug, or an ancestor is untrackable.
	Trackable bool
	// Digest is the section fingerprint of the normalized source text.
	Digest string
	// Text is that normalized source text.
	Text string
}

// Errors returned by FindSection.
var (
	ErrSectionNotFound = errors.New("section not found")
	ErrUntrackable     = errors.New("section cannot be identified uniquely")
)

// Sections returns the sections of the document in source order. The first
// one is always the preamble.
func (d *Document) Sections() []*Section { return d.sections }

// FindSection returns the section with the given full ID. A section that is
// not trackable (duplicate or empty slug) is reported as ErrUntrackable.
func (d *Document) FindSection(id string) (*Section, error) {
	var found []*Section
	for _, s := range d.sections {
		if s.ID == id {
			found = append(found, s)
		}
	}
	switch {
	case len(found) == 0:
		return nil, ErrSectionNotFound
	case len(found) > 1 || !found[0].Trackable:
		return nil, ErrUntrackable
	}
	return found[0], nil
}

// ResolveShort returns every section matched by a short-form reference
// "path#a/b": those of this document whose slug path ends with the segments
// a/b. A reference is usable only when exactly one section is returned and it
// is trackable. A reference that is just the document path returns the
// preamble.
func (d *Document) ResolveShort(ref string) []*Section {
	p, frag, hasFrag := strings.Cut(ref, "#")
	if p != d.Path {
		return nil
	}
	if !hasFrag || frag == "" {
		return []*Section{d.sections[0]}
	}
	want := strings.Split(norm.NFC.String(frag), "/")
	var out []*Section
	for _, s := range d.sections[1:] {
		n := len(s.Slugs)
		if n < len(want) {
			continue
		}
		match := true
		for i, w := range want {
			if s.Slugs[n-len(want)+i] != w {
				match = false
				break
			}
		}
		if match {
			out = append(out, s)
		}
	}
	return out
}

var atxHeadingRe = regexp.MustCompile(`^ {0,3}#{1,6}([ \t]|$)`)

type headingInfo struct {
	node  *ast.Heading
	line  int
	slug  string
	level int
}

func buildSections(root ast.Node, path string, src []byte, lines lineIndex) []*Section {
	srcLines := strings.Split(string(src), "\n")
	total := len(srcLines)
	if total > 0 && srcLines[total-1] == "" {
		total-- // the final newline does not start another line
	}

	var heads []headingInfo
	prevLast := 0
	for c := root.FirstChild(); c != nil; c = c.NextSibling() {
		if h, ok := c.(*ast.Heading); ok {
			line := 0
			if h.Lines().Len() > 0 {
				line = lines.line(h.Lines().At(0).Start)
			} else {
				// An empty ATX heading has no text segment: find its line
				// after the previous block.
				line = prevLast + 1
				for line < total && !atxHeadingRe.MatchString(srcLines[line-1]) {
					line++
				}
			}
			heads = append(heads, headingInfo{node: h, line: line, slug: Slug(HeadingText(h, src)), level: h.Level})
		}
		prevLast = max(prevLast, lastLine(c, lines))
	}

	nz := newNormalizer(root, src, lines, srcLines)
	mk := func(start, end int) (digest, text string) {
		text = nz.text(start, end)
		return fingerprint.Digest("stumble-section-v"+strconv.Itoa(fingerprint.SchemaVersion), []byte(text)), text
	}

	firstEnd := total
	if len(heads) > 0 {
		firstEnd = heads[0].line - 1
	}
	preDigest, preText := mk(1, firstEnd)
	sections := []*Section{{
		ID: path, Path: path, StartLine: 1, EndLine: firstEnd, Trackable: true, Digest: preDigest, Text: preText,
	}}

	type frame struct {
		level int
		slugs []string
	}
	var stack []frame
	keyCount := map[string]int{}
	slugsOf := make([][]string, len(heads))
	for i, h := range heads {
		for len(stack) > 0 && stack[len(stack)-1].level >= h.level {
			stack = stack[:len(stack)-1]
		}
		var slugs []string
		if len(stack) > 0 {
			slugs = append(slugs, stack[len(stack)-1].slugs...)
		}
		slugs = append(slugs, h.slug)
		slugsOf[i] = slugs
		keyCount[strings.Join(slugs, "/")]++
		stack = append(stack, frame{h.level, slugs})
	}

	// Second pass: duplicates make a section and all its descendants untrackable.
	untrackable := make([]bool, len(heads))
	stack2 := []int{}
	for i, h := range heads {
		for len(stack2) > 0 && heads[stack2[len(stack2)-1]].level >= h.level {
			stack2 = stack2[:len(stack2)-1]
		}
		bad := h.slug == "" || keyCount[strings.Join(slugsOf[i], "/")] > 1
		if len(stack2) > 0 && untrackable[stack2[len(stack2)-1]] {
			bad = true
		}
		untrackable[i] = bad
		stack2 = append(stack2, i)
	}

	for i, h := range heads {
		end := total
		if i+1 < len(heads) {
			end = heads[i+1].line - 1
		}
		digest, text := mk(h.line, end)
		sections = append(sections, &Section{
			ID:        path + "#" + strings.Join(slugsOf[i], "/"),
			Path:      path,
			Slugs:     slugsOf[i],
			Title:     HeadingText(h.node, src),
			Level:     h.level,
			StartLine: h.line,
			EndLine:   end,
			Trackable: !untrackable[i],
			Digest:    digest,
			Text:      text,
		})
	}
	return sections
}

// lastLine returns the last source line covered by the text segments of n and
// its descendants (0 if there are none).
func lastLine(n ast.Node, lines lineIndex) int {
	last := 0
	_ = ast.Walk(n, func(c ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering || c.Type() != ast.TypeBlock {
			return ast.WalkContinue, nil
		}
		if ls := c.Lines(); ls != nil && ls.Len() > 0 {
			last = max(last, lines.line(max(ls.At(ls.Len()-1).Stop-1, 0)))
		}
		if h, ok := c.(*ast.HTMLBlock); ok && h.HasClosure() {
			last = max(last, lines.line(max(h.ClosureLine.Stop-1, 0)))
		}
		return ast.WalkContinue, nil
	})
	return last
}
