// SPDX-License-Identifier: Apache-2.0

package script_test

import (
	"testing"

	"github.com/christiankakesa/kx/internal/app"
	"github.com/christiankakesa/kx/internal/testutil"
)

func TestGolden(t *testing.T) {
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
		{Name: "probe_allows_checked_ok", Args: []string{"eval", "vs := []interface{}{\"x\", nil}\nn := 0\nfor _, v := range vs {\n\te, ok := v.(string)\n\tif ok && (e == \"x\" || e == \"y\") {\n\t\tn++\n\t}\n}\nfmt.Println(n)"}},
		{Name: "void_call_last", Args: []string{"eval", "f := func() { fmt.Println(\"called\") }\nf()"}},
		{Name: "top_level_return", Args: []string{"eval", "if true {\n\tfmt.Println(\"early\")\n\treturn\n}\nfmt.Println(\"late\")"}},
		{Name: "no_start_process", Args: []string{"eval", `os.StartProcess("/bin/true", nil, nil)`}},
	}, nil)
}
