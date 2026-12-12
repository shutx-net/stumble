package markdown

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"unicode"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/util"
	"golang.org/x/text/unicode/norm"
)

// SlugRuleVersion is the version of the slug rule implemented by Slug.
const SlugRuleVersion = 1

// Slug turns heading text into a slug (docs/init-plan.md section 5.1): NFC,
// Unicode lowercase, every character that is not a letter, mark, number,
// connector punctuation, space or "-" removed, then each space replaced by
// "-" (without collapsing). This is GitHub's rule.
func Slug(text string) string {
	text = strings.ToLower(norm.NFC.String(strings.TrimSpace(text)))
	var b strings.Builder
	for _, r := range text {
		switch {
		case r == ' ' || r == '\t':
			b.WriteByte('-')
		case r == '-', unicode.IsLetter(r), unicode.IsMark(r), unicode.IsNumber(r), unicode.Is(unicode.Pc, r):
			b.WriteRune(r)
		}
	}
	return b.String()
}

// HeadingText returns the plain text of a heading: code span text, link text
// and image alt text are kept, raw inline HTML is dropped.
func HeadingText(n ast.Node, src []byte) string {
	var b strings.Builder
	writeInlineText(&b, n, src)
	return strings.TrimSpace(b.String())
}

func writeInlineText(b *strings.Builder, n ast.Node, src []byte) {
	for c := n.FirstChild(); c != nil; c = c.NextSibling() {
		switch c := c.(type) {
		case *ast.Text:
			b.WriteString(string(util.ResolveEntityNames(util.UnescapePunctuations(c.Segment.Value(src)))))
			if c.SoftLineBreak() || c.HardLineBreak() {
				b.WriteByte(' ')
			}
		case *ast.String:
			b.Write(c.Value)
		case *ast.CodeSpan:
			for t := c.FirstChild(); t != nil; t = t.NextSibling() {
				if t, ok := t.(*ast.Text); ok {
					b.Write(t.Segment.Value(src))
				}
			}
		case *ast.AutoLink:
			b.Write(c.Label(src))
		case *ast.RawHTML:
			// dropped
		default:
			writeInlineText(b, c, src)
		}
	}
}

// htmlAnchorRe finds id="..." and name="..." attributes in raw HTML.
var htmlAnchorRe = regexp.MustCompile(`(?i)[\s"'](?:id|name)\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'<>=` + "`" + `]+))`)

// Anchors returns the anchors a link fragment can match in doc: GitHub-style
// heading anchors (repeats get -1, -2, ... in document order) and the
// id/name attributes of raw HTML. Keys are NFC-normalized.
func Anchors(doc *Document) map[string]bool {
	return doc.anchors
}

func computeAnchors(root ast.Node, src []byte) map[string]bool {
	anchors := map[string]bool{}
	seen := map[string]int{}
	addHTML := func(raw []byte) {
		for _, m := range htmlAnchorRe.FindAllSubmatch(raw, -1) {
			for _, g := range m[1:] {
				if len(g) > 0 {
					anchors[norm.NFC.String(string(g))] = true
				}
			}
		}
	}
	_ = ast.Walk(root, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch n := n.(type) {
		case *ast.Heading:
			slug := Slug(HeadingText(n, src))
			if slug == "" {
				break
			}
			name := slug
			if k := seen[slug]; k > 0 {
				name = fmt.Sprintf("%s-%d", slug, k)
			}
			seen[slug]++
			anchors[name] = true
		case *ast.HTMLBlock:
			lines := n.Lines()
			for i := 0; i < lines.Len(); i++ {
				seg := lines.At(i)
				addHTML(seg.Value(src))
			}
			if n.HasClosure() {
				addHTML(n.ClosureLine.Value(src))
			}
		case *ast.RawHTML:
			for i := 0; i < n.Segments.Len(); i++ {
				seg := n.Segments.At(i)
				addHTML(seg.Value(src))
			}
		}
		return ast.WalkContinue, nil
	})
	return anchors
}

// HasAnchor reports whether the link fragment frag (as written in a link)
// matches an anchor of the document: it is percent-decoded and NFC-normalized,
// then matched exactly and, failing that, case-insensitively.
func (d *Document) HasAnchor(frag string) bool {
	if decoded, err := url.PathUnescape(frag); err == nil {
		frag = decoded
	}
	frag = norm.NFC.String(frag)
	if d.anchors[frag] {
		return true
	}
	lower := strings.ToLower(frag)
	for a := range d.anchors {
		if strings.ToLower(a) == lower {
			return true
		}
	}
	return false
}
