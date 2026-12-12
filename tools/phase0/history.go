package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"runtime"
	"sort"
	"strings"
)

// Replay of the first-parent Git history. After every commit the symbols of the
// directories it touched are recomputed and compared with the previous state.
//
// A "re-review request" is one symbol in one commit whose watched digest changed:
//
//	watch=[signature]       the signature digest changed
//	watch=[signature, body] the signature digest or the body digest changed
//
// Added and removed symbols are not requests.

const (
	classAdded    = "added"
	classRemoved  = "removed"
	classSig      = "signature-changed"
	classBodyOnly = "body-only-changed"
)

// Symbol sets for the re-review estimates.
const (
	setAll         = "all"
	setExported    = "exported"
	setDocumentedA = "documented-A"
	setDocumentedB = "documented-B"
)

var estimateSets = []string{setAll, setExported, setDocumentedA, setDocumentedB}

type historyResult struct {
	Repo               string `json:"repo"`
	Head               string `json:"head"`
	HeadDate           string `json:"headDate"`
	GoVersion          string `json:"goVersion"`
	FingerprintVersion string `json:"fingerprintVersion"`
	IncludeTests       bool   `json:"includeTests"`

	CommitsReplayed       int `json:"commitsReplayed"`
	Transitions           int `json:"transitions"` // commits that have a first parent
	CommitsTouchingGo     int `json:"commitsTouchingGo"`
	CommitsWithSigChange  int `json:"commitsWithSignatureChange"`
	CommitsWithBodyOnly   int `json:"commitsWithBodyOnlyChange"`
	CommitsWithAnyChange  int `json:"commitsWithSignatureOrBodyChange"`
	ParseFailures         int `json:"parseFailures"`
	ParseFailureFiles     int `json:"parseFailureDistinctBlobs"`
	GoFilesAtHead         int `json:"goFilesAtHead"`
	ForeignFilesAtHead    int `json:"foreignPackageFilesSkippedAtHead"`
	SymbolsAtHead         int `json:"symbolsAtHead"`
	SymbolsEver           int `json:"symbolsEver"`
	SymbolsEverChanged    int `json:"symbolsEverChanged"`
	MultiVariantAtHead    int `json:"multiVariantSymbolsAtHead"`
	DocumentedProvidedA   int `json:"documentedProvidedA"`
	DocumentedLiveA       int `json:"documentedLiveAtHeadA"`
	DocumentedProvidedB   int `json:"documentedProvidedB"`
	DocumentedLiveB       int `json:"documentedLiveAtHeadB"`
	DocumentedEverMatched int `json:"documentedEverSeenA"`

	Events     map[string]int            `json:"eventsByClass"`
	ByKind     map[string]map[string]int `json:"eventsByKind"`
	ByExported map[string]map[string]int `json:"eventsByVisibility"`
	SymbolsAt  map[string]map[string]int `json:"symbolsAtHeadByKind"`
	Dist       map[string]distribution   `json:"perSymbolDistribution"`
	Estimates  map[string]estimate       `json:"reReviewEstimates"`
	TopChanged []changedSymbol           `json:"topChangedSymbols"`
}

type distribution struct {
	Symbols int `json:"symbols"` // symbols with at least one such change
	Median  int `json:"median"`
	P90     int `json:"p90"`
	Max     int `json:"max"`
}

type estimate struct {
	Symbols               int     `json:"symbolsInSetAtHead"`
	SigRequests           int     `json:"requestsWatchSignature"`
	SigBodyRequests       int     `json:"requestsWatchSignatureAndBody"`
	SigPer100Commits      float64 `json:"requestsPer100CommitsWatchSignature"`
	SigBodyPer100Commits  float64 `json:"requestsPer100CommitsWatchSignatureAndBody"`
	Ratio                 float64 `json:"ratioSignatureAndBodyOverSignature"`
	CommitsWithSigReq     int     `json:"commitsWithRequestWatchSignature"`
	CommitsWithSigBodyReq int     `json:"commitsWithRequestWatchSignatureAndBody"`
}

type changedSymbol struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"`
	SigN     int    `json:"signatureChanges"`
	BodyOnly int    `json:"bodyOnlyChanges"`
}

type symCounts struct {
	sig, bodyOnly int
	kind          string
}

