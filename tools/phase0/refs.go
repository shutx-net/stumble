package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"path"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"unicode"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/text"
)

// Measurement of the references in Markdown documents (docs/init-plan.md section 7).
// Explicit references are Markdown links; inferred references are inline code spans.

// Forms of an inline code span.
const (
	formPath       = "path"
	formFilename   = "filename"
	formQualified  = "symbol-qualified"
	formCall       = "symbol-call"
	formBareMixed  = "symbol-bare-mixed"
	formBareLower  = "bare-lowercase-word"
	formDotLower   = "dotted-lowercase"
	formURL        = "url"
	formAbsolute   = "absolute-path"
	formWhitespace = "whitespace"
	formPlaceholdr = "placeholder"
	formSlashOther = "slash-not-path"
	formOther      = "other"
)

var inferredForms = []string{formPath, formFilename, formQualified, formCall, formBareMixed, formBareLower, formDotLower}
var bucketForms = []string{formURL, formAbsolute, formWhitespace, formPlaceholdr, formSlashOther, formOther}

var (
	schemeRe    = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9+.\-]*:`)
	urlSpanRe   = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9+.\-]*://|^(mailto|data|file|javascript):`)
	callRe      = regexp.MustCompile(`^((?:\(\*?[A-Za-z_]\w*\)|[A-Za-z_]\w*)(?:\.[A-Za-z_]\w*)*)(\(.*\))?$`)
	identRe     = regexp.MustCompile(`^[A-Za-z_]\w*$`)
	lowerWordRe = regexp.MustCompile(`^[a-z]+$`)
	filenameRe  = regexp.MustCompile(`^[A-Za-z0-9_.\-]+$`)
	lineSuffix  = regexp.MustCompile(`(:\d+(-\d+)?|#L\d+(-L?\d+)?)$`)
	badPathChar = regexp.MustCompile(`[$\\|;&"'(),]`)
)

// repoIndex is the set of tracked paths of the commit under measurement.
type repoIndex struct {
	files    map[string]bool
	dirs     map[string]bool
	byBase   map[string][]string
	exts     map[string]bool
	baseSeen map[string]bool
}

func newRepoIndex(entries []TreeEntry) *repoIndex {
	ix := &repoIndex{files: map[string]bool{}, dirs: map[string]bool{".": true}, byBase: map[string][]string{},
		exts: map[string]bool{}, baseSeen: map[string]bool{}}
	for _, e := range entries {
		ix.files[e.Path] = true
		for d := dirOf(e.Path); d != "."; d = dirOf(d) {
			ix.dirs[d] = true
		}
		base := path.Base(e.Path)
		ix.byBase[base] = append(ix.byBase[base], e.Path)
		ix.baseSeen[base] = true
		if i := strings.LastIndexByte(base, '.'); i > 0 {
			ix.exts[base[i+1:]] = true
		}
	}
	for _, v := range ix.byBase {
		sort.Strings(v)
	}
	return ix
}

func (ix *repoIndex) exists(p string) bool { return ix.files[p] || ix.dirs[p] }

// symbolIndex maps lookup names to the symbols that carry them.
type symbolIndex struct {
	lookup map[string][]*Symbol
}

func buildSymbolIndex(syms []*Symbol) *symbolIndex {
	si := &symbolIndex{lookup: map[string][]*Symbol{}}
	add := func(name string, s *Symbol) {
		for _, o := range si.lookup[name] {
			if o.ID() == s.ID() {
				return
			}
		}
		si.lookup[name] = append(si.lookup[name], s)
	}
	for _, s := range syms {
		switch s.Kind {
		case kindMethod:
			add(s.Name, s)
			add(s.Owner+"."+s.Name, s)
			add(s.Pkg+"."+s.Owner+"."+s.Name, s)
		case kindField, kindIMethod:
			add(s.Owner+"."+s.Name, s)
			add(s.Pkg+"."+s.Owner+"."+s.Name, s)
		default:
			add(s.Name, s)
			add(s.Pkg+"."+s.Name, s)
		}
	}
	return si
}

// spanClass is the classification of one inline code span.
type spanClass struct {
	Form string
	// Text is the text used for lookups: the line suffix removed for paths and
	// filenames, the callee for call forms.
	Text string
}

