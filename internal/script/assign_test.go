// SPDX-License-Identifier: Apache-2.0

package script

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/christiankakesa/kitnix/internal/core"
)

// snippet is the body of a script's main, after the declarations in decls,
// and what Go prints for it.
type snippet struct{ name, code, want string }

const decls = `package main

import ("fmt"; "strconv"; "strings"; "time")

type P struct {
	A, B int
	M    map[string]int
}

func one() int           { return 1 }
func id(x int) int       { return x }
func two() (int, error)  { return 2, nil }
func pair() (int, int)   { return 3, 4 }
func (p P) sum() int     { return p.A + p.B }

var _, _, _ = strconv.Itoa, strings.ToUpper, time.Second

func main() {
	x := 7; _ = x
`

// lost are patterns the interpreter gets wrong without an error.
var lost = []snippet{
	{"assign_var_and_call", `a, b := 0, 0; a, b = x, one(); fmt.Println(a, b)`, "7 1"},
	{"assign_call_and_var", `a, b := 0, 0; a, b = one(), x; fmt.Println(a, b)`, "1 7"},
	{"assign_calls_that_swap", `a, b := 1, 2; a, b = id(b), id(a); fmt.Println(a, b)`, "2 1"},
	{"assign_calls_to_interface", `var a any; b := 0; a, b = one(), one(); fmt.Println(a, b)`, "1 1"},
	{"assign_elements", `s := []string{"a", "b"}; s[0], s[1] = "x", fmt.Sprintf("%d!", x); fmt.Println(s)`, "[x 7!]"},
	{"assign_fields", `p := P{}; p.A, p.B = x, one(); fmt.Println(p.A, p.B)`, "7 1"},
	{"assign_map_elements", `m := map[string]int{}; m["a"], m["b"] = one(), one(); n := 0; m["c"], n = x, one(); fmt.Println(m, n)`, "map[a:1 b:1 c:7] 1"},
	{"assign_append", `s, n := []int(nil), 0; n, s = x, append(s, 2); fmt.Println(n, s)`, "7 [2]"},
	{"assign_len", `a, b := 0, 0; a, b = x, len("abc"); fmt.Println(a, b)`, "7 3"},
	{"assign_library_call", `s, n := "", 0; n, s = x, strings.ToUpper("a"); fmt.Println(n, s)`, "7 A"},
	{"assign_method", `n, k := 0, 0; n, k = x, P{A: 1}.sum(); fmt.Println(n, k)`, "7 1"},
	{"assign_literal", `s, n := []int(nil), 0; n, s = x, []int{4}; fmt.Println(n, s)`, "7 [4]"},
	{"assign_receive", `c := make(chan int, 1); c <- 4; n, r := 0, 0; n, r = x, <-c; fmt.Println(n, r)`, "7 4"},
	{"assign_in_closure", `a, b := 0, 0; func() { a, b = x, one() }(); fmt.Println(a, b)`, "7 1"},
	{"define_literal", `n, s := 5, []int{4}; fmt.Println(n, s)`, "5 [4]"},
	{"define_map_literal_first", `m, s := map[string]int{"a": 1}, "z"; fmt.Println(m, s)`, "map[a:1] z"},
	{"define_struct_literal", `n, p := 5, struct{ A int }{4}; fmt.Println(n, p)`, "5 {4}"},
	{"define_call_and_literal", `n, s := one(), [2]int{4, 5}; fmt.Println(n, s)`, "1 [4 5]"},
	{"define_receive", `c := make(chan int, 1); c <- 4; n, r := x, <-c; fmt.Println(n, r)`, "7 4"},
	{"define_in_if", `if n, s := 5, []int{4}; n == 5 { fmt.Println(n, s) }`, "5 [4]"},
	{"define_in_for", `for i, s := 3, []int{4}; i < 5; i++ { fmt.Print(i, s, " ") }`, "3 [4] 4 [4]"},
	{"var_literal", `var n, s = 5, []int{4}; fmt.Println(n, s)`, "5 [4]"},
	{"results_to_map", `m := map[string]int{"a": 9}; m["a"], _ = two(); fmt.Println(m)`, "map[a:2]"},
	{"results_to_map_and_error", `m := map[string]int{}; var err error; m["a"], err = strconv.Atoi("7"); fmt.Println(m, err)`, "map[a:7] <nil>"},
	{"results_to_map_second", `m, n := make(map[string]int), 0; n, m["b"] = pair(); fmt.Println(n, m)`, "3 map[b:4]"},
	{"results_to_field_map", `p := P{M: map[string]int{}}; p.M["a"], _ = two(); fmt.Println(p.M)`, "map[a:2]"},
	{"results_to_map_in_slice", `s := []map[string]int{{}}; s[0]["a"], _ = two(); fmt.Println(s)`, "[map[a:2]]"},
	{"results_to_pointed_map", `m := &map[string]int{}; (*m)["a"], _ = two(); fmt.Println(*m)`, "map[a:2]"},
	{"results_to_named_map", `type T map[string]int; m := T{}; m["a"], _ = two(); fmt.Println(m)`, "map[a:2]"},
	{"lookup_to_map", `m, k := map[string]int{}, map[string]int(nil); ok := true; m["a"], ok = k["z"]; fmt.Println(m, ok)`, "map[a:0] false"},
	{"receive_to_map", `m := map[string]int{}; c := make(chan int, 1); c <- 4; ok := false; m["a"], ok = <-c; fmt.Println(m, ok)`, "map[a:4] true"},
	{"range_sets_outer", `i := 0; for i = range []int{5, 6} { _ = i }; fmt.Println(i)`, "1"},
	{"range_sets_outer_value", `v := 0; for _, v = range []int{5, 6} { _ = v }; fmt.Println(v)`, "6"},
	{"range_sets_map", `m := map[string]int{}; for m["i"] = range []int{5, 6} { continue }; fmt.Println(m)`, "map[i:1]"},
	{"empty_range", `for range []int{1} {}; fmt.Println("after")`, "after"},
	{"empty_range_comment", "for range []int{1} { /* wait */ }; fmt.Println(\"after\")", "after"},
	{"empty_for", `for i := 0; i < 3; i++ {}; fmt.Println("after")`, "after"},
	{"empty_for_semicolon", `for i := 0; i < 3; i++ { ; }; fmt.Println("after")`, "after"},
}

