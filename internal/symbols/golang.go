// SPDX-License-Identifier: Apache-2.0

package symbols

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"regexp"
	"strings"

	"github.com/christiankakesa/kitnix/internal/core"
)

func compileName(pattern string) (*regexp.Regexp, error) {
	re, err := regexp.Compile(pattern)
	if err != nil {
		return nil, core.UsageErr("use an RE2 regex, e.g. --name '^Test'", "bad --name: %v", err)
	}
	return re, nil
}

// goSymbols lists top-level declarations with go/parser. It keeps going on
// syntax errors: the parser returns a partial file and the error is reported.
func goSymbols(_ context.Context, src []byte) ([]Symbol, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "", src, parser.SkipObjectResolution)
	if f == nil {
		return nil, err
	}
	lines := splitLines(src)
	line := func(p token.Pos) int { return fset.PositionFor(p, false).Line } // as in the file: no //line directives
	var out []Symbol
	for _, d := range f.Decls {
		switch d := d.(type) {
		case *ast.FuncDecl:
			kind := "function"
			if d.Recv != nil {
				kind = "method"
			}
			out = append(out, Symbol{Kind: kind, Name: funcName(d), Start: line(d.Pos()), End: line(d.End()),
				Signature: signature(lines, line(d.Name.Pos()))})
		case *ast.GenDecl:
			for _, spec := range d.Specs {
				out = append(out, specSymbols(d, spec, lines, line)...)
			}
		}
	}
	return out, firstError(err)
}

func funcName(d *ast.FuncDecl) string {
	if d.Recv == nil || len(d.Recv.List) == 0 {
		return d.Name.Name
	}
	t := d.Recv.List[0].Type
	for {
		switch x := t.(type) {
		case *ast.StarExpr:
			t = x.X
			continue
		case *ast.IndexExpr:
			t = x.X
			continue
		case *ast.IndexListExpr:
			t = x.X
			continue
		case *ast.Ident:
			return x.Name + "." + d.Name.Name
		}
		return d.Name.Name
	}
}

func specSymbols(d *ast.GenDecl, spec ast.Spec, lines []string, line func(token.Pos) int) []Symbol {
	keyword := d.Tok.String()
	// In a grouped declaration the spec's own line lacks the keyword.
	sig := func(p token.Pos) string {
		s := signature(lines, line(p))
		if !strings.HasPrefix(s, keyword+" ") {
			s = keyword + " " + s
		}
		return s
	}
	switch s := spec.(type) {
	case *ast.TypeSpec:
		kind := "type"
		switch s.Type.(type) {
		case *ast.StructType:
			kind = "struct"
		case *ast.InterfaceType:
			kind = "interface"
		}
		start, end := line(s.Pos()), line(s.End())
		if !d.Lparen.IsValid() {
			start = line(d.Pos())
		}
		return []Symbol{{Kind: kind, Name: s.Name.Name, Start: start, End: end, Signature: sig(s.Pos())}}
	case *ast.ValueSpec:
		kind := "variable"
		if d.Tok == token.CONST {
			kind = "constant"
		}
		var out []Symbol
		for _, n := range s.Names {
			if n.Name == "_" {
				continue
			}
			out = append(out, Symbol{Kind: kind, Name: n.Name, Start: line(s.Pos()), End: line(s.End()), Signature: sig(s.Pos())})
		}
		return out
	}
	return nil
}

func firstError(err error) error {
	if err == nil {
		return nil
	}
	msg, _, _ := strings.Cut(err.Error(), "\n")
	return &parseError{"parse error: " + msg}
}

type parseError struct{ msg string }

func (e *parseError) Error() string { return e.msg }
