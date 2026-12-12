package goanalyzer

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/build/constraint"
	"go/token"
	"slices"
	"strconv"
	"strings"

	"github.com/shutx-net/stumble/internal/analyzer"
	"github.com/shutx-net/stumble/internal/fingerprint"
)

// Go signature and body fingerprints (init-plan section 8.4, schema 1).
//
// A digest is the SHA-256 of a canonical serialization of the go/ast tree
// that is written by hand in this file. Comments, positions and the output of
// go/printer or go/format are never used, so a digest depends only on the
// syntax of a declaration and on the meaningful directives around it, not on
// formatting, line endings, file order or the Go toolchain's printer. Changing
// any rule here changes digests and therefore needs a new schema version.

// digestPrefix returns the prefix of every hash input: "stumble-go-v<schema>"
// and the kind of the fingerprint. fingerprint.Digest adds the newline.
func digestPrefix(kind string) string {
	return "stumble-go-v" + strconv.Itoa(fingerprint.SchemaVersion) + "\n" + kind
}

func digest(kind string, data []byte) string {
	return fingerprint.Digest(digestPrefix(kind), data)
}

// combineVariants merges the digests of all definitions (variants) of one
// symbol. The digests are sorted first, so the file order and the paths do not
// matter.
func combineVariants(kind string, digests []string) string {
	sorted := slices.Clone(digests)
	slices.Sort(sorted)
	return digest(kind+"-set", []byte(strings.Join(sorted, "\n")))
}

// normalizeNewlines makes CRLF and LF sources identical.
func normalizeNewlines(src []byte) []byte {
	return bytes.ReplaceAll(src, []byte("\r\n"), []byte("\n"))
}

// fileFingerprinter computes the digests of the declarations of one file.
type fileFingerprinter struct {
	buildExpr string
	err       error
}

func newFileFingerprinter(f *ast.File) *fileFingerprinter {
	return &fileFingerprinter{buildExpr: fileBuildConstraint(f)}
}

// fileBuildConstraint returns the file's //go:build expression in the
// normalized form of go/build/constraint, or the joined legacy // +build
// lines when there is none.
func fileBuildConstraint(f *ast.File) string {
	var plus []string
	for _, cg := range f.Comments {
		if cg.Pos() >= f.Package {
			break
		}
		for _, c := range cg.List {
			switch {
			case constraint.IsGoBuild(c.Text):
				if x, err := constraint.Parse(c.Text); err == nil {
					return x.String()
				}
				return strings.TrimSpace(c.Text)
			case constraint.IsPlusBuild(c.Text):
				plus = append(plus, strings.TrimSpace(c.Text))
			}
		}
	}
	return strings.Join(plus, "\n")
}

// directives returns the lines of a declaration's doc comment that carry
// meaning for the compiler or the linker: //go:<name>, //export and //extern.
func directives(doc *ast.CommentGroup) []string {
	if doc == nil {
		return nil
	}
	var out []string
	for _, c := range doc.List {
		t := c.Text
		if strings.HasPrefix(t, "//go:") || strings.HasPrefix(t, "//export ") || strings.HasPrefix(t, "//extern ") {
			out = append(out, strings.TrimRight(t, " \t\r"))
		}
	}
	return out
}

// finish adds the directives and the build constraint to the signature and
// returns both digests.
func (fp *fileFingerprinter) finish(sig, body *enc, doc *ast.CommentGroup) (sigDigest, bodyDigest string) {
	sig.open("directives")
	for _, d := range directives(doc) {
		sig.str(d)
	}
	sig.close()
	sig.open("build")
	sig.str(fp.buildExpr)
	sig.close()
	for _, e := range []*enc{sig, body} {
		if e.err != nil && fp.err == nil {
			fp.err = e.err
		}
	}
	return digest(analyzer.FingerprintSignature, sig.b.Bytes()), digest(analyzer.FingerprintBody, body.b.Bytes())
}

// function fingerprints a function or a method. The caller has already
// decided that the declaration is a symbol.
func (fp *fileFingerprinter) function(d *ast.FuncDecl) (string, string) {
	sig, body := &enc{}, &enc{}
	sig.open("func")
	if d.Recv != nil && len(d.Recv.List) == 1 {
		ptr, nargs := receiverShape(d.Recv.List[0].Type)
		sig.open("recv")
		sig.str(receiverBase(d.Recv.List[0].Type))
		sig.boolean(ptr)
		sig.str(strconv.Itoa(nargs))
		sig.close()
	}
	sig.str(d.Name.Name)
	sig.funcType(d.Type, false)
	sig.close()
	if d.Body == nil {
		body.open("nobody")
		body.close()
	} else {
		body.stmt(d.Body)
	}
	return fp.finish(sig, body, d.Doc)
}

