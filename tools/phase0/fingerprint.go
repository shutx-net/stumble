package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"go/ast"
	"go/build/constraint"
	"go/parser"
	"go/token"
	"sort"
	"strconv"
	"strings"
)

// Prototype of the Go signature/body fingerprints (docs/init-plan.md section 8).
//
// Digests are computed from a canonical serialization of the go/ast tree that
// is written by hand in this file. Positions, comments and the output of
// go/printer or go/format are never used, so the digests do not depend on
// formatting, comments, line endings or the Go toolchain's printer.

const fingerprintVersion = "stumble-go-v1"

// Definition kinds.
const (
	kindFunction = "function"
	kindMethod   = "method"
	kindType     = "type"
	kindConst    = "const"
	kindVar      = "var"
	kindField    = "field"
	kindIMethod  = "interface method"
)

// Def is one definition of a symbol found in one file.
type Def struct {
	Desc     string // SCIP-style descriptor, e.g. "Store#Put()."
	Kind     string
	Name     string // the member or top-level name
	Owner    string // the type that owns a method, field or interface method
	Exported bool
	Sig      string // digest of the signature
	Body     string // digest of the body
}

// ParsedFile is the result of parsing one Go source file.
type ParsedFile struct {
	Path string
	Dir  string
	Pkg  string
	Defs []Def
}

// Symbol combines all definitions (variants) of one descriptor in a directory.
type Symbol struct {
	Dir      string
	Desc     string
	Kind     string
	Name     string
	Owner    string
	Pkg      string
	Exported bool
	Sig      string
	Body     string
	Variants int
}

// ID is the identity of a symbol used by the measurements: directory plus descriptor.
func (s *Symbol) ID() string { return symbolID(s.Dir, s.Desc) }

func symbolID(dir, desc string) string { return dir + "::" + desc }

func digest(kind string, data []byte) string {
	h := sha256.New()
	h.Write([]byte(fingerprintVersion + "\n" + kind + "\n"))
	h.Write(data)
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}

func combineDigests(kind string, digests []string) string {
	sorted := append([]string(nil), digests...)
	sort.Strings(sorted)
	return digest(kind+"-set", []byte(strings.Join(sorted, "\n")))
}

// normalizeNewlines makes CRLF and LF sources identical.
func normalizeNewlines(src []byte) []byte {
	return bytes.ReplaceAll(src, []byte("\r\n"), []byte("\n"))
}

// ParseGoFile parses src and returns its definitions with per-definition digests.
// path is repository-relative with forward slashes.
func ParseGoFile(path string, src []byte) (*ParsedFile, error) {
	src = normalizeNewlines(src)
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, path, src, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	pf := &ParsedFile{Path: path, Dir: dirOf(path), Pkg: f.Name.Name}
	b := &builder{file: pf, buildExpr: fileBuildConstraint(f)}
	for _, decl := range f.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			b.funcDecl(d)
		case *ast.GenDecl:
			b.genDecl(d)
		}
	}
	if b.err != nil {
		return nil, b.err
	}
	return pf, nil
}

func dirOf(path string) string {
	i := strings.LastIndexByte(path, '/')
	if i < 0 {
		return "."
	}
	return path[:i]
}

// fileBuildConstraint returns the file's //go:build expression, re-stringified,
// or the joined legacy // +build lines when there is none.
func fileBuildConstraint(f *ast.File) string {
	var plus []string
	for _, cg := range f.Comments {
		if cg.Pos() >= f.Package {
			break
		}
		for _, c := range cg.List {
			if constraint.IsGoBuild(c.Text) {
				if x, err := constraint.Parse(c.Text); err == nil {
					return x.String()
				}
				return strings.TrimSpace(c.Text)
			}
			if constraint.IsPlusBuild(c.Text) {
				plus = append(plus, strings.TrimSpace(c.Text))
			}
		}
	}
	return strings.Join(plus, "\n")
}

// directives returns the declaration's doc-comment lines that carry meaning
// for the compiler or linker: //go:<word>, //export and //extern.
func directives(doc *ast.CommentGroup) []string {
	if doc == nil {
		return nil
	}
	var out []string
	for _, c := range doc.List {
		t := c.Text
		if strings.HasPrefix(t, "//go:") || strings.HasPrefix(t, "//export ") || strings.HasPrefix(t, "//extern ") {
			out = append(out, strings.TrimRight(t, " \t"))
		}
	}
	return out
}

