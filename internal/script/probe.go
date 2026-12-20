// SPDX-License-Identifier: Apache-2.0

package script

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"strings"

	"github.com/christiankakesa/kitnix/internal/core"
)

// Known yaegi v0.16.3 bugs (still on its master) that give silent wrong
// answers. probe refuses scripts that hit them, with the rewrite to use.
//
//  1. In a loop, `v, _ := x.(T)` (or `=`) keeps the previous iteration's v
//     when the assertion fails, instead of T's zero value. ok is right.
//  2. `case a, b:` in a switch with no tag tests only a.

// parseScript parses src as a file, or as the body of main when it has no
// package clause. It returns the line offset of the wrapper (0 or 2).
func parseScript(src string) (*ast.File, *token.FileSet, int, error) {
	fset := token.NewFileSet()
	if strings.Contains(src, "package ") {
		f, err := parser.ParseFile(fset, "", src, 0)
		return f, fset, 0, err
	}
	f, err := parser.ParseFile(fset, "", "package main\nfunc main() {\n"+src+"\n}\n", 0)
	return f, fset, 2, err
}

type finding struct {
	line int
	msg  string
}

type prober struct {
	inLoop bool
	fset   *token.FileSet
	shift  int
	found  *[]finding
}

func (p prober) add(pos token.Pos, msg string) {
	*p.found = append(*p.found, finding{p.fset.Position(pos).Line - p.shift, msg})
}

func (p prober) Visit(n ast.Node) ast.Visitor {
	switch n := n.(type) {
	case *ast.FuncLit, *ast.FuncDecl:
		q := p
		q.inLoop = false
		return q
	case *ast.ForStmt, *ast.RangeStmt:
		q := p
		q.inLoop = true
		return q
	case *ast.AssignStmt:
		if p.inLoop && len(n.Lhs) == 2 && len(n.Rhs) == 1 {
			if ta, ok := n.Rhs[0].(*ast.TypeAssertExpr); ok && ta.Type != nil {
				if id, ok := n.Lhs[1].(*ast.Ident); ok && id.Name == "_" {
					p.add(n.Pos(), "in a loop, `v, _ := x.(T)` keeps the previous value when the assertion fails; name ok and check it (`v, ok := x.(T); if !ok { … }`), or use kx.Str/kx.Num/kx.List")
				}
			}
		}
	case *ast.SwitchStmt:
		if n.Tag == nil {
			for _, c := range n.Body.List {
				if cc, ok := c.(*ast.CaseClause); ok && len(cc.List) > 1 {
					p.add(cc.Pos(), "`case a, b:` in a switch with no tag tests only a; write `case a || b:`")
				}
			}
		}
	}
	return p
}

// probe returns a usage error naming every known-bug pattern in src, or nil.
// Code that does not parse is left to the interpreter's own error.
func probe(src string) error {
	f, fset, shift, perr := parseScript(src)
	if perr != nil {
		return nil //nolint:nilerr // unparsable code gets the interpreter's own error
	}
	var found []finding
	ast.Walk(prober{fset: fset, shift: shift, found: &found}, f)
	if len(found) == 0 {
		return nil
	}
	msgs := make([]string, len(found))
	for i, x := range found {
		msgs[i] = fmt.Sprintf("line %d: %s", x.line, x.msg)
	}
	return core.UsageErr(strings.Join(msgs, "\nnext: "),
		"script not run: it uses a pattern the Go interpreter (yaegi) gets wrong without an error")
}

// asMain wraps a snippet (no package clause, no top-level declarations) as
// the body of main. printed is the same with a final non-call expression
// statement wrapped in fmt.Println, so `x` alone shows x's value.
func asMain(src string) (body, printed string, ok bool) {
	if strings.Contains(src, "package ") {
		return "", "", false
	}
	const head = "package main\nfunc main() {\n"
	body = head + src + "\n}\n"
	f, fset, _, err := parseScript(src)
	if err != nil || len(f.Decls) != 1 {
		return "", "", false
	}
	printed = body
	main := f.Decls[0].(*ast.FuncDecl)
	if n := len(main.Body.List); n > 0 {
		if es, ok := main.Body.List[n-1].(*ast.ExprStmt); ok {
			if !printsItself(es.X) {
				from, to := fset.Position(es.X.Pos()).Offset, fset.Position(es.X.End()).Offset
				printed = body[:from] + "fmt.Println(" + body[from:to] + ")" + body[to:]
			}
		}
	}
	return body, printed, true
}

// printsItself reports calls whose result is not worth printing: printing
// and exiting functions, which return nothing useful.
func printsItself(x ast.Expr) bool {
	call, ok := x.(*ast.CallExpr)
	if !ok {
		return false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return false // print; with no result it fails to compile and runs again unprinted
	}
	pkg, _ := sel.X.(*ast.Ident)
	if pkg == nil {
		return false
	}
	switch pkg.Name {
	case "fmt":
		return strings.HasPrefix(sel.Sel.Name, "Print") || strings.HasPrefix(sel.Sel.Name, "Fprint")
	case "os":
		return sel.Sel.Name == "Exit"
	}
	return false
}
