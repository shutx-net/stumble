package markdown

import (
	"strings"

	"github.com/yuin/goldmark/ast"
)

// normalizer produces the normalized text a section fingerprint is computed
// from. It works on source lines (never on rendered output): line endings are
// already LF, trailing whitespace is stripped, the lines of a paragraph are
// joined with single spaces, runs of blank lines collapse to one, and code
// block content is kept line for line.
type normalizer struct {
	srcLines []string
	// cont maps a paragraph's second and later lines to their text.
	cont map[int]string
	// code marks lines inside code blocks, whose blank lines are kept.
	code map[int]bool
}

func newNormalizer(root ast.Node, src []byte, lines lineIndex, srcLines []string) *normalizer {
	n := &normalizer{srcLines: srcLines, cont: map[int]string{}, code: map[int]bool{}}
	_ = ast.Walk(root, func(c ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch c.(type) {
		case *ast.Paragraph, *ast.TextBlock:
			ls := c.Lines()
			for i := 1; i < ls.Len(); i++ {
				seg := ls.At(i)
				n.cont[lines.line(seg.Start)] = strings.TrimSpace(string(seg.Value(src)))
			}
		case *ast.FencedCodeBlock, *ast.CodeBlock:
			ls := c.Lines()
			for i := 0; i < ls.Len(); i++ {
				seg := ls.At(i)
				n.code[lines.line(seg.Start)] = true
			}
		}
		return ast.WalkContinue, nil
	})
	return n
}

// text returns the normalized text of the 1-based inclusive line range.
func (n *normalizer) text(start, end int) string {
	var out []string
	prevBlank := false
	for ln := start; ln <= end && ln <= len(n.srcLines); ln++ {
		if t, ok := n.cont[ln]; ok && len(out) > 0 {
			out[len(out)-1] += " " + t
			continue
		}
		s := strings.TrimRight(n.srcLines[ln-1], " \t\r")
		if s == "" {
			if !n.code[ln] {
				if prevBlank || len(out) == 0 {
					continue
				}
				prevBlank = true
			} else {
				prevBlank = false
			}
			out = append(out, "")
			continue
		}
		prevBlank = false
		out = append(out, s)
	}
	for len(out) > 0 && out[len(out)-1] == "" {
		out = out[:len(out)-1]
	}
	return strings.Join(out, "\n")
}