type builder struct {
	file      *ParsedFile
	buildExpr string
	err       error
}

func (b *builder) add(d Def, sig, body *enc, dirs []string) {
	// Directives and the build constraint belong to the signature.
	sig.open("directives")
	for _, s := range dirs {
		sig.str(s)
	}
	sig.close()
	sig.open("build")
	sig.str(b.buildExpr)
	sig.close()
	d.Sig = digest("signature", sig.b.Bytes())
	d.Body = digest("body", body.b.Bytes())
	if sig.err != nil && b.err == nil {
		b.err = sig.err
	}
	if body.err != nil && b.err == nil {
		b.err = body.err
	}
	b.file.Defs = append(b.file.Defs, d)
}

func (b *builder) funcDecl(d *ast.FuncDecl) {
	name := d.Name.Name
	if name == "_" {
		return
	}
	sig, body := &enc{}, &enc{}
	def := Def{Name: name, Exported: token.IsExported(name)}
	sig.open("func")
	if d.Recv != nil && len(d.Recv.List) == 1 {
		owner, ptr, nargs := receiverBase(d.Recv.List[0].Type)
		if owner == "" || owner == "_" {
			return
		}
		def.Kind = kindMethod
		def.Owner = owner
		def.Desc = owner + "#" + name + "()."
		def.Exported = token.IsExported(name) && token.IsExported(owner)
		sig.open("recv")
		sig.str(owner)
		sig.boolean(ptr)
		sig.str(strconv.Itoa(nargs))
		sig.close()
	} else {
		if name == "init" {
			return
		}
		def.Kind = kindFunction
		def.Desc = name + "()."
	}
	sig.str(name)
	sig.funcType(d.Type)
	sig.close()
	if d.Body == nil {
		body.open("nobody")
		body.close()
	} else {
		body.stmt(d.Body)
	}
	b.add(def, sig, body, directives(d.Doc))
}

// receiverBase returns the base type name, pointer-ness and the number of type
// arguments of a method receiver type expression.
func receiverBase(e ast.Expr) (name string, ptr bool, nargs int) {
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
		case *ast.Ident:
			return x.Name, ptr, nargs
		default:
			return "", ptr, nargs
		}
	}
}

func (b *builder) genDecl(d *ast.GenDecl) {
	grouped := d.Lparen.IsValid()
	var lastType ast.Expr
	var lastValues []ast.Expr
	for i, spec := range d.Specs {
		doc := d.Doc
		if grouped {
			doc = nil
		}
		switch s := spec.(type) {
		case *ast.TypeSpec:
			if grouped {
				doc = s.Doc
			}
			b.typeSpec(s, directives(doc))
		case *ast.ValueSpec:
			if grouped {
				doc = s.Doc
			}
			typ, values := s.Type, s.Values
			if d.Tok == token.CONST {
				if typ == nil && len(values) == 0 {
					typ, values = lastType, lastValues
				} else {
					lastType, lastValues = typ, values
				}
			}
			b.valueSpec(d.Tok, s, typ, values, i, directives(doc))
		}
	}
}

func (b *builder) valueSpec(tok token.Token, s *ast.ValueSpec, typ ast.Expr, values []ast.Expr, index int, dirs []string) {
	usesIota := false
	for _, v := range values {
		ast.Inspect(v, func(n ast.Node) bool {
			if id, ok := n.(*ast.Ident); ok && id.Name == "iota" {
				usesIota = true
			}
			return true
		})
	}
	for j, id := range s.Names {
		if id.Name == "_" {
			continue
		}
		kind := kindVar
		if tok == token.CONST {
			kind = kindConst
		}
		def := Def{Kind: kind, Name: id.Name, Desc: id.Name + ".", Exported: token.IsExported(id.Name)}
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
			body.expr(values[0])
		case len(values) == 0:
			body.open("noinit")
			body.close()
		default:
			for _, v := range values {
				body.expr(v)
			}
		}
		if usesIota {
			body.str("iota=" + strconv.Itoa(index))
		}
		body.close()
		b.add(def, sig, body, dirs)
	}
}

