// SPDX-License-Identifier: Apache-2.0

package symbols

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	ts "github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/grammars/c"
	"github.com/odvcencio/gotreesitter/grammars/c_sharp"
	"github.com/odvcencio/gotreesitter/grammars/cpp"
	"github.com/odvcencio/gotreesitter/grammars/java"
	"github.com/odvcencio/gotreesitter/grammars/javascript"
	"github.com/odvcencio/gotreesitter/grammars/php"
	"github.com/odvcencio/gotreesitter/grammars/python"
	"github.com/odvcencio/gotreesitter/grammars/ruby"
	"github.com/odvcencio/gotreesitter/grammars/rust"
	"github.com/odvcencio/gotreesitter/grammars/tsx"
	"github.com/odvcencio/gotreesitter/grammars/typescript"
	"github.com/odvcencio/gotreesitter/grammars/zig"

	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/symbols/blood"
	"github.com/christiankakesa/kitnix/internal/symbols/rattle"
)

// The tags queries below are kx's own: definitions only, in the tree-sitter
// tags convention (@definition.<kind> around the node, @name on its name).
// Kinds outside gotreesitter's fixed table (struct, enum, trait, impl, macro)
// pass through unchanged.

const pythonTags = `
(class_definition name: (identifier) @name) @definition.class
(function_definition name: (identifier) @name) @definition.function
`

const rubyTags = `
(module name: (_) @name) @definition.module
(class name: (_) @name) @definition.class
(singleton_class value: (_) @name) @definition.class
(method name: (_) @name) @definition.method
(singleton_method name: (_) @name) @definition.method
`

const rustTags = `
(function_item name: (identifier) @name) @definition.function
(function_signature_item name: (identifier) @name) @definition.method
(struct_item name: (type_identifier) @name) @definition.struct
(enum_item name: (type_identifier) @name) @definition.enum
(union_item name: (type_identifier) @name) @definition.struct
(trait_item name: (type_identifier) @name) @definition.trait
(impl_item type: (_) @name) @definition.impl
(mod_item name: (identifier) @name) @definition.module
(type_item name: (type_identifier) @name) @definition.type
(const_item name: (identifier) @name) @definition.constant
(static_item name: (identifier) @name) @definition.variable
(macro_definition name: (identifier) @name) @definition.macro
`

// Rattle is Rust with proofs: ghost items exist only for these.
const rattleTags = rustTags + `
(ghost_item name: (identifier) @name) @definition.constant
`

const jsTags = `
(function_declaration name: (identifier) @name) @definition.function
(generator_function_declaration name: (identifier) @name) @definition.function
(class_declaration name: (_) @name) @definition.class
(method_definition name: (_) @name) @definition.method
(variable_declarator name: (identifier) @name value: [(arrow_function) (function_expression) (generator_function)]) @definition.function
`

const jsOnlyTags = `
(field_definition property: (_) @name value: [(arrow_function) (function_expression)]) @definition.method
`

const tsExtraTags = `
(public_field_definition name: (_) @name value: [(arrow_function) (function_expression)]) @definition.method
(interface_declaration name: (_) @name) @definition.interface
(type_alias_declaration name: (_) @name) @definition.type
(enum_declaration name: (_) @name) @definition.enum
(abstract_class_declaration name: (_) @name) @definition.class
(method_signature name: (_) @name) @definition.method
(abstract_method_signature name: (_) @name) @definition.method
(function_signature name: (_) @name) @definition.function
`

const javaTags = `
(class_declaration name: (identifier) @name) @definition.class
(interface_declaration name: (identifier) @name) @definition.interface
(enum_declaration name: (identifier) @name) @definition.enum
(record_declaration name: (identifier) @name) @definition.class
(annotation_type_declaration name: (identifier) @name) @definition.interface
(method_declaration name: (identifier) @name) @definition.method
(constructor_declaration name: (identifier) @name) @definition.constructor
`

const csharpTags = `
(namespace_declaration name: (_) @name) @definition.module
(file_scoped_namespace_declaration name: (_) @name) @definition.module
(class_declaration name: (identifier) @name) @definition.class
(struct_declaration name: (identifier) @name) @definition.struct
(interface_declaration name: (identifier) @name) @definition.interface
(enum_declaration name: (identifier) @name) @definition.enum
(record_declaration name: (identifier) @name) @definition.class
(delegate_declaration name: (identifier) @name) @definition.type
(method_declaration name: (identifier) @name) @definition.method
(constructor_declaration name: (identifier) @name) @definition.constructor
`

