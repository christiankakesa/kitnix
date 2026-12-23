// SPDX-License-Identifier: Apache-2.0

package script

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"slices"
)

// Assignments that yaegi v0.16.3 gets wrong without an error. Most come from
// one shortcut (interp/cfg.go, "attempt to optimize by skipping the assign
// operation"): a source writes straight to the place of its target.
//
//   - With several sources, the shortcut of one makes the whole statement a
//     no-op, and the other targets keep their old values. With `=` it is taken
//     by a call, a receive and a composite literal; with `:=` and `var` by the
//     last two. Calls also run in order: `a, b = f(b), f(a)` uses the new a.
//   - A receive and a struct literal replace the variable instead of its value:
//     closures and pointers keep the old one, and an element, a field or a
//     variable of an outer function is not set at all.
//   - `-x` (or !x, ^x) set to or returned as an interface loses the value, or
//     ends the script.
//   - A slice, map or array literal in a loop is the same variable each turn
//     for the closures and pointers that outlive it. So is j in
//     `for i, j := …`.
//
// Others come from the order of things:
//
//   - `:=` with several sources writes one after the other, so a source sees
//     the new value of a variable declared before. So do the map elements
//     among the targets of `=`, and named results in `return b, a`.
//   - One source with several results stores nothing in a map element
//     (assignFromCall in interp/run.go, and its likes).

const (
	lostNew     = "leaves a at its zero value when another value is a literal like []T{…} or a receive <-c; give each variable its own "
	varFirst    = "; put the value in a new variable first: `v := …`, then assign v"
	sameLiteral = "`v := []T{…}` in a loop is the same variable in each turn for a function or a pointer that outlives the turn; " +
		"write `v := append([]T(nil), …)`, or make and fill it"
	lostSign = "`-x`, `!x` or `^x` does not fit into a value of type any, and can end the script without an error; write `v := -x` first, then use v"
)

// facts is what the type checker knows of a script. The types of packages
// other than kx are unknown.
type facts struct {
	info *types.Info
	// kept are variables that a closure or a pointer may use later on. A
	// function or an address that is directly an argument of a call, as in
	// sort.Slice(s, func…) or json.Unmarshal(b, &v), counts as used at once.
	kept map[types.Object]bool
}

func factsOf(f *ast.File, fset *token.FileSet) facts {
	fs := facts{
		info: &types.Info{Types: map[ast.Expr]types.TypeAndValue{}, Defs: map[*ast.Ident]types.Object{}, Uses: map[*ast.Ident]types.Object{}},
		kept: map[types.Object]bool{},
	}
	conf := types.Config{Importer: kxOnly{}, Error: func(error) {}} // what it can tell in spite of errors
	_, _ = conf.Check("main", fset, []*ast.File{f}, fs.info)
	usedAtOnce, later := map[ast.Expr]bool{}, map[*ast.CallExpr]bool{}
	ast.Inspect(f, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.GoStmt:
			later[n.Call] = true
		case *ast.DeferStmt:
			later[n.Call] = true
		case *ast.CallExpr:
			if later[n] {
				return true
			}
			usedAtOnce[n.Fun] = true
			if id, ok := n.Fun.(*ast.Ident); !ok || id.Name != "append" {
				for _, a := range n.Args {
					usedAtOnce[a] = true
				}
			}
		case *ast.UnaryExpr:
			if v := fs.root(n.X); n.Op == token.AND && v != nil && !usedAtOnce[n] {
				fs.kept[v] = true
			}
		case *ast.FuncLit:
			if usedAtOnce[n] {
				return true
			}
			ast.Inspect(n.Body, func(m ast.Node) bool {
				if id, ok := m.(*ast.Ident); ok && fs.outer(id, n) {
					fs.kept[fs.info.Uses[id]] = true
				}
				return true
			})
		}
		return true
	})
	return fs
}