// classifySpan assigns exactly one form to an inline code span. The order of the
// checks is part of the definition: URL, call form, absolute path, whitespace,
// placeholder characters, path, filename, then the identifier forms.
func classifySpan(raw string, ix *repoIndex, docDir string) spanClass {
	s := strings.TrimSpace(raw)
	switch {
	case s == "":
		return spanClass{formOther, s}
	case urlSpanRe.MatchString(s):
		return spanClass{formURL, s}
	}
	if m := callRe.FindStringSubmatch(s); m != nil {
		callee := m[1]
		isCall := m[2] != "" || (strings.HasPrefix(callee, "(") && strings.Contains(callee, ")."))
		if isCall {
			callee = strings.NewReplacer("(*", "", "(", "", ")", "").Replace(callee)
			return spanClass{formCall, callee}
		}
	}
	switch {
	case strings.HasPrefix(s, "/") || strings.HasPrefix(s, "~/"):
		return spanClass{formAbsolute, s}
	case strings.ContainsAny(s, " \t\r\n"):
		return spanClass{formWhitespace, s}
	case strings.ContainsAny(s, "*?[]{}<>"):
		return spanClass{formPlaceholdr, s}
	}
	stripped := lineSuffix.ReplaceAllString(s, "")
	if strings.Contains(stripped, "/") {
		if badPathChar.MatchString(stripped) {
			return spanClass{formOther, s}
		}
		seg := strings.SplitN(strings.TrimPrefix(stripped, "./"), "/", 2)[0]
		if seg == "." || seg == ".." || ix.exists(seg) || ix.exists(path.Join(docDir, seg)) {
			return spanClass{formPath, stripped}
		}
		return spanClass{formSlashOther, s}
	}
	if filenameRe.MatchString(stripped) {
		ext := ""
		if i := strings.LastIndexByte(stripped, '.'); i > 0 {
			ext = stripped[i+1:]
		}
		if (ext != "" && ix.exts[ext]) || ix.baseSeen[stripped] {
			return spanClass{formFilename, stripped}
		}
	}
	segs := strings.Split(s, ".")
	for _, seg := range segs {
		if !identRe.MatchString(seg) {
			return spanClass{formOther, s}
		}
	}
	if len(segs) == 1 {
		if lowerWordRe.MatchString(s) {
			return spanClass{formBareLower, s}
		}
		return spanClass{formBareMixed, s}
	}
	allLower := true
	for _, seg := range segs {
		if !lowerWordRe.MatchString(seg) {
			allLower = false
		}
	}
	if allLower {
		return spanClass{formDotLower, s}
	}
	return spanClass{formQualified, s}
}

// Resolution statuses.
const (
	stResolved   = "resolved"
	stAmbiguous  = "ambiguous"
	stUnresolved = "unresolved"
)

// resolveSpan resolves a classified span. It returns the status and, for symbol
// forms, the matching symbol IDs.
func resolveSpan(c spanClass, ix *repoIndex, si *symbolIndex, docDir string) (string, []string) {
	switch c.Form {
	case formPath:
		for _, p := range []string{path.Clean(c.Text), path.Join(docDir, c.Text)} {
			if ix.exists(p) {
				return stResolved, nil
			}
		}
		return stUnresolved, nil
	case formFilename:
		if ix.files[path.Join(docDir, c.Text)] {
			return stResolved, nil
		}
		switch n := len(ix.byBase[c.Text]); {
		case n == 1:
			return stResolved, nil
		case n > 1:
			return stAmbiguous, nil
		}
		return stUnresolved, nil
	case formQualified, formCall, formBareMixed, formBareLower, formDotLower:
		var ids []string
		for _, s := range si.lookup[c.Text] {
			if c.Form == formCall && s.Kind != kindFunction && s.Kind != kindMethod && s.Kind != kindIMethod {
				continue
			}
			ids = append(ids, s.ID())
		}
		sort.Strings(ids)
		switch len(ids) {
		case 0:
			return stUnresolved, nil
		case 1:
			return stResolved, ids
		}
		return stAmbiguous, ids
	}
	return "", nil
}

func isSymbolForm(f string) bool {
	switch f {
	case formQualified, formCall, formBareMixed, formBareLower, formDotLower:
		return true
	}
	return false
}

// ruleB reports whether rule set B keeps the span: bare lowercase words,
// dotted lowercase spans and one-character names are excluded.
func ruleB(c spanClass) bool {
	switch c.Form {
	case formBareLower, formDotLower:
		return false
	case formBareMixed:
		return len(c.Text) > 1
	}
	return true
}

