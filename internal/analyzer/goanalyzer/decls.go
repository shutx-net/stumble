package goanalyzer

import (
	"go/ast"
	"go/token"
	"strings"

	"github.com/shutx-net/stumble/internal/analyzer"
)

// decl is one declared symbol of a file, before the files of a directory are
// merged into symbols.
type decl struct {
	desc       string // SCIP-style descriptors, e.g. "Store#Put()."
	name       string
	kind       string
	container  string // receiver or owning type
	exported   bool
	member     bool   // a struct field or interface method: found only as Type.Member
	start, end int    // 1-based lines, inclusive
	sig, body  string // fingerprints of this one definition
}

// lookupNames returns the texts a documentation reference is matched against.
func (d decl) lookupNames(pkg string) []string {
	switch {
	case d.member:
		return []string{d.container + "." + d.name, pkg + "." + d.container + "." + d.name}
	case d.kind == analyzer.KindMethod:
		return []string{d.name, d.container + "." + d.name, pkg + "." + d.container + "." + d.name}
	default:
		return []string{d.name, pkg + "." + d.name}
	}
}

// descName writes an identifier as a SCIP descriptor name: identifiers with
// characters outside [A-Za-z0-9_$+-] are wrapped in backquotes.
func descName(name string) string {
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '$', r == '+', r == '-':
		default:
			return "`" + strings.ReplaceAll(name, "`", "``") + "`"
		}
	}
	return name
}

type collector struct {
	fset  *token.FileSet
	fp    *fileFingerprinter
	decls []decl
}

// collect returns the symbols declared at the top level of a file: functions,
// methods, types, constants, variables, struct fields and interface methods,
// each with the fingerprints of its definition. init functions and "_"
// declarations produce nothing. An error means the file contains syntax the
// fingerprint serialization does not know; the caller then drops the file.
func collect(fset *token.FileSet, f *ast.File) ([]decl, error) {
	c := &collector{fset: fset, fp: newFileFingerprinter(f)}
	for _, d := range f.Decls {
		switch d := d.(type) {
		case *ast.FuncDecl:
			c.funcDecl(d)
		case *ast.GenDecl:
			c.genDecl(d)
		}
	}
	return c.decls, c.fp.err
}

// span returns the first and last line of a node, doc comments excluded.
func (c *collector) span(from, to token.Pos) (start, end int) {
	return c.fset.Position(from).Line, c.fset.Position(to - 1).Line
}

func (c *collector) funcDecl(d *ast.FuncDecl) {
	name := d.Name.Name
	if name == "_" {
		return
	}
	start, end := c.span(d.Pos(), d.End())
	if d.Recv == nil {
		if name == "init" {
			return
		}
		sig, body := c.fp.function(d)
		c.decls = append(c.decls, decl{
			desc: descName(name) + "().", name: name, kind: analyzer.KindFunction,
			exported: token.IsExported(name), start: start, end: end, sig: sig, body: body,
		})
		return
	}
	if len(d.Recv.List) != 1 {
		return
	}
	owner := receiverBase(d.Recv.List[0].Type)
	if owner == "" || owner == "_" {
		return
	}
	sig, body := c.fp.function(d)
	c.decls = append(c.decls, decl{
		desc: descName(owner) + "#" + descName(name) + "().", name: name, kind: analyzer.KindMethod,
		container: owner, exported: token.IsExported(name) && token.IsExported(owner),
		start: start, end: end, sig: sig, body: body,
	})
}

// receiverBase returns the base type name of a method receiver, looking
// through pointers, parentheses and type arguments.
func receiverBase(e ast.Expr) string {
	for {
		switch x := e.(type) {
		case *ast.ParenExpr:
			e = x.X
		case *ast.StarExpr:
			e = x.X
		case *ast.IndexExpr:
			e = x.X
		case *ast.IndexListExpr:
			e = x.X
		case *ast.Ident:
			return x.Name
		default:
			return ""
		}
	}
}

func (c *collector) genDecl(d *ast.GenDecl) {
	grouped := d.Lparen.IsValid()
	// A constant spec without a type and values repeats those of the previous
	// spec with values.
	var lastType ast.Expr
	var lastValues []ast.Expr
	for index, spec := range d.Specs {
		// The doc comment of an ungrouped declaration belongs to the
		// GenDecl; in a group each spec has its own.
		doc := d.Doc

		// A declaration without parentheses spans the whole statement from its
		// keyword; a spec in a group spans only itself.
		from, to := d.Pos(), d.End()
		if grouped {
			from, to = spec.Pos(), spec.End()
		}
		start, end := c.span(from, to)
		switch s := spec.(type) {
		case *ast.TypeSpec:
			if grouped {
				doc = s.Doc
			}
			c.typeSpec(s, doc, start, end)
		case *ast.ValueSpec:
			if grouped {
				doc = s.Doc
			}
			kind := analyzer.KindVariable
			typ, values := s.Type, s.Values
			if d.Tok == token.CONST {
				kind = analyzer.KindConstant
				if typ == nil && len(values) == 0 {
					typ, values = lastType, lastValues
				} else {
					lastType, lastValues = typ, values
				}
			}
			for j, id := range s.Names {
				if id.Name == "_" {
					continue
				}
				sig, body := c.fp.value(d.Tok, s, doc, typ, values, index, j)
				c.decls = append(c.decls, decl{
					desc: descName(id.Name) + ".", name: id.Name, kind: kind,
					exported: token.IsExported(id.Name), start: start, end: end, sig: sig, body: body,
				})
			}
		}
	}
}

func (c *collector) typeSpec(s *ast.TypeSpec, doc *ast.CommentGroup, start, end int) {
	name := s.Name.Name
	if name == "_" {
		return
	}
	exported := token.IsExported(name)
	sig, body := c.fp.typeSpec(s, doc)
	c.decls = append(c.decls, decl{
		desc: descName(name) + "#", name: name, kind: analyzer.KindType,
		exported: exported, start: start, end: end, sig: sig, body: body,
	})
	switch t := s.Type.(type) {
	case *ast.StructType:
		for _, f := range t.Fields.List {
			start, end := c.span(f.Pos(), f.End())
			if len(f.Names) == 0 {
				c.member(name, embeddedName(f.Type), analyzer.KindField, exported, start, end, f.Type, f.Tag)
				continue
			}
			for _, id := range f.Names {
				c.member(name, id.Name, analyzer.KindField, exported, start, end, f.Type, f.Tag)
			}
		}
	case *ast.InterfaceType:
		for _, m := range t.Methods.List {
			if _, ok := m.Type.(*ast.FuncType); !ok {
				continue // an embedded interface or a type-set element
			}
			start, end := c.span(m.Pos(), m.End())
			for _, id := range m.Names {
				c.member(name, id.Name, analyzer.KindMethod, exported, start, end, m.Type, nil)
			}
		}
	}
}

// member records a struct field or an interface method of a type.
func (c *collector) member(owner, name, kind string, ownerExported bool, start, end int, typ ast.Expr, tag *ast.BasicLit) {
	if name == "" || name == "_" {
		return
	}
	desc := descName(owner) + "#" + descName(name) + "."
	if kind == analyzer.KindMethod {
		desc = descName(owner) + "#" + descName(name) + "()."
	}
	sig, body := c.fp.member(typ, tag)
	c.decls = append(c.decls, decl{
		desc: desc, name: name, kind: kind, container: owner, member: true,
		exported: token.IsExported(name) && ownerExported, start: start, end: end, sig: sig, body: body,
	})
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
