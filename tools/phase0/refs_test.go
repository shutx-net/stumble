package main

import "testing"

func testIndex() *repoIndex {
	return newRepoIndex([]TreeEntry{
		{Path: "internal/store/store.go"},
		{Path: "internal/storage/hash.go"},
		{Path: "docs/guide.md"},
		{Path: "docs/guide/part.md"},
		{Path: "config/server.json"},
		{Path: "go.mod"},
		{Path: "Makefile"},
	})
}

func TestClassifySpan(t *testing.T) {
	ix := testIndex()
	tests := []struct {
		in   string
		form string
		text string // expected lookup text; "" means the same as in
	}{
		{"internal/store", formPath, ""},
		{"internal/storage/hash.go", formPath, ""},
		{"internal/storage/hash.go:42", formPath, "internal/storage/hash.go"},
		{"internal/storage/hash.go:42-50", formPath, "internal/storage/hash.go"},
		{"internal/storage/hash.go#L10-L20", formPath, "internal/storage/hash.go"},
		{"./internal/store", formPath, ""},
		{"../internal/store", formPath, ""},
		{"guide/part.md", formPath, ""},
		{"application/json", formSlashOther, ""},
		{"owner/repo", formSlashOther, ""},
		{"GET /api/users", formWhitespace, ""},
		{"files/<hex>/<hex>", formPlaceholdr, ""},
		{"docs/*.md", formPlaceholdr, ""},
		{"{a,b}", formPlaceholdr, ""},
		{"https://example.com", formURL, ""},
		{"mailto:a@example.com", formURL, ""},
		{"/srv/data", formAbsolute, ""},
		{"~/.config/x", formAbsolute, ""},
		{"hash.go", formFilename, ""},
		{"hash.go:12", formFilename, "hash.go"},
		{"server.json", formFilename, ""},
		{"go.mod", formFilename, ""},
		{"Makefile", formFilename, ""},
		{"storage.ComputeHash", formQualified, ""},
		{"Store.Put", formQualified, ""},
		{"ComputeHash()", formCall, "ComputeHash"},
		{"storage.ComputeHash(data)", formCall, "storage.ComputeHash"},
		{"s.Put(a, b)", formCall, "s.Put"},
		{"(*Store).Put", formCall, "Store.Put"},
		{"(Store).Len", formCall, "Store.Len"},
		{"ComputeHash", formBareMixed, ""},
		{"HTTP2", formBareMixed, ""},
		{"max_size", formBareLower, ""}, // not lowercase letters only: see below
		{"legacy", formBareLower, ""},
		{"x", formBareLower, ""},
		{"seo.noindex", formDotLower, ""},
		{"a.b.c", formDotLower, ""},
		{"", formOther, ""},
		{"--flag", formOther, ""},
		{"a=b", formOther, ""},
		{"$HOME", formOther, ""},
	}
	for _, tc := range tests {
		if tc.in == "max_size" {
			tc.form = formBareMixed // underscore: not a plain lowercase word
		}
		got := classifySpan(tc.in, ix, "docs")
		want := tc.text
		if want == "" {
			want = tc.in
		}
		if got.Form != tc.form || (tc.form != formOther && tc.form != formURL && got.Text != want) {
			t.Errorf("classifySpan(%q) = {%s %q}, want {%s %q}", tc.in, got.Form, got.Text, tc.form, want)
		}
	}
}

func TestResolveSpan(t *testing.T) {
	ix := testIndex()
	syms := []*Symbol{
		{Dir: "internal/storage", Desc: "ComputeHash().", Kind: kindFunction, Name: "ComputeHash", Pkg: "storage"},
		{Dir: "internal/store", Desc: "Store#", Kind: kindType, Name: "Store", Pkg: "store"},
		{Dir: "internal/store", Desc: "Store#Put().", Kind: kindMethod, Name: "Put", Owner: "Store", Pkg: "store"},
		{Dir: "internal/store", Desc: "Store#name.", Kind: kindField, Name: "name", Owner: "Store", Pkg: "store"},
		{Dir: "a", Desc: "Dup().", Kind: kindFunction, Name: "Dup", Pkg: "a"},
		{Dir: "b", Desc: "Dup().", Kind: kindFunction, Name: "Dup", Pkg: "b"},
	}
	si := buildSymbolIndex(syms)
	tests := []struct {
		in     string
		status string
	}{
		{"internal/store", stResolved},
		{"internal/store/missing.go", stUnresolved},
		{"hash.go", stResolved},
		{"nothere.go", stUnresolved},
		{"storage.ComputeHash", stResolved},
		{"ComputeHash()", stResolved},
		{"Store.Put", stResolved},
		{"(*Store).Put", stResolved},
		{"store.Store.Put", stResolved},
		{"Put", stResolved},
		{"Store.name", stResolved},
		{"name", stUnresolved},    // fields have no bare lookup name
		{"Store()", stUnresolved}, // call form excludes types
		{"Dup", stAmbiguous},
		{"Nope", stUnresolved},
	}
	for _, tc := range tests {
		c := classifySpan(tc.in, ix, "docs")
		got, _ := resolveSpan(c, ix, si, "docs")
		if got != tc.status {
			t.Errorf("resolve(%q) [%s] = %q, want %q", tc.in, c.Form, got, tc.status)
		}
	}
}

func TestRuleB(t *testing.T) {
	ix := testIndex()
	for in, want := range map[string]bool{
		"legacy": false, "seo.noindex": false, "x": false, "T": false,
		"ComputeHash": true, "ComputeHash()": true, "storage.ComputeHash": true, "hash.go": true,
	} {
		if got := ruleB(classifySpan(in, ix, "docs")); got != want {
			t.Errorf("ruleB(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestGithubSlug(t *testing.T) {
	for in, want := range map[string]string{
		"Hello World":          "hello-world",
		"1. Goals & Non-goals": "1-goals--non-goals",
		"`code` and_more":      "code-and_more",
		"日本語 見出し":              "日本語-見出し",
	} {
		if got := githubSlug(in); got != want {
			t.Errorf("githubSlug(%q) = %q, want %q", in, got, want)
		}
	}
}
