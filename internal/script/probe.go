// SPDX-License-Identifier: Apache-2.0

package script

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"slices"
	"strings"

	"github.com/christiankakesa/kitnix/internal/core"
)

// Known yaegi v0.16.3 bugs that give silent wrong
// answers. probe refuses scripts that hit them, with the rewrite to use.
//
//  1. A two-value type assertion `v, ok := x.(T)` or map lookup
//     `v, ok := m[k]` that fails leaves v unchanged instead of setting the
//     zero value; ok is right (github.com/traefik/yaegi/issues/1795). With
//     `_` for ok, v is used unchecked: refused for `=` anywhere (v held a
//     value) and for `:=` or `var` in a loop, or in a function with a goto
//     (v keeps the previous iteration's value).
//  2. `case a, b:` in a switch with no tag tests only a
//     (github.com/traefik/yaegi/issues/1789).
//  3. Assignments, see assign.go.
//  4. `for i = range x`, with `=`, leaves the i of outside the loop unset.
//  5. A range over anything but a channel, or a for loop with all three parts,
//     whose body is empty ends the function it is in (interp/cfg.go takes
//     body.child[0]).
//  6. `case v = <-c:` in a select, with `=`, does not set v.
//  7. A function deferred in a loop sees the variables of the last turn.

type finding struct {
	line int
	msg  string
}

type prober struct {
	inLoop bool
	loop   ast.Node // the outermost loop around the node, in the same function
	fset   *token.FileSet
	shift  int
	fn     ast.Node // the function around the node
	facts
	found *[]finding
}

func (p prober) add(pos token.Pos, msg string) {
	*p.found = append(*p.found, finding{p.fset.Position(pos).Line - p.shift, msg})
}