type replay struct {
	repo         string
	includeTests bool
	blobs        *blobReader
	cache        map[string]*ParsedFile // parsed result by blob
	failed       map[string]bool
	files        map[string]*ParsedFile            // current parsed files by path
	dirFiles     map[string]map[string]*ParsedFile // dir -> path -> file
	agg          map[string]map[string]*Symbol     // dir -> desc -> symbol
	res          *historyResult
	counts       map[string]*symCounts
	seen         map[string]bool
	docA, docB   map[string]bool
	reqSig       map[string]int
	reqSigBody   map[string]int
	commitSig    map[string]int
	commitSigBod map[string]int
}

func runHistory(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("history", flag.ContinueOnError)
	fs.SetOutput(stderr)
	repo := fs.String("repo", "", "path of the Git repository (read only)")
	includeTests := fs.Bool("include-tests", false, "include _test.go files")
	documented := fs.String("documented", "", "refs.json written by the refs subcommand")
	out := fs.String("out", "", "write the result as JSON to this file")
	if err := fs.Parse(args); err != nil {
		return usageError(err.Error())
	}
	if *repo == "" || fs.NArg() != 0 {
		return usageError("history: -repo is required")
	}
	r := &replay{
		repo: *repo, includeTests: *includeTests,
		cache: map[string]*ParsedFile{}, failed: map[string]bool{},
		files: map[string]*ParsedFile{}, dirFiles: map[string]map[string]*ParsedFile{},
		agg: map[string]map[string]*Symbol{}, counts: map[string]*symCounts{}, seen: map[string]bool{},
		docA: map[string]bool{}, docB: map[string]bool{},
		reqSig: map[string]int{}, reqSigBody: map[string]int{}, commitSig: map[string]int{}, commitSigBod: map[string]int{},
	}
	if *documented != "" {
		refs, err := readRefsResult(*documented)
		if err != nil {
			return err
		}
		for _, id := range refs.DocumentedA {
			r.docA[id] = true
		}
		for _, id := range refs.DocumentedB {
			r.docB[id] = true
		}
	}
	res, err := r.run()
	if err != nil {
		return err
	}
	_, _ = fmt.Fprint(stdout, historySummary(res))
	if *out != "" {
		return writeJSON(*out, res)
	}
	return nil
}

func writeJSON(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o644)
}

// relevantGoPath applies the Go scope rules: no vendor/ or testdata/ directories,
// no path component starting with "." or "_", and no _test.go files unless asked.
func relevantGoPath(path string, includeTests bool) bool {
	if !strings.HasSuffix(path, ".go") {
		return false
	}
	if !includeTests && strings.HasSuffix(path, "_test.go") {
		return false
	}
	for _, c := range strings.Split(path, "/") {
		if c == "vendor" || c == "testdata" || strings.HasPrefix(c, ".") || strings.HasPrefix(c, "_") {
			return false
		}
	}
	return true
}

func (r *replay) run() (*historyResult, error) {
	head, err := resolveCommit(r.repo, "HEAD")
	if err != nil {
		return nil, err
	}
	date, err := commitDate(r.repo, head)
	if err != nil {
		return nil, err
	}
	commits, err := firstParentHistory(r.repo, head)
	if err != nil {
		return nil, err
	}
	r.blobs, err = newBlobReader(r.repo)
	if err != nil {
		return nil, err
	}
	defer func() { _ = r.blobs.close() }()

	r.res = &historyResult{
		Repo: r.repo, Head: head, HeadDate: date, GoVersion: runtime.Version(),
		FingerprintVersion: fingerprintVersion, IncludeTests: r.includeTests,
		CommitsReplayed: len(commits),
		Events:          map[string]int{}, ByKind: map[string]map[string]int{}, ByExported: map[string]map[string]int{},
	}
	failedBlobs := map[string]bool{}
	for i, commit := range commits {
		var changes []Change
		if i == 0 {
			entries, err := listTree(r.repo, commit)
			if err != nil {
				return nil, err
			}
			for _, e := range entries {
				changes = append(changes, Change(e))
			}
		} else {
			changes, err = diffFirstParent(r.repo, commits[i-1], commit)
			if err != nil {
				return nil, err
			}
		}
		if err := r.applyCommit(i, changes, failedBlobs); err != nil {
			return nil, fmt.Errorf("commit %s: %w", commit, err)
		}
	}
	r.res.ParseFailureFiles = len(failedBlobs)
	if len(commits) > 0 {
		r.res.Transitions = len(commits) - 1
	}
	r.finish()
	return r.res, nil
}