// outer reports a variable that belongs to a function around fn.
func (fs facts) outer(id *ast.Ident, fn ast.Node) bool {
	v, ok := fs.info.Uses[id].(*types.Var)
	if !ok || v.IsField() || fn == nil {
		return false
	}
	global := v.Pkg() != nil && v.Parent() == v.Pkg().Scope()
	return !global && (v.Pos() < fn.Pos() || v.Pos() >= fn.End())
}

// root is the variable that x is a part of: v for v, v.f, v[i] and *v.
func (fs facts) root(x ast.Expr) types.Object {
	for {
		switch y := x.(type) {
		case *ast.ParenExpr:
			x = y.X
		case *ast.SelectorExpr:
			x = y.X
		case *ast.IndexExpr:
			x = y.X
		case *ast.StarExpr:
			x = y.X
		case *ast.Ident:
			if v, ok := fs.info.ObjectOf(y).(*types.Var); ok {
				return v
			}
			return nil
		default:
			return nil
		}
	}
}

// uses reports whether x mentions one of the variables.
func (fs facts) uses(x ast.Expr, vars []types.Object) bool {
	found := false
	ast.Inspect(x, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok && fs.info.Uses[id] != nil && slices.Contains(vars, fs.info.Uses[id]) {
			found = true
		}
		return !found
	})
	return found
}

// lostAssign explains what goes wrong in an assignment, or returns "".
func (fs facts) lostAssign(n *ast.AssignStmt, fn ast.Node, inLoop bool) string {
	switch {
	case n.Tok == token.DEFINE:
		switch {
		case fs.losesNew(n.Lhs, n.Rhs, inLoop):
			return "`a, b := x, []T{…}` " + lostNew + "`:=`"
		case fs.seesNew(n):
			return "`a, c := b, a`, where a is not new, gives c the new a; declare c first: `c := a`, then `a = b`"
		case inLoop && fs.reusesLiteral(n.Lhs, n.Rhs):
			return sameLiteral
		}
	case n.Tok != token.ASSIGN:
	case len(n.Rhs) > 1:
		switch {
		case allBlank(n.Lhs):
		case slices.ContainsFunc(n.Rhs, func(x ast.Expr) bool { return fs.isCall(x) || writesItself(x) }):
			return "`a, b = x, f()` can lose x when a value is a call, a receive or a literal like []T{…}; " +
				"put that one in a new variable first: `v := f()`, then `a, b = x, v`"
		case fs.movesKey(n.Lhs):
			return "`k, m[k] = x, y` uses the new k for a map m; write `m[k] = y` first, then `k = x`"
		}
	case len(n.Lhs) > 1:
		if slices.ContainsFunc(n.Lhs, fs.maybeMapElement) {
			return "`m[k], err = f()` stores nothing in a map m; write `v, err := f()`, then `m[k] = v`"
		}
	default:
		return fs.lostSingle(n.Lhs[0], n.Rhs[0], fn)
	}
	return ""
}

// lostSingle explains what goes wrong in x = value.
func (fs facts) lostSingle(x, value ast.Expr, fn ast.Node) string {
	id, isVar := x.(*ast.Ident)
	reach := isVar && !isBlank(x) && (fs.outer(id, fn) || fs.kept[fs.info.Uses[id]])
	switch v := value.(type) {
	case *ast.UnaryExpr:
		switch {
		case v.Op == token.ARROW:
			if reach || !isVar && !fs.isMapElement(x) {
				return "`x = <-c` does not set an element, a field, or a variable that a closure or a pointer shares" + varFirst
			}
		case fs.signLost(v, fs.info.TypeOf(x)):
			return lostSign
		}
	case *ast.CompositeLit:
		if reach && !fs.isList(v) {
			return "`x = T{…}` of a struct does not reach a variable that a closure or a pointer shares" + varFirst
		}
	}
	return ""
}

