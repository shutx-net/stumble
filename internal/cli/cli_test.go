package cli

import (
	"bytes"
	"flag"
	"slices"
	"testing"
)

func TestParseFlags(t *testing.T) {
	tests := []struct {
		name     string
		args     []string
		wantPos  []string
		wantDoc  bool
		wantFmt  string
		wantCode int
		wantDone bool
	}{
		{"flags first", []string{"--doc", "id"}, []string{"id"}, true, "text", 0, false},
		{"flags after", []string{"id", "--doc"}, []string{"id"}, true, "text", 0, false},
		{"single dash", []string{"id", "-doc", "-format", "json"}, []string{"id"}, true, "json", 0, false},
		{"interleaved", []string{"a", "--format=json", "b", "--doc", "c"}, []string{"a", "b", "c"}, true, "json", 0, false},
		{"double dash", []string{"a", "--", "--doc", "b"}, []string{"a", "--doc", "b"}, false, "text", 0, false},
		{"none", nil, nil, false, "text", 0, false},
		{"unknown flag", []string{"id", "--nope"}, nil, false, "text", 2, true},
		{"help", []string{"-h"}, nil, false, "text", 0, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fs := flag.NewFlagSet("t", flag.ContinueOnError)
			doc := fs.Bool("doc", false, "")
			format := fs.String("format", "text", "")
			var out, errOut bytes.Buffer
			pos, code, done := parseFlags(Env{Stdout: &out, Stderr: &errOut}, fs, "usage", tt.args)
			if done != tt.wantDone || code != tt.wantCode {
				t.Fatalf("done=%v code=%d, want done=%v code=%d", done, code, tt.wantDone, tt.wantCode)
			}
			if done {
				return
			}
			if !slices.Equal(pos, tt.wantPos) || *doc != tt.wantDoc || *format != tt.wantFmt {
				t.Errorf("pos=%v doc=%v format=%q", pos, *doc, *format)
			}
		})
	}
}