// parsedDoc is the extracted content of one Markdown document.
type parsedDoc struct {
	path  string
	links []string // destinations of inline links and images
	auto  int      // autolinks
	spans []string
	slugs map[string]bool
	lines int
}

func plainText(n ast.Node, source []byte, b *bytes.Buffer) {
	for c := n.FirstChild(); c != nil; c = c.NextSibling() {
		switch v := c.(type) {
		case *ast.Text:
			b.Write(v.Value(source))
			if v.SoftLineBreak() || v.HardLineBreak() {
				b.WriteByte(' ')
			}
		case *ast.String:
			b.Write(v.Value)
		case *ast.RawHTML:
		default:
			plainText(c, source, b)
		}
	}
}

// codeSpanText returns the content of a code span as CommonMark defines it:
// line endings become spaces, and one leading and one trailing space are
// stripped when both exist and the content is not only spaces.
func codeSpanText(n *ast.CodeSpan, source []byte) string {
	var b bytes.Buffer
	for c := n.FirstChild(); c != nil; c = c.NextSibling() {
		if t, ok := c.(*ast.Text); ok {
			b.Write(t.Value(source))
		}
	}
	s := strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ").Replace(b.String())
	if len(s) >= 2 && s[0] == ' ' && s[len(s)-1] == ' ' && strings.Trim(s, " ") != "" {
		s = s[1 : len(s)-1]
	}
	return s
}

// githubSlug converts heading text to the anchor GitHub generates (before the -N suffix).
func githubSlug(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		switch {
		case r == ' ' || r == '-':
			b.WriteByte('-')
		case r == '_' || unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsMark(r):
			b.WriteRune(r)
		}
	}
	return b.String()
}

func parseDoc(md goldmark.Markdown, docPath string, source []byte) *parsedDoc {
	doc := &parsedDoc{path: docPath, slugs: map[string]bool{}, lines: bytes.Count(source, []byte("\n")) + 1}
	root := md.Parser().Parse(text.NewReader(source))
	seen := map[string]int{}
	var walk func(n ast.Node, inLink bool)
	walk = func(n ast.Node, inLink bool) {
		switch v := n.(type) {
		case *ast.Heading:
			var b bytes.Buffer
			plainText(v, source, &b)
			slug := githubSlug(b.String())
			if k := seen[slug]; k == 0 {
				doc.slugs[slug] = true
			} else {
				doc.slugs[fmt.Sprintf("%s-%d", slug, k)] = true
			}
			seen[slug]++
		case *ast.Link:
			doc.links = append(doc.links, string(v.Destination))
			inLink = true
		case *ast.Image:
			doc.links = append(doc.links, string(v.Destination))
			inLink = true
		case *ast.AutoLink:
			doc.auto++
		case *ast.CodeSpan:
			if !inLink {
				doc.spans = append(doc.spans, codeSpanText(v, source))
			}
			return
		}
		for c := n.FirstChild(); c != nil; c = c.NextSibling() {
			walk(c, inLink)
		}
	}
	walk(root, false)
	return doc
}

type linkCategory struct {
	Category string // url, outside-repo, same-doc-anchor, file, directory, empty
	OK       bool
	// Anchor is "ok", "broken" or "" (no fragment, or not checkable).
	Anchor string
}

