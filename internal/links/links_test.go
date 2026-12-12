package links

import (
	"slices"
	"strings"
	"testing"
)

func TestParseDefaultsAndSorting(t *testing.T) {
	ls, err := Parse([]byte(`
[[links]]
id = "a"
section = "docs/a.md#x"
target = "go:m/p:F()."
relation = "describes"

[[links]]
id = "b.1_2-3"
section = "docs/a.md"
target = "go:m/p:G()."
relation = "describes"
watch = ["body", "signature", "body"]
`))
	if err != nil {
		t.Fatal(err)
	}
	if len(ls) != 2 || !slices.Equal(ls[0].Watch, []string{"signature"}) || !slices.Equal(ls[1].Watch, []string{"body", "signature"}) {
		t.Errorf("links = %+v", ls)
	}
	if !ls[1].Watches(WatchBody) || ls[0].Watches(WatchBody) {
		t.Error("Watches is wrong")
	}
}

func TestParseErrors(t *testing.T) {
	for _, tc := range []struct{ name, src, want string }{
		{"id with space", "[[links]]\nid = \"a b\"\n", "id must match"},
		{"target without namespace", "[[links]]\nid = \"a\"\nsection = \"s\"\ntarget = \"go:F\"\nrelation = \"describes\"\n", "not a symbol ID"},
		{"windows path", "[[links]]\nid = \"a\"\nsection = \"s\"\ntarget = \"C:\\\\dir\\\\f.go\"\nrelation = \"describes\"\n", "not a symbol ID"},
	} {
		_, err := Parse([]byte(tc.src))
		if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), Path) {
			t.Errorf("%s: err = %v", tc.name, err)
		}
	}
}

func TestLoadMissingFile(t *testing.T) {
	ls, err := Load(t.TempDir())
	if err != nil || ls != nil {
		t.Errorf("Load = %v, %v", ls, err)
	}
}
