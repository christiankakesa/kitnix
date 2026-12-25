// SPDX-License-Identifier: Apache-2.0

package script_test

import (
	"os"
	"strings"
	"testing"

	"github.com/christiankakesa/kitnix/internal/app"
	"github.com/christiankakesa/kitnix/internal/script"
	"github.com/christiankakesa/kitnix/internal/testutil"
)

// bothWays runs a test with scripts in this process and in a child.
func bothWays(t *testing.T, test func(*testing.T)) {
	t.Helper()
	t.Run("in process", test)
	script.SetIsolated(true)
	defer script.SetIsolated(false)
	t.Run("child", test)
}

func TestGolden(t *testing.T) { bothWays(t, testGolden) }

func testGolden(t *testing.T) {
	t.Helper()
	dir := testutil.Sample(t)
	t.Chdir(dir) // scripts resolve relative paths against the process cwd
	testutil.RunGolden(t, app.Registry(), dir, []testutil.Case{
		{Name: "expression", Args: []string{"eval", "x := 0; for i := 1; i <= 10; i++ { x += i }; x"}},
		{Name: "print", Args: []string{"eval", `for _, w := range strings.Fields("b a c") { fmt.Println(strings.ToUpper(w)) }`}},
		{Name: "declarations", Args: []string{"eval", "var total int\nfor _, n := range []int{1, 2, 3} { total += n }\nfmt.Println(total)"}},
		{Name: "package_main", Args: []string{"eval", "package main\n\nimport \"fmt\"\n\nfunc main() { fmt.Println(\"from main\") }\n"}},
		{Name: "kx_do", Args: []string{"eval", `out, err := kx.Do("search", "Reverse", "-g", "*.go"); fmt.Print(out, err)`}},
		{Name: "kx_data", Args: []string{"eval", `d, _ := kx.Data("tree", "util", "-d", "1"); fmt.Println(d.(map[string]interface{})["files"])`}},
		{Name: "kx_data_unbounded", Args: []string{"eval", `_ = os.WriteFile("huge.txt", []byte(strings.Repeat("0123456789012345678901234567890123456789\n", 4000)), 0o644)
d, err := kx.Data("search", "0123", "huge.txt", "--limit", "5000", "--max-per-file", "5000")
fmt.Println(len(d.(map[string]interface{})["matches"].([]interface{})), err)`}},
		{Name: "kx_data_json_given", Args: []string{"eval", `d, err := kx.Data("tree", "util", "-d", "1", "--json"); fmt.Println(d.(map[string]interface{})["files"], err)`}},
		{Name: "kx_do_repeated_flag", Args: []string{"eval", `_, err := kx.Do("read", "README.md", "--lines", "1:1", "--lines", "2:2"); fmt.Println(err)`}},
		{Name: "kx_do_error", Args: []string{"eval", `_, err := kx.Do("read", "nope.txt"); fmt.Println(err)`}},
		{Name: "read_file", Args: []string{"eval", `b, _ := os.ReadFile("README.md"); fmt.Println(len(strings.Split(string(b), "\n")))`}},
		{Name: "json", Args: []string{"eval", `b, _ := json.Marshal(map[string]int{"a": 1}); fmt.Println(string(b))`}},
		{Name: "exit_zero", Args: []string{"eval", `fmt.Println("x"); os.Exit(0)`}},
		{Name: "exit_nonzero", Args: []string{"eval", `fmt.Println("x"); os.Exit(3)`}},
		{Name: "panic", Args: []string{"eval", `fmt.Println("before"); var m map[string]int; m["a"] = 1`}},
		{Name: "compile_error", Args: []string{"eval", "undefinedThing()"}},
		{Name: "no_exec", Args: []string{"eval", `import "os/exec"`}},
		{Name: "timeout", Args: []string{"eval", "--timeout", "200ms", "for {}"}},
		{Name: "paged", Args: []string{"eval", "--limit", "2", `for i := 0; i < 5; i++ { fmt.Println(i) }`}},
		{Name: "no_code", Args: []string{"eval"}},
		{Name: "os_stdio", Args: []string{"eval", `fmt.Fprintln(os.Stdout, "direct"); fmt.Println("captured"); fmt.Fprintln(os.Stderr, "to stderr"); b := make([]byte, 4); n, err := os.Stdin.Read(b); fmt.Println(n, err)`}},
		{Name: "accessors", Args: []string{"eval", `_ = os.WriteFile("data.json", []byte(` + "`" + `[{"results":[{"name":"a","n":2}]}]` + "`" + `), 0o644); d, _ := kx.Data("json", "data.json", ".[0].results[0]"); fmt.Println(kx.Str(d, "results", 0, "name"), kx.Num(d, "results", 0, "n"), len(kx.List(d, "results")), kx.Get(d, "results", 5, "x") == nil, kx.Str(d, "results", 0, "n"))`}},
		{Name: "probe_refuses", Args: []string{"eval", "vs := []interface{}{\"x\", nil}\nn := 0\nfor _, v := range vs {\n\te, _ := v.(string)\n\tswitch {\n\tcase e == \"x\", e == \"y\":\n\t\tn++\n\t}\n}\nfmt.Println(n)"}},
		{Name: "probe_refuses_map_loop", Args: []string{"eval", "m := map[string]string{\"a\": \"A\"}\nfor _, k := range []string{\"a\", \"b\"} {\n\ts, _ := m[k]\n\tfmt.Println(s)\n}"}},
		{Name: "probe_refuses_assign", Args: []string{"eval", "var w interface{} = 4\nt := \"old\"\nt, _ = w.(string)\nfmt.Printf(\"%q\\n\", t)"}},
		{Name: "probe_refuses_var_loop", Args: []string{"eval", "m := map[string]string{\"a\": \"A\"}\nfor _, k := range []string{\"a\", \"b\"} {\n\tvar s, _ = m[k]\n\tfmt.Println(s)\n}"}},
		{Name: "probe_refuses_goto", Args: []string{"eval", "m := map[string]string{\"a\": \"A\"}\nkeys := []string{\"a\", \"b\"}\ni := 0\nagain:\ns, _ := m[keys[i]]\nfmt.Println(s)\ni++\nif i < len(keys) {\n\tgoto again\n}"}},
		{Name: "probe_refuses_lost_values", Args: []string{"eval", "n, s := 5, []int{4}\nn, s = 6, append(s, 1)\nm := map[string]int{}\nvar err error\nm[\"a\"], err = strconv.Atoi(\"7\")\nfor n = range s {}\nfmt.Println(n, s, m, err)"}},
		{Name: "probe_allows_new_var", Args: []string{"eval", "var w interface{} = 4\nt, _ := w.(string)\nfmt.Printf(\"%q\\n\", t)"}},
		{Name: "probe_allows_one_value_lookup", Args: []string{"eval", "m := map[string]string{\"a\": \"A\"}\nfor _, k := range []string{\"a\", \"b\"} {\n\ts := m[k]\n\tfmt.Printf(\"%q\\n\", s)\n}"}},
		{Name: "probe_allows_checked_ok", Args: []string{"eval", "vs := []interface{}{\"x\", nil}\nn := 0\nfor _, v := range vs {\n\te, ok := v.(string)\n\tif ok && (e == \"x\" || e == \"y\") {\n\t\tn++\n\t}\n}\nfmt.Println(n)"}},
		{Name: "void_call_last", Args: []string{"eval", "f := func() { fmt.Println(\"called\") }\nf()"}},
		{Name: "top_level_return", Args: []string{"eval", "if true {\n\tfmt.Println(\"early\")\n\treturn\n}\nfmt.Println(\"late\")"}},
		{Name: "any_index", Args: []string{"eval", "var m any\n_ = json.Unmarshal([]byte(`{\"l\":[{\"a\":1}]}`), &m)\nfor _, c := range kx.List(m, \"l\") {\n\tfmt.Println(c[\"a\"])\n}"}},
		{Name: "any_range_main", Args: []string{"eval", "package main\n\nimport \"fmt\"\n\nfunc main() {\n\td, _ := kx.Data(\"tree\")\n\tfor _, f := range d {\n\t\tfmt.Println(f)\n\t}\n}\n"}},
		{Name: "any_func_main", Args: []string{"eval", "func main() {\n\tm := map[string]any{}\n\tfmt.Println(m[\"a\"][\"b\"])\n}"}},
		{Name: "any_field", Args: []string{"eval", `d, _ := kx.Data("tree"); fmt.Println(d.files)`}},
		{Name: "any_argument", Args: []string{"eval", "fmt.Println(\"before\")\nl := []any{\"x\"}\nfmt.Println(strings.ToUpper(l[0]))"}},
		{Name: "index_out_of_range", Args: []string{"eval", "var a []int\nfmt.Println(a[3])"}},
		{Name: "no_min", Args: []string{"eval", "fmt.Println(min(1, 2))"}},
		{Name: "no_exec_name", Args: []string{"eval", `exec.Command("ls")`}},
		{Name: "dotted_keys", Args: []string{"eval", "var m any\n_ = json.Unmarshal([]byte(`{\"a\":{\"l\":[{\"p\":\"x\"}]},\"a.l\":\"exact\"}`), &m)\nfmt.Println(kx.Str(m, \"a.l.0.p\"), kx.Str(m, \"a.l\"), len(kx.List(kx.Get(m, \"a\"), \"l\")), kx.Get(m, \"a.x\") == nil, kx.Get(m, \"a.l.9.p\") == nil, kx.Str(m, \"a\", \"l.0\", \"p\"))"}},
		{Name: "long_small", Args: []string{"eval", `fmt.Println(strings.Repeat("x", 400) + "END")`}},
		{Name: "long_clipped", Args: []string{"eval", `fmt.Println(strings.Repeat("x", 5000) + "END")`}},
		{Name: "long_huge", Args: []string{"eval", `fmt.Println(strings.Repeat("x", 20000) + "END")`}},
		{Name: "long_width", Args: []string{"eval", "--width", "40", `fmt.Println(strings.Repeat("x", 60) + "END")`}},
		{Name: "bad_width", Args: []string{"eval", "--width", "0", "1"}},
		{Name: "no_start_process", Args: []string{"eval", `os.StartProcess("/bin/true", nil, nil)`}},
	}, nil)
}