// parseBlob returns the parsed file for a blob. parseErr is a Go syntax error
// (counted, not fatal); err is an I/O error from git.
func (r *replay) parseBlob(path, blob string) (pf *ParsedFile, parseErr, err error) {
	if cached, ok := r.cache[blob]; ok {
		cp := *cached
		cp.Path, cp.Dir = path, dirOf(path)
		return &cp, nil, nil
	}
	if r.failed[blob] {
		return nil, fmt.Errorf("parse failure (cached)"), nil
	}
	src, err := r.blobs.read(blob)
	if err != nil {
		return nil, nil, err
	}
	pf, perr := ParseGoFile(path, src)
	if perr != nil {
		r.failed[blob] = true
		return nil, perr, nil
	}
	r.cache[blob] = pf
	return pf, nil, nil
}

func (r *replay) applyCommit(index int, changes []Change, failedBlobs map[string]bool) error {
	affected := map[string]bool{}
	for _, c := range changes {
		if !relevantGoPath(c.Path, r.includeTests) {
			continue
		}
		dir := dirOf(c.Path)
		affected[dir] = true
		if c.Blob == "" {
			delete(r.files, c.Path)
			if m := r.dirFiles[dir]; m != nil {
				delete(m, c.Path)
			}
			continue
		}
		pf, parseErr, err := r.parseBlob(c.Path, c.Blob)
		if err != nil {
			return err
		}
		if parseErr != nil {
			// Keep the previous symbols of this file; count the failure.
			r.res.ParseFailures++
			failedBlobs[c.Blob] = true
			continue
		}
		r.files[c.Path] = pf
		if r.dirFiles[dir] == nil {
			r.dirFiles[dir] = map[string]*ParsedFile{}
		}
		r.dirFiles[dir][c.Path] = pf
	}
	if len(affected) == 0 {
		return nil
	}
	if index > 0 {
		r.res.CommitsTouchingGo++
	}
	dirs := make([]string, 0, len(affected))
	for d := range affected {
		dirs = append(dirs, d)
	}
	sort.Strings(dirs)
	var sigChange, bodyOnly bool
	commitSets := map[string][2]bool{}
	for _, dir := range dirs {
		var list []*ParsedFile
		for _, f := range r.dirFiles[dir] {
			list = append(list, f)
		}
		sort.Slice(list, func(i, j int) bool { return list[i].Path < list[j].Path })
		var next map[string]*Symbol
		if len(list) > 0 {
			next, _ = AggregateDir(dir, list)
		}
		prev := r.agg[dir]
		if len(next) == 0 {
			delete(r.agg, dir)
		} else {
			r.agg[dir] = next
		}
		for _, s := range next {
			r.seen[s.ID()] = true
		}
		if index == 0 {
			continue // the first commit is the initial state, not a change
		}
		descs := map[string]bool{}
		for d := range prev {
			descs[d] = true
		}
		for d := range next {
			descs[d] = true
		}
		for d := range descs {
			p, n := prev[d], next[d]
			switch {
			case p == nil:
				r.event(n, classAdded)
			case n == nil:
				r.event(p, classRemoved)
			case p.Sig != n.Sig:
				r.event(n, classSig)
				sigChange = true
				r.request(n, true, commitSets)
			case p.Body != n.Body:
				r.event(n, classBodyOnly)
				bodyOnly = true
				r.request(n, false, commitSets)
			}
		}
	}
	if sigChange {
		r.res.CommitsWithSigChange++
	}
	if bodyOnly {
		r.res.CommitsWithBodyOnly++
	}
	if sigChange || bodyOnly {
		r.res.CommitsWithAnyChange++
	}
	for set, flags := range commitSets {
		if flags[0] {
			r.commitSig[set]++
		}
		if flags[1] {
			r.commitSigBod[set]++
		}
	}
	return nil
}

func vis(exported bool) string {
	if exported {
		return "exported"
	}
	return "unexported"
}

func bump(m map[string]map[string]int, k1, k2 string) {
	if m[k1] == nil {
		m[k1] = map[string]int{}
	}
	m[k1][k2]++
}