// receiverShape returns whether a receiver type is a pointer and how many type
// arguments it has.
func receiverShape(e ast.Expr) (ptr bool, nargs int) {
	for {
		switch x := e.(type) {
		case *ast.ParenExpr:
			e = x.X
		case *ast.StarExpr:
			ptr = true
			e = x.X
		case *ast.IndexExpr:
			nargs = 1
			e = x.X
		case *ast.IndexListExpr:
			nargs = len(x.Indices)
			e = x.X
		default:
			return ptr, nargs
		}
	}
}

// typeSpec fingerprints a type declaration. The body is the whole spec; the
// signature leaves out the unexported fields of a struct type (and their
// tags).
func (fp *fileFingerprinter) typeSpec(s *ast.TypeSpec, doc *ast.CommentGroup) (string, string) {
	sig, body := &enc{}, &enc{}
	for _, e := range []*enc{sig, body} {
		e.open("typespec")
		e.str(s.Name.Name)
		e.fieldList(s.TypeParams)
		e.boolean(s.Assign.IsValid())
		if st, ok := s.Type.(*ast.StructType); ok {
			e.structType(st, e == sig)
		} else {
			e.expr(s.Type)
		}
		e.close()
	}
	return fp.finish(sig, body, doc)
}

// value fingerprints one name of a constant or variable declaration. typ and
// values are the declared type and initializers after implicit repetition;
// index is the position of the spec in its declaration (the value of iota) and
// j the position of the name in the spec. doc is the doc comment that
// belongs to the spec.
func (fp *fileFingerprinter) value(tok token.Token, s *ast.ValueSpec, doc *ast.CommentGroup, typ ast.Expr, values []ast.Expr, index, j int) (string, string) {
	sig, body := &enc{}, &enc{}
	sig.open("value")
	sig.str(tok.String())
	if typ == nil {
		sig.open("untyped")
		sig.close()
	} else {
		sig.expr(typ)
	}
	sig.close()

	body.open("init")
	switch {
	case len(values) == len(s.Names):
		body.expr(values[j])
	case len(values) == 1:
		// "a, b = f()": the position tells the names apart.
		body.expr(values[0])
		body.str("pos=" + strconv.Itoa(j))
	case len(values) == 0:
		body.open("noinit")
		body.close()
	default:
		for _, v := range values {
			body.expr(v)
		}
	}
	if usesIota(values) {
		body.str("iota=" + strconv.Itoa(index))
	}
	body.close()
	return fp.finish(sig, body, doc)
}

func usesIota(values []ast.Expr) bool {
	found := false
	for _, v := range values {
		ast.Inspect(v, func(n ast.Node) bool {
			if id, ok := n.(*ast.Ident); ok && id.Name == "iota" {
				found = true
			}
			return !found
		})
	}
	return found
}

// member fingerprints a struct field or an interface method: the signature
// and the body are the type and the tag.
func (fp *fileFingerprinter) member(typ ast.Expr, tag *ast.BasicLit) (string, string) {
	sig, body := &enc{}, &enc{}
	for _, e := range []*enc{sig, body} {
		e.open("member")
		e.expr(typ)
		if tag != nil {
			e.str(tag.Value)
		}
		e.close()
	}
	return fp.finish(sig, body, nil)
}

// enc writes the canonical serialization: a tree of "(tag ...)" groups whose
// strings are length-prefixed, so no two different trees give the same bytes.
type enc struct {
	b   bytes.Buffer
	err error
}

func (e *enc) open(tag string) { e.b.WriteByte('('); e.b.WriteString(tag) }
func (e *enc) close()          { e.b.WriteByte(')') }
func (e *enc) str(s string)    { fmt.Fprintf(&e.b, " %d:%s", len(s), s) }
func (e *enc) nilNode()        { e.b.WriteString("(nil)") }
func (e *enc) boolean(v bool) {
	if v {
		e.b.WriteString(" T")
	} else {
		e.b.WriteString(" F")
	}
}

func (e *enc) ident(id *ast.Ident) {
	if id == nil {
		e.nilNode()
		return
	}
	e.open("id")
	e.str(id.Name)
	e.close()
}

func (e *enc) exprs(list []ast.Expr) {
	e.open("list")
	for _, x := range list {
		e.expr(x)
	}
	e.close()
}

// fieldList writes the fields of a struct or interface or the type
// parameters. A field that declares several names is written once per name, so
// "a, b int" and "a int; b int" give the same bytes.
func (e *enc) fieldList(fl *ast.FieldList) {
	if fl == nil {
		e.nilNode()
		return
	}
	e.open("fields")
	for _, f := range fl.List {
		e.field(f, f.Names)
	}
	e.close()
}

func (e *enc) field(f *ast.Field, names []*ast.Ident) {
	if len(names) == 0 {
		e.fieldOne(nil, f)
		return
	}
	for _, id := range names {
		e.fieldOne(id, f)
	}
}