// signLost reports an operator whose result does not get into an interface.
// Constants and conversions in parentheses do.
func (fs facts) signLost(x ast.Expr, to types.Type) bool {
	u, ok := x.(*ast.UnaryExpr)
	if !ok || u.Op == token.AND || u.Op == token.ARROW || fs.info.Types[x].Value != nil {
		return false
	}
	return to != nil && types.IsInterface(to)
}

// lostReturn explains what goes wrong in a return statement of fn.
func (fs facts) lostReturn(n *ast.ReturnStmt, fn ast.Node) string {
	var sig *types.Signature
	switch fn := fn.(type) {
	case *ast.FuncLit:
		sig, _ = fs.info.TypeOf(fn).(*types.Signature)
	case *ast.FuncDecl:
		if f := fs.info.Defs[fn.Name]; f != nil {
			sig, _ = f.Type().(*types.Signature)
		}
	}
	if sig == nil || sig.Results().Len() != len(n.Results) {
		return ""
	}
	var before []types.Object
	for i, x := range n.Results {
		to := sig.Results().At(i)
		if fs.signLost(x, to.Type()) {
			return lostSign
		}
		id, plain := x.(*ast.Ident)
		if plain && slices.Contains(before, fs.info.Uses[id]) {
			return "`return b, a` with named results a and b gives the new a for b; copy it first: `c := a`, then `return b, c`"
		}
		if to.Name() != "" && (!plain || fs.info.Uses[id] != to) {
			before = append(before, to)
		}
	}
	return ""
}

// losesNew reports new variables that stay at zero because another one gets a
// literal or a receive. Nothing is lost when every value is of that kind, or
// when the value is zero and the variable has not been used before.
func (fs facts) losesNew(names, values []ast.Expr, inLoop bool) bool {
	if len(values) < 2 || len(names) != len(values) || !slices.ContainsFunc(values, writesItself) {
		return false
	}
	for i, v := range values {
		if writesItself(v) || isBlank(names[i]) {
			continue
		}
		id, _ := names[i].(*ast.Ident)
		if isNew := id != nil && fs.info.Defs[id] != nil; inLoop || !isNew || !fs.isZero(v) {
			return true
		}
	}
	return false
}

// seesNew reports a := that sets a variable declared before, and reads it in a
// later value.
func (fs facts) seesNew(n *ast.AssignStmt) bool {
	if len(n.Rhs) < 2 || len(n.Lhs) != len(n.Rhs) {
		return false
	}
	var set []types.Object
	for i, v := range n.Rhs {
		if fs.uses(v, set) {
			return true
		}
		if id, ok := n.Lhs[i].(*ast.Ident); ok && fs.info.Uses[id] != nil {
			set = append(set, fs.info.Uses[id])
		}
	}
	return false
}

// movesKey reports a map element among several targets whose map or key is set
// by an earlier target.
func (fs facts) movesKey(targets []ast.Expr) bool {
	var set []types.Object
	for _, x := range targets {
		if fs.maybeMapElement(x) && fs.uses(x, set) {
			return true
		}
		if v := fs.root(x); v != nil {
			set = append(set, v)
		}
	}
	return false
}

// reusesLiteral reports a slice, map or array literal for a variable that may
// be used after its turn of a loop.
func (fs facts) reusesLiteral(names, values []ast.Expr) bool {
	if len(names) != len(values) {
		return false
	}
	for i, v := range values {
		id, _ := names[i].(*ast.Ident)
		if lit, ok := v.(*ast.CompositeLit); ok && id != nil && fs.isList(lit) && fs.kept[fs.info.ObjectOf(id)] {
			return true
		}
	}
	return false
}

