// Package config loads and validates .stumble/config.toml (init-plan §11).
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/shutx-net/stumble/internal/diag"
)

// Path is the location of the configuration file relative to the root.
const Path = ".stumble/config.toml"

// Analyzer modes.
const (
	ModeSyntactic = "syntactic"
	ModePrecise   = "precise"
)

// ErrNotFound is returned (wrapped) when config.toml does not exist.
var ErrNotFound = errors.New("not found")

// Defaults of the scan section.
var (
	defaultDocuments = []string{"docs/**/*.md", "README.md", "CLAUDE.md", "AGENTS.md"}
	defaultExclude   = []string{"**/.*/**", "**/vendor/**", "**/node_modules/**", "**/generated/**", "**/testdata/**"}
)

// DefaultTemplate is the content `stumble init` writes.
const DefaultTemplate = `# Stumble configuration. The design is described in docs/init-plan.md.
version = 1

[scan]
# Documents to check. Patterns are relative to the repository root, use "/"
# and are case-sensitive; "**" matches any number of directories.
documents = ["docs/**/*.md", "README.md", "CLAUDE.md", "AGENTS.md"]
# Paths that are neither analyzed nor checked. Hidden directories can hold
# copies of the repository made by tools, and testdata holds test fixtures.
exclude = ["**/.*/**", "**/vendor/**", "**/node_modules/**", "**/generated/**", "**/testdata/**"]

[analyzers.go]
mode = "syntactic"
required = true

[checks]
# Severity of each rule: "error", "warning", "notice" or "off".
broken_reference = "error"
unresolved_reference = "notice"
ambiguous_reference = "notice"
unrecorded_reference = "notice"
stale_code = "warning"
stale_document = "warning"
stale_both = "warning"
unreviewed_link = "notice"
analysis_incomplete = "warning"

# Change logs and ADRs name removed files and symbols on purpose: stop
# extracting inline-code references there (Markdown links are still checked).
# [[overrides]]
# documents = ["CHANGELOG.md", "docs/adr/**"]
# inline_references = "off"

# Suppress one reference (code span text or link destination as written) in
# one document.
# [[ignore]]
# document = "docs/tutorial.md"
# reference = "src/plugins/my_plugin.py"

[policy]
# "check" exits with 1 when a diagnostic has at least this severity
# ("error", "warning" or "notice").
fail_on = "error"
`

// ScanConfig is the [scan] table with defaults applied.
type ScanConfig struct {
	Documents []string
	Exclude   []string
}

// Excluded reports whether the repository-relative path matches an exclude
// pattern.
func (s ScanConfig) Excluded(p string) bool {
	return matchAny(s.Exclude, p)
}

// PrunesDir reports whether a walk can skip the whole directory.
func (s ScanConfig) PrunesDir(dir string) bool {
	for _, p := range s.Exclude {
		if CanPruneDir(p, dir) {
			return true
		}
	}
	return false
}

// IsDocument reports whether the path matches a documents pattern.
func (s ScanConfig) IsDocument(p string) bool {
	return matchAny(s.Documents, p)
}

// Analyzer is one [analyzers.<name>] table with defaults applied.
type Analyzer struct {
	Mode     string
	Required bool
}

// IgnoreRule is one [[ignore]] table: the reference text Reference is not
// checked in the documents matching the glob Document.
type IgnoreRule struct {
	Document  string
	Reference string
}

// Override is one [[overrides]] table.
type Override struct {
	Documents []string
	// InlineReferences is "on" or "off".
	InlineReferences string
}

// Config is the validated configuration.
type Config struct {
	Ignore    []IgnoreRule
	Overrides []Override

	Version   int
	Scan      ScanConfig
	Analyzers map[string]Analyzer
	// Severities holds the severity of every rule, keyed by rule ID. Off
	// drops the rule.
	Severities map[string]diag.Severity
	FailOn     diag.Severity
}

// Ignored reports whether an [[ignore]] rule matches the reference text in
// the document.
func (c *Config) Ignored(doc, ref string) bool {
	for _, r := range c.Ignore {
		if r.Reference == ref && Match(r.Document, doc) {
			return true
		}
	}
	return false
}

// InlineReferences reports whether inline code is extracted from the
// document. The last matching [[overrides]] table wins; the default is on.
func (c *Config) InlineReferences(doc string) bool {
	on := true
	for _, o := range c.Overrides {
		if matchAny(o.Documents, doc) {
			on = o.InlineReferences != "off"
		}
	}
	return on
}

// Severity returns the configured severity of a rule.
func (c *Config) Severity(rule string) diag.Severity {
	if s, ok := c.Severities[rule]; ok {
		return s
	}
	return diag.DefaultSeverity(rule)
}

// AnalyzerNames returns the configured analyzer names in sorted order.
func (c *Config) AnalyzerNames() []string {
	names := make([]string, 0, len(c.Analyzers))
	for n := range c.Analyzers {
		names = append(names, n)
	}
	slices.Sort(names)
	return names
}

type rawAnalyzer struct {
	Mode     string `toml:"mode"`
	Required bool   `toml:"required"`
}

type rawConfig struct {
	Version int `toml:"version"`
	Scan    struct {
		Documents []string `toml:"documents"`
		Exclude   []string `toml:"exclude"`
	} `toml:"scan"`
	Analyzers map[string]rawAnalyzer `toml:"analyzers"`
	Ignore    []struct {
		Document  *string `toml:"document"`
		Reference *string `toml:"reference"`
	} `toml:"ignore"`
	Overrides []struct {
		Documents        []string `toml:"documents"`
		InlineReferences *string  `toml:"inline_references"`
	} `toml:"overrides"`
	Checks map[string]string `toml:"checks"`
	Policy struct {
		FailOn string `toml:"fail_on"`
	} `toml:"policy"`
}

