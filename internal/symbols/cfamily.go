// SPDX-License-Identifier: Apache-2.0

package symbols

import "strings"

// The tags queries of C, C++ and Zig, in the convention of treesitter.go.
//
// A name in C sits inside its declarator, below one node for each * and & of
// the return type, so each function pattern is written once per wrapping.
// Declarations without a body count too: they are all a header has. Structs,
// classes and enums need a body: "struct S;" and "struct S *p" define nothing.

// declarators are the wrappings of a function declarator, %s being that node.
var declarators = []string{
	"%s",
	"(pointer_declarator declarator: %s)",
	"(pointer_declarator declarator: (pointer_declarator declarator: %s))",
}

var cppDeclarators = append(declarators[:len(declarators):len(declarators)], "(reference_declarator %s)")

// functionTags matches the function named by one of names in a kind of node,
// below each wrapping. It is one pattern, not one per wrapping: tree-sitter
// analyzes every pattern on first use, which took C++ half a second.
func functionTags(node string, wrappings []string, names, kind string) string {
	fn := "(function_declarator declarator: " + names + " @name)"
	alt := strings.ReplaceAll(strings.Join(wrappings, " "), "%s", fn)
	return "(" + node + " declarator: [" + alt + "]) @definition." + kind + "\n"
}

const cTypeTags = `
(struct_specifier name: (_) @name body: (_)) @definition.struct
(union_specifier name: (_) @name body: (_)) @definition.struct
(enum_specifier name: (_) @name body: (_)) @definition.enum
(preproc_function_def name: (identifier) @name) @definition.macro
(preproc_def name: (identifier) @name value: (_)) @definition.constant
(type_definition declarator: (type_identifier) @name) @definition.type
(type_definition declarator: (pointer_declarator declarator: (type_identifier) @name)) @definition.type
(type_definition declarator: (function_declarator declarator: (parenthesized_declarator (pointer_declarator declarator: (type_identifier) @name)))) @definition.type
`

// A "prototype" becomes a function, or a method in a class; see tsFor.
var cTags = cTypeTags +
	functionTags("function_definition", declarators, "(identifier)", "function") +
	functionTags("declaration", declarators, "(identifier)", "prototype")

const cppNames = "[(identifier) (field_identifier) (operator_name) (destructor_name) (qualified_identifier)]"

// "class EXPORT Foo {" parses as a function named Foo that returns a class.
var cppTags = cTypeTags +
	functionTags("function_definition", cppDeclarators, cppNames, "function") +
	functionTags("declaration", cppDeclarators, cppNames, "prototype") +
	functionTags("field_declaration", cppDeclarators, cppNames, "method") + `
(class_specifier name: (_) @name body: (_)) @definition.class
(function_definition type: (class_specifier) declarator: (identifier) @name) @definition.class
(function_definition type: (struct_specifier) declarator: (identifier) @name) @definition.struct
(namespace_definition name: (_) @name) @definition.module
(alias_declaration name: (_) @name) @definition.type
(concept_definition name: (_) @name) @definition.type
(function_definition declarator: (operator_cast) @name) @definition.method
(declaration declarator: (operator_cast) @name) @definition.method
(function_definition declarator: (qualified_identifier name: (operator_cast)) @name) @definition.method
`

// isMember reports whether a C++ function name is one of a class: C::m or ~C.
func isMember(name string) bool {
	return strings.HasPrefix(name, "~") || strings.Contains(name, "::")
}

// isConstructor reports whether a C++ method is one: C in class C, C::C, or
// C<T>::C.
func isConstructor(name, class string) bool {
	if i := strings.LastIndex(name, "::"); i >= 0 {
		class, name = name[:i], name[i+2:]
	}
	if strings.HasSuffix(class, ">") {
		class, _, _ = strings.Cut(class, "<")
	}
	return name == class[strings.LastIndexByte(class, ':')+1:]
}

// isStatement reports whether a line that parsed as a function is a
// statement: "if CONSTEXPR (x) {", where the macro stands for constexpr.
func isStatement(line string) bool {
	line = strings.TrimLeft(line, "} ")
	if i := strings.IndexAny(line, " ("); i >= 0 {
		line = line[:i]
	}
	switch line {
	case "if", "else", "for", "while", "switch", "catch", "__catch":
		return true
	}
	return false
}

const zigTags = `
(function_declaration name: (identifier) @name) @definition.function
(test_declaration (string) @name) @definition.function
(test_declaration (identifier) @name) @definition.function
(variable_declaration . (identifier) @name (struct_declaration)) @definition.struct
(variable_declaration . (identifier) @name (union_declaration)) @definition.struct
(variable_declaration . (identifier) @name (enum_declaration)) @definition.enum
(variable_declaration . (identifier) @name (opaque_declaration)) @definition.type
(variable_declaration . (identifier) @name (error_set_declaration)) @definition.type
`
