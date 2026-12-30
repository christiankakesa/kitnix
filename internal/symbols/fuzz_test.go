// SPDX-License-Identifier: Apache-2.0

package symbols

import (
	"context"
	"testing"
	"time"
)

func FuzzOutline(f *testing.F) {
	f.Add(".go", []byte("package a\nfunc F() {}\n//line x.go:9\ntype T struct{}\n"))
	f.Add(".py", []byte("class A:\n  def f(self): pass\n"))
	f.Add(".ts", []byte("export class A { f(): void {} }\n"))
	f.Add(".md", []byte("# a\n```\n# b\n```\n"))
	f.Add(".c", []byte("typedef struct a { int x; } a;\nstatic int *f(void) { return 0; }\n"))
	f.Add(".h", []byte("class API A : B { A(); };\nA::A() { C c(1); }\n"))
	f.Add(".zig", []byte("const A = struct { fn f() void {} };\ntest \"a\" {}\n"))
	f.Add(".blood", []byte("pub fn A.f(x: [u8; 4]) needs { B } { let s = r#\"}\"# }\n"))
	f.Add(".rt", []byte("// a\nghost V = { ℕ };\npub asm fn f(x: u8) -> u8 requires { x < 4 } for \"x86-64-v3\" { r#\"}\"# }\n"))
	f.Fuzz(func(t *testing.T, ext string, src []byte) {
		e, ok := byExt[ext]
		if !ok || len(src) > 4096 {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		syms, err := e.fn(ctx, src)
		if err != nil {
			return
		}
		for _, s := range syms {
			if s.Start < 1 || s.End < s.Start || s.End > countLines(src)+1 {
				t.Errorf("%s %q at lines %d-%d of %d", s.Kind, s.Name, s.Start, s.End, countLines(src))
			}
		}
	})
}
