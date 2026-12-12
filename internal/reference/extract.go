// Package reference extracts inferred references from inline code and
// resolves them against the index (init-plan section 7). The rules are
// language-neutral: symbols are matched on analyzer lookup names only.
package reference

import (
	"path"
	"regexp"
	"strings"

	"github.com/shutx-net/stumble/internal/index"
)

// Forms of an inline code reference.
const (
	FormNone      = "none"
	FormPath      = "path"
	FormFilename  = "filename"
	FormQualified = "qualified"
	FormCall      = "call"
	FormBare      = "bare"
)

// Reasons a span is counted but not checked.
const (
	SkipURL     = "url"
	SkipOutside = "outside_repository"
	SkipExcl    = "excluded"
)

// Candidate is the classification of one inline code span.
type Candidate struct {
	// Form is one of the Form constants; FormNone means the span is not a
	// reference.
	Form string
	// Text is the span as written, trimmed.
	Text string
	// Normalized is the key the reference is resolved and aggregated by: the
	// cleaned path without a line suffix, the file name, or the symbol name
	// without the argument list and the receiver notation.
	Normalized string
	// Skip is not empty when the span points to something that is not
	// checked: one of the Skip constants. Form is FormNone then.
	Skip string
}

var (
	urlRe      = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9+.\-]*://|^(mailto|data|file|javascript):`)
	identRe    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	lowerRe    = regexp.MustCompile(`^[a-z]+$`)
	filenameRe = regexp.MustCompile(`^[A-Za-z0-9_.\-]+$`)
	lineSuffix = regexp.MustCompile(`(:\d+(-\d+)?|#L\d+(-L?\d+)?)$`)
	// badPathChar marks text that is code or prose rather than a path.
	badPathChar = regexp.MustCompile(`[$\\|;&"'(),]`)
)

// Classify assigns a form to an inline code span of the document docPath.
// The order of the checks is part of the rules (rule version 1): URL,
// placeholders, call form, absolute path, whitespace, placeholder characters,
// path, file name, then the identifier forms.
func Classify(text, docPath string, idx *index.Index) Candidate {
	s := strings.TrimSpace(text)
	none := Candidate{Form: FormNone, Text: s}
	if s == "" {
		return none
	}
	if urlRe.MatchString(s) {
		return Candidate{Form: FormNone, Text: s, Skip: SkipURL}
	}
	if strings.Contains(s, "...") || strings.Contains(s, "://") {
		return none
	}
	if callee, ok := parseCall(s); ok {
		if !strings.Contains(callee, ".") && len(callee) < 2 {
			return none
		}
		return Candidate{Form: FormCall, Text: s, Normalized: callee}
	}
	if strings.ContainsAny(s, " \t\r\n") || strings.ContainsAny(s, "*?[]{}<>") {
		return none
	}
	if strings.Trim(s, "/") == "" {
		return none
	}
	if strings.HasPrefix(s, "~/") || strings.HasPrefix(s, "/") {
		return Candidate{Form: FormNone, Text: s, Skip: SkipOutside}
	}
	stripped := lineSuffix.ReplaceAllString(s, "")
	if strings.Contains(stripped, "/") {
		return classifyPath(s, stripped, docPath, idx)
	}
	if filenameRe.MatchString(stripped) {
		ext := ""
		if i := strings.LastIndexByte(stripped, '.'); i > 0 {
			ext = stripped[i+1:]
		}
		if (ext != "" && idx.HasExtension(ext)) || len(idx.FilesByBase(stripped)) > 0 {
			return Candidate{Form: FormFilename, Text: s, Normalized: stripped}
		}
	}
	segs := strings.Split(s, ".")
	for _, seg := range segs {
		if !identRe.MatchString(seg) {
			return none
		}
	}
	if len(segs) == 1 {
		if len(s) < 2 || lowerRe.MatchString(s) {
			return none
		}
		return Candidate{Form: FormBare, Text: s, Normalized: s}
	}
	allLower := true
	for _, seg := range segs {
		allLower = allLower && lowerRe.MatchString(seg)
	}
	if allLower {
		return none
	}
	return Candidate{Form: FormQualified, Text: s, Normalized: s}
}