const phpTags = `
(namespace_definition name: (namespace_name) @name) @definition.module
(class_declaration name: (name) @name) @definition.class
(interface_declaration name: (name) @name) @definition.interface
(trait_declaration name: (name) @name) @definition.trait
(enum_declaration name: (name) @name) @definition.enum
(method_declaration name: (name) @name) @definition.method
(function_definition name: (name) @name) @definition.function
`

// Blood names are paths, "Teddy.find", that the grammar does not group: the
// query takes the first name after the keyword and dottedRest the others.
const bloodTags = `
(namespace_item "namespace" . (_) @name) @definition.module
(fn_item "fn" . (_) @name) @definition.function
(test_item name: (string) @name) @definition.function
(struct_item "struct" . (_) @name) @definition.struct
(enum_item "enum" . (_) @name) @definition.enum
(type_item "type" . (_) @name) @definition.type
(trait_item "trait" . (_) @name) @definition.trait
(impl_item type: (_) @name) @definition.impl
(service_item "service" . (_) @name) @definition.service
(layer_item "layer" . (_) @name) @definition.layer
(bundle_item "bundle" . (_) @name) @definition.bundle
(const_item "const" . (_) @name) @definition.constant
(let_member name: (_) @name) @definition.variable
`

var dottedPath = regexp.MustCompile(`^(?:\.(?:r#)?[A-Za-z_][A-Za-z0-9_]*)+`)

// dottedRest returns the ".find" of a Blood name of which "Teddy" ends at end.
func dottedRest(src []byte, end uint32) string {
	return string(dottedPath.Find(src[end:]))
}

type tsLang struct {
	lang  func() *ts.Language
	query string

	once     sync.Once
	outliner *ts.Outliner
	err      error
}

var tsLangs = map[string]*tsLang{
	"python":     {lang: python.Language, query: pythonTags},
	"ruby":       {lang: ruby.Language, query: rubyTags},
	"rust":       {lang: rust.Language, query: rustTags},
	"javascript": {lang: javascript.Language, query: jsTags + jsOnlyTags},
	"typescript": {lang: typescript.Language, query: jsTags + tsExtraTags},
	"tsx":        {lang: tsx.Language, query: jsTags + tsExtraTags},
	"java":       {lang: java.Language, query: javaTags},
	"csharp":     {lang: c_sharp.Language, query: csharpTags},
	"php":        {lang: php.Language, query: phpTags},
	"c":          {lang: c.Language, query: cTags},
	"cpp":        {lang: cpp.Language, query: cppTags},
	"zig":        {lang: zig.Language, query: zigTags},
	"blood":      {lang: blood.Language, query: bloodTags},
	"rattle":     {lang: rattle.Language, query: rattleTags},
}

func (l *tsLang) get() (*ts.Outliner, error) {
	l.once.Do(func() {
		l.outliner, l.err = ts.NewOutliner(l.lang(), l.query)
	})
	return l.outliner, l.err
}

// parseTime is how long one file may take. Some input takes the parser
// quadratic time: 200,000 open brackets in Python are half a minute.
var parseTime = 10 * time.Second