func (r *replay) event(s *Symbol, class string) {
	r.res.Events[class]++
	bump(r.res.ByKind, s.Kind, class)
	bump(r.res.ByExported, vis(s.Exported), class)
	if class == classSig || class == classBodyOnly {
		c := r.counts[s.ID()]
		if c == nil {
			c = &symCounts{kind: s.Kind}
			r.counts[s.ID()] = c
		}
		if class == classSig {
			c.sig++
		} else {
			c.bodyOnly++
		}
	}
}

func (r *replay) sets(s *Symbol) []string {
	out := []string{setAll}
	if s.Exported {
		out = append(out, setExported)
	}
	if r.docA[s.ID()] {
		out = append(out, setDocumentedA)
	}
	if r.docB[s.ID()] {
		out = append(out, setDocumentedB)
	}
	return out
}

// request tallies one re-review request under both watch policies. isSig is true
// when the signature digest changed; a body-only change triggers only
// watch=[signature, body].
func (r *replay) request(s *Symbol, isSig bool, commitSets map[string][2]bool) {
	for _, set := range r.sets(s) {
		flags := commitSets[set]
		if isSig {
			r.reqSig[set]++
			flags[0] = true
		}
		r.reqSigBody[set]++
		flags[1] = true
		commitSets[set] = flags
	}
}

func dist(values []int) distribution {
	if len(values) == 0 {
		return distribution{}
	}
	sort.Ints(values)
	rank := func(p float64) int {
		i := int(math.Ceil(p*float64(len(values)))) - 1
		return values[max(i, 0)]
	}
	return distribution{Symbols: len(values), Median: rank(0.5), P90: rank(0.9), Max: values[len(values)-1]}
}

func (r *replay) finish() {
	res := r.res
	res.SymbolsAt = map[string]map[string]int{}
	live := map[string]*Symbol{}
	dirs := make([]string, 0, len(r.agg))
	for d := range r.agg {
		dirs = append(dirs, d)
	}
	sort.Strings(dirs)
	for _, d := range dirs {
		for _, s := range r.agg[d] {
			live[s.ID()] = s
			res.SymbolsAtHead++
			if s.Variants > 1 {
				res.MultiVariantAtHead++
			}
			bump(res.SymbolsAt, s.Kind, vis(s.Exported))
		}
	}
	res.GoFilesAtHead = len(r.files)
	for _, dir := range dirs {
		var list []*ParsedFile
		for _, f := range r.dirFiles[dir] {
			list = append(list, f)
		}
		_, skipped := AggregateDir(dir, list)
		res.ForeignFilesAtHead += skipped
	}
	res.SymbolsEver = len(r.seen)
	res.SymbolsEverChanged = len(r.counts)
	res.DocumentedProvidedA, res.DocumentedProvidedB = len(r.docA), len(r.docB)
	for id := range r.docA {
		if live[id] != nil {
			res.DocumentedLiveA++
		}
		if r.seen[id] {
			res.DocumentedEverMatched++
		}
	}
	for id := range r.docB {
		if live[id] != nil {
			res.DocumentedLiveB++
		}
	}

	var sigs, bodies []int
	var top []changedSymbol
	for id, c := range r.counts {
		if c.sig > 0 {
			sigs = append(sigs, c.sig)
		}
		if c.bodyOnly > 0 {
			bodies = append(bodies, c.bodyOnly)
		}
		top = append(top, changedSymbol{ID: id, Kind: c.kind, SigN: c.sig, BodyOnly: c.bodyOnly})
	}
	res.Dist = map[string]distribution{"signatureChanges": dist(sigs), "bodyOnlyChanges": dist(bodies)}
	sort.Slice(top, func(i, j int) bool {
		a, b := top[i].SigN+top[i].BodyOnly, top[j].SigN+top[j].BodyOnly
		if a != b {
			return a > b
		}
		return top[i].ID < top[j].ID
	})
	if len(top) > 15 {
		top = top[:15]
	}
	res.TopChanged = top

	res.Estimates = map[string]estimate{}
	for _, set := range estimateSets {
		e := estimate{
			SigRequests: r.reqSig[set], SigBodyRequests: r.reqSigBody[set],
			CommitsWithSigReq: r.commitSig[set], CommitsWithSigBodyReq: r.commitSigBod[set],
		}
		for _, s := range live {
			for _, m := range r.sets(s) {
				if m == set {
					e.Symbols++
				}
			}
		}
		if res.Transitions > 0 {
			e.SigPer100Commits = round2(100 * float64(e.SigRequests) / float64(res.Transitions))
			e.SigBodyPer100Commits = round2(100 * float64(e.SigBodyRequests) / float64(res.Transitions))
		}
		if e.SigRequests > 0 {
			e.Ratio = round2(float64(e.SigBodyRequests) / float64(e.SigRequests))
		}
		res.Estimates[set] = e
	}
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }

