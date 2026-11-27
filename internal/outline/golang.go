package outline

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
)

// parseGo: go/ast. Top level: import, func X, func (*T) M, type X, const X,
// var X; a grouped declaration is "const (a…)" with a child per spec. A
// struct's fields and an interface's methods are the type's children. A
// node starts at its doc comment.
func parseGo(t *Tree, ls *lines) error {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, t.Path, ls.src, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil && f == nil {
		return err
	}
	off := func(p token.Pos) int { return fset.Position(p).Offset }
	span := func(doc *ast.CommentGroup, from, to token.Pos) (int, int) {
		a := off(from)
		if doc != nil {
			a = off(doc.Pos())
		}
		// Whole lines: from the line's start to its newline.
		a, _ = ls.span(ls.lineOf(a), ls.lineOf(a))
		_, b := ls.span(ls.lineOf(off(to)-1), ls.lineOf(off(to)-1))
		return a, b
	}
	for _, d := range f.Decls {
		switch d := d.(type) {
		case *ast.FuncDecl:
			n := &Node{Kind: "func", Seg: "func " + d.Name.Name, quiet: true}
			if d.Recv != nil && len(d.Recv.List) > 0 {
				n.Kind, n.Seg = "method", "func ("+recvType(d.Recv.List[0].Type)+") "+d.Name.Name
			}
			n.From, n.To = span(d.Doc, d.Pos(), d.End())
			t.Root.Children = append(t.Root.Children, n)
		case *ast.GenDecl:
			kind := d.Tok.String()
			if d.Tok == token.IMPORT {
				n := &Node{Kind: "import", Seg: "import", quiet: true}
				n.From, n.To = span(d.Doc, d.Pos(), d.End())
				t.Root.Children = append(t.Root.Children, n)
				continue
			}
			if !d.Lparen.IsValid() && len(d.Specs) == 1 {
				n := specNode(d.Specs[0], kind, span)
				n.Seg, n.quiet = kind+" "+n.Seg, true
				n.From, n.To = span(d.Doc, d.Pos(), d.End())
				t.Root.Children = append(t.Root.Children, n)
				continue
			}
			first := ""
			if len(d.Specs) > 0 {
				first = specNode(d.Specs[0], kind, span).Seg
			}
			g := &Node{Kind: kind, Seg: kind + " (" + first + "…)", quiet: true}
			g.From, g.To = span(d.Doc, d.Pos(), d.End())
			for _, s := range d.Specs {
				n := specNode(s, kind, span)
				n.From, n.To = span(specDoc(s), s.Pos(), s.End())
				g.Children = append(g.Children, n)
			}
			t.Root.Children = append(t.Root.Children, g)
		}
	}
	return nil
}

type goSpan func(doc *ast.CommentGroup, from, to token.Pos) (int, int)

// specNode is a spec's node, named by its names; a type's fields or
// methods are its children.
func specNode(s ast.Spec, kind string, span goSpan) *Node {
	switch s := s.(type) {
	case *ast.TypeSpec:
		n := &Node{Kind: "type", Seg: s.Name.Name}
		var fl *ast.FieldList
		ck := "field"
		switch tt := s.Type.(type) {
		case *ast.StructType:
			fl = tt.Fields
		case *ast.InterfaceType:
			fl, ck = tt.Methods, "method"
		}
		if fl != nil {
			for _, f := range fl.List {
				name := exprName(f.Type)
				if len(f.Names) > 0 {
					var ns []string
					for _, id := range f.Names {
						ns = append(ns, id.Name)
					}
					name = strings.Join(ns, ", ")
				}
				c := &Node{Kind: ck, Seg: name}
				c.From, c.To = span(f.Doc, f.Pos(), f.End())
				n.Children = append(n.Children, c)
			}
		}
		return n
	case *ast.ValueSpec:
		var ns []string
		for _, id := range s.Names {
			ns = append(ns, id.Name)
		}
		return &Node{Kind: kind, Seg: strings.Join(ns, ", ")}
	}
	return &Node{Kind: kind, Seg: "?"}
}

func specDoc(s ast.Spec) *ast.CommentGroup {
	switch s := s.(type) {
	case *ast.TypeSpec:
		return s.Doc
	case *ast.ValueSpec:
		return s.Doc
	}
	return nil
}

// recvType is a receiver's type without its type parameters: *List, T.
func recvType(e ast.Expr) string {
	switch e := e.(type) {
	case *ast.StarExpr:
		return "*" + recvType(e.X)
	case *ast.IndexExpr:
		return recvType(e.X)
	case *ast.IndexListExpr:
		return recvType(e.X)
	case *ast.Ident:
		return e.Name
	}
	return "?"
}

// exprName names an embedded field: io.Reader, *T.
func exprName(e ast.Expr) string {
	switch e := e.(type) {
	case *ast.StarExpr:
		return "*" + exprName(e.X)
	case *ast.SelectorExpr:
		return exprName(e.X) + "." + e.Sel.Name
	case *ast.Ident:
		return e.Name
	case *ast.IndexExpr:
		return exprName(e.X)
	case *ast.IndexListExpr:
		return exprName(e.X)
	}
	return "?"
}
