// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"golang.org/x/net/websocket"

	"github.com/christiankakesa/kitnix/internal/app"
	"github.com/christiankakesa/kitnix/internal/testutil"
)

// With --json, "truncated":true is there if something is missing, and only then.
func TestTruncated(t *testing.T) {
	dir := t.TempDir()
	keys := map[string]int{}
	for i := range 400 {
		keys[fmt.Sprintf("k%03d", i)] = i
	}
	object, err := json.Marshal(keys)
	if err != nil {
		t.Fatal(err)
	}
	numbered := func(n int, format string) string {
		var b strings.Builder
		for i := range n {
			fmt.Fprintf(&b, format, i+1)
		}
		return b.String()
	}
	for name, text := range map[string]string{
		"short.txt": numbered(500, "line %d\n"),
		"other.txt": numbered(500, "line %d\n"),
		"long.txt":  numbered(500, "line %d "+strings.Repeat("x", 280)+"\n"),
		"one.json":  "1",
		"big.json":  string(object),
		"wide.csv":  strings.Repeat("c,", 299) + "c\n" + strings.Repeat("1,", 299) + "1\n",
		"a.go":      "package a\n" + numbered(2700, "func F%d() {}\n"),
		"heads.md":  numbered(100, "# Heading %d\n\n"),
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	web := httptest.NewServer(websocket.Server{Handler: func(c *websocket.Conn) {
		for i := range 400 {
			_, _ = fmt.Fprintf(c, "message %d", i+1)
		}
		_, _ = io.Copy(io.Discard, c)
	}})
	t.Cleanup(web.Close) // the subtests run after this function
	socket := "ws" + strings.TrimPrefix(web.URL, "http")
	const yes, no = `{"ok":true,"truncated":true,`, `{"ok":true,`
	tests := []struct {
		name  string
		args  []string
		start string
		want  []string // in the output
	}{
		{"read_end_over_size_keeps_the_end", []string{"read", "long.txt", "--lines", "-300:", "--limit", "300"}, yes, []string{`"end":500`, `"line 500 `}},
		{"read_end_that_fits_is_whole", []string{"read", "short.txt", "--lines", "-100:"}, no, []string{`"start":401`, `"end":500`}},
		{"read_ends_of_files_over_limit", []string{"read", "short.txt", "other.txt", "--lines", "-300:"}, yes, []string{`"start":401`, `"end":500`}},
		{"read_ends_of_files_that_fit", []string{"read", "short.txt", "other.txt", "--lines", "-3:"}, no, []string{`"start":498`}},
		{"read_headings_left_out", []string{"read", "heads.md", "--section", "zzz"}, yes, []string{"40 of 100 headings left out. next: kx search"}},
		{"query_stopped_last_page", []string{"json", "one.json", "range(150000)", "--offset", "99990"}, yes, []string{`"end":100000`, "stopped after 100000 results"}},
		{"query_with_just_as_many_as_fit_is_whole", []string{"json", "one.json", "range(100000)", "--offset", "99990"}, no, []string{`"end":100000`}},
		{"query_last_page_is_whole", []string{"json", "one.json", "range(20)", "--offset", "10"}, no, []string{`"end":20`}},
		{"csv_columns_are_all_there", []string{"csv", "wide.csv"}, no, []string{`"end":304,"total":304`}},
		{"outline_over_limit", []string{"json", "big.json"}, yes, []string{`"next":`}},
		{"query_error_after_a_result", []string{"json", "one.json", `1, error("no")`}, yes, []string{"query error after 1 result"}},
		{"search_over_max_per_file", []string{"search", "line", "short.txt", "--max-per-file", "3"}, yes, []string{"497"}},
		{"search_under_max_per_file", []string{"search", "line 49", "short.txt", "--max-per-file", "30"}, no, []string{`"total":11`}},
		{"tree_over_max_entries", []string{"tree", "--max-entries", "2"}, yes, []string{`"more":`}},
		{"tree_that_fits_is_whole", []string{"tree"}, no, []string{"wide.csv"}},
		{"run_with_a_middle_left_out", []string{"run", "--head", "1", "--tail", "1", "--", "go", "help"}, yes, []string{`"omitted":`}},
		{"run_that_fits_is_whole", []string{"run", "go", "version"}, no, []string{"go version"}},
		{"ws_with_messages_left_out", []string{"ws", socket, "--count", "400"}, yes, []string{"message 400"}},
		{"ws_that_fits_is_whole", []string{"ws", socket, "--count", "5"}, no, []string{"message 5"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			o := testutil.Exec(t, app.Registry(), dir, slices.Insert(slices.Clone(tt.args), 1, "--json")...)
			if strings.HasPrefix(o.Stdout, yes) != (tt.start == yes) || !strings.HasPrefix(o.Stdout, tt.start) {
				t.Errorf("starts with %.60s", o.Stdout)
			}
			// The program that called it learns the same, also of the text.
			if o.Cut != (tt.start == yes) {
				t.Errorf("cut is %t", o.Cut)
			}
			text := testutil.Exec(t, app.Registry(), dir, tt.args...)
			if text.Cut != (tt.start == yes || strings.Contains(text.Stdout, "… truncated: ")) { // it has fewer columns of a table
				t.Errorf("cut is %t for the text, which ends with %s", text.Cut, text.Stdout[max(0, len(text.Stdout)-200):])
			}
			for _, w := range tt.want {
				if !strings.Contains(o.Stdout, w) {
					t.Errorf("no %s; end: %s", w, o.Stdout[max(0, len(o.Stdout)-300):])
				}
			}
		})
	}
	if runtime.GOOS != "windows" {
		o := testutil.Exec(t, app.Registry(), dir, "run", "--json", "--timeout", "300ms", "--shell", "echo a; sleep 20")
		if !strings.HasPrefix(o.Stdout, yes) || !strings.Contains(o.Stdout, `"timed_out":true`) {
			t.Errorf("a run that timed out: %s%s", o.Stdout, o.Stderr)
		}
	}

	// Text says it, too.
	o := testutil.Exec(t, app.Registry(), dir, "read", "long.txt", "--lines", "-300:", "--limit", "300")
	if !strings.Contains(o.Stdout, "\n500\tline 500 ") || !strings.Contains(o.Stdout, "… lines 201-") || strings.Contains(o.Stdout, "--limit") {
		t.Errorf("text: %.100s … %s", o.Stdout, o.Stdout[max(0, len(o.Stdout)-200):])
	}
	o = testutil.Exec(t, app.Registry(), dir, "read", "short.txt", "other.txt", "--lines", "-300:")
	if want := "… 200 lines before these. next: kx read other.txt --lines 201:400\n"; !strings.Contains(o.Stdout, want) {
		t.Errorf("no %q in %s", want, o.Stdout[max(0, len(o.Stdout)-200):])
	}
}

// A script gets lists inside of lists whole, and no sign that they are not.
func TestTruncatedInScript(t *testing.T) {
	dir := t.TempDir()
	src := "package a\n" + strings.Repeat("func F() {}\n", 2700)
	if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct{ script, want string }{
		{`s, err := kx.Do("symbols", "a.go", "--json"); fmt.Println(strings.Count(s, "\"kind\""), strings.Contains(s, "truncated"), strings.Contains(s, "\"next\""), err)`, "2700 false false <nil>"},
		{`d, err := kx.Data("symbols", "a.go"); fmt.Println(len(kx.List(d, "files.0.symbols")), err)`, "2700 <nil>"},
		{`d, err := kx.Data("symbols", "a.go", "--limit", "100000"); fmt.Println(len(kx.List(d, "files.0.symbols")), err)`, "2700 <nil>"},
		{`s, err := kx.Do("symbols", "a.go", "--json", "--limit", "5"); fmt.Println(strings.Count(s, "\"kind\""), strings.Contains(s, "\"truncated\":true"), err)`, "4 true <nil>"},
	} {
		if o := testutil.Exec(t, app.Registry(), dir, "eval", tt.script); strings.TrimSpace(o.Stdout) != tt.want {
			t.Errorf("%s\ngives %s%s\nwant %s", tt.script, o.Stdout, o.Stderr, tt.want)
		}
	}
	o := testutil.Exec(t, app.Registry(), dir, "eval", `for range 100000 { fmt.Println(strings.Repeat("x", 99)) }`, "--json", "--offset", "83800")
	if !strings.HasPrefix(o.Stdout, `{"ok":true,"truncated":true,`) || !strings.Contains(o.Stdout, "cut at 8 MiB") {
		t.Errorf("a script with too much output: %.80s … %s", o.Stdout, o.Stdout[max(0, len(o.Stdout)-300):])
	}
}
