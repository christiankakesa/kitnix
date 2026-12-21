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
//  1. A two-value type assertion `v, ok := x.(T)` or map lookup
//     `v, ok := m[k]` that fails leaves v unchanged instead of setting the
//     zero value; ok is right (github.com/traefik/yaegi/issues/1795). With
//     `_` for ok, v is used unchecked: refused for `=` anywhere (v held a
//     value) and for `:=` in a loop (v keeps the previous iteration's value).
//  2. `case a, b:` in a switch with no tag tests only a
//     (github.com/traefik/yaegi/issues/1789).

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
		if msg := staleCommaOk(n, p.inLoop); msg != "" {
			p.add(n.Pos(), msg)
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

// staleCommaOk explains bug 1 when n uses the value of a failed two-value
// type assertion or map lookup without checking ok, or returns "".
func staleCommaOk(n *ast.AssignStmt, inLoop bool) string {
	if len(n.Lhs) != 2 || len(n.Rhs) != 1 {
		return ""
	}
	if !isBlank(n.Lhs[1]) || isBlank(n.Lhs[0]) {
		return "" // ok is named, or the value is not kept
	}
	define := n.Tok == token.DEFINE
	if define && !inLoop {
		return "" // a new variable starts at the zero value
	}
	op, where, keeps := ":=", "in a loop, ", "keeps the previous iteration's value"
	if !define {
		op, where, keeps = "=", "", "keeps the value it had"
	}
	switch rhs := n.Rhs[0].(type) {
	case *ast.TypeAssertExpr:
		if rhs.Type == nil {
			return "" // x.(type) only appears in a type switch
		}
		return where + "`v, _ " + op + " x.(T)` " + keeps + " when the assertion fails; name ok and check it (`v, ok " + op + " x.(T); if !ok { v = … }`), or use kx.Str/kx.Num/kx.List"
	case *ast.IndexExpr:
		return where + "`v, _ " + op + " m[k]` " + keeps + " when the key is missing; write `v " + op + " m[k]` (one value gives the zero value), or name ok and check it"
	}
	return ""
}

func isBlank(x ast.Expr) bool {
	id, ok := x.(*ast.Ident)
	return ok && id.Name == "_"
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
