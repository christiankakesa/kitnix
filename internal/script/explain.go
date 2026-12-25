// SPDX-License-Identifier: Apache-2.0

package script

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/christiankakesa/kitnix/internal/script/symbols"
)

// yaegi panics on some code that Go rejects, with a message about its own
// insides ("CFG post-order panic: nil type"). explain finds the error Go
// would give. It runs only after a failure: it must never stop a script the
// interpreter can run.

// wrongType matches the panics of a running script that used a value, mostly
// an any, where another type (the group) is needed.
var wrongType = regexp.MustCompile(`^reflect(?:\.Set)?: (?:Call using|cannot use|value of type) .+ (?:as type|assignable to type) (\S+)`)

// kxAPI declares the kx package for the type checker.
const kxAPI = `package kx
func Do(args ...string) (string, error)
func Data(args ...string) (any, error)
func Get(v any, path ...any) any
func Str(v any, path ...any) string
func Num(v any, path ...any) float64
func List(v any, path ...any) []any
`

// kxOnly imports kx and nothing else. What comes from other packages has an
// unknown type, about which the checker stays silent.
type kxOnly struct{}

func (kxOnly) Import(path string) (*types.Package, error) {
	if path != "kx" {
		return nil, errors.New("not loaded")
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "kx.go", kxAPI, 0)
	if err != nil {
		return nil, err
	}
	return (&types.Config{IgnoreFuncBodies: true}).Check("kx", fset, []*ast.File{f}, nil)
}

// notTold are errors that come from checking without the other packages, or
// that the interpreter does not mind.
var notTold = regexp.MustCompile(`^(could not import|declared and not used|"[^"]*" imported|missing return)`)

// isThere reports whether the message calls a name undefined that the script
// can use, and the checker does not know: a package, which need not be
// imported, or what a package has that is imported with a dot.
func isThere(msg string, f *ast.File) bool {
	name, ok := strings.CutPrefix(msg, "undefined: ")
	if !ok {
		return false
	}
	if slices.ContainsFunc(shortPackages(), func(p string) bool { return path.Base(p) == name }) {
		return true
	}
	return slices.ContainsFunc(f.Imports, func(im *ast.ImportSpec) bool {
		if im.Name == nil || im.Name.Name != "." {
			return false
		}
		p := strings.Trim(im.Path.Value, "\"`")
		_, has := symbols.Symbols[p+"/"+path.Base(p)][name]
		return has
	})
}

// explain returns the first error Go gives for src as "line:column: text", in
// the script's own lines, and what to write instead; "" if it finds none.
func explain(src string) (msg, next string) {
	f, fset, shift := parseWithKx(src)
	if f == nil {
		return "", ""
	}
	conf := types.Config{Importer: kxOnly{}, Error: func(err error) {
		var te types.Error
		if msg != "" || !errors.As(err, &te) || notTold.MatchString(te.Msg) || isThere(te.Msg, f) {
			return
		}
		pos := te.Fset.Position(te.Pos)
		msg = fmt.Sprintf("%d:%d: %s", max(1, pos.Line-shift), pos.Column, te.Msg)
	}}
	_, _ = conf.Check("main", fset, []*ast.File{f}, nil)
	if next = undefinedHint(msg, src); next == "" && anyType.MatchString(msg) {
		next = anyHint
	}
	return msg, next
}

var anyType = regexp.MustCompile(`\bany\b|interface ?\{\}|interface type`)

const anyHint = "a value of type any (from kx.Data, kx.List or JSON) must be read through kx.Get(v, \"key\", 0), kx.Str, kx.Num or kx.List, or asserted first: m, ok := v.(map[string]any)"

// parseWithKx parses src as the interpreter would take it, with kx imported
// as the interpreter does when a script uses it. shift is the number of lines
// put before the script.
func parseWithKx(src string) (f *ast.File, fset *token.FileSet, shift int) {
	const kx = `; import "kx"; `
	lines := 2
	var tries []string
	if at := packageClause.FindStringIndex(src); at != nil {
		lines = 0
		tries = []string{src[:at[1]] + kx + src[at[1]:], src}
	} else {
		tries = []string{"package main" + kx + "\nfunc main() {\n" + src + "\n}\n", "package main" + kx + "\n\n" + src}
	}
	for i, t := range tries {
		fset = token.NewFileSet()
		f, err := parser.ParseFile(fset, "", t, 0)
		if err != nil || i == 0 && importsKx(f) {
			continue
		}
		return f, fset, lines
	}
	return nil, nil, 0
}

var packageClause = regexp.MustCompile(`(?m)^package \w+`)

func importsKx(f *ast.File) bool {
	n := 0
	for _, im := range f.Imports {
		if im.Path.Value == `"kx"` {
			n++
		}
	}
	return n > 1
}

// undefinedHint says what to use instead of a name scripts often expect. That
// of a package counts only where src uses it as one: color can be a variable.
func undefinedHint(msg, src string) string {
	_, name, ok := strings.Cut(msg, "undefined: ")
	if !ok {
		return ""
	}
	switch name {
	case "min", "max", "clear":
		return "the interpreter has no min, max or clear: use an if, math.Min, math.Max, or delete in a loop"
	}
	if used, err := regexp.MatchString(`\b`+regexp.QuoteMeta(name)+`\.`, src); err != nil || !used {
		return ""
	}
	switch name {
	case "exec":
		return `os/exec is not available: start programs with kx.Do("run", "--", "go", "version")`
	case "http", "net", "url":
		return `no network packages: fetch with kx.Do("http", "get", url), or use a WebSocket with kx.Do("ws", url, "--send", msg)`
	case "image", "color", "draw", "png", "jpeg", "gif":
		return `no image packages: use kx.Do("img", …), such as kx.Do("img", "compare", "a.png", "b.png"); kx help img lists the actions`
	case "reflect", "context", "sync", "log", "flag", "slices", "maps", "template":
		return name + " is not available; scripts may use: " + strings.Join(shortPackages(), " ")
	}
	return ""
}