// classifyPath handles a span that contains "/" and no whitespace or
// placeholder character. stripped is the span without its line suffix.
func classifyPath(text, stripped, docPath string, idx *index.Index) Candidate {
	none := Candidate{Form: FormNone, Text: text}
	if badPathChar.MatchString(stripped) {
		return none
	}
	norm := path.Clean(stripped)
	if norm == "." {
		return none
	}
	cands := PathCandidates(norm, docPath)
	if len(cands) == 0 {
		return Candidate{Form: FormNone, Text: text, Skip: SkipOutside}
	}
	for _, c := range cands {
		if idx.HasPath(c) {
			return Candidate{Form: FormPath, Text: text, Normalized: norm}
		}
	}
	for _, c := range cands {
		if idx.IsExcluded(c) {
			return Candidate{Form: FormNone, Text: text, Skip: SkipExcl}
		}
	}
	// An explicit "./" or "../" can only be a path. Otherwise the first
	// segment must exist, which keeps "application/json" out.
	if strings.HasPrefix(stripped, "./") || strings.HasPrefix(stripped, "../") {
		return Candidate{Form: FormPath, Text: text, Normalized: norm}
	}
	// The first segment is looked up where the path is read from: at the
	// root, and in the document's directory.
	first, _, _ := strings.Cut(norm, "/")
	if idx.HasPath(first) || idx.HasPath(path.Join(path.Dir(docPath), first)) {
		return Candidate{Form: FormPath, Text: text, Normalized: norm}
	}
	return none
}

// PathCandidates returns the repository paths a path written in the document
// docPath can mean: relative to the repository root and relative to the
// document's directory, without the ones that leave the repository. The
// result has no duplicates.
func PathCandidates(norm, docPath string) []string {
	var out []string
	if !escapes(norm) {
		out = append(out, norm)
	}
	if doc := path.Join(path.Dir(docPath), norm); !escapes(doc) && (len(out) == 0 || out[0] != doc) {
		out = append(out, doc)
	}
	return out
}

func escapes(p string) bool {
	return p == ".." || strings.HasPrefix(p, "../")
}

// parseCall recognizes the call forms and returns the callee as a dotted
// name: "Name(...)", "a.b.Name(...)" with a balanced argument list, and the
// receiver notation "(*T).M" (with or without an argument list), read as
// "T.M". ok is false for anything else, including plain dotted names.
func parseCall(s string) (callee string, ok bool) {
	var segs []string
	i := 0
	receiver := false
	if strings.HasPrefix(s, "(") {
		j := strings.IndexByte(s, ')')
		if j < 0 {
			return "", false
		}
		recv := strings.TrimPrefix(s[1:j], "*")
		if !identRe.MatchString(recv) || j+1 >= len(s) || s[j+1] != '.' {
			return "", false
		}
		segs = append(segs, recv)
		i = j + 2
		receiver = true
	}
	for {
		j := i
		for j < len(s) && isIdentByte(s[j], j == i) {
			j++
		}
		if j == i {
			return "", false
		}
		segs = append(segs, s[i:j])
		i = j
		if i < len(s) && s[i] == '.' {
			i++
			continue
		}
		break
	}
	rest := s[i:]
	switch {
	case rest == "":
		if !receiver {
			return "", false
		}
	case rest[0] == '(' && balanced(rest):
	default:
		return "", false
	}
	return strings.Join(segs, "."), true
}

func isIdentByte(b byte, first bool) bool {
	switch {
	case b == '_', b >= 'a' && b <= 'z', b >= 'A' && b <= 'Z':
		return true
	case b >= '0' && b <= '9':
		return !first
	}
	return false
}

// balanced reports whether s is one parenthesized group: its first "(" is
// closed by the last character.
func balanced(s string) bool {
	depth := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return i == len(s)-1
			}
		}
	}
	return false
}