func (b *builder) typeSpec(s *ast.TypeSpec, dirs []string) {
	name := s.Name.Name
	if name == "_" {
		return
	}
	def := Def{Kind: kindType, Name: name, Desc: name + "#", Exported: token.IsExported(name)}
	// The body is the whole spec; the signature leaves out unexported struct fields.
	sig, body := &enc{sigMode: true}, &enc{}
	for _, e := range []*enc{sig, body} {
		e.open("typespec")
		e.str(name)
		e.fieldList(s.TypeParams, true)
		e.boolean(s.Assign.IsValid())
		e.expr(s.Type)
		e.close()
	}
	b.add(def, sig, body, dirs)

	switch t := s.Type.(type) {
	case *ast.StructType:
		for _, f := range t.Fields.List {
			if len(f.Names) == 0 {
				fname := embeddedName(f.Type)
				if fname == "" || fname == "_" {
					continue
				}
				b.member(kindField, name, fname, f.Type, f.Tag, false)
				continue
			}
			for _, id := range f.Names {
				if id.Name == "_" {
					continue
				}
				b.member(kindField, name, id.Name, f.Type, f.Tag, false)
			}
		}
	case *ast.InterfaceType:
		for _, m := range t.Methods.List {
			ft, ok := m.Type.(*ast.FuncType)
			if !ok {
				continue // embedded interface or type-set element
			}
			for _, id := range m.Names {
				if id.Name == "_" {
					continue
				}
				b.member(kindIMethod, name, id.Name, ft, nil, true)
			}
		}
	}
}

// member adds a struct field or an interface method. Signature and body are the same.
func (b *builder) member(kind, owner, name string, typ ast.Expr, tag *ast.BasicLit, isMethod bool) {
	desc := owner + "#" + name + "."
	if isMethod {
		desc = owner + "#" + name + "()."
	}
	def := Def{Kind: kind, Name: name, Owner: owner, Desc: desc,
		Exported: token.IsExported(name) && token.IsExported(owner)}
	sig, body := &enc{}, &enc{}
	for _, e := range []*enc{sig, body} {
		e.open("member")
		e.expr(typ)
		if tag != nil {
			e.str(tag.Value)
		}
		e.close()
	}
	b.add(def, sig, body, nil)
}

// embeddedName returns the field name an embedded type expression declares.
func embeddedName(e ast.Expr) string {
	switch x := e.(type) {
	case *ast.Ident:
		return x.Name
	case *ast.StarExpr:
		return embeddedName(x.X)
	case *ast.ParenExpr:
		return embeddedName(x.X)
	case *ast.SelectorExpr:
		return x.Sel.Name
	case *ast.IndexExpr:
		return embeddedName(x.X)
	case *ast.IndexListExpr:
		return embeddedName(x.X)
	}
	return ""
}

// AggregateDir combines the files of one directory into symbols. Files whose
// package clause differs from the directory's majority package are skipped and
// counted. Definitions with the same descriptor become variants of one symbol.
func AggregateDir(dir string, files []*ParsedFile) (symbols map[string]*Symbol, skipped int) {
	counts := map[string]int{}
	for _, f := range files {
		counts[f.Pkg]++
	}
	pkg := ""
	for p, n := range counts {
		if pkg == "" || n > counts[pkg] || (n == counts[pkg] && p < pkg) {
			pkg = p
		}
	}
	type group struct {
		first      Def
		sigs, bods []string
	}
	groups := map[string]*group{}
	for _, f := range files {
		if f.Pkg != pkg {
			skipped++
			continue
		}
		for _, d := range f.Defs {
			g := groups[d.Desc]
			if g == nil {
				g = &group{first: d}
				groups[d.Desc] = g
			}
			g.sigs = append(g.sigs, d.Sig)
			g.bods = append(g.bods, d.Body)
		}
	}
	symbols = make(map[string]*Symbol, len(groups))
	for desc, g := range groups {
		symbols[desc] = &Symbol{
			Dir: dir, Desc: desc, Kind: g.first.Kind, Name: g.first.Name, Owner: g.first.Owner,
			Pkg: pkg, Exported: g.first.Exported,
			Sig:      combineDigests("signature", g.sigs),
			Body:     combineDigests("body", g.bods),
			Variants: len(g.sigs),
		}
	}
	return symbols, skipped
}

