package stubanalyzer_test

import (
	"context"
	"io/fs"
	"os"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/shutx-net/stumble/internal/analyzer"
	"github.com/shutx-net/stumble/internal/analyzer/analyzertest"
	"github.com/shutx-net/stumble/internal/analyzer/stubanalyzer"
)

func TestConformance(t *testing.T) {
	fsys := os.DirFS("testdata/repo")
	var files []string
	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(p, ".stub") {
			files = append(files, p)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	analyzertest.Run(t, stubanalyzer.New(), fsys, files)
}

func TestSymbols(t *testing.T) {
	fsys := os.DirFS("testdata/repo")
	res, err := stubanalyzer.New().Analyze(context.Background(), analyzer.Request{
		Files: []string{"a.stub", "pkg/b.stub", "pkg/inner/c.stub"}, Mode: analyzer.ModeSyntactic, FS: fsys,
	})
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, s := range res.Symbols {
		ids = append(ids, s.ID)
	}
	want := []string{"stub:.:Hash().", "stub:.:Limit.", "stub:.:Store#", "stub:pkg/inner:Hash().", "stub:pkg:Hash()."}
	if !slices.Equal(ids, want) {
		t.Fatalf("IDs = %q, want %q", ids, want)
	}
	inner := res.Symbols[3]
	if len(inner.Definitions) != 2 || !slices.Equal(inner.LookupNames, []string{"Hash", "inner.Hash"}) {
		t.Errorf("inner symbol = %+v", inner)
	}
}

func TestMisbehaviour(t *testing.T) {
	fsys := fstest.MapFS{
		"ok.stub":      {Data: []byte("func A sig=1 body=2\n")},
		"partial.stub": {Data: []byte("!partial\nfunc B sig=1 body=2\n")},
		"junk.stub":    {Data: []byte("nonsense\n")},
		"fail.stub":    {Data: []byte("func C sig=1 body=2\n!fail\n")},
	}
	run := func(files ...string) analyzer.Result {
		res, err := stubanalyzer.New().Analyze(context.Background(), analyzer.Request{Files: files, Mode: analyzer.ModeSyntactic, FS: fsys})
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	if res := run("ok.stub"); res.Status != analyzer.StatusComplete {
		t.Errorf("ok: %s", res.Status)
	}
	if res := run("ok.stub", "partial.stub"); res.Status != analyzer.StatusPartial || len(res.Symbols) != 2 {
		t.Errorf("partial: %s, %d symbols", res.Status, len(res.Symbols))
	}
	if res := run("junk.stub"); res.Status != analyzer.StatusPartial || len(res.Diagnostics) != 1 {
		t.Errorf("junk: %+v", res)
	}
	if res := run("ok.stub", "fail.stub"); res.Status != analyzer.StatusFailed || len(res.Symbols) != 0 {
		t.Errorf("fail: %+v", res)
	}
}
