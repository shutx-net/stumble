package markdown

import (
	"encoding/json"
	"errors"
	"flag"
	"os"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "regenerate golden files")

func sectionByID(t *testing.T, d *Document, id string) *Section {
	t.Helper()
	s, err := d.FindSection(id)
	if err != nil {
		t.Fatalf("FindSection(%q): %v", id, err)
	}
	return s
}

func TestSlug(t *testing.T) {
	tests := map[string]string{
		"Hash Algorithm":           "hash-algorithm",
		"`PutObject()` の仕組み":       "putobject-の仕組み",
		"C++ & Go":                 "c--go",
		"ハッシュ方式":                   "ハッシュ方式",
		"Ａｂｃ":                      "ａｂｃ", // full-width ASCII stays full-width (NFC only)
		"snake_case name":          "snake_case-name",
		"  padded  ":               "padded",
		"Ünïcode":                  "ünïcode",
		"école":                   "école", // NFC composes
		"!!!":                      "",
		"a - b":                    "a---b",
		"Mixed CASE Ω":             "mixed-case-ω",
		"Tab\tSeparated":           "tab-separated",
		"emoji \U0001F600 is gone": "emoji--is-gone",
	}
	for in, want := range tests {
		if got := Slug(in); got != want {
			t.Errorf("Slug(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSectionHeadingText(t *testing.T) {
	src := "# *Em* and **strong** [link text](x.md) ![alt](i.png) `code` <b>raw</b> \\* done\n"
	d := Parse("a.md", []byte(src))
	s := d.Sections()[1]
	if want := "Em and strong link text alt code raw * done"; s.Title != want {
		t.Errorf("Title = %q, want %q", s.Title, want)
	}
}

func TestSectionChildChangeKeepsParentDigest(t *testing.T) {
	a := Parse("a.md", []byte("# Top\n\nparent text\n\n## Child\n\nchild one\n"))
	b := Parse("a.md", []byte("# Top\n\nparent text\n\n## Child\n\nchild two, changed\n"))
	if sectionByID(t, a, "a.md#top").Digest != sectionByID(t, b, "a.md#top").Digest {
		t.Error("parent digest changed when only the child changed")
	}
	if sectionByID(t, a, "a.md#top/child").Digest == sectionByID(t, b, "a.md#top/child").Digest {
		t.Error("child digest did not change")
	}
}

func TestSectionDigestIgnoresLineEndingsAndWhitespace(t *testing.T) {
	base := "# Top\n\nfirst line\nsecond line\n\n- a\n  b\n\n> q1\n> q2\n"
	variants := map[string]string{
		"crlf":       strings.ReplaceAll(base, "\n", "\r\n"),
		"cr":         strings.ReplaceAll(base, "\n", "\r"),
		"trailing":   "# Top   \n\nfirst line  \nsecond line\t\n\n- a \n  b\n\n> q1 \n> q2\n",
		"soft break": "# Top\n\nfirst line second line\n\n- a b\n\n> q1 q2\n",
		"blank runs": "# Top\n\n\n\nfirst line\nsecond line\n\n\n- a\n  b\n\n\n> q1\n> q2\n\n\n",
		"no newline": strings.TrimSuffix(base, "\n"),
	}
	want := sectionByID(t, Parse("a.md", []byte(base)), "a.md#top").Digest
	for name, src := range variants {
		if got := sectionByID(t, Parse("a.md", []byte(src)), "a.md#top").Digest; got != want {
			t.Errorf("%s: digest %s, want %s", name, got, want)
		}
	}
}

func TestSectionDigestSeesContentChanges(t *testing.T) {
	base := "# Top\n\ntext\n\n```\ncode a\n```\n"
	want := sectionByID(t, Parse("a.md", []byte(base)), "a.md#top").Digest
	for name, src := range map[string]string{
		"code changed":  "# Top\n\ntext\n\n```\ncode b\n```\n",
		"text changed":  "# Top\n\ntexts\n\n```\ncode a\n```\n",
		"blank in code": "# Top\n\ntext\n\n```\ncode a\n\n```\n",
	} {
		if got := sectionByID(t, Parse("a.md", []byte(src)), "a.md#top").Digest; got == want {
			t.Errorf("%s: digest did not change", name)
		}
	}
}

func TestSectionJapaneseHeadingID(t *testing.T) {
	d := Parse("docs/a.md", []byte("# 概要\n\n## ハッシュ方式\n\n本文\n"))
	s := sectionByID(t, d, "docs/a.md#概要/ハッシュ方式")
	if s.Level != 2 || s.Title != "ハッシュ方式" || !s.Trackable {
		t.Errorf("unexpected section %+v", s)
	}
}

func TestSectionDuplicateSiblingsUntrackable(t *testing.T) {
	src := "# Doc\n\n## Setup\n\none\n\n## Setup\n\ntwo\n\n### Inner\n\n# Other\n\n## Setup\n\nfine\n"
	d := Parse("a.md", []byte(src))
	var untrackable, trackable []string
	for _, s := range d.Sections() {
		if s.Trackable {
			trackable = append(trackable, s.ID)
		} else {
			untrackable = append(untrackable, s.ID)
		}
	}
	if len(untrackable) != 3 { // two Setup sections and the Inner child of the second
		t.Errorf("untrackable = %v", untrackable)
	}
	for _, id := range []string{"a.md#other/setup", "a.md#doc", "a.md#other"} {
		if !contains(trackable, id) {
			t.Errorf("%s should be trackable; trackable = %v", id, trackable)
		}
	}
	if _, err := d.FindSection("a.md#doc/setup"); !errors.Is(err, ErrUntrackable) {
		t.Errorf("FindSection on duplicate: err = %v, want ErrUntrackable", err)
	}
	if _, err := d.FindSection("a.md#doc/missing"); !errors.Is(err, ErrSectionNotFound) {
		t.Errorf("FindSection on missing: err = %v", err)
	}
}

func TestSectionEmptySlugUntrackable(t *testing.T) {
	d := Parse("a.md", []byte("# !!!\n\ntext\n\n## Child\n\ntext\n"))
	for _, s := range d.Sections()[1:] {
		if s.Trackable {
			t.Errorf("%s should be untrackable", s.ID)
		}
	}
}

func TestSectionSkippedLevelsNest(t *testing.T) {
	d := Parse("a.md", []byte("# One\n\n### Deep\n\n## Mid\n\n#### Deeper\n"))
	for _, id := range []string{"a.md#one", "a.md#one/deep", "a.md#one/mid", "a.md#one/mid/deeper"} {
		sectionByID(t, d, id)
	}
}

func TestSectionFrontMatterIsNotAHeading(t *testing.T) {
	src := "---\ntitle: x\n# not a heading\n---\n# Real\n\ntext\n"
	d := Parse("a.md", []byte(src))
	secs := d.Sections()
	if len(secs) != 2 || secs[1].ID != "a.md#real" || secs[1].StartLine != 5 {
		t.Fatalf("sections = %+v", secs)
	}
	if secs[0].ID != "a.md" || secs[0].EndLine != 4 {
		t.Errorf("preamble = %+v", secs[0])
	}
}

func TestSectionPreambleAndLines(t *testing.T) {
	d := Parse("a.md", []byte("# First\n\ntext\n\nSecond\n------\n\nbody\n"))
	secs := d.Sections()
	if len(secs) != 3 {
		t.Fatalf("sections = %+v", secs)
	}
	if secs[0].StartLine != 1 || secs[0].EndLine != 0 {
		t.Errorf("empty preamble = %+v", secs[0])
	}
	if secs[1].StartLine != 1 || secs[1].EndLine != 4 {
		t.Errorf("first = %+v", secs[1])
	}
	if secs[2].ID != "a.md#first/second" || secs[2].StartLine != 5 || secs[2].EndLine != 8 {
		t.Errorf("setext = %+v", secs[2])
	}

	plain := Parse("p.md", []byte("no headings\nat all\n"))
	if s := plain.Sections(); len(s) != 1 || s[0].ID != "p.md" || s[0].EndLine != 2 {
		t.Errorf("heading-less document = %+v", s)
	}
}

func TestSectionEmptyATXHeadingLine(t *testing.T) {
	d := Parse("a.md", []byte("# A\n\ntext\n\n##\n\nmore\n\n## B\n"))
	secs := d.Sections()
	if len(secs) != 4 {
		t.Fatalf("sections = %+v", secs)
	}
	if secs[2].StartLine != 5 || secs[2].Trackable {
		t.Errorf("empty heading = %+v", secs[2])
	}
	if secs[1].EndLine != 4 || secs[3].StartLine != 9 {
		t.Errorf("neighbours = %+v %+v", secs[1], secs[3])
	}
}

func TestSectionResolveShort(t *testing.T) {
	src := "# Storage\n\n## Hash Algorithm\n\n### Details\n\n## Other\n\n### Details\n"
	d := Parse("docs/s.md", []byte(src))
	one := func(ref, wantID string) {
		t.Helper()
		got := d.ResolveShort(ref)
		if len(got) != 1 || got[0].ID != wantID {
			t.Errorf("ResolveShort(%q) = %v, want %s", ref, ids(got), wantID)
		}
	}
	one("docs/s.md#hash-algorithm", "docs/s.md#storage/hash-algorithm")
	one("docs/s.md#storage/other", "docs/s.md#storage/other")
	one("docs/s.md#hash-algorithm/details", "docs/s.md#storage/hash-algorithm/details")
	one("docs/s.md#storage", "docs/s.md#storage")
	one("docs/s.md", "docs/s.md")
	if got := d.ResolveShort("docs/s.md#details"); len(got) != 2 {
		t.Errorf("ambiguous short form = %v, want two", ids(got))
	}
	if got := d.ResolveShort("docs/s.md#missing"); len(got) != 0 {
		t.Errorf("missing short form = %v", ids(got))
	}
	if got := d.ResolveShort("other.md#storage"); len(got) != 0 {
		t.Errorf("other file = %v", ids(got))
	}
}

func TestAnchors(t *testing.T) {
	src := "# Setup\n\n## Setup\n\n## Setup\n\n## `Code` & Stuff\n\n## 日本語 見出し\n\n" +
		"<a id=\"custom\"></a> and <span name='named'></span>\n\n<div id=blockid>\n</div>\n\n- ## in list\n"
	d := Parse("a.md", []byte(src))
	for _, a := range []string{"setup", "setup-1", "setup-2", "code--stuff", "日本語-見出し", "custom", "named", "blockid", "in-list"} {
		if !Anchors(d)[a] {
			t.Errorf("anchor %q missing; have %v", a, Anchors(d))
		}
	}
	for _, f := range []string{"SETUP-1", "%E6%97%A5%E6%9C%AC%E8%AA%9E-%E8%A6%8B%E5%87%BA%E3%81%97"} {
		if !d.HasAnchor(f) {
			t.Errorf("HasAnchor(%q) = false", f)
		}
	}
	for _, f := range []string{"setup-3", "missing"} {
		if d.HasAnchor(f) {
			t.Errorf("HasAnchor(%q) = true", f)
		}
	}
}

type goldenEntry struct {
	ID        string `json:"id"`
	StartLine int    `json:"start_line"`
	EndLine   int    `json:"end_line"`
	Trackable bool   `json:"trackable"`
	Digest    string `json:"digest"`
}

func goldenOf(d *Document) []goldenEntry {
	var out []goldenEntry
	for _, s := range d.Sections() {
		out = append(out, goldenEntry{s.ID, s.StartLine, s.EndLine, s.Trackable, s.Digest})
	}
	return out
}

func TestSectionGolden(t *testing.T) {
	src, err := os.ReadFile("testdata/sections/doc.md")
	if err != nil {
		t.Fatal(err)
	}
	got := goldenOf(Parse("testdata/sections/doc.md", src))
	const goldenPath = "testdata/sections/golden.json"
	if *update {
		b, err := json.MarshalIndent(got, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(goldenPath, append(b, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := os.ReadFile(goldenPath)
	if err != nil {
		t.Fatal(err)
	}
	var want []goldenEntry
	if err := json.Unmarshal(raw, &want); err != nil {
		t.Fatal(err)
	}
	compare := func(name string, got []goldenEntry) {
		t.Helper()
		if len(got) != len(want) {
			t.Fatalf("%s: %d sections, golden has %d", name, len(got), len(want))
		}
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("%s: section %d = %+v, golden %+v", name, i, got[i], want[i])
			}
		}
	}
	compare("LF", got)
	crlf := strings.ReplaceAll(strings.ReplaceAll(string(src), "\r\n", "\n"), "\n", "\r\n")
	compare("CRLF", goldenOf(Parse("testdata/sections/doc.md", []byte(crlf))))
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func ids(secs []*Section) []string {
	var out []string
	for _, s := range secs {
		out = append(out, s.ID)
	}
	return out
}