// classifyLink classifies one Markdown link destination found in docPath.
func classifyLink(dest, docPath string, ix *repoIndex, docs map[string]*parsedDoc) linkCategory {
	if strings.TrimSpace(dest) == "" {
		return linkCategory{Category: "empty"}
	}
	if schemeRe.MatchString(dest) || strings.HasPrefix(dest, "//") {
		return linkCategory{Category: "url", OK: true}
	}
	p, frag, _ := strings.Cut(dest, "#")
	p, _, _ = strings.Cut(p, "?")
	if up, err := url.PathUnescape(p); err == nil {
		p = up
	}
	if uf, err := url.PathUnescape(frag); err == nil {
		frag = uf
	}
	checkAnchor := func(d *parsedDoc) string {
		if frag == "" || d == nil {
			return ""
		}
		if d.slugs[strings.ToLower(frag)] {
			return "ok"
		}
		return "broken"
	}
	if p == "" {
		if frag == "" {
			return linkCategory{Category: "empty"}
		}
		a := checkAnchor(docs[docPath])
		return linkCategory{Category: "same-doc-anchor", OK: a == "ok", Anchor: a}
	}
	var rel string
	if strings.HasPrefix(p, "/") {
		rel = path.Clean(strings.TrimPrefix(p, "/"))
	} else {
		rel = path.Join(dirOf(docPath), p)
	}
	if rel == ".." || strings.HasPrefix(rel, "../") {
		return linkCategory{Category: "outside-repo", OK: true}
	}
	switch {
	case ix.files[rel]:
		lc := linkCategory{Category: "file", OK: true}
		if d := docs[rel]; d != nil {
			lc.Anchor = checkAnchor(d)
			lc.OK = lc.Anchor != "broken"
		}
		return lc
	case ix.dirs[rel]:
		return linkCategory{Category: "directory", OK: true}
	}
	if strings.HasSuffix(p, "/") {
		return linkCategory{Category: "directory"}
	}
	return linkCategory{Category: "file"}
}

type formStats struct {
	Occurrences int `json:"occurrences"`
	Unique      int `json:"uniqueDocText"`
	Resolved    int `json:"resolved"`
	Ambiguous   int `json:"ambiguous"`
	Unresolved  int `json:"unresolved"`
	UResolved   int `json:"uniqueResolved"`
	UAmbiguous  int `json:"uniqueAmbiguous"`
	UUnresolved int `json:"uniqueUnresolved"`
}

type noticeStats struct {
	// Notices before any record: UNRECORDED (resolved symbol or filename), AMBIGUOUS and UNRESOLVED.
	Occurrences  int `json:"occurrences"`
	Unique       int `json:"uniqueDocText"`
	Unrecorded   int `json:"unrecorded"`
	Ambiguous    int `json:"ambiguous"`
	Unresolved   int `json:"unresolved"`
	AfterRecord  int `json:"afterRecordOccurrences"` // ambiguous + unresolved
	AfterRecordU int `json:"afterRecordUniqueDocText"`
}

type countedText struct {
	Text  string `json:"text"`
	Form  string `json:"form"`
	Count int    `json:"count"`
	Docs  int    `json:"documents"`
}

type refsResult struct {
	Repo               string                    `json:"repo"`
	Head               string                    `json:"head"`
	HeadDate           string                    `json:"headDate"`
	GoVersion          string                    `json:"goVersion"`
	TrackedFiles       int                       `json:"trackedFiles"`
	Documents          int                       `json:"documents"`
	DocumentLines      int                       `json:"documentLines"`
	GoFilesIndexed     int                       `json:"goFilesIndexed"`
	SymbolsIndexed     int                       `json:"symbolsIndexed"`
	ParseFailures      int                       `json:"goParseFailures"`
	Explicit           map[string]map[string]int `json:"explicitLinks"`
	ExplicitTotal      int                       `json:"explicitLinksTotal"`
	Autolinks          int                       `json:"autolinks"`
	SpansTotal         int                       `json:"codeSpansTotal"`
	Forms              map[string]*formStats     `json:"formStats"`
	NoticesA           noticeStats               `json:"projectedNoticesRuleA"`
	NoticesB           noticeStats               `json:"projectedNoticesRuleB"`
	NoticesC           noticeStats               `json:"projectedNoticesRuleC"`
	BrokenPaths        noticeStats               `json:"brokenPathReferences"`
	LowerResolved      map[string]*formStats     `json:"lowercaseFormsThatResolve"`
	LowerResolvedItems []countedText             `json:"lowercaseResolvedTop"`
	TopUnresolved      []countedText             `json:"topUnresolved"`
	TopAmbiguous       []countedText             `json:"topAmbiguous"`
	TopBroken          []countedText             `json:"topBrokenPaths"`
	ResolvedTop        map[string][]countedText  `json:"topResolvedByForm"`
	DocumentedA        []string                  `json:"documentedSymbolsRuleA"`
	DocumentedB        []string                  `json:"documentedSymbolsRuleB"`
}

func readRefsResult(file string) (*refsResult, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	var r refsResult
	if err := json.Unmarshal(data, &r); err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	return &r, nil
}

