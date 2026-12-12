package acceptance

import (
	"testing"

	"github.com/shutx-net/stumble/internal/diag"
	"github.com/shutx-net/stumble/internal/testkit"
)

func TestWorkItem2_BrokenAnchor(t *testing.T) {
	dir := testkit.NewRepo(t, map[string]string{
		"docs/main.md": "# Main\n\n" +
			"[a](other.md#missing)\n\n" +
			"[b](#missing)\n\n" +
			"[c](other.md#existing-heading)\n\n" +
			"[d](other.md#setup-1)\n\n" +
			"[e](other.md#x)\n\n" +
			"[f](../main.go#L10)\n\n" +
			"[g](#main)\n\n" +
			"[h](other.md#EXISTING-HEADING)\n",
		"docs/other.md": "# Other\n\n## Existing Heading\n\n## Setup\n\n## Setup\n\n<a id=\"x\"></a>\n",
		"main.go":       "package main\n",
		"go.mod":        "module example.org/fixture\n", // keeps the Go analyzer complete
	})
	rep, code := testkit.CheckJSON(t, dir)
	if code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}
	if len(rep.Diagnostics) != 2 {
		t.Fatalf("want two diagnostics, got %+v", rep.Diagnostics)
	}
	a := rep.Find(diag.BrokenReference, "docs/main.md", 3)
	if len(a) != 1 || a[0].Message != "Anchor `#missing` not found in docs/other.md." {
		t.Errorf("other.md#missing: %+v", a)
	}
	b := rep.Find(diag.BrokenReference, "docs/main.md", 5)
	if len(b) != 1 || b[0].Message != "Anchor `#missing` not found in docs/main.md." {
		t.Errorf("#missing: %+v", b)
	}
}
