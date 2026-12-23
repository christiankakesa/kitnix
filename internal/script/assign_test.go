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

import ("encoding/json"; "fmt"; "sort"; "strconv"; "strings"; "time")

type P struct {
	A, B int
	M    map[string]int
}

func one() int           { return 1 }
func id(x int) int       { return x }
func two() (int, error)  { return 2, nil }
func pair() (int, int)   { return 3, 4 }
func (p P) sum() int     { return p.A + p.B }

var _, _, _, _, _ = strconv.Itoa, strings.ToUpper, time.Second, sort.Ints, json.Marshal

var gn int
var gp P

func same() (a, b int)      { a, b = 1, 2; return a, a + b }
func text() (a int, s string) { a = 1; return 5, fmt.Sprint(a) }
func give(v ...int) chan int { c := make(chan int, 9); for _, x := range v { c <- x }; return c }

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
	{"receive_and_ok_to_map", `m := map[string]int{}; c := make(chan int, 1); c <- 4; ok := false; m["a"], ok = <-c; fmt.Println(m, ok)`, "map[a:4] true"},
	{"range_sets_outer", `i := 0; for i = range []int{5, 6} { _ = i }; fmt.Println(i)`, "1"},
	{"range_sets_outer_value", `v := 0; for _, v = range []int{5, 6} { _ = v }; fmt.Println(v)`, "6"},
	{"range_sets_map", `m := map[string]int{}; for m["i"] = range []int{5, 6} { continue }; fmt.Println(m)`, "map[i:1]"},
	{"empty_range", `for range []int{1} {}; fmt.Println("after")`, "after"},
	{"empty_range_comment", "for range []int{1} { /* wait */ }; fmt.Println(\"after\")", "after"},
	{"empty_for", `for i := 0; i < 3; i++ {}; fmt.Println("after")`, "after"},
	{"empty_for_semicolon", `for i := 0; i < 3; i++ { ; }; fmt.Println("after")`, "after"},
	{"receive_to_element", `s := []int{0}; s[0] = <-give(4); fmt.Println(s)`, "[4]"},
	{"receive_to_field", `p := P{}; p.A = <-give(4); fmt.Println(p.A)`, "4"},
	{"receive_to_pointer", `n := 0; q := &n; *q = <-give(4); fmt.Println(n)`, "4"},
	{"receive_to_captured", `n := 0; f := func() { n = <-give(4) }; f(); fmt.Println(n)`, "4"},
	{"receive_seen_by_closure", `n := 0; f := func() int { return n }; n = <-give(4); fmt.Println(f())`, "4"},
	{"struct_to_captured", `best := P{}; keep := func(i int) { if i > best.A { best = P{A: i} } }; keep(3); fmt.Println(best.A)`, "3"},
	{"struct_seen_by_pointer", `y := P{}; z := &y; y = P{A: 3}; fmt.Println(z.A)`, "3"},
	{"struct_seen_by_closure", `y := P{}; f := func() int { return y.A }; y = P{A: 3}; fmt.Println(f())`, "3"},
	{"struct_global_by_pointer", `z := &gp; gp = P{A: 3}; fmt.Println(z.A)`, "3"},
	{"define_reads_redeclared", `a, b := 1, 2; a, c := b, a; fmt.Println(a, b, c)`, "2 2 1"},
	{"define_zero_redeclares", `n := x; n, s := 0, []int{4}; fmt.Println(n, s)`, "0 [4]"},
	{"define_zero_in_loop", `for range 2 { n, s := 0, []int{4}; n += len(s); fmt.Print(n, " ") }`, "1 1"},
	{"assign_moves_map_key", `m := map[string]int{}; k := "a"; k, m[k] = "b", 1; fmt.Println(k, m)`, "b map[a:1]"},
	{"minus_to_any_element", `d := 3; m := map[string]any{}; m["d"] = -d; fmt.Println(m)`, "map[d:-3]"},
	{"minus_to_any", `d := 3; var y any; y = -d; fmt.Println(y)`, "-3"},
	{"complement_to_any", `d := 3; var y any; y = ^d; fmt.Println(y)`, "-4"},
	{"minus_returned_as_any", `f := func(n int) (any, error) { return -n, nil }; v, _ := f(3); fmt.Println(v)`, "-3"},
	{"minus_returned_by_closure", `f := func(n int) any { return -n }; fmt.Println(f(3))`, "-3"},
	{"return_swaps_results", `f := func() (a, b int) { a, b = 1, 2; return b, a }; a, b := f(); fmt.Println(a, b)`, "2 1"},
	{"return_result_after_new", `f := func() (a, b int) { a = 1; return a + 1, a }; a, b := f(); fmt.Println(a, b)`, "2 1"},
	{"loop_slice_captured", `var fs []func() []int; for i := 0; i < 2; i++ { r := []int{i}; fs = append(fs, func() []int { return r }) }; fmt.Println(fs[0](), fs[1]())`, "[0] [1]"},
	{"loop_slice_pointed", `var ps []*[]int; for i := range 2 { r := []int{i}; ps = append(ps, &r) }; fmt.Println(*ps[0], *ps[1])`, "[0] [1]"},
	{"loop_map_captured", `var fs []func() int; for i := range 2 { var m = map[string]int{"a": i}; fs = append(fs, func() int { return m["a"] }) }; fmt.Println(fs[0](), fs[1]())`, "0 1"},
	{"for_second_counter_captured", `var fs []func() int; for i, j := 0, 9; i < 2; i, j = i+1, j-1 { fs = append(fs, func() int { return i*10 + j }) }; fmt.Println(fs[0](), fs[1]())`, "9 18"},
	{"defer_in_loop", `func() { for i := 0; i < 3; i++ { defer func() { fmt.Print(i, " ") }() } }()`, "2 1 0"},
	{"defer_in_range_copy", `func() { for i := range 3 { v := i; defer func() { fmt.Print(v, " ") }() } }()`, "2 1 0"},
	{"return_two_operators", `f := func() (a, b int) { a, b = 5, 2; return a / b, a % b }; q, r := f(); fmt.Println(q, r)`, "2 1"},
	{"return_plain_before_operator", `f := func() (a, b int) { a, b = 5, 2; return b, a + 1 }; q, r := f(); fmt.Println(q, r)`, "2 6"},
	{"return_literal_and_part", `f := func() (p P, n int) { p.A = 7; return P{A: 4}, p.A }; p, n := f(); fmt.Println(p.A, n)`, "4 7"},
	{"defer_literal_argument", `func() { for i := range 3 { r := []int{i}; defer func(v []int) { fmt.Print(v) }(r) } }()`, "[2][1][0]"},
	{"assign_moves_field_key", `m := make(map[int]int); p := P{A: 5}; p.A, m[p.A] = 1, 2; fmt.Println(m)`, "map[5:2]"},
	{"assign_moves_element_key", `m := make(map[int]int); s := []int{5}; s[0], m[s[0]] = 1, 2; fmt.Println(m)`, "map[5:2]"},
	{"loop_slice_in_kept_helper", `var fs []func() int; for i := range 2 { r := []int{i}; get := func() int { return r[0] }; fs = append(fs, get) }; fmt.Println(fs[0](), fs[1]())`, "0 1"},
	{"loop_slice_in_helper_of_kept", `var fs []func() int; for i := range 2 { r := []int{i}; get := func() int { return r[0] }; fs = append(fs, func() int { return get() }) }; fmt.Println(fs[0](), fs[1]())`, "0 1"},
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
	{"receive_to_local", `n := 0; n = <-give(4); fmt.Println(n)`, "4"},
	{"receive_to_global", `gn = <-give(4); func() { gn = <-give(5) }(); fmt.Println(gn)`, "5"},
	{"receive_to_map", `m := map[string]int{}; m["a"] = <-give(4); fmt.Println(m)`, "map[a:4]"},
	{"receive_and_ok", `s, ok := []int{0}, false; s[0], ok = <-give(4); fmt.Println(s, ok)`, "[4] true"},
	{"receive_in_new_variable", `s := []int{0}; v := <-give(4); s[0] = v; fmt.Println(s)`, "[4]"},
	{"literal_to_captured_list", `s, m := []int{}, map[string]int{}; func() { s = []int{3}; m = map[string]int{"a": 1} }(); fmt.Println(s, m)`, "[3] map[a:1]"},
	{"struct_in_new_variable", `y := P{}; f := func() { t := P{A: 3}; y = t }; f(); fmt.Println(y.A)`, "3"},
	{"struct_to_local", `y, l := P{}, []P{}; for i := range 2 { y = P{A: i}; l = append(l, y) }; l[0] = P{A: 9}; fmt.Println(l[0].A, l[1].A)`, "9 1"},
	{"struct_reset_after_decoding", `y := P{}; for i := range 2 { _ = json.Unmarshal([]byte(fmt.Sprintf("{\"A\":%d}", i+1)), &y); fmt.Print(y.A, " "); y = P{} }`, "1 2"},
	{"struct_to_global", `func() { gp = P{A: 3} }(); fmt.Println(gp.A)`, "3"},
	{"define_shadows", `a, b := 2, 1; if a > b { a, c := b, a; fmt.Println(a, c) }`, "1 2"},
	{"define_zero_and_literal", `n, seen := 0, map[string]bool{}; s, l, ok, p := "", []int{}, false, 0.0; fmt.Println(n, seen, s, l, ok, p)`, "0 map[]  [] false 0"},
	{"assign_map_key_first", `m := map[int]int{}; n := 0; m[n], n = 5, n+1; fmt.Println(m, n)`, "map[0:5] 1"},
	{"assign_reverses_list", `type N struct { v int; next *N }; var prev *N; cur := &N{1, &N{2, nil}}; for cur != nil { cur.next, prev, cur = prev, cur, cur.next }; fmt.Println(prev.v, prev.next.v)`, "2 1"},
	{"minus_constant_to_any", `var y any; y = -3; fmt.Println(y)`, "-3"},
	{"minus_in_literal_and_call", `d := 3; m := map[string]any{"d": -d}; l := []any{-d}; l = append(l, -d); var y any = -d; fmt.Println(m, l, y, -d)`, "map[d:-3] [-3 -3] -3 -3"},
	{"minus_to_number", `d, m := 3, make(map[string]int); d = -d; m["d"] = -d; func() { d = -d }(); fmt.Println(d, m)`, "3 map[d:3]"},
	{"return_result_in_order", `a, b := same(); fmt.Println(a, b)`, "1 3"},
	{"return_result_in_call", `a, s := text(); fmt.Println(a, s)`, "5 1"},
	{"loop_slice_appended", `var l [][]int; for i := range 2 { r := []int{i}; l = append(l, r) }; fmt.Println(l)`, "[[0] [1]]"},
	{"loop_slice_sorted", `for i := range 2 { r := []int{2, 1 - i}; sort.Slice(r, func(a, b int) bool { return r[a] < r[b] }); fmt.Print(r, " ") }`, "[1 2] [0 2]"},
	{"loop_map_decoded", `for i := range 2 { m := map[string]int{}; _ = json.Unmarshal([]byte(fmt.Sprintf("{\"a\":%d}", i)), &m); fmt.Print(m, " ") }`, "map[a:0] map[a:1]"},
	{"for_length_captured", `s := []int{1, 2}; for i, n := 0, len(s); i < n; i++ { f := func() int { return s[i] + n }; fmt.Print(f(), " ") }`, "3 4"},
	{"for_two_counters", `r := 0; for i, j := 0, 9; i < j; i, j = i+1, j-1 { r += j }; fmt.Println(r)`, "35"},
	{"range_empty_channel", `c := give(1, 2); close(c); for range c {}; fmt.Println("after")`, "after"},
	{"for_empty_without_init", `n := 0; for ; n < 3; n++ {}; fmt.Println(n)`, "3"},
	{"defer_argument", `func() { for i := range 3 { defer func(v int) { fmt.Print(v, " ") }(i); defer fmt.Print(i, " ") } }()`, "2 2 1 1 0 0"},
	{"defer_outside_loop", `n := 0; func() { defer func() { fmt.Println(n) }(); for range 2 { n++ } }()`, "2"},
	{"assign_swaps_unknown", `s := strings.Split("a,b", ","); s[0], s[1] = s[1], s[0]; fmt.Println(s)`, "[b a]"},
	{"assign_swaps_map_elements", `m := map[string]int{"a": 1, "b": 2}; m["a"], m["b"] = m["b"], m["a"]; m["c"], m["d"] = 3, 4; fmt.Println(m)`, "map[a:2 b:1 c:3 d:4]"},
	{"assign_swaps_field_map", `p := P{M: map[string]int{"a": 1, "b": 2}}; p.M["a"], p.M["b"] = p.M["b"], p.M["a"]; fmt.Println(p.M)`, "map[a:2 b:1]"},
	{"assign_reverses_unknown", `s := strings.Fields("a b c"); for i, j := 0, len(s)-1; i < j; i, j = i+1, j-1 { s[i], s[j] = s[j], s[i] }; fmt.Println(s)`, "[c b a]"},
	{"assign_copied_key", `m, k := make(map[string]int), "a"; old := k; k, m[old] = "b", 1; fmt.Println(k, m)`, "b map[a:1]"},
	{"define_splits", `line := "abcd"; line, key := line[2:], line[:1]; line, n := line[1:], len(line); fmt.Println(line, key, n)`, "d a 2"},
	{"define_computes_from_redeclared", `a, b := 1, 5; a, c := b, a+1; a, d := c, float64(a); a, e := b, id(a); fmt.Println(a, c, d, e)`, "5 2 5 2"},
	{"loop_helper_closure", `for _, w := range []string{"a", "b"} { out := []string{}; add := func(s string) { out = append(out, s) }; add(w); fmt.Print(out, " ") }`, "[a] [b]"},
	{"loop_recursive_helper", `for i := range 2 { seen := map[int]bool{}; var walk func(int); walk = func(n int) { seen[n] = true; if n > 0 { walk(n - 1) } }; walk(i); fmt.Print(len(seen), " ") }`, "1 2"},
	{"loop_less_helper", `for i := range 2 { r := []int{2, 1 - i}; less := func(a, b int) bool { return r[a] < r[b] }; sort.Slice(r, less); fmt.Print(r, " ") }`, "[1 2] [0 2]"},
	{"for_swap_helper", `s := []int{1, 2, 3}; for i, j := 0, 2; i < j; i, j = i+1, j-1 { swap := func() { s[i], s[j] = s[j], s[i] }; swap() }; fmt.Println(s)`, "[3 2 1]"},
	{"select_and_ok", `n, ok, c := 0, false, give(4); select { case n, ok = <-c: _ = n }; fmt.Println(n, ok)`, "4 true"},
	{"return_new_variables", `f := func() (a, b int) { a, b = 5, 2; x, y := a/b, a%b; return x, y }; q, r := f(); fmt.Println(q, r)`, "2 1"},
	{"defer_copied_literal", `func() { for i := range 3 { r := append([]int(nil), i); defer func(v []int) { fmt.Print(v) }(r) } }()`, "[2][1][0]"},
	{"loop_array_declared", `var fs []func() int; for i := range 2 { var r [2]int; r[0] = i; fs = append(fs, func() int { return r[0] }) }; fmt.Println(fs[0](), fs[1]())`, "0 1"},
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

// Some of the same bugs end in a panic; kx says how to write it instead.
func TestPanicsAreRefused(t *testing.T) {
	for _, code := range []string{
		`n := 0; select { case n = <-give(4): }; fmt.Println(n)`,
		`d := true; var y any; y = !d; fmt.Println(y)`,
		`f := func(b bool) any { return !b }; fmt.Println(f(true))`,
	} {
		if probe(decls+code+"\n}\n") == nil {
			t.Errorf("not refused: %s", code)
		}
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