func tsFor(name string) func(context.Context, []byte) ([]Symbol, error) {
	return func(ctx context.Context, src []byte) (out []Symbol, err error) {
		// One odd file must not take down a directory run.
		defer func() {
			if r := recover(); r != nil {
				out, err = nil, fmt.Errorf("tree-sitter failed on this file: %v", r)
			}
		}()
		l := tsLangs[name]
		o, err := l.get()
		if err != nil {
			return nil, fmt.Errorf("kx bug: %s tags query does not compile: %w", name, err)
		}
		p := ts.NewParser(o.Language())
		var stop uint32
		p.SetCancellationFlag(&stop)
		defer context.AfterFunc(ctx, func() { // no guard: it only sets a number
			atomic.StoreUint32(&stop, 1)
		})()
		p.SetTimeoutMicros(uint64(parseTime.Microseconds()))
		tree, err := p.Parse(src)
		if err != nil {
			return nil, err
		}
		defer tree.Release()
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if tree.ParseStopReason() == ts.ParseStopTimeout || tree.RetryStopReason() == ts.ParseStopTimeout {
			return nil, fmt.Errorf("not parsed in %s", parseTime)
		}
		if tooBroken(tree.RootNode()) {
			return nil, fmt.Errorf("no outline: too much unparsed code, from line %d", firstErrorLine(tree.RootNode()))
		}
		outline, report := o.OutlineTree(tree)
		if report.Declined() {
			return nil, fmt.Errorf("outline declined: %s", report.DeclineReason)
		}
		text := newSource(src)
		var walk func(syms []ts.OutlineSymbol, depth int, parentKind, parentName string)
		walk = func(syms []ts.OutlineSymbol, depth int, parentKind, parentName string) {
			for _, s := range syms {
				kind := s.Kind
				if kind == "prototype" {
					// Inside a function, "Foo y(x);" is a variable.
					if parentKind == "function" || parentKind == "method" || parentKind == "constructor" {
						continue
					}
					kind = "function"
				}
				if kind == "function" && (holdsMethods[parentKind] || name == "cpp" && isMember(s.Name)) {
					kind = "method"
				}
				if kind == "method" && name == "cpp" && isConstructor(s.Name, parentName) {
					kind = "constructor"
				}
				if name == "blood" && kind != "impl" {
					s.Name += dottedRest(src, s.NameRange.EndByte)
				}
				// typedef struct S { … } S;
				if parentKind == "type" && s.Name == parentName {
					continue
				}
				start := int(s.Range.StartPoint.Row) + 1
				end := int(s.Range.EndPoint.Row) + 1
				if s.Range.EndPoint.Column == 0 && end > start {
					end--
				}
				nameLine := int(s.NameRange.StartPoint.Row) + 1
				sig := text.signature(nameLine)
				if (name == "c" || name == "cpp") && (kind == "function" || kind == "method") && isStatement(sig) {
					continue
				}
				if last := int(s.NameRange.EndPoint.Row) + 1; last > nameLine {
					// "Class::" and "method(int x)" on two lines, as in GNU code.
					s.Name = joinLines(s.Name)
					sig = joinLines(strings.Join(text.lines[nameLine-1:last-1], "\n") + "\n" + text.signature(last))
					sig = core.ClipLine(sig, 160)
				}
				if i := strings.LastIndexByte(sig, '}'); kind == "type" && nameLine > start && i >= 0 {
					sig = text.signature(start) + " … " + sig[i:]
				}
				out = append(out, Symbol{Kind: kind, Name: s.Name, Start: start, End: end,
					Signature: sig, Depth: depth})
				walk(s.Children, depth+1, kind, s.Name)
			}
		}
		walk(outline, 0, "", "")
		// tree-sitter recovers from syntax errors (and from valid code its
		// grammar does not cover, e.g. unusual macro tokens), so the outline
		// may still be mostly right; say where the first gap is.
		if root := tree.RootNode(); root.HasErrorOrMissing() {
			return out, fmt.Errorf("unparsed code from line %d, outline may be incomplete", firstErrorLine(root))
		}
		// Exact repeats are harmless; any other omission is a definition the
		// output would silently lack, so it is reported.
		if n := report.Omitted() - report.OmittedDuplicate; n > 0 {
			return out, &omitted{n}
		}
		return out, nil
	}
}

// joinLines puts text of several lines on one, with a space between them
// except after "::".
func joinLines(s string) string {
	return strings.ReplaceAll(strings.Join(strings.Fields(s), " "), ":: ", "::")
}

// holdsMethods are the kinds whose functions are methods ("type" is an opaque
// type in Zig).
var holdsMethods = map[string]bool{"class": true, "impl": true, "trait": true, "struct": true, "enum": true, "type": true,
	"service": true, "layer": true}

// tooBroken reports whether the outline would take too long. The query, which
// cannot be stopped, takes time by the square of the children of an ERROR
// node, and code that does not parse at all is one such node: 20,000 children
// take a second. The children of other nodes cost little.
func tooBroken(root *ts.Node) bool {
	const most = 20_000 * 20_000
	cost := 0
	for todo := []*ts.Node{root}; len(todo) > 0; {
		n := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if n == nil || !n.HasErrorOrMissing() {
			continue
		}
		k := n.ChildCount()
		if n.IsError() {
			if cost += k * k; cost > most {
				return true
			}
		}
		for i := range k {
			todo = append(todo, n.Child(i))
		}
	}
	return false
}

// firstErrorLine returns the 1-based line of the first ERROR or MISSING node.
func firstErrorLine(n *ts.Node) int {
	for {
		if n.IsError() || n.IsMissing() {
			return int(n.StartPoint().Row) + 1
		}
		var next *ts.Node
		for i := range n.ChildCount() {
			if c := n.Child(i); c != nil && c.HasErrorOrMissing() {
				next = c
				break
			}
		}
		if next == nil {
			return int(n.StartPoint().Row) + 1
		}
		n = next
	}
}

// omitted reports definitions the outliner dropped as ambiguous.
type omitted struct{ n int }

func (e *omitted) Error() string { return fmt.Sprintf("%d definitions omitted (ambiguous)", e.n) }
