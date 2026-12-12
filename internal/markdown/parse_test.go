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

func TestParseCodeSpans(t *testing.T) {
	src := "intro `a`\n\n# Title with `code`\n\n" +
		"Text `  spaced  ` and `` ` tick `` and `multi\nline`.\n\n" +
		"- item `in list`\n\n| h | `in cell` |\n|---|---|\n| x | y |\n\n" +
		"See [the `linked` text](x.md) and ![img `alt`](i.png) and `after`.\n\n" +
		"```\nfenced `not` a span\n```\n\n## Sub\n\n`last`\n"
	d := Parse("doc.md", []byte(src))
	var got []string
	for _, s := range d.CodeSpans {
		got = append(got, fmt.Sprintf("%d|%s|%s", s.Line, s.Text, s.Section))
	}
	want := []string{
		"1|a|doc.md",
		"3|code|doc.md#title-with-code",
		"5|spaced|doc.md#title-with-code",
		"5|` tick|doc.md#title-with-code",
		"5|multi line|doc.md#title-with-code",
		"8|in list|doc.md#title-with-code",
		"10|in cell|doc.md#title-with-code",
		"14|after|doc.md#title-with-code",
		"22|last|doc.md#title-with-code/sub",
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("code spans:\n got %q\nwant %q", got, want)
	}
}