// kept are patterns close to those that the interpreter gets right.
var kept = []snippet{
	{"assign_swap", `a, b := 1, 2; a, b = b, a+b; s := []int{3, 1}; s[0], s[1] = s[1], s[0]; fmt.Println(a, b, s)`, "2 3 [1 3]"},
	{"assign_conversions", `a, d, m := 0.0, time.Duration(0), 0; a, m = float64(x), x; fmt.Println(a, d, m)`, "7 0s 7"},
	{"assign_conversion_to_local_type", `type T int; var t T; n := 0; n, t = x, T(x); fmt.Println(n, t)`, "7 7"},
	{"assign_pointer_literal", `p, n := &P{}, 0; n, p = x, &P{A: 4}; fmt.Println(n, p.A)`, "7 4"},
	{"assign_blanks", `_, _ = x, one(); fmt.Println(x)`, "7"},
	{"define_calls", `a, b := x, one(); fmt.Println(a, b)`, "7 1"},
	{"define_make", `n, m := 5, make(map[string]int); fmt.Println(n, m)`, "5 map[]"},
	{"define_literals", `a, b := []int{1}, map[string]int{"a": 1}; fmt.Println(a, b)`, "[1] map[a:1]"},
	{"define_receives", `c := make(chan int, 2); c <- 1; c <- 2; a, b := <-c, <-c; fmt.Println(a, b)`, "1 2"},
	{"define_literal_and_receive", `c := make(chan int, 1); c <- 1; a, b := []int{4}, <-c; fmt.Println(a, b)`, "[4] 1"},
	{"define_blank_and_literal", `_, s := x, []int{4}; fmt.Println(s)`, "[4]"},
	{"define_length_of_literal", `n, k := 5, len([]int{4}); fmt.Println(n, k)`, "5 1"},
	{"var_typed_literals", `var a, b []int = []int{1}, []int{2}; fmt.Println(a, b)`, "[1] [2]"},
	{"var_interface_literals", `var a, b any = []int{1}, []int{2}; fmt.Println(a, b)`, "[1] [2]"},
	{"results_to_slice", `s := make([]int, 2); s[1], _ = two(); fmt.Println(s)`, "[0 2]"},
	{"results_to_array", `var s [3]int; k := 1; s[k], k = pair(); fmt.Println(s, k)`, "[0 3 0] 4"},
	{"results_to_slice_in_map", `m := map[string][]int{"a": {0}}; m["a"][0], _ = two(); fmt.Println(m)`, "map[a:[2]]"},
	{"results_to_field", `p := &P{}; var err error; p.A, err = two(); fmt.Println(p.A, err)`, "2 <nil>"},
	{"results_to_interface", `var v any; var err error; v, err = two(); fmt.Println(v, err)`, "2 <nil>"},
	{"result_to_map", `m := map[string]int{}; m["a"] = one(); m["b"] += one(); m["c"]++; fmt.Println(m)`, "map[a:1 b:1 c:1]"},
	{"range_defines", `n := 0; for i := range []int{5, 6} { n += i }; for _ = range []int{1} { n++ }; fmt.Println(n)`, "2"},
	{"range_continue", `c := make(chan int, 1); c <- 1; close(c); for range c { continue }; fmt.Println("after")`, "after"},
	{"for_continue", `i := 0; for i = 0; i < 3; i++ { continue }; fmt.Println(i)`, "3"},
	{"for_condition_empty", `n := 0; f := func() bool { n++; return n < 3 }; for f() {}; fmt.Println(n)`, "3"},
	{"for_empty_block", `for i := 0; i < 2; i++ { if i > 5 {} }; for range 2 { if x > 9 {} }; fmt.Println("after")`, "after"},
}