func (p prober) Visit(n ast.Node) ast.Visitor {
	switch n := n.(type) {
	case *ast.FuncLit:
		q := p
		q.fn, q.loop = n, nil
		q.inLoop = hasGoto(n.Body) // a goto can run any statement again
		return q
	case *ast.FuncDecl:
		q := p
		q.fn, q.loop = n, nil
		q.inLoop = n.Body != nil && hasGoto(n.Body)
		return q
	case *ast.ForStmt:
		if n.Init != nil && n.Cond != nil && n.Post != nil && isEmpty(n.Body) {
			p.add(n.Pos(), emptyLoop)
		}
		if p.sharesCounter(n) {
			p.add(n.Pos(), "of `for i, j := …` only i is new in each turn, and a function that outlives the turn sees the last j; copy it first: `k := j`")
		}
		return p.inside(n)
	case *ast.RangeStmt:
		if isEmpty(n.Body) && !p.isChan(n.X) {
			p.add(n.Pos(), emptyLoop)
		}
		if n.Tok == token.ASSIGN && !allBlank([]ast.Expr{n.Key, n.Value}) {
			p.add(n.Pos(), "`for i = range x` does not set the i of outside the loop; write `for j := range x { i = j; … }`")
		}
		return p.inside(n)
	case *ast.AssignStmt:
		if msg := p.lostAssign(n, p.fn, p.inLoop); msg != "" {
			p.add(n.Pos(), msg)
		}
		if len(n.Lhs) == 2 && len(n.Rhs) == 1 {
			form := ":="
			if n.Tok != token.DEFINE {
				form = "="
			}
			if msg := staleCommaOk(n.Lhs[0], n.Lhs[1], n.Rhs[0], form, p.inLoop); msg != "" {
				p.add(n.Pos(), msg)
			}
		}
	case *ast.ValueSpec:
		names := make([]ast.Expr, len(n.Names))
		for i, id := range n.Names {
			names[i] = id
		}
		if p.losesNew(names, n.Values, p.inLoop) {
			p.add(n.Pos(), "`var a, b = x, []T{…}` "+lostNew+"`var`")
		}
		if p.inLoop && p.reusesLiteral(names, n.Values) {
			p.add(n.Pos(), sameLiteral)
		}
		if len(n.Names) == 2 && len(n.Values) == 1 {
			if msg := staleCommaOk(n.Names[0], n.Names[1], n.Values[0], "var", p.inLoop); msg != "" {
				p.add(n.Pos(), msg)
			}
		}
	case *ast.DeferStmt:
		if p.defersTurn(n, p.loop) {
			p.add(n.Pos(), "a function deferred in a loop sees the values of the last turn; pass them: `defer func(v int) {…}(i)`")
		}
	case *ast.ReturnStmt:
		if msg := p.lostReturn(n, p.fn); msg != "" {
			p.add(n.Pos(), msg)
		}
	case *ast.CommClause:
		if a, ok := n.Comm.(*ast.AssignStmt); ok && a.Tok == token.ASSIGN && len(a.Lhs) == 1 && !allBlank(a.Lhs) {
			p.add(n.Pos(), "`case v = <-c:` in a select does not set v; write `case w := <-c: v = w`")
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

const emptyLoop = "a loop with an empty body ends the script there, without an error; write `continue` in it"

// inside is p for what is in a loop.
func (p prober) inside(loop ast.Node) prober {
	p.inLoop = true
	if p.loop == nil {
		p.loop = loop
	}
	return p
}

// isEmpty reports a block without a statement that does something.
func isEmpty(b *ast.BlockStmt) bool {
	return !slices.ContainsFunc(b.List, func(s ast.Stmt) bool {
		_, empty := s.(*ast.EmptyStmt)
		return !empty
	})
}

// allBlank reports whether every target is _ or not there.
func allBlank(xs []ast.Expr) bool {
	return !slices.ContainsFunc(xs, func(x ast.Expr) bool { return x != nil && !isBlank(x) })
}

// staleCommaOk explains bug 1 when v, ok (form ":=", "=" or "var") takes
// the value of a two-value type assertion or map lookup and leaves ok blank,
// where a failure would show v's old value; otherwise it returns "".
func staleCommaOk(v, ok, rhs ast.Expr, form string, inLoop bool) string {
	if !isBlank(ok) || isBlank(v) {
		return "" // ok is named, or the value is not kept
	}
	if form != "=" && !inLoop {
		return "" // a new variable starts at the zero value
	}
	where, keeps := "in a loop, ", "keeps the previous iteration's value"
	if form == "=" {
		where, keeps = "", "keeps the value it had"
	}
	pat := func(rhs string) (blank, named, one string) {
		if form == "var" {
			return "var v, _ = " + rhs, "var v, ok = " + rhs, "var v = " + rhs
		}
		return "v, _ " + form + " " + rhs, "v, ok " + form + " " + rhs, "v " + form + " " + rhs
	}
	switch r := ast.Unparen(rhs).(type) {
	case *ast.TypeAssertExpr:
		if r.Type == nil {
			return "" // x.(type) only appears in a type switch
		}
		blank, named, _ := pat("x.(T)")
		return where + "`" + blank + "` " + keeps + " when the assertion fails; name ok and check it (`" + named + "; if !ok { v = … }`), or use kx.Str/kx.Num/kx.List"
	case *ast.IndexExpr:
		blank, _, one := pat("m[k]")
		return where + "`" + blank + "` " + keeps + " when the key is missing; write `" + one + "` (one value gives the zero value), or name ok and check it"
	}
	return ""
}

// hasGoto reports a goto in body, outside nested function literals.
func hasGoto(body *ast.BlockStmt) bool {
	found := false
	ast.Inspect(body, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncLit:
			return false
		case *ast.BranchStmt:
			if n.Tok == token.GOTO {
				found = true
			}
		}
		return !found
	})
	return found
}

func isBlank(x ast.Expr) bool {
	id, ok := x.(*ast.Ident)
	return ok && id.Name == "_"
}

// probe returns a usage error naming every known-bug pattern in src, or nil.
// Code that does not parse is left to the interpreter's own error.
func probe(src string) error {
	f, fset, shift := parseWithKx(src)
	if f == nil {
		return nil
	}
	var found []finding
	ast.Walk(prober{fset: fset, shift: shift, facts: factsOf(f, fset), found: &found}, f)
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
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "", body, 0)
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
