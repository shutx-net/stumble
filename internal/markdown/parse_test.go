package markdown

import (
	"fmt"
	"testing"
)

func summarize(d *Document) string {
	var s string
	for _, l := range d.Links {
		kind := "link"
		if l.IsImage {
			kind = "image"
		}
		if l.IsAutoLink {
			kind = "auto"
		}
		s += fmt.Sprintf("%s:%d:%s;", kind, l.Line, l.Dest)
	}
	return s
}

func TestParseLinks(t *testing.T) {
	tests := []struct {
		name, src, want string
	}{
		{"inline", "# T\n\nSee [a](a.md) and [b](b.md#x \"title\").\n", "link:3:a.md;link:3:b.md#x;"},
		{"multi-line paragraph", "first line\nsecond [a](a.md)\nthird [b](b.md)\n", "link:2:a.md;link:3:b.md;"},
		{"image and nested", "![alt](i.png)\n\n[![img](i.png)](p.md)\n", "image:1:i.png;link:3:p.md;image:3:i.png;"},
		{"reference", "[a][r]\n\n[r]: x.md\n", "link:1:x.md;"},
		{"autolink", "<https://example.com>\n<me@example.com>\n", "auto:1:https://example.com;auto:2:mailto:me@example.com;"},
		{"code is not a link", "`[a](a.md)`\n\n```\n[b](b.md)\n```\n", ""},
		{"table", "| a | b |\n|---|---|\n| [x](x.md) | y |\n", "link:3:x.md;"},
		{"strikethrough text", "~~[x](x.md)~~\n", "link:1:x.md;"},
		{"code span text", "[`x`](x.md)\n", "link:1:x.md;"},
		{"empty text", "para\n\n[](x.md)\n", "link:3:x.md;"},
		{"CRLF", "a\r\n\r\n[x](x.md)\r\n", "link:3:x.md;"},
		{"front matter", "---\ntitle: x\n---\n# T\n\n[x](x.md)\n", "link:6:x.md;"},
		{"unterminated front matter", "---\n[x](x.md)\n", "link:2:x.md;"},
		{"front matter not first", "# T\n---\nx\n---\n[x](x.md)\n", "link:5:x.md;"},
		{"angle destination", "[x](<my file.md>)\n", "link:1:my file.md;"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := summarize(Parse("a.md", []byte(tt.src))); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}