// An error says "does not compile" (exit 2) only if nothing ran: an agent
// runs such a script again after a fix, and must not repeat its effects.
func TestNotCompiledMeansNotRun(t *testing.T) { bothWays(t, testNotCompiledMeansNotRun) }

func testNotCompiledMeansNotRun(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	t.Chdir(dir)
	for _, c := range []struct {
		code string
		exit int
		want string
	}{
		{`var m any; _ = m["a"]`, 2, "cannot index m"},
		{`f := func() { var m any = 1; _ = m["a"] }; f()`, 2, "cannot index m"},
		{`var m any; for _, f := range m { _ = f }`, 2, "cannot range over m"},
		{`x := nil; _ = x`, 2, "use of untyped nil"},
		// The interpreter crashes on a type from a package that is not there.
		{`f := func() image.Image { return nil }; _ = f`, 2, "1:50: undefined: image\nnext: no image packages: use kx.Do(\"img\""},
		{`var m image.Image; _ = m`, 2, "undefined: image\nnext: no image packages"},
		{`f := func(wg *sync.WaitGroup) {}; _ = f`, 2, "undefined: sync\nnext: sync is not available"},
		{`f := func() nosuch.Thing { return nil }; _ = f`, 2, "undefined: nosuch\nnext: fix the code; scripts may use: bufio"},
		{`f := func(b *strings.Builder) image.Image { return nil }; _ = f`, 2, "undefined: image"},
		{`l := []any{"x"}; _ = strings.ToUpper(l[0])`, 7, "value of type any used as string"},
		{`var a any = "tree"; _, _ = kx.Do(a)`, 7, "need type assertion"},
		{`var s string; var a any = 1; s = a; _ = s`, 7, "need type assertion"},
		{`var a []int; _ = a[3]`, 7, "out of range"},
		{`panic("nil type")`, 7, "script panicked: nil type\nnext: fix the script"},
		{`panic("12:5: bad token")`, 7, "script panicked: 12:5: bad token"},
	} {
		_ = os.Remove("ran")
		out := testutil.Exec(t, app.Registry(), dir, "eval", `_ = os.WriteFile("ran", nil, 0o644); `+c.code)
		_, err := os.Stat("ran")
		if text := out.Stdout + out.Stderr; out.Code != c.exit || !strings.Contains(text, c.want) || (err == nil) != (c.exit == 7) {
			t.Errorf("%s: exit %d, ran %v; want exit %d with %q:\n%s", c.code, out.Code, err == nil, c.exit, c.want, text)
		}
	}
}

