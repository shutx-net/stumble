package acceptance

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// lastAC is the number of acceptance criteria of init-plan §16.
const lastAC = 26

// TestEveryACHasATest fails when one of AC-01 to AC-26 has no TestACnn_*
// function in this package.
func TestEveryACHasATest(t *testing.T) {
	files, err := filepath.Glob("*_test.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	var names []string
	for _, name := range files {
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		f, err := parser.ParseFile(fset, name, src, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		for _, decl := range f.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil {
				names = append(names, fn.Name.Name)
			}
		}
	}
	for n := 1; n <= lastAC; n++ {
		prefix := fmt.Sprintf("TestAC%02d_", n)
		found := false
		for _, name := range names {
			if strings.HasPrefix(name, prefix) && len(name) > len(prefix) {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("AC-%02d has no %s* test", n, prefix)
		}
	}
}
