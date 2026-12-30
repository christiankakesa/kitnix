// SPDX-License-Identifier: Apache-2.0

package symbols

import (
	"context"
	"fmt"
	"slices"
	"testing"
)

// What Rattle adds to Rust, and the comments, which need the repairs that
// grammarruntime.LoadLanguage makes to the tables.
func TestRattleOutline(t *testing.T) {
	for _, tc := range []struct {
		name, src string
		want      []string
	}{
		{"comments",
			"// a\n/// b\nfn f() { /* c /* d */ */ }\n//! e\nfn g() {}\n",
			[]string{"function f 3-3", "function g 5-5"}},
		{"braces in contracts and strings",
			"fn f(a: usize) -> usize\n    requires { map { a } < 4 }\n    ensures { result ≡ a }\n{\n    r#\"}\"#.len()\n}\nfn g() {}\n",
			[]string{"function f 1-6", "function g 7-7"}},
		{"ghost items and imports",
			"ghost { from std.List use map };\nghost V = { ℕ };\nstruct S {\n    ghost even: { n ≡ 0 }\n}\n",
			[]string{"constant V 2-2", "struct S 3-5"}},
		{"named impl",
			"impl Ord for P as ByX {\n    ghost W = { ℕ };\n    final fn lt(&self) -> bool { true }\n}\n",
			[]string{"impl P 1-4", "constant W 2-2", "method lt 3-3"}},
		{"asm and safe functions",
			"asm fn a(x: u8)\n    requires { x < 4 }\n    for \"x86-64-v3\" { specs.a }\n{\n}\nsafe fn b() {}\n",
			[]string{"function a 1-5", "function b 6-6"}},
		{"levels and pins",
			"fn a<level l, T>(self: &pin mut T) where l >= 1 {}\nfn b() { let pin mut x = 1; }\n",
			[]string{"function a 1-1", "function b 2-2"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			syms, err := tsFor("rattle")(context.Background(), []byte(tc.src))
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, s := range syms {
				got = append(got, fmt.Sprintf("%s %s %d-%d", s.Kind, s.Name, s.Start, s.End))
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}
