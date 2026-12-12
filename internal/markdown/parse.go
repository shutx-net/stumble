// Package markdown parses documents with goldmark (CommonMark plus the GFM
// table and strikethrough extensions) and extracts what the checks need.
package markdown

import (
	"bytes"
	"sort"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/text"
)

// Link is a link or image destination found in a document.
type Link struct {
	// Dest is the destination as written (after Markdown unescaping, before
	// percent-decoding). Autolinks of the form <foo@bar> get a mailto: prefix.
	Dest string
	// Line is the 1-based line of the link text.
	Line    int
	IsImage bool
	// IsAutoLink marks <...> autolinks, which are always URLs.
	IsAutoLink bool
}

// Document is a parsed Markdown file.
type Document struct {
	Path  string
	Links []Link

	sections []*Section
	anchors  map[string]bool
}

var parser = goldmark.New(goldmark.WithExtensions(extension.Table, extension.Strikethrough)).Parser()

// Parse parses src. A leading YAML front matter block is blanked out (its
// lines are kept) so line numbers still refer to the original file.
func Parse(path string, src []byte) *Document {
	// Line endings are normalized first so offsets, line numbers and
	// fingerprints do not depend on CRLF or CR files.
	src = bytes.ReplaceAll(src, []byte("\r\n"), []byte("\n"))
	src = bytes.ReplaceAll(src, []byte("\r"), []byte("\n"))
	src = blankFrontMatter(src)
	lines := newLineIndex(src)
	root := parser.Parse(text.NewReader(src))
	doc := &Document{Path: path}
	autoFrom := 0 // autolinks have no text segment: search for them in document order
	_ = ast.Walk(root, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch n := n.(type) {
		case *ast.Link:
			doc.Links = append(doc.Links, Link{
				Dest: string(n.Destination),
				Line: lines.line(offsetOf(n, src)),
			})
		case *ast.Image:
			doc.Links = append(doc.Links, Link{
				Dest:    string(n.Destination),
				Line:    lines.line(offsetOf(n, src)),
				IsImage: true,
			})
		case *ast.AutoLink:
			dest := string(n.URL(src))
			off := offsetOf(n, src)
			if i := bytes.Index(src[max(off, autoFrom):], append(append([]byte("<"), n.Label(src)...), '>')); i >= 0 {
				off = max(off, autoFrom) + i
				autoFrom = off + 1
			}
			if n.AutoLinkType == ast.AutoLinkEmail {
				dest = "mailto:" + dest
			}
			doc.Links = append(doc.Links, Link{
				Dest:       dest,
				Line:       lines.line(off),
				IsAutoLink: true,
			})
		}
		return ast.WalkContinue, nil
	})
	doc.sections = buildSections(root, path, src, lines)
	doc.anchors = computeAnchors(root, src)
	return doc
}

// blankFrontMatter replaces a leading "---" ... "---" block with blank lines.
func blankFrontMatter(src []byte) []byte {
	first, rest, ok := bytes.Cut(src, []byte("\n"))
	if !ok || string(bytes.TrimRight(first, " \t\r")) != "---" {
		return src
	}
	offset := len(first) + 1
	for len(rest) > 0 {
		line, next, _ := bytes.Cut(rest, []byte("\n"))
		end := offset + len(line)
		if string(bytes.TrimRight(line, " \t\r")) == "---" {
			if end < len(src) {
				end++ // include the newline
			}
			out := make([]byte, 0, len(src))
			for _, b := range src[:end] {
				if b == '\n' {
					out = append(out, '\n')
				}
			}
			return append(out, src[end:]...)
		}
		offset = end + 1
		rest = next
	}
	return src
}

// offsetOf returns a byte offset inside the node: the start of its first text
// segment, or of its parent block when the node has no text of its own.
func offsetOf(n ast.Node, src []byte) int {
	if off, ok := firstText(n); ok {
		return off
	}
	if n.Type() == ast.TypeInline {
		for p := n.Parent(); p != nil; p = p.Parent() {
			if p.Type() == ast.TypeBlock {
				if lines := p.Lines(); lines != nil && lines.Len() > 0 {
					return lines.At(0).Start
				}
				break
			}
		}
	}
	return 0
}

func firstText(n ast.Node) (int, bool) {
	for c := n.FirstChild(); c != nil; c = c.NextSibling() {
		if t, ok := c.(*ast.Text); ok {
			return t.Segment.Start, true
		}
		if off, ok := firstText(c); ok {
			return off, true
		}
	}
	return 0, false
}

// lineIndex maps byte offsets to 1-based line numbers.
type lineIndex struct {
	newlines []int
}

func newLineIndex(src []byte) lineIndex {
	var idx lineIndex
	for i, b := range src {
		if b == '\n' {
			idx.newlines = append(idx.newlines, i)
		}
	}
	return idx
}

func (l lineIndex) line(offset int) int {
	return sort.SearchInts(l.newlines, offset) + 1
}