// enc writes the canonical serialization: a tree of "(tag ...)" groups whose
// strings are length-prefixed, so no two different trees give the same bytes.
type enc struct {
	b       bytes.Buffer
	sigMode bool // omit unexported struct fields (type signatures)
	err     error
}

func (e *enc) open(tag string) { e.b.WriteByte('('); e.b.WriteString(tag) }
func (e *enc) close()          { e.b.WriteByte(')') }
func (e *enc) str(s string)    { fmt.Fprintf(&e.b, " %d:%s", len(s), s) }
func (e *enc) boolean(v bool) {
	if v {
		e.b.WriteString(" T")
	} else {
		e.b.WriteString(" F")
	}
}
func (e *enc) nilNode() { e.b.WriteString("(nil)") }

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

// fieldList writes a field list. Names are written for struct fields, interface
// methods and type parameters; parameter and result lists of function types
// are written by funcType, which leaves the names out.
func (e *enc) fieldList(fl *ast.FieldList, withNames bool) {
	if fl == nil {
		e.nilNode()
		return
	}
	e.open("fields")
	for _, f := range fl.List {
		e.field(f, withNames)
	}
	e.close()
}

func (e *enc) field(f *ast.Field, withNames bool) {
	e.open("field")
	if withNames {
		e.open("names")
		for _, id := range f.Names {
			e.ident(id)
		}
		e.close()
	}
	e.expr(f.Type)
	if f.Tag != nil {
		e.str(f.Tag.Value)
	}
	e.close()
}

// structFields writes the fields of a struct type. In signature mode the
// unexported fields (and their tags) are left out.
func (e *enc) structFields(fl *ast.FieldList) {
	if fl == nil {
		e.nilNode()
		return
	}
	e.open("fields")
	for _, f := range fl.List {
		if !e.sigMode {
			e.field(f, true)
			continue
		}
		if !fieldExported(f) {
			continue
		}
		kept := &ast.Field{Type: f.Type, Tag: f.Tag}
		for _, id := range f.Names {
			if id.IsExported() {
				kept.Names = append(kept.Names, id)
			}
		}
		e.field(kept, true)
	}
	e.close()
}

// fieldExported reports whether a struct field is part of the type's signature:
// at least one of its names is exported, or it embeds an exported type.
func fieldExported(f *ast.Field) bool {
	if len(f.Names) == 0 {
		return token.IsExported(embeddedName(f.Type))
	}
	for _, id := range f.Names {
		if id.IsExported() {
			return true
		}
	}
	return false
}

// paramList writes parameter or result types without names: "a, b int" is two int.
func (e *enc) paramList(fl *ast.FieldList) {
	if fl == nil {
		e.nilNode()
		return
	}
	e.open("params")
	for _, f := range fl.List {
		n := len(f.Names)
		if n == 0 {
			n = 1
		}
		for range n {
			e.expr(f.Type)
		}
	}
	e.close()
}

func (e *enc) funcType(t *ast.FuncType) {
	e.open("functype")
	e.fieldList(t.TypeParams, true)
	e.paramList(t.Params)
	e.paramList(t.Results)
	e.close()
}

func (e *enc) unknown(n any) {
	if e.err == nil {
		e.err = fmt.Errorf("unsupported AST node %T", n)
	}
	e.open("unknown")
	e.str(fmt.Sprintf("%T", n))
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
		e.funcType(n.Type)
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
		e.open("struct")
		e.structFields(n.Fields)
		e.close()
	case *ast.FuncType:
		e.funcType(n)
	case *ast.InterfaceType:
		e.open("interface")
		e.fieldList(n.Methods, true)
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
			e.fieldList(s.TypeParams, true)
			e.boolean(s.Assign.IsValid())
			e.expr(s.Type)
			e.close()
		default:
			e.unknown(spec)
		}
	}
	e.close()
}
