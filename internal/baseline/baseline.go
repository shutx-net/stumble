// Package baseline reads and writes .stumble/baseline.lock: the recorded
// references and the accepted states (init-plan sections 7.2, 9 and 11). The
// file is written only by Format, so the same content always gives the same
// bytes.
package baseline

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/BurntSushi/toml"

	"github.com/shutx-net/stumble/internal/fingerprint"
	"github.com/shutx-net/stumble/internal/links"
)

// Path is the location of the baseline file relative to the root.
const Path = ".stumble/baseline.lock"

// Version is the version of the file format.
const Version = 1

// Kinds of a recorded target.
const (
	// KindSymbol is a target that is a symbol ID.
	KindSymbol = "symbol"
	// KindPath is a target that is a repository path.
	KindPath = "path"
)

// Reference records that the text of a document pointed to a target.
type Reference struct {
	Document string `toml:"document"`
	Text     string `toml:"text"`
	Kind     string `toml:"kind"`
	Target   string `toml:"target"`
}

// Accepted is the accepted state of one link.
type Accepted struct {
	Link            string `toml:"link"`
	State           string `toml:"state"`
	SectionDigest   string `toml:"section_digest"`
	SignatureDigest string `toml:"signature_digest"`
	BodyDigest      string `toml:"body_digest"`
}

// StateDigest computes the state digest of an accepted link (init-plan section
// 9.2) from its current definition and the stored individual digests. It
// covers only the digests of the kinds the link watches, in sorted order.
func StateDigest(link links.Link, a Accepted) string {
	watch := slices.Clone(link.Watch)
	slices.Sort(watch)
	var b strings.Builder
	fmt.Fprintf(&b, "section=%s\ntarget=%s\nwatch=%s\nsection_digest=%s\n",
		link.Section, link.Target, strings.Join(watch, ","), a.SectionDigest)
	for _, kind := range watch {
		fmt.Fprintf(&b, "%s_digest=%s\n", kind, a.KindDigest(kind))
	}
	return fingerprint.Digest("stumble-state-v1", []byte(b.String()))
}

// KindDigest returns the stored digest of a watched fingerprint kind.
func (a Accepted) KindDigest(kind string) string {
	switch kind {
	case links.WatchSignature:
		return a.SignatureDigest
	case links.WatchBody:
		return a.BodyDigest
	}
	return ""
}

// Lock is the content of baseline.lock.
type Lock struct {
	Version           int         `toml:"version"`
	FingerprintSchema int         `toml:"fingerprint_schema"`
	References        []Reference `toml:"references"`
	Accepted          []Accepted  `toml:"accepted"`
}

// New returns an empty lock with the current versions.
func New() *Lock {
	return &Lock{Version: Version, FingerprintSchema: fingerprint.SchemaVersion}
}

// Read loads the baseline of the repository. A missing file is an empty lock.
// An unknown key or an unsupported version is an error.
func Read(root string) (*Lock, error) {
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(Path)))
	if errors.Is(err, os.ErrNotExist) {
		return New(), nil
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", Path, err)
	}
	return Parse(data)
}

// Parse decodes the content of a baseline file.
func Parse(data []byte) (*Lock, error) {
	var l Lock
	md, err := toml.Decode(string(data), &l)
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
	if l.Version != Version {
		return nil, fmt.Errorf("%s: unsupported version %d (this stumble reads version %d)", Path, l.Version, Version)
	}
	for _, r := range l.References {
		if r.Kind != KindSymbol && r.Kind != KindPath {
			return nil, fmt.Errorf("%s: reference %q in %s has unknown kind %q", Path, r.Text, r.Document, r.Kind)
		}
	}
	return &l, nil
}

// Write stores the lock in the fixed layout, through a temporary file and a
// rename so a failed write never leaves a partial baseline.
func Write(root string, l *Lock) error {
	full := filepath.Join(root, filepath.FromSlash(Path))
	tmp, err := os.CreateTemp(filepath.Dir(full), ".baseline-*.tmp")
	if err != nil {
		return fmt.Errorf("%s: %w", Path, err)
	}
	name := tmp.Name()
	_, werr := tmp.Write(Format(l))
	cerr := tmp.Close()
	if err := errors.Join(werr, cerr); err != nil {
		_ = os.Remove(name)
		return fmt.Errorf("%s: %w", Path, err)
	}
	if err := os.Chmod(name, 0o644); err != nil {
		_ = os.Remove(name)
		return fmt.Errorf("%s: %w", Path, err)
	}
	if err := os.Rename(name, full); err != nil {
		_ = os.Remove(name)
		return fmt.Errorf("%s: %w", Path, err)
	}
	return nil
}

// Format renders the lock: header, [[references]] sorted by document, text and
// target, then [[accepted]] sorted by link. Blocks are separated by one blank
// line; lines end in LF.
func Format(l *Lock) []byte {
	var b bytes.Buffer
	version, schema := l.Version, l.FingerprintSchema
	if version == 0 {
		version = Version
	}
	if schema == 0 {
		schema = fingerprint.SchemaVersion
	}
	fmt.Fprintf(&b, "version = %d\nfingerprint_schema = %d\n", version, schema)

	refs := slices.Clone(l.References)
	slices.SortStableFunc(refs, func(x, y Reference) int {
		return cmp.Or(cmp.Compare(x.Document, y.Document), cmp.Compare(x.Text, y.Text),
			cmp.Compare(x.Target, y.Target), cmp.Compare(x.Kind, y.Kind))
	})
	for _, r := range refs {
		b.WriteString("\n[[references]]\n")
		writeKV(&b, "document", r.Document)
		writeKV(&b, "text", r.Text)
		writeKV(&b, "kind", r.Kind)
		writeKV(&b, "target", r.Target)
	}
	acc := slices.Clone(l.Accepted)
	slices.SortStableFunc(acc, func(x, y Accepted) int { return cmp.Compare(x.Link, y.Link) })
	for _, a := range acc {
		b.WriteString("\n[[accepted]]\n")
		writeKV(&b, "link", a.Link)
		writeKV(&b, "state", a.State)
		writeKV(&b, "section_digest", a.SectionDigest)
		if a.SignatureDigest != "" {
			writeKV(&b, "signature_digest", a.SignatureDigest)
		}
		if a.BodyDigest != "" {
			writeKV(&b, "body_digest", a.BodyDigest)
		}
	}
	return b.Bytes()
}

func writeKV(b *bytes.Buffer, key, value string) {
	b.WriteString(key + " = " + quote(value) + "\n")
}

// quote renders s as a TOML basic string. Non-ASCII text is written as is;
// quotes, backslashes and control characters are escaped.
func quote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"':
			b.WriteString(`\"`)
		case r == '\\':
			b.WriteString(`\\`)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\t':
			b.WriteString(`\t`)
		case r == '\r':
			b.WriteString(`\r`)
		case r < 0x20 || r == 0x7f:
			b.WriteString(`\u` + fmt.Sprintf("%04X", r))
		case r == utf8.RuneError:
			// Invalid UTF-8 cannot be stored; keep the file valid.
			b.WriteString(`�`)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// Key identifies a recorded reference: a document and the reference text.
type Key struct{ Document, Text string }

// Index maps every record to its key. The first record of a key wins.
func (l *Lock) Index() map[Key]*Reference {
	m := make(map[Key]*Reference, len(l.References))
	for i := range l.References {
		r := &l.References[i]
		k := Key{r.Document, r.Text}
		if _, ok := m[k]; !ok {
			m[k] = r
		}
	}
	return m
}