// A name is called undefined only if it is, and the hint fits its use.
func TestUndefinedNames(t *testing.T) { bothWays(t, testUndefinedNames) }

func testUndefinedNames(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	t.Chdir(dir)
	const dot = "package main\nimport . \"strings\"\n"
	for _, c := range []struct {
		code string
		exit int
		want string
	}{
		{dot + `func main() { l := []any{"x"}; _ = ToUpper(l[0]) }`, 7, "type string is needed there"},
		{dot + `func main() { _ = ToUpper("a"); x := nil; _ = x }`, 2, "use of untyped nil"},
		{dot + `func main() { _ = ToUpper("a"); m := map[string]any{}; _ = m["a"]["b"] }`, 2, "next: a value of type any"},
		{dot + `func main() { _ = ToUpper("a"); f := func() image.Image { return nil }; _ = f }`, 2, "undefined: image\nnext: no image packages"},
		{`fmt.Println(color)`, 2, "undefined: color\nnext: fix the code; scripts may use: bufio"},
		{`fmt.Println(color.White)`, 2, "undefined: color\nnext: no image packages"},
		{`fmt.Println(url)`, 2, "undefined: url\nnext: fix the code; scripts may use: bufio"},
		{`fmt.Println(url.Parse("a"))`, 2, "undefined: url\nnext: no network packages"},
		{`f := func(c strings) {}; _ = f`, 2, "does not say where"},
	} {
		out := testutil.Exec(t, app.Registry(), dir, "eval", c.code)
		if text := out.Stdout + out.Stderr; out.Code != c.exit || !strings.Contains(text, c.want) {
			t.Errorf("%s: exit %d; want exit %d with %q:\n%s", c.code, out.Code, c.exit, c.want, text)
		}
	}
}

