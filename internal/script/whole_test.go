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