func historySummary(res *historyResult) string {
	var b strings.Builder
	fmt.Fprintf(&b, "repo: %s\nhead: %s (%s)\ngo: %s, fingerprint: %s, include-tests: %v\n",
		res.Repo, res.Head, res.HeadDate, res.GoVersion, res.FingerprintVersion, res.IncludeTests)
	fmt.Fprintf(&b, "commits replayed: %d (transitions %d), commits touching Go: %d, parse failures: %d (%d distinct blobs)\n",
		res.CommitsReplayed, res.Transitions, res.CommitsTouchingGo, res.ParseFailures, res.ParseFailureFiles)
	fmt.Fprintf(&b, "at HEAD: %d Go files, %d symbols (%d multi-variant), %d foreign-package files skipped; symbols ever: %d, ever changed: %d\n",
		res.GoFilesAtHead, res.SymbolsAtHead, res.MultiVariantAtHead, res.ForeignFilesAtHead, res.SymbolsEver, res.SymbolsEverChanged)
	fmt.Fprintf(&b, "commits with signature change: %d, with body-only change: %d, with either: %d\n",
		res.CommitsWithSigChange, res.CommitsWithBodyOnly, res.CommitsWithAnyChange)
	fmt.Fprintf(&b, "documented symbols provided: A=%d (live at HEAD %d, ever seen %d), B=%d (live at HEAD %d)\n",
		res.DocumentedProvidedA, res.DocumentedLiveA, res.DocumentedEverMatched, res.DocumentedProvidedB, res.DocumentedLiveB)
	classes := []string{classAdded, classRemoved, classSig, classBodyOnly}
	fmt.Fprintf(&b, "\nevents by class:")
	for _, c := range classes {
		fmt.Fprintf(&b, " %s=%d", c, res.Events[c])
	}
	fmt.Fprintf(&b, "\n\nevents by kind:\n")
	for _, k := range sortedKeys(res.ByKind) {
		fmt.Fprintf(&b, "  %-17s", k)
		for _, c := range classes {
			fmt.Fprintf(&b, " %s=%d", c, res.ByKind[k][c])
		}
		fmt.Fprintln(&b)
	}
	fmt.Fprintf(&b, "\nevents by visibility:\n")
	for _, k := range sortedKeys(res.ByExported) {
		fmt.Fprintf(&b, "  %-17s", k)
		for _, c := range classes {
			fmt.Fprintf(&b, " %s=%d", c, res.ByExported[k][c])
		}
		fmt.Fprintln(&b)
	}
	fmt.Fprintf(&b, "\nper-symbol distribution (symbols with at least one such change):\n")
	for _, k := range []string{"signatureChanges", "bodyOnlyChanges"} {
		d := res.Dist[k]
		fmt.Fprintf(&b, "  %-17s symbols=%d median=%d p90=%d max=%d\n", k, d.Symbols, d.Median, d.P90, d.Max)
	}
	fmt.Fprintf(&b, "\nre-review estimates (requests; per 100 transitions; commits with a request):\n")
	for _, set := range estimateSets {
		e := res.Estimates[set]
		fmt.Fprintf(&b, "  %-13s symbols=%d  sig: %d (%.2f/100c, %d commits)  sig+body: %d (%.2f/100c, %d commits)  ratio=%.2f\n",
			set, e.Symbols, e.SigRequests, e.SigPer100Commits, e.CommitsWithSigReq,
			e.SigBodyRequests, e.SigBodyPer100Commits, e.CommitsWithSigBodyReq, e.Ratio)
	}
	fmt.Fprintf(&b, "\nmost changed symbols:\n")
	for _, t := range res.TopChanged {
		fmt.Fprintf(&b, "  %-60s %-17s sig=%d body-only=%d\n", t.ID, t.Kind, t.SigN, t.BodyOnly)
	}
	return b.String()
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
