// SPDX-License-Identifier: Apache-2.0

package symbols

import (
	"context"
	"fmt"
	"slices"
	"testing"
)

// The cases a hand-written scanner gets wrong, and the ones that the parser of
// gotreesitter 0.59 got wrong.
func TestBloodOutline(t *testing.T) {
	for _, tc := range []struct {
		name, src string
		want      []string
	}{
		{"clauses before the body",
			"fn w(p: str) -> () needs { std.sys.Fs } fails { std.sys.IoError } {\n  p\n}\n",
			[]string{"function w 1-3"}},
		{"dotted names",
			"fn a.b.find() {}\nservice ps.Host {\n  fn call()\n}\n",
			[]string{"function a.b.find 1-1", "service ps.Host 2-4", "method call 3-3"}},
		{"braces and semicolons in literals and types",
			"fn a(x: [i32; 3]) {\n  print(\"set {\")\n}\nfn b() {}\n",
			[]string{"function a 1-3", "function b 4-4"}},
		{"two struct literals with calls",
			"fn f() {\n  let b = I { u: u(1), n: \"a\" }\n  let c = I { u: u(2), n: \"a\" }\n}\n",
			[]string{"function f 1-4"}},
		{"bundle written as a layer",
			"layer All = { A, B }\n",
			[]string{"layer All 1-1"}},
		{"package manifest",
			"Package { name: \"thorn\" }\n",
			nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			syms, err := tsFor("blood")(context.Background(), []byte(tc.src))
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