func (e *enc) fieldOne(name *ast.Ident, f *ast.Field) {
	e.open("field")
	e.ident(name)
	e.expr(f.Type)
	if f.Tag != nil {
		e.str(f.Tag.Value)
	}
	e.close()
}

// structType writes a struct type. With omitUnexported the unexported fields
// and their tags are left out (the signature of a type declaration).
func (e *enc) structType(n *ast.StructType, omitUnexported bool) {
	e.open("struct")
	if n.Fields == nil {
		e.nilNode()
		e.close()
		return
	}
	e.open("fields")
	for _, f := range n.Fields.List {
		if !omitUnexported {
			e.field(f, f.Names)
			continue
		}
		if len(f.Names) == 0 {
			if token.IsExported(embeddedName(f.Type)) {
				e.field(f, nil)
			}
			continue
		}
		var kept []*ast.Ident
		for _, id := range f.Names {
			if id.IsExported() {
				kept = append(kept, id)
			}
		}
		if len(kept) > 0 {
			e.field(f, kept)
		}
	}
	e.close()
	e.close()
}

// paramList writes parameter or result types. Without names, "a, b int" is
// two int; with names the declared names are written as well (function
// literals in a body, whose parameter names are code).
func (e *enc) paramList(fl *ast.FieldList, withNames bool) {
	if fl == nil {
		e.nilNode()
		return
	}
	e.open("params")
	for _, f := range fl.List {
		if withNames {
			e.field(f, f.Names)
			continue
		}
		for range max(len(f.Names), 1) {
			e.expr(f.Type)
		}
	}
	e.close()
}

// funcType writes a function type. The parameter and result names of a
// function declaration or a function type expression are not part of it.
func (e *enc) funcType(t *ast.FuncType, withNames bool) {
	e.open("functype")
	e.fieldList(t.TypeParams)
	e.paramList(t.Params, withNames)
	e.paramList(t.Results, withNames)
	e.close()
}

func (e *enc) unknown(n any) {
	if e.err == nil {
		e.err = fmt.Errorf("unsupported syntax node %T", n)
	}
	e.open("unknown")
	e.close()
}

func (e *enc) expr(x ast.Expr) {
	switch n := x.(type) {
	case nil:
		e.nilNode()
	case *ast.BadExpr:
		e.open("badexpr")
		e.close()
	case *ast.Ident:
		e.ident(n)
	case *ast.Ellipsis:
		e.open("ellipsis")
		e.expr(n.Elt)
		e.close()
	case *ast.BasicLit:
		e.open("lit")
		e.str(n.Kind.String())
		e.str(n.Value)
		e.close()
	case *ast.FuncLit:
		e.open("funclit")
		e.funcType(n.Type, true)
		e.stmt(n.Body)
		e.close()
	case *ast.CompositeLit:
		e.open("complit")
		e.expr(n.Type)
		e.exprs(n.Elts)
		e.close()
	case *ast.ParenExpr:
		e.open("paren")
		e.expr(n.X)
		e.close()
	case *ast.SelectorExpr:
		e.open("selector")
		e.expr(n.X)
		e.ident(n.Sel)
		e.close()
	case *ast.IndexExpr:
		e.open("index")
		e.expr(n.X)
		e.expr(n.Index)
		e.close()
	case *ast.IndexListExpr:
		e.open("indexlist")
		e.expr(n.X)
		e.exprs(n.Indices)
		e.close()
	case *ast.SliceExpr:
		e.open("slice")
		e.expr(n.X)
		e.expr(n.Low)
		e.expr(n.High)
		e.expr(n.Max)
		e.boolean(n.Slice3)
		e.close()
	case *ast.TypeAssertExpr:
		e.open("typeassert")
		e.expr(n.X)
		e.expr(n.Type)
		e.close()
	case *ast.CallExpr:
		e.open("call")
		e.expr(n.Fun)
		e.exprs(n.Args)
		e.boolean(n.Ellipsis.IsValid())
		e.close()
	case *ast.StarExpr:
		e.open("star")
		e.expr(n.X)
		e.close()
	case *ast.UnaryExpr:
		e.open("unary")
		e.str(n.Op.String())
		e.expr(n.X)
		e.close()
	case *ast.BinaryExpr:
		e.open("binary")
		e.str(n.Op.String())
		e.expr(n.X)
		e.expr(n.Y)
		e.close()
	case *ast.KeyValueExpr:
		e.open("keyvalue")
		e.expr(n.Key)
		e.expr(n.Value)
		e.close()
	case *ast.ArrayType:
		e.open("array")
		e.expr(n.Len)
		e.expr(n.Elt)
		e.close()
	case *ast.StructType:
		e.structType(n, false)
	case *ast.FuncType:
		e.funcType(n, false)
	case *ast.InterfaceType:
		e.open("interface")
		e.fieldList(n.Methods)
		e.close()
	case *ast.MapType:
		e.open("map")
		e.expr(n.Key)
		e.expr(n.Value)
		e.close()
	case *ast.ChanType:
		e.open("chan")
		e.str(strconv.Itoa(int(n.Dir)))
		e.expr(n.Value)
		e.close()
	default:
		e.unknown(x)
	}
}