func TestLostAssignmentsAreRefused(t *testing.T) {
	t.Parallel()
	for _, s := range lost {
		t.Run(s.name, func(t *testing.T) {
			t.Parallel()
			src := decls + s.code + "\n}\n"
			if probe(src) == nil {
				t.Error("probe does not catch it")
			}
			if got := interpreted(t, src); got == s.want {
				t.Errorf("yaegi now gives the right answer (%s): remove the probe check", got)
			}
		})
	}
}

func TestSoundAssignmentsRun(t *testing.T) {
	t.Parallel()
	for _, s := range kept {
		t.Run(s.name, func(t *testing.T) {
			t.Parallel()
			src := decls + s.code + "\n}\n"
			if err := probe(src); err != nil {
				t.Errorf("probe refuses it: %v", err)
			}
			if got := interpreted(t, src); got != s.want {
				t.Errorf("got %s, Go prints %s: probe must refuse it", got, s.want)
			}
		})
	}
}

// Every form of script is looked at, not only the body of main.
func TestProbeReadsEveryForm(t *testing.T) {
	const bad = `n, s := 5, []int{4}; fmt.Println(n, s)`
	for name, src := range map[string]string{
		"body":              bad,
		"functions":         "func f() { " + bad + " }\nfunc main() { f() }",
		"package main":      "package main\nimport \"fmt\"\nfunc main() { " + bad + " }",
		"word package":      "// a package of numbers\n" + bad,
		"package-level var": "package main\nvar n, s = 5, []int{4}\nfunc main() { println(n, len(s)) }",
	} {
		if probe(src) == nil {
			t.Errorf("%s: not refused", name)
		}
	}
}

func interpreted(t *testing.T, src string) string {
	t.Helper()
	var out bytes.Buffer
	std, err := newStdio(&out)
	if err != nil {
		t.Fatal(err)
	}
	_, err = interpret(context.Background(), core.NewRegistry(), t.TempDir(), src, std)
	std.close()
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(out.String())
}
