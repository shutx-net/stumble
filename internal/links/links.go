// Package links reads .stumble/links.toml: the explicit relations between a
// documentation section and a code symbol whose changes are tracked
// (init-plan section 11).
package links

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"
)

// Path is the location of the links file relative to the root.
const Path = ".stumble/links.toml"

// RelationDescribes is the only relation of Phase 1.
const RelationDescribes = "describes"

// Fingerprint kinds a link can watch.
const (
	WatchSignature = "signature"
	WatchBody      = "body"
)

var idRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// Link is one validated entry of links.toml.
type Link struct {
	ID string
	// Section is the full section ID.
	Section string
	// Target is a symbol ID.
	Target   string
	Relation string
	// Watch lists the fingerprint kinds to track, sorted and without
	// duplicates.
	Watch []string
}

// Watches reports whether the link tracks the fingerprint kind.
func (l Link) Watches(kind string) bool { return slices.Contains(l.Watch, kind) }

type rawFile struct {
	Links []rawLink `toml:"links"`
}

type rawLink struct {
	ID       string    `toml:"id"`
	Section  string    `toml:"section"`
	Target   string    `toml:"target"`
	Relation string    `toml:"relation"`
	Watch    *[]string `toml:"watch"`
}

// Load reads and validates the links of the repository. A missing file means
// there are no links. Every error names the file and, where there is one, the
// link.
func Load(root string) ([]Link, error) {
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(Path)))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", Path, err)
	}
	return Parse(data)
}

// Parse decodes and validates the content of a links file.
func Parse(data []byte) ([]Link, error) {
	var raw rawFile
	md, err := toml.Decode(string(data), &raw)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", Path, err)
	}
	if un := md.Undecoded(); len(un) > 0 {
		keys := make([]string, len(un))
		for i, k := range un {
			keys[i] = k.String()
		}
		return nil, fmt.Errorf("%s: unknown key %s", Path, strings.Join(keys, ", "))
	}
	var out []Link
	seen := map[string]bool{}
	for i, r := range raw.Links {
		name := fmt.Sprintf("link %d", i+1)
		if r.ID != "" {
			name = fmt.Sprintf("link %q", r.ID)
		}
		fail := func(format string, a ...any) ([]Link, error) {
			return nil, fmt.Errorf("%s: %s: %s", Path, name, fmt.Sprintf(format, a...))
		}
		switch {
		case r.ID == "":
			return fail("id is required")
		case !idRe.MatchString(r.ID):
			return fail("id must match %s", idRe)
		case seen[r.ID]:
			return fail("duplicate id")
		}
		seen[r.ID] = true
		if strings.TrimSpace(r.Section) == "" {
			return fail("section is required (a full section ID such as docs/a.md#heading)")
		}
		if err := checkTarget(r.Target); err != nil {
			return fail("%v", err)
		}
		if r.Relation != RelationDescribes {
			return fail("relation must be %q", RelationDescribes)
		}
		watch := []string{WatchSignature}
		if r.Watch != nil {
			watch = slices.Clone(*r.Watch)
			if len(watch) == 0 {
				return fail("watch must not be empty")
			}
			for _, w := range watch {
				if w != WatchSignature && w != WatchBody {
					return fail("unknown watch value %q (want %q or %q)", w, WatchSignature, WatchBody)
				}
			}
			slices.Sort(watch)
			watch = slices.Compact(watch)
		}
		out = append(out, Link{ID: r.ID, Section: r.Section, Target: r.Target, Relation: r.Relation, Watch: watch})
	}
	return out, nil
}

// checkTarget requires a symbol ID, "<language>:<namespace>:<descriptors>".
// Paths are not targets in Phase 1.
func checkTarget(t string) error {
	if t == "" {
		return errors.New("target is required (a symbol ID)")
	}
	lang, rest, ok := strings.Cut(t, ":")
	if !ok || lang == "" || strings.ContainsAny(lang, " /\\") || !strings.Contains(rest, ":") {
		return fmt.Errorf("target %q is not a symbol ID (want <language>:<namespace>:<descriptors>)", t)
	}
	return nil
}
