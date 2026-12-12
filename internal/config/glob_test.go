package config

import "testing"

func TestMatch(t *testing.T) {
	tests := []struct {
		pattern, name string
		want          bool
	}{
		// ** at the start, in the middle and at the end.
		{"**/vendor/**", "vendor", true},
		{"**/vendor/**", "vendor/a.go", true},
		{"**/vendor/**", "a/b/vendor/c/d.go", true},
		{"**/vendor/**", "a/vendors/c.go", false},
		{"docs/**", "docs", true},
		{"docs/**", "docs/a/b.md", true},
		{"docs/**", "doc/a.md", false},
		{"**", "a/b", true},
		{"**/*.md", "a.md", true},
		{"**/*.md", "a/b/c.md", true},
		{"a/**/b", "a/b", true},
		{"a/**/b", "a/x/y/b", true},
		{"a/**/b", "a/x/y/c", false},
		// docs/**/*.md with zero segments.
		{"docs/**/*.md", "docs/a.md", true},
		{"docs/**/*.md", "docs/x/y/a.md", true},
		{"docs/**/*.md", "docs/a.txt", false},
		{"docs/**/*.md", "other/docs/a.md", false},
		// Anchoring.
		{"README.md", "README.md", true},
		{"README.md", "sub/README.md", false},
		{"README.md", "readme.md", false},
		{"*.md", "a/b.md", false},
		// Hidden directories.
		{"**/.*/**", ".github/workflows/ci.yml", true},
		{"**/.*/**", "a/.cache/x", true},
		{"**/.*/**", "a/b/c.md", false},
		// Within-segment wildcards do not cross '/'.
		{"a/?.md", "a/b.md", true},
		{"a/?.md", "a/bc.md", false},
		{"a/[bc].md", "a/c.md", true},
		{"*", "a/b", false},
		{"a*", "abc", true},
		// Case sensitivity.
		{"Docs/**", "docs/a.md", false},
		// Malformed patterns never match.
		{"a/[", "a/b", false},
	}
	for _, tt := range tests {
		if got := Match(tt.pattern, tt.name); got != tt.want {
			t.Errorf("Match(%q, %q) = %v, want %v", tt.pattern, tt.name, got, tt.want)
		}
	}
}

func TestCanPruneDir(t *testing.T) {
	tests := []struct {
		pattern, dir string
		want         bool
	}{
		{"**/vendor/**", "vendor", true},
		{"**/vendor/**", "a/vendor", true},
		{"**/vendor/**", "a/vendors", false},
		{"**/.*/**", ".git", true},
		{"docs/gen/**", "docs/gen", true},
		{"docs/gen/**", "docs", false},
		{"**/*.tmp", "a.tmp", false},
		{"**", "a", false},
	}
	for _, tt := range tests {
		if got := CanPruneDir(tt.pattern, tt.dir); got != tt.want {
			t.Errorf("CanPruneDir(%q, %q) = %v, want %v", tt.pattern, tt.dir, got, tt.want)
		}
	}
}

func TestValidatePattern(t *testing.T) {
	for _, ok := range []string{"README.md", "docs/**/*.md", "**/.*/**", "a/[bc]?.md"} {
		if err := ValidatePattern(ok); err != nil {
			t.Errorf("ValidatePattern(%q) = %v", ok, err)
		}
	}
	for _, bad := range []string{"", "/docs/**", "docs/[", "a/b\\"} {
		if err := ValidatePattern(bad); err == nil {
			t.Errorf("ValidatePattern(%q) = nil, want an error", bad)
		}
	}
}
