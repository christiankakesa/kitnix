// SPDX-License-Identifier: Apache-2.0

package script_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/christiankakesa/kitnix/internal/app"
	"github.com/christiankakesa/kitnix/internal/testutil"
)

// kx.Data gives a script all the data of a command, not the first 200 items
// that an agent would read: a sum over a part is wrong without a sign of it.
func TestDataIsWhole(t *testing.T) {
	dir := t.TempDir()
	write := func(name, text string) {
		t.Helper()
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	const n = 500
	var lines, list, code strings.Builder
	code.WriteString("package p\n")
	for i := range n {
		fmt.Fprintf(&lines, "%d\n", i)
		fmt.Fprintf(&list, "- %d\n", i)
		fmt.Fprintf(&code, "func f%d() {}\n", i)
		write(fmt.Sprintf("many/f%d.txt", i), "word\n")
	}
	write("a.txt", lines.String())
	write("b.txt", lines.String())
	write("n.csv", "n\n"+lines.String())
	write("n.yaml", list.String())
	write("n.json", "["+strings.TrimSuffix(strings.ReplaceAll(lines.String(), "\n", ","), ",")+"]")
	write("p.go", code.String())
	write("long.txt", strings.Repeat("x\n", 10_500)) // more than search keeps for an agent
	write("wide.txt", strings.Repeat("x", 3<<20))    // a longer line than read keeps for an agent
	write("bad.csv", "v\n1\n2\nx\n4\n")

	for _, c := range []struct {
		name, args, path string
		want             int
	}{
		{"read", `"read", "a.txt"`, `"lines"`, n},
		{"read last lines", `"read", "a.txt", "--lines", "-300:"`, `"lines"`, 300},
		{"read several files", `"read", "a.txt", "b.txt"`, `"files", 1, "lines"`, n},
		{"search", `"search", "[0-9]", "a.txt"`, `"matches"`, n},
		{"search several files", `"search", "[0-9]", "a.txt", "b.txt"`, `"matches"`, 2 * n},
		{"search a long file", `"search", "x", "long.txt"`, `"matches"`, 10_500},
		{"search -l", `"search", "word", "many", "-l"`, `"files"`, n},
		{"search -c", `"search", "word", "many", "-c"`, `"files"`, n},
		{"tree --glob", `"tree", "many", "--glob", "*.txt"`, `"entries"`, n},
		{"json", `"json", "n.json", ".[]"`, `"results"`, n},
		{"yaml", `"yaml", "n.yaml", ".[]"`, `"results"`, n},
		{"csv", `"csv", "n.csv", ".[]"`, `"results"`, n},
		{"symbols", `"symbols", "p.go"`, `"files", 0, "symbols"`, n},
		{"diff", `"diff", "a.txt", "` + os.DevNull + `"`, `"lines"`, n + 1},
		{"more results than a query gives an agent", `"json", "n.json", "range(100001)"`, `"results"`, 100_001},
		// A page that is asked for stays a page.
		{"--limit", `"json", "n.json", ".[]", "--limit", "7"`, `"results"`, 7},
		{"--offset", `"json", "n.json", ".[]", "--offset", "10"`, `"results"`, 200},
		{"read --limit", `"read", "a.txt", "--limit", "7"`, `"lines"`, 7},
		{"--max-per-file", `"search", "[0-9]", "a.txt", "--max-per-file", "7"`, `"matches"`, 7},
	} {
		t.Run(c.name, func(t *testing.T) {
			o := testutil.Exec(t, app.Registry(), dir, "eval",
				fmt.Sprintf(`d, err := kx.Data(%s); fmt.Println(len(kx.List(d, %s)), err)`, c.args, c.path))
			if want := fmt.Sprintf("%d <nil>\n", c.want); o.Stdout != want {
				t.Errorf("got %q, want %q\n%s", o.Stdout, want, o.Stderr)
			}
		})
	}

	// What is missing all the same is an error, with the data there is.
	for _, c := range []struct{ name, code, want string }{
		{"query error", `d, err := kx.Data("csv", "bad.csv", ".[] | .v | tonumber"); fmt.Println(len(kx.List(d, "results")), err)`,
			"2 kx csv: the data is not complete: query error after 2 results: "},
		{"output of a nested script", `d, err := kx.Data("eval", "for i := 0; i < 100000; i++ { fmt.Println(strings.Repeat(\"x\", 99)) }"); fmt.Println(len(kx.List(d, "output")) > 1000, err)`,
			"true kx eval: the data is not complete: the output of the script was cut at 8 MiB"},
		{"nested script that panics", `d, err := kx.Data("eval", "fmt.Println(1); fmt.Println(2); panic(\"no\")"); fmt.Println(len(kx.List(d, "output")), err)`,
			"2 kx eval: the data is not complete: the script did not end well: script panicked: no"},
		{"nested script without enough time", `d, err := kx.Data("eval", "fmt.Println(1); time.Sleep(time.Minute)", "-t", "300ms"); fmt.Println(len(kx.List(d, "output")), err)`,
			"1 kx eval: the data is not complete: the script did not end well: script timed out"},
		{"nested script that ends well", `d, err := kx.Data("eval", "fmt.Println(1); os.Exit(0)"); fmt.Println(len(kx.List(d, "output")), err)`, "1 <nil>"},
		{"long line", `d, err := kx.Data("read", "wide.txt"); fmt.Println(len(kx.Str(d, "lines", 0)), err)`, "3145728 <nil>"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if o := testutil.Exec(t, app.Registry(), dir, "eval", c.code); !strings.HasPrefix(o.Stdout, c.want) {
				t.Errorf("got %.200q, want %q\n%s", o.Stdout, c.want, o.Stderr)
			}
		})
	}

	// kx.Do keeps its limit with --json too.
	for _, args := range []string{`"read", "a.txt"`, `"read", "a.txt", "b.txt"`, `"search", "[0-9]", "a.txt"`, `"json", "n.json", ".[]"`, `"tree", "many", "--glob", "*.txt"`} {
		o := testutil.Exec(t, app.Registry(), dir, "eval", fmt.Sprintf(`s, err := kx.Do(%s, "--json"); fmt.Println(strings.Contains(s, "450"), strings.Contains(s, "partial\":\""), err)`, args))
		if o.Stdout != "false false <nil>\n" {
			t.Errorf("kx.Do(%s, --json): %q %s", args, o.Stdout, o.Stderr)
		}
	}

	// What an agent reads keeps its limit, in text and in JSON.
	for _, args := range [][]string{{"read", "a.txt"}, {"json", "n.json", ".[]", "--json"}} {
		if o := testutil.Exec(t, app.Registry(), dir, args...); strings.Contains(o.Stdout, "450") {
			t.Errorf("kx %s is not limited", strings.Join(args, " "))
		}
	}
	if o := testutil.Exec(t, app.Registry(), dir, "eval", `s, _ := kx.Do("read", "a.txt"); fmt.Println(strings.Contains(s, "truncated"), strings.Contains(s, "450"))`); o.Stdout != "true false\n" {
		t.Errorf("kx.Do: %q %s", o.Stdout, o.Stderr)
	}
}