func (e *enc) stmts(list []ast.Stmt) {
	e.open("stmts")
	for _, s := range list {
		e.stmt(s)
	}
	e.close()
}

func (e *enc) stmt(s ast.Stmt) {
	switch n := s.(type) {
	case nil:
		e.nilNode()
	case *ast.BadStmt:
		e.open("badstmt")
		e.close()
	case *ast.DeclStmt:
		e.open("declstmt")
		e.decl(n.Decl)
		e.close()
	case *ast.EmptyStmt:
		e.open("empty")
		e.boolean(n.Implicit)
		e.close()
	case *ast.LabeledStmt:
		e.open("labeled")
		e.ident(n.Label)
		e.stmt(n.Stmt)
		e.close()
	case *ast.ExprStmt:
		e.open("exprstmt")
		e.expr(n.X)
		e.close()
	case *ast.SendStmt:
		e.open("send")
		e.expr(n.Chan)
		e.expr(n.Value)
		e.close()
	case *ast.IncDecStmt:
		e.open("incdec")
		e.str(n.Tok.String())
		e.expr(n.X)
		e.close()
	case *ast.AssignStmt:
		e.open("assign")
		e.str(n.Tok.String())
		e.exprs(n.Lhs)
		e.exprs(n.Rhs)
		e.close()
	case *ast.GoStmt:
		e.open("go")
		e.expr(n.Call)
		e.close()
	case *ast.DeferStmt:
		e.open("defer")
		e.expr(n.Call)
		e.close()
	case *ast.ReturnStmt:
		e.open("return")
		e.exprs(n.Results)
		e.close()
	case *ast.BranchStmt:
		e.open("branch")
		e.str(n.Tok.String())
		e.ident(n.Label)
		e.close()
	case *ast.BlockStmt:
		e.open("block")
		e.stmts(n.List)
		e.close()
	case *ast.IfStmt:
		e.open("if")
		e.stmt(n.Init)
		e.expr(n.Cond)
		e.stmt(n.Body)
		e.stmt(n.Else)
		e.close()
	case *ast.CaseClause:
		e.open("case")
		e.exprs(n.List)
		e.boolean(n.List == nil)
		e.stmts(n.Body)
		e.close()
	case *ast.SwitchStmt:
		e.open("switch")
		e.stmt(n.Init)
		e.expr(n.Tag)
		e.stmt(n.Body)
		e.close()
	case *ast.TypeSwitchStmt:
		e.open("typeswitch")
		e.stmt(n.Init)
		e.stmt(n.Assign)
		e.stmt(n.Body)
		e.close()
	case *ast.CommClause:
		e.open("comm")
		e.stmt(n.Comm)
		e.stmts(n.Body)
		e.close()
	case *ast.SelectStmt:
		e.open("select")
		e.stmt(n.Body)
		e.close()
	case *ast.ForStmt:
		e.open("for")
		e.stmt(n.Init)
		e.expr(n.Cond)
		e.stmt(n.Post)
		e.stmt(n.Body)
		e.close()
	case *ast.RangeStmt:
		e.open("range")
		e.expr(n.Key)
		e.expr(n.Value)
		e.str(n.Tok.String())
		e.expr(n.X)
		e.stmt(n.Body)
		e.close()
	default:
		e.unknown(s)
	}
}

// decl writes a declaration inside a function body.
func (e *enc) decl(d ast.Decl) {
	g, ok := d.(*ast.GenDecl)
	if !ok {
		e.unknown(d)
		return
	}
	e.open("gendecl")
	e.str(g.Tok.String())
	for i, spec := range g.Specs {
		switch s := spec.(type) {
		case *ast.ImportSpec:
			e.open("import")
			e.ident(s.Name)
			e.expr(s.Path)
			e.close()
		case *ast.ValueSpec:
			e.open("valuespec")
			e.str(strconv.Itoa(i))
			e.open("names")
			for _, id := range s.Names {
				e.ident(id)
			}
			e.close()
			e.expr(s.Type)
			e.exprs(s.Values)
			e.close()
		case *ast.TypeSpec:
			e.open("typespec")
			e.ident(s.Name)
			e.fieldList(s.TypeParams)
			e.boolean(s.Assign.IsValid())
			e.expr(s.Type)
			e.close()
		default:
			e.unknown(spec)
		}
	}
	e.close()
}