func runRefs(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("refs", flag.ContinueOnError)
	fs.SetOutput(stderr)
	repo := fs.String("repo", "", "path of the Git repository (read only)")
	out := fs.String("out", "", "write the result as JSON to this file")
	if err := fs.Parse(args); err != nil {
		return usageError(err.Error())
	}
	if *repo == "" || fs.NArg() != 0 {
		return usageError("refs: -repo is required")
	}
	res, err := measureRefs(*repo)
	if err != nil {
		return err
	}
	_, _ = fmt.Fprint(stdout, refsSummary(res))
	if *out != "" {
		return writeJSON(*out, res)
	}
	return nil
}

func isDocPath(p string) bool {
	if !strings.HasSuffix(p, ".md") {
		return false
	}
	for _, c := range strings.Split(p, "/") {
		if c == "vendor" || c == "testdata" {
			return false
		}
	}
	return true
}

type spanKey struct{ doc, text string }

func measureRefs(repo string) (*refsResult, error) {
	head, err := resolveCommit(repo, "HEAD")
	if err != nil {
		return nil, err
	}
	date, err := commitDate(repo, head)
	if err != nil {
		return nil, err
	}
	entries, err := listTree(repo, head)
	if err != nil {
		return nil, err
	}
	ix := newRepoIndex(entries)
	blobs, err := newBlobReader(repo)
	if err != nil {
		return nil, err
	}
	defer func() { _ = blobs.close() }()

	res := &refsResult{Repo: repo, Head: head, HeadDate: date, GoVersion: runtime.Version(), TrackedFiles: len(entries),
		Explicit: map[string]map[string]int{}, Forms: map[string]*formStats{}}

	// Symbol index of HEAD from the non-test Go files.
	dirFiles := map[string][]*ParsedFile{}
	for _, e := range entries {
		if !relevantGoPath(e.Path, false) {
			continue
		}
		src, err := blobs.read(e.Blob)
		if err != nil {
			return nil, err
		}
		pf, err := ParseGoFile(e.Path, src)
		if err != nil {
			res.ParseFailures++
			continue
		}
		res.GoFilesIndexed++
		dirFiles[pf.Dir] = append(dirFiles[pf.Dir], pf)
	}
	var syms []*Symbol
	for dir, list := range dirFiles {
		sort.Slice(list, func(i, j int) bool { return list[i].Path < list[j].Path })
		m, _ := AggregateDir(dir, list)
		for _, s := range m {
			syms = append(syms, s)
		}
	}
	res.SymbolsIndexed = len(syms)
	si := buildSymbolIndex(syms)

	// Documents.
	md := goldmark.New(goldmark.WithExtensions(extension.Table, extension.Strikethrough))
	docs := map[string]*parsedDoc{}
	var docPaths []string
	for _, e := range entries {
		if !isDocPath(e.Path) {
			continue
		}
		src, err := blobs.read(e.Blob)
		if err != nil {
			return nil, err
		}
		docs[e.Path] = parseDoc(md, e.Path, normalizeNewlines(src))
		docPaths = append(docPaths, e.Path)
	}
	sort.Strings(docPaths)
	res.Documents = len(docPaths)

	// Explicit references.
	for _, dp := range docPaths {
		d := docs[dp]
		res.DocumentLines += d.lines
		res.Autolinks += d.auto
		for _, dest := range d.links {
			res.ExplicitTotal++
			lc := classifyLink(dest, dp, ix, docs)
			st := "ok"
			if !lc.OK {
				st = "broken"
			}
			if res.Explicit[lc.Category] == nil {
				res.Explicit[lc.Category] = map[string]int{}
			}
			res.Explicit[lc.Category][st]++
			if lc.Anchor != "" {
				if res.Explicit["anchor"] == nil {
					res.Explicit["anchor"] = map[string]int{}
				}
				res.Explicit["anchor"][lc.Anchor]++
			}
		}
	}

	// Inferred references.
	type tally struct {
		count int
		docs  map[string]bool
		form  string
	}
	resolvedBy := map[string]map[string]*tally{}
	unresolved, ambiguous, broken, lowerOK := map[string]*tally{}, map[string]*tally{}, map[string]*tally{}, map[string]*tally{}
	bump := func(m map[string]*tally, c spanClass, doc string) {
		t := m[c.Text]
		if t == nil {
			t = &tally{docs: map[string]bool{}, form: c.Form}
			m[c.Text] = t
		}
		t.count++
		t.docs[doc] = true
	}
	for _, f := range append(append([]string{}, inferredForms...), bucketForms...) {
		res.Forms[f] = &formStats{}
	}
	res.LowerResolved = map[string]*formStats{formBareLower: {}, formDotLower: {}}
	uniq := map[string]map[spanKey]bool{}
	uniqStatus := map[string]map[spanKey]bool{}
	markUnique := func(m map[string]map[spanKey]bool, key string, k spanKey) bool {
		if m[key] == nil {
			m[key] = map[spanKey]bool{}
		}
		if m[key][k] {
			return false
		}
		m[key][k] = true
		return true
	}
	docA, docB := map[string]bool{}, map[string]bool{}
	noticeSeenA, noticeSeenB, afterSeenA, afterSeenB, brokenSeen := map[spanKey]bool{}, map[spanKey]bool{}, map[spanKey]bool{}, map[spanKey]bool{}, map[spanKey]bool{}
	noticeSeenC, afterSeenC := map[spanKey]bool{}, map[spanKey]bool{}
	addNotice := func(n *noticeStats, seen, afterSeen map[spanKey]bool, k spanKey, st string) {
		n.Occurrences++
		if !seen[k] {
			seen[k] = true
			n.Unique++
		}
		switch st {
		case stResolved:
			n.Unrecorded++
		case stAmbiguous:
			n.Ambiguous++
		case stUnresolved:
			n.Unresolved++
		}
		if st != stResolved {
			n.AfterRecord++
			if !afterSeen[k] {
				afterSeen[k] = true
				n.AfterRecordU++
			}
		}
	}
	for _, dp := range docPaths {
		docDir := dirOf(dp)
		for _, raw := range docs[dp].spans {
			res.SpansTotal++
			c := classifySpan(raw, ix, docDir)
			fsx := res.Forms[c.Form]
			fsx.Occurrences++
			k := spanKey{dp, c.Text}
			if markUnique(uniq, c.Form, k) {
				fsx.Unique++
			}
			status, ids := resolveSpan(c, ix, si, docDir)
			if status == "" {
				continue // non-reference bucket
			}
			newKey := markUnique(uniqStatus, c.Form+"/"+status, k)
			switch status {
			case stResolved:
				fsx.Resolved++
				if newKey {
					fsx.UResolved++
				}
				if resolvedBy[c.Form] == nil {
					resolvedBy[c.Form] = map[string]*tally{}
				}
				bump(resolvedBy[c.Form], c, dp)
			case stAmbiguous:
				fsx.Ambiguous++
				if newKey {
					fsx.UAmbiguous++
				}
				bump(ambiguous, c, dp)
			case stUnresolved:
				fsx.Unresolved++
				if newKey {
					fsx.UUnresolved++
				}
				if c.Form == formPath {
					bump(broken, c, dp)
				} else {
					bump(unresolved, c, dp)
				}
			}
			if c.Form == formPath {
				if status == stUnresolved {
					addNotice(&res.BrokenPaths, brokenSeen, map[spanKey]bool{}, k, status)
				}
				continue
			}
			addNotice(&res.NoticesA, noticeSeenA, afterSeenA, k, status)
			if ruleB(c) {
				addNotice(&res.NoticesB, noticeSeenB, afterSeenB, k, status)
			}
			// Rule C: rule B, and a bare mixed-case identifier (Commit, SITE) that
			// does not resolve to exactly one symbol is not reported at all.
			if ruleB(c) && (c.Form != formBareMixed || status == stResolved) {
				addNotice(&res.NoticesC, noticeSeenC, afterSeenC, k, status)
			}
			if status == stResolved && isSymbolForm(c.Form) {
				for _, id := range ids {
					docA[id] = true
					if ruleB(c) {
						docB[id] = true
					}
				}
			}
			if (c.Form == formBareLower || c.Form == formDotLower) && status == stResolved {
				ls := res.LowerResolved[c.Form]
				ls.Occurrences++
				if markUnique(uniqStatus, "lower/"+c.Form, k) {
					ls.Unique++
				}
				bump(lowerOK, c, dp)
			}
		}
	}
	top := func(m map[string]*tally) []countedText {
		var out []countedText
		for text, t := range m {
			out = append(out, countedText{Text: text, Form: t.form, Count: t.count, Docs: len(t.docs)})
		}
		sort.Slice(out, func(i, j int) bool {
			if out[i].Count != out[j].Count {
				return out[i].Count > out[j].Count
			}
			return out[i].Text < out[j].Text
		})
		if len(out) > 30 {
			out = out[:30]
		}
		return out
	}
	res.TopUnresolved, res.TopAmbiguous, res.TopBroken, res.LowerResolvedItems = top(unresolved), top(ambiguous), top(broken), top(lowerOK)
	res.ResolvedTop = map[string][]countedText{}
	for form, m := range resolvedBy {
		res.ResolvedTop[form] = top(m)
	}
	for id := range docA {
		res.DocumentedA = append(res.DocumentedA, id)
	}
	for id := range docB {
		res.DocumentedB = append(res.DocumentedB, id)
	}
	sort.Strings(res.DocumentedA)
	sort.Strings(res.DocumentedB)
	return res, nil
}

