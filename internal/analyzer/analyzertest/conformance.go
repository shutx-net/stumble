// Package analyzertest is the conformance suite every analyzer must pass
// (init-plan section 6.6). It checks the properties the core relies on:
// a well-formed result, deterministic output independent of the order of the
// requested files, and a model that survives a JSON round trip, which is what
// an out-of-process analyzer has to guarantee.
package analyzertest

import (
	"bytes"
	"context"
	"encoding/json"
	"io/fs"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/shutx-net/stumble/internal/analyzer"
)

// Run analyzes files of fsys with a and fails t when the analyzer breaks the
// contract. files are repository-relative paths; the suite sorts a copy. The
// fixtures must make the analyzer produce at least one symbol, so the suite
// cannot pass without checking anything.
func Run(t *testing.T, a analyzer.Analyzer, fsys fs.FS, files []string) {
	t.Helper()
	info := a.Info()
	for _, p := range analyzer.ValidateInfo(info) {
		t.Errorf("info: %s", p)
	}
	if t.Failed() {
		return
	}
	sorted := slices.Clone(files)
	slices.Sort(sorted)
	mode := info.Modes[0]
	req := analyzer.Request{Files: sorted, Mode: mode, FS: fsys}

	first := analyze(t, a, req)
	if first.Status == analyzer.StatusFailed {
		t.Fatalf("analysis failed: %+v", first.Diagnostics)
	}
	if len(first.Symbols) == 0 {
		t.Fatal("the fixtures produced no symbol; the conformance run would prove nothing")
	}
	for _, p := range analyzer.Validate(info, req, first) {
		t.Errorf("invalid result: %s", p)
	}
	checkRanges(t, fsys, first)
	checkSorted(t, first)

	t.Run("deterministic", func(t *testing.T) {
		again := analyze(t, a, req)
		if !reflect.DeepEqual(first, again) {
			t.Errorf("two runs on the same request differ:\nfirst:  %s\nsecond: %s", dump(first), dump(again))
		}
	})
	t.Run("file order", func(t *testing.T) {
		rng := rand.New(rand.NewPCG(1, 2))
		orders := [][]string{slices.Clone(sorted)}
		slices.Reverse(orders[0])
		for range 3 {
			shuffled := slices.Clone(sorted)
			rng.Shuffle(len(shuffled), func(i, j int) { shuffled[i], shuffled[j] = shuffled[j], shuffled[i] })
			orders = append(orders, shuffled)
		}
		for _, order := range orders {
			other := analyze(t, a, analyzer.Request{Files: order, Mode: mode, FS: fsys})
			if !reflect.DeepEqual(first, other) {
				t.Errorf("the result depends on the order of the files %v:\nsorted: %s\nother:  %s", order, dump(first), dump(other))
			}
		}
	})
	t.Run("json round trip", func(t *testing.T) {
		encoded, err := json.Marshal(first)
		if err != nil {
			t.Fatal(err)
		}
		var decoded analyzer.Result
		if err := json.Unmarshal(encoded, &decoded); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(first, decoded) {
			t.Errorf("the result changed in a JSON round trip:\nbefore: %s\nafter:  %s", dump(first), dump(decoded))
		}
		again, err := json.Marshal(decoded)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(encoded, again) {
			t.Errorf("the encoding is not stable:\n%s\n%s", encoded, again)
		}
	})
}

func analyze(t *testing.T, a analyzer.Analyzer, req analyzer.Request) analyzer.Result {
	t.Helper()
	res, err := a.Analyze(context.Background(), req)
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	return res
}

func dump(res analyzer.Result) string {
	b, err := json.Marshal(res)
	if err != nil {
		return err.Error()
	}
	return string(b)
}

// checkRanges verifies that every range lies within the file.
func checkRanges(t *testing.T, fsys fs.FS, res analyzer.Result) {
	t.Helper()
	lines := map[string]int{}
	for _, s := range res.Symbols {
		for _, d := range s.Definitions {
			n, ok := lines[d.Path]
			if !ok {
				src, err := fs.ReadFile(fsys, d.Path)
				if err != nil {
					t.Errorf("symbol %q: cannot read %s: %v", s.ID, d.Path, err)
					continue
				}
				n = lineCount(src)
				lines[d.Path] = n
			}
			if d.Range.EndLine > n {
				t.Errorf("symbol %q: range %d-%d is beyond the %d lines of %s",
					s.ID, d.Range.StartLine, d.Range.EndLine, n, d.Path)
			}
		}
	}
}

// lineCount counts the lines of a file; a last line without a newline counts.
func lineCount(src []byte) int {
	n := bytes.Count(src, []byte("\n"))
	if len(src) > 0 && src[len(src)-1] != '\n' {
		n++
	}
	return n
}

// checkSorted verifies the ordering rules that make the output reproducible.
func checkSorted(t *testing.T, res analyzer.Result) {
	t.Helper()
	if !slices.IsSortedFunc(res.Symbols, func(a, b analyzer.Symbol) int { return strings.Compare(a.ID, b.ID) }) {
		t.Error("symbols are not sorted by ID")
	}
	for _, s := range res.Symbols {
		sorted := slices.IsSortedFunc(s.Definitions, func(a, b analyzer.Definition) int {
			if c := strings.Compare(a.Path, b.Path); c != 0 {
				return c
			}
			return a.Range.StartLine - b.Range.StartLine
		})
		if !sorted {
			t.Errorf("definitions of %q are not sorted by path and line", s.ID)
		}
	}
	if !slices.IsSortedFunc(res.Diagnostics, func(a, b analyzer.Diagnostic) int {
		return strings.Compare(a.Path+"\x00"+a.Message, b.Path+"\x00"+b.Message)
	}) {
		t.Error("diagnostics are not sorted by path and message")
	}
	if !slices.IsSortedFunc(res.Skipped, func(a, b analyzer.SkippedFile) int { return strings.Compare(a.Path, b.Path) }) {
		t.Error("skipped files are not sorted by path")
	}
}