// What the help says is missing must be missing, and what it lists must work.
func TestHelpIsTrue(t *testing.T) { bothWays(t, testHelpIsTrue) }

func testHelpIsTrue(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	var uses []string
	for _, p := range script.Packages() {
		uses = append(uses, "_ \""+p+"\"")
	}
	if out := testutil.Exec(t, app.Registry(), dir, "eval", "package main\nimport (\n"+strings.Join(uses, "\n")+"\n)\nfunc main() {}"); out.Code != 0 {
		t.Errorf("a listed package does not import:\n%s%s", out.Stdout, out.Stderr)
	}
	for _, p := range []string{"os/exec", "net/http", "reflect", "sync", "context"} {
		if out := testutil.Exec(t, app.Registry(), dir, "eval", "package main\nimport _ \""+p+"\"\nfunc main() {}"); out.Code != 2 {
			t.Errorf("%s: exit %d, want 2: the help says it is not there", p, out.Code)
		}
	}
	for _, code := range []string{"fmt.Println(min(1, 2))", "fmt.Println(max(1, 2))", "clear(map[int]int{})"} {
		if out := testutil.Exec(t, app.Registry(), dir, "eval", code); out.Code != 2 {
			t.Errorf("%s: exit %d, want 2: the help says it is not there", code, out.Code)
		}
	}
}