func refsSummary(res *refsResult) string {
	var b strings.Builder
	fmt.Fprintf(&b, "repo: %s\nhead: %s (%s)\ngo: %s\n", res.Repo, res.Head, res.HeadDate, res.GoVersion)
	fmt.Fprintf(&b, "tracked files: %d, documents: %d (%d lines), Go files indexed: %d (%d parse failures), symbols indexed: %d\n",
		res.TrackedFiles, res.Documents, res.DocumentLines, res.GoFilesIndexed, res.ParseFailures, res.SymbolsIndexed)
	fmt.Fprintf(&b, "\nexplicit links: %d (+%d autolinks)\n", res.ExplicitTotal, res.Autolinks)
	for _, k := range sortedKeys(res.Explicit) {
		fmt.Fprintf(&b, "  %-16s ok=%d broken=%d\n", k, res.Explicit[k]["ok"], res.Explicit[k]["broken"])
	}
	fmt.Fprintf(&b, "\ncode spans: %d\n", res.SpansTotal)
	fmt.Fprintf(&b, "  %-20s %6s | %6s %6s %6s | unique (doc,text): %6s %6s %6s %6s\n", "form", "occ", "res", "amb", "unres", "all", "res", "amb", "unres")
	for _, f := range append(append([]string{}, inferredForms...), bucketForms...) {
		s := res.Forms[f]
		fmt.Fprintf(&b, "  %-20s %6d | %6d %6d %6d | %24d %6d %6d %6d\n", f, s.Occurrences, s.Resolved, s.Ambiguous, s.Unresolved, s.Unique, s.UResolved, s.UAmbiguous, s.UUnresolved)
	}
	n := func(name string, x noticeStats) {
		fmt.Fprintf(&b, "  %-28s occurrences=%d unique=%d (unrecorded=%d ambiguous=%d unresolved=%d) after-record: occ=%d unique=%d\n",
			name, x.Occurrences, x.Unique, x.Unrecorded, x.Ambiguous, x.Unresolved, x.AfterRecord, x.AfterRecordU)
	}
	fmt.Fprintf(&b, "\nprojected notices (before any record):\n")
	n("rule A (all identifiers)", res.NoticesA)
	n("rule B (no lowercase/1char)", res.NoticesB)
	n("rule C (B, bare unresolved off)", res.NoticesC)
	n("broken path references", res.BrokenPaths)
	fmt.Fprintf(&b, "\nlowercase forms that resolve:\n")
	for _, f := range []string{formBareLower, formDotLower} {
		fmt.Fprintf(&b, "  %-20s occurrences=%d unique=%d\n", f, res.LowerResolved[f].Occurrences, res.LowerResolved[f].Unique)
	}
	list := func(title string, items []countedText) {
		fmt.Fprintf(&b, "\n%s:\n", title)
		for _, it := range items {
			fmt.Fprintf(&b, "  %4d x %-3d docs  %-20s %s\n", it.Count, it.Docs, it.Form, it.Text)
		}
	}
	list("top unresolved", res.TopUnresolved)
	list("top ambiguous", res.TopAmbiguous)
	list("top broken paths", res.TopBroken)
	list("lowercase spans that resolve (top)", res.LowerResolvedItems)
	for _, f := range []string{formBareMixed, formQualified, formCall, formFilename} {
		list("top resolved "+f, res.ResolvedTop[f])
	}
	fmt.Fprintf(&b, "\ndocumented symbols: rule A=%d, rule B=%d\n", len(res.DocumentedA), len(res.DocumentedB))
	return b.String()
}