// sharesCounter reports a for loop with a second variable that a function or
// a pointer may use after its turn, when the loop changes it.
func (fs facts) sharesCounter(n *ast.ForStmt) bool {
	init, ok := n.Init.(*ast.AssignStmt)
	if !ok || init.Tok != token.DEFINE {
		return false
	}
	return slices.ContainsFunc(init.Lhs[1:], func(x ast.Expr) bool {
		id, ok := x.(*ast.Ident)
		return ok && fs.kept[fs.info.Defs[id]] && (fs.changes(n.Post, fs.info.Defs[id]) || fs.changes(n.Body, fs.info.Defs[id]))
	})
}

// defersTurn reports a deferred function in a loop that uses a variable of
// the loop: when it runs, it finds the value of the last turn.
func (fs facts) defersTurn(n *ast.DeferStmt, loop ast.Node) bool {
	lit, ok := n.Call.Fun.(*ast.FuncLit)
	if !ok || loop == nil {
		return false
	}
	found := false
	ast.Inspect(lit.Body, func(m ast.Node) bool {
		if id, ok := m.(*ast.Ident); ok && fs.outer(id, lit) {
			pos := fs.info.Uses[id].Pos()
			found = found || loop.Pos() <= pos && pos < loop.End()
		}
		return !found
	})
	return found
}

// changes reports an assignment to v, or to a part of it, in n.
func (fs facts) changes(n ast.Node, v types.Object) bool {
	found := false
	is := func(x ast.Expr) bool { return fs.root(x) == v }
	ast.Inspect(n, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.AssignStmt:
			found = found || slices.ContainsFunc(n.Lhs, is)
		case *ast.IncDecStmt:
			found = found || is(n.X)
		}
		return !found
	})
	return found
}

// writesItself reports a composite literal (not &T{…}) or a receive.
func writesItself(x ast.Expr) bool {
	switch x := x.(type) {
	case *ast.CompositeLit:
		return true
	case *ast.UnaryExpr:
		return x.Op == token.ARROW
	}
	return false
}

// isCall reports a call that is not known to be a conversion.
func (fs facts) isCall(x ast.Expr) bool {
	call, ok := x.(*ast.CallExpr)
	return ok && !fs.info.Types[call.Fun].IsType()
}

// isZero reports a constant zero, "", false or nil.
func (fs facts) isZero(x ast.Expr) bool {
	tv := fs.info.Types[x]
	if tv.Value == nil {
		return tv.IsNil()
	}
	switch tv.Value.Kind() {
	case constant.Bool:
		return !constant.BoolVal(tv.Value)
	case constant.String:
		return constant.StringVal(tv.Value) == ""
	case constant.Int, constant.Float, constant.Complex:
		return constant.Compare(tv.Value, token.EQL, constant.MakeInt64(0))
	case constant.Unknown:
	}
	return false
}

// isList reports a literal of a slice, a map or an array.
func (fs facts) isList(lit *ast.CompositeLit) bool {
	switch fs.under(lit).(type) {
	case *types.Slice, *types.Map, *types.Array:
		return true
	}
	return false
}

func (fs facts) isChan(x ast.Expr) bool {
	_, ok := fs.under(x).(*types.Chan)
	return ok
}

// isMapElement reports m[k] of what is known to be a map.
func (fs facts) isMapElement(x ast.Expr) bool {
	ix, ok := ast.Unparen(x).(*ast.IndexExpr)
	if !ok {
		return false
	}
	_, ok = fs.under(ix.X).(*types.Map)
	return ok
}

// maybeMapElement reports x[k] unless x is known to be no map.
func (fs facts) maybeMapElement(x ast.Expr) bool {
	ix, ok := ast.Unparen(x).(*ast.IndexExpr)
	if !ok {
		return false
	}
	switch fs.under(ix.X).(type) {
	case *types.Slice, *types.Array, *types.Pointer: // a pointer to an array
		return false
	}
	return true
}

// under is the underlying type of x, or nil if x is not known.
func (fs facts) under(x ast.Expr) types.Type {
	if t := fs.info.TypeOf(x); t != nil {
		return t.Underlying()
	}
	return nil
}