// Load reads and validates <root>/.stumble/config.toml. Every error message
// starts with the config path.
func Load(root string) (*Config, error) {
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(Path)))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("%s: %w; run stumble init", Path, ErrNotFound)
		}
		return nil, fmt.Errorf("%s: %w", Path, err)
	}
	return Parse(data)
}

// Parse validates configuration text. Every error message starts with the
// config path.
func Parse(data []byte) (*Config, error) {
	cfg, err := parse(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", Path, err)
	}
	return cfg, nil
}

func parse(data []byte) (*Config, error) {
	var raw rawConfig
	md, err := toml.Decode(string(data), &raw)
	if err != nil {
		return nil, err
	}
	if undecoded := md.Undecoded(); len(undecoded) > 0 {
		keys := make([]string, len(undecoded))
		for i, k := range undecoded {
			keys[i] = k.String()
		}
		slices.Sort(keys)
		return nil, fmt.Errorf("unknown key(s): %s", strings.Join(keys, ", "))
	}
	if !md.IsDefined("version") {
		return nil, errors.New("version is required (expected version = 1)")
	}
	if raw.Version != 1 {
		return nil, fmt.Errorf("unsupported version %d (expected 1)", raw.Version)
	}

	cfg := &Config{
		Version:    1,
		Analyzers:  map[string]Analyzer{},
		Severities: map[string]diag.Severity{},
	}

	cfg.Scan.Documents = slices.Clone(defaultDocuments)
	if md.IsDefined("scan", "documents") {
		if len(raw.Scan.Documents) == 0 {
			return nil, errors.New("scan.documents must not be empty")
		}
		cfg.Scan.Documents = raw.Scan.Documents
	}
	cfg.Scan.Exclude = slices.Clone(defaultExclude)
	if md.IsDefined("scan", "exclude") {
		cfg.Scan.Exclude = raw.Scan.Exclude
	}
	for _, key := range []struct {
		name     string
		patterns []string
	}{{"scan.documents", cfg.Scan.Documents}, {"scan.exclude", cfg.Scan.Exclude}} {
		for _, p := range key.patterns {
			if err := ValidatePattern(p); err != nil {
				return nil, fmt.Errorf("%s: %w", key.name, err)
			}
		}
	}

	for name, a := range raw.Analyzers {
		if a.Mode == "" {
			a.Mode = ModeSyntactic
		}
		if a.Mode != ModeSyntactic && a.Mode != ModePrecise {
			return nil, fmt.Errorf("analyzers.%s.mode: unknown mode %q (want %q or %q)", name, a.Mode, ModeSyntactic, ModePrecise)
		}
		cfg.Analyzers[name] = Analyzer(a)
	}

	for _, rule := range diag.Rules {
		cfg.Severities[rule] = diag.DefaultSeverity(rule)
	}
	known := map[string]string{}
	for _, rule := range diag.Rules {
		known[diag.ConfigKey(rule)] = rule
	}
	keys := make([]string, 0, len(raw.Checks))
	for k := range raw.Checks {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		rule, ok := known[k]
		if !ok {
			return nil, fmt.Errorf("unknown key %q in [checks]", "checks."+k)
		}
		sev, ok := diag.ParseSeverity(raw.Checks[k])
		if !ok {
			return nil, fmt.Errorf("checks.%s: unknown severity %q (want error, warning, notice or off)", k, raw.Checks[k])
		}
		cfg.Severities[rule] = sev
	}

	for i, r := range raw.Ignore {
		name := fmt.Sprintf("ignore[%d]", i+1)
		if r.Document == nil || r.Reference == nil {
			return nil, fmt.Errorf("%s: document and reference are both required", name)
		}
		if *r.Reference == "" {
			return nil, fmt.Errorf("%s.reference must not be empty", name)
		}
		if err := ValidatePattern(*r.Document); err != nil {
			return nil, fmt.Errorf("%s.document: %w", name, err)
		}
		cfg.Ignore = append(cfg.Ignore, IgnoreRule{Document: *r.Document, Reference: *r.Reference})
	}
	for i, o := range raw.Overrides {
		name := fmt.Sprintf("overrides[%d]", i+1)
		if len(o.Documents) == 0 {
			return nil, fmt.Errorf("%s.documents is required and must not be empty", name)
		}
		for _, p := range o.Documents {
			if err := ValidatePattern(p); err != nil {
				return nil, fmt.Errorf("%s.documents: %w", name, err)
			}
		}
		if o.InlineReferences == nil || (*o.InlineReferences != "on" && *o.InlineReferences != "off") {
			return nil, fmt.Errorf("%s.inline_references: required, want \"on\" or \"off\"", name)
		}
		cfg.Overrides = append(cfg.Overrides, Override{Documents: o.Documents, InlineReferences: *o.InlineReferences})
	}

	cfg.FailOn = diag.Error
	if md.IsDefined("policy", "fail_on") {
		sev, ok := diag.ParseSeverity(raw.Policy.FailOn)
		if !ok || sev == diag.Off {
			return nil, fmt.Errorf("policy.fail_on: invalid value %q (want error, warning or notice)", raw.Policy.FailOn)
		}
		cfg.FailOn = sev
	}
	return cfg, nil
}
