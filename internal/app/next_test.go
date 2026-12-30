// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/christiankakesa/kitnix/internal/app"
	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/testutil"
	"github.com/christiankakesa/kitnix/internal/tooldesc"
)

// words splits a command line as core.Quote quotes it.
func words(s string) []string {
	var out []string
	for _, m := range regexp.MustCompile(`(?:'[^']*'|\\'|[^\s'\\])+`).FindAllString(s, -1) {
		out = append(out, strings.ReplaceAll(strings.ReplaceAll(m, `'\''`, "\x00"), "'", ""))
		out[len(out)-1] = strings.ReplaceAll(out[len(out)-1], "\x00", "'")
	}
	return out
}

// Following next: to the end shows every item once and in order, however the
// pages are cut: by --limit, by the size of an output, or both.
func TestNextShowsAll(t *testing.T) {
	dir := t.TempDir()
	const n = 700
	var text, code strings.Builder
	var list []string
	keys := map[string]string{}
	code.WriteString("package a\n\n")
	for i := range n {
		fmt.Fprintf(&text, "- item%04d %s\n", i, strings.Repeat("y", i%7*40))
		fmt.Fprintf(&code, "func item%04d(%s int) {}\n", i, strings.Repeat("p", 1+i%7*30))
		list = append(list, fmt.Sprintf("item%04d %s", i, strings.Repeat("z", i%5*60)))
		keys[fmt.Sprintf("item%04d", i)] = strings.Repeat("k", i%50)
	}
	b, err := json.Marshal(list)
	if err != nil {
		t.Fatal(err)
	}
	k, err := json.Marshal(keys)
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string]string{"a b.txt": text.String(), "a.go": code.String(), "list.json": string(b), "keys.json": string(k)} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	item := regexp.MustCompile(`item(\d{4})`)
	for _, args := range [][]string{
		{"read", "a b.txt"}, {"read", "a b.txt", "--limit", "70"}, {"read", "a b.txt", "--limit", "5000"},
		{"read", "a b.txt", "--limit", "5000", "--lines", "101:650"},
		{"search", "item", "a b.txt"}, {"search", "item", "a b.txt", "--limit", "5000"}, {"search", "--limit", "5000", "--", "- item", "a b.txt"},
		{"search", "item0.*", "a b.txt", "a.go", "--limit", "5000", "--max-per-file", "9999", "-C", "0"},
		{"symbols", "a.go"}, {"symbols", "a.go", "--limit", "600"},
		{"diff", os.DevNull, "a b.txt"}, {"diff", "a.go", os.DevNull, "--limit", "5000"},
		{"json", "list.json", ".[]"}, {"json", "list.json", ".[]", "--limit", "5000"}, {"json", "keys.json", "--limit", "300"},
	} {
		for _, asJSON := range []bool{false, true} {
			call := slices.Clone(args)
			if asJSON {
				call = slices.Insert(call, 1, "--json")
			}
			first := strings.Join(call, " ")
			var got []string
			pages := 0
			for ; call != nil && pages < 60; pages++ {
				o := testutil.Exec(t, app.Registry(), dir, call...)
				if o.Code != core.ExitOK && (args[0] != "diff" || o.Code != core.ExitNoMatch) {
					t.Fatalf("%q: exit %d: %s%s", call, o.Code, o.Stdout, o.Stderr)
				}
				body, next := o.Stdout, ""
				if asJSON {
					var r struct {
						Truncated bool
						Data      any
						Page      struct{ Next string }
					}
					if err := json.Unmarshal([]byte(body), &r); err != nil {
						t.Fatal(err)
					}
					data, err := json.Marshal(r.Data)
					if err != nil {
						t.Fatal(err)
					}
					body, next = string(data), r.Page.Next
					if head := `{"ok":true,"truncated":true,`; r.Truncated != (next != "") || r.Truncated != strings.HasPrefix(o.Stdout, head) {
						t.Errorf("%q: truncated %t at %.40s, next: %q", call, r.Truncated, o.Stdout, next)
					}
					if len(o.Stdout) > core.MaxJSONBytes {
						t.Errorf("%q gives %d bytes", call, len(o.Stdout))
					}
				} else if i := strings.LastIndex(body, "… truncated"); i >= 0 {
					_, next, _ = strings.Cut(strings.TrimSpace(body[i:]), "next: ")
					body = body[:i]
				}
				for _, l := range strings.FieldsFunc(body, func(r rune) bool { return r == '\n' || asJSON && r == '{' }) {
					// JSON has items without a line each, and names twice.
					for _, m := range item.FindAllStringSubmatch(l, -1) {
						if len(got) == 0 || got[len(got)-1] != m[1] {
							got = append(got, m[1])
						}
					}
				}
				call = nil
				if next != "" {
					call = words(next)[1:]
				}
			}
			var want []string
			for i := range n {
				want = append(want, fmt.Sprintf("%04d", i))
			}
			if slices.Contains(args, "101:650") {
				want = want[100:650]
			}
			if slices.Contains(args, "a.go") && args[0] == "search" {
				want = append(slices.Clone(want), want...)
			}
			if !slices.Equal(got, want) {
				t.Errorf("%s: %d items in %d pages, want %d; first %.60q", first, len(got), pages, len(want), got)
			}
		}
	}
}

// The call for the next page is there as data, too, and is the one in the text.
// Following it shows every item and ends with the last page. The caps on the size
// of an output cut some pages: read ends its page itself, for search and json the
// renderer does.
func TestNextAsData(t *testing.T) {
	dir := t.TempDir()
	var text strings.Builder
	for i := range 900 {
		fmt.Fprintf(&text, "- item%04d <%s>\n", i, strings.Repeat("y", i%7*40))
	}
	if err := os.WriteFile(filepath.Join(dir, "a b.txt"), []byte(text.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "n.json"), []byte("900"), 0o600); err != nil {
		t.Fatal(err)
	}
	reg := app.Registry()
	item := regexp.MustCompile(`item\d{4}`)
	for _, tt := range []struct {
		name  string
		tool  string
		args  string
		pages int // at least
		items int
	}{
		{"Next_of_lines", "read", `{"path":["a b.txt"]}`, 5, 900},
		{"Next_after_the_size_cap", "read", `{"path":["a b.txt"],"limit":5000}`, 3, 900},
		{"Next_of_matches", "search", `{"pattern":"<y*>","path":["a b.txt"],"glob":["*.txt","!x"],"max_per_file":2000}`, 5, 900},
		{"Next_of_matches_over_the_size_cap", "search", `{"pattern":"item","path":["a b.txt"],"limit":5000,"max_per_file":2000}`, 2, 900},
		{"Next_of_a_query", "json", `{"file":"n.json","query":"range(.) | select(. > 1)"}`, 5, 0},
		{"Next_of_a_query_over_the_size_cap", "json", `{"file":"n.json","query":"range(.) | \"item\\(1000 + .) \" + \"y\" * 150","limit":5000}`, 3, 900},
		{"Next_is_nil_for_one_page", "read", `{"path":["a b.txt"],"lines":"1:9"}`, 1, 9},
	} {
		for _, asJSON := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s_json_%t", tt.name, asJSON), func(t *testing.T) {
				cmd, args, pages := reg.Get(tt.tool), []byte(tt.args), 0
				known, ok := tooldesc.Schema(cmd, core.DefaultLimit)["properties"].(map[string]any)
				if !ok {
					t.Fatal("a schema without properties")
				}
				run := func(mode core.Mode) core.Outcome {
					var params map[string]any
					dec := json.NewDecoder(bytes.NewReader(args))
					dec.UseNumber()
					if err := dec.Decode(&params); err != nil {
						t.Fatal(err)
					}
					if asJSON {
						params["json"] = true
					}
					in, err := core.ParseParams(cmd, params)
					if err != nil {
						t.Fatalf("%s: %v", args, err)
					}
					in.Mode = mode
					o := core.RunInput(t.Context(), in, core.Env{Dir: dir, Mode: mode})
					if o.Code != core.ExitOK {
						t.Fatalf("%s: exit %d: %s", args, o.Code, o.Stderr)
					}
					return o
				}
				seen := map[string]bool{}
				for more := true; more; {
					if pages++; pages > 20 {
						t.Fatal("no end after 20 pages")
					}
					o := run(core.ModeMCP)
					for _, m := range item.FindAllString(o.Stdout, -1) {
						seen[m] = true
					}
					// It is the same whatever the text looks like.
					if cli := run(core.ModeCLI); cli.Cut != o.Cut || (cli.Next == nil) != (o.Next == nil) || cli.Next != nil && cli.Next.String() != o.Next.String() {
						t.Errorf("%s: next is %v on the command line, %v over MCP", args, cli.Next, o.Next)
					}
					more = o.Next != nil
					if o.Cut != more {
						t.Errorf("%s: cut is %t, next is %v", args, o.Cut, o.Next)
					}
					if !more {
						if strings.Contains(o.Stdout, "next: ") || strings.Contains(o.Stdout, `"next":`) {
							t.Errorf("%s: the text has a next call:\n%s", args, o.Stdout[max(0, len(o.Stdout)-200):])
						}
						continue
					}
					said := " next: " + o.Next.String() + "\n"
					if asJSON {
						var r struct{ Page struct{ Next string } }
						if err := json.Unmarshal([]byte(o.Stdout), &r); err != nil {
							t.Fatal(err)
						}
						if r.Page.Next != o.Next.String() {
							t.Errorf("page.next is %s, want %s", r.Page.Next, o.Next)
						}
					} else if !strings.HasSuffix(o.Stdout, said) {
						t.Errorf("%s: the text ends with %s, want %s", args, o.Stdout[max(0, len(o.Stdout)-200):], said)
					}
					if o.Next.Name != tt.tool {
						t.Errorf("next is a call of %s", o.Next.Name)
					}
					args = o.Next.Args
					// Clients check a call against the schema, which kx itself does not.
					var names map[string]any
					if err := json.Unmarshal(args, &names); err != nil {
						t.Fatal(err)
					}
					for name := range names {
						if _, ok := known[name]; !ok {
							t.Errorf("%s: the schema has no %s", args, name)
						}
					}
				}
				if pages < tt.pages {
					t.Errorf("%d pages, want at least %d", pages, tt.pages)
				}
				if len(seen) != tt.items {
					t.Errorf("%d items in all pages, want %d", len(seen), tt.items)
				}
			})
		}
	}
}

// Many files share the lines of one output; the rest is named.
func TestReadManyFiles(t *testing.T) {
	dir := t.TempDir()
	args := []string{"read"}
	for i := range 30 {
		name := fmt.Sprintf("f%02d.txt", i)
		if err := os.WriteFile(filepath.Join(dir, name), []byte(strings.Repeat("x\n", 100)), 0o600); err != nil {
			t.Fatal(err)
		}
		args = append(args, name)
	}
	o := testutil.Exec(t, app.Registry(), dir, args...)
	if n := strings.Count(o.Stdout, "\tx\n"); n != 200 || !strings.Contains(o.Stdout, "20 more files not shown. next: kx read f10.txt f11.txt") {
		t.Errorf("%d lines of text; end: %s", n, o.Stdout[max(0, len(o.Stdout)-300):])
	}
	o = testutil.Exec(t, app.Registry(), dir, append(args, "--json")...)
	if !strings.HasPrefix(o.Stdout, `{"ok":true,"truncated":true,`) || !strings.Contains(o.Stdout, `"not_shown":["f10.txt"`) {
		t.Errorf("--json does not name the rest: %s", o.Stdout[max(0, len(o.Stdout)-300):])
	}
}

// The call for the files left out keeps the flags, and names files that are
// not there.
func TestReadManyFilesFlags(t *testing.T) {
	dir := t.TempDir()
	args := []string{"read", "--lines", "1:90", "--width", "80"}
	for i := range 12 {
		name := fmt.Sprintf("f%02d.txt", i)
		if err := os.WriteFile(filepath.Join(dir, name), []byte(strings.Repeat("x\n", 100)), 0o600); err != nil {
			t.Fatal(err)
		}
		args = append(args, name)
	}
	o := testutil.Exec(t, app.Registry(), dir, append(args, "gone.txt")...)
	for _, want := range []string{"next: kx read f10.txt f11.txt --lines 1:90 --width 80\n", "next: kx read f00.txt --lines 21:90 --width 80\n", "error: gone.txt: no such file"} {
		if !strings.Contains(o.Stdout, want) {
			t.Errorf("want %q in:\n%s", want, o.Stdout[max(0, len(o.Stdout)-400):])
		}
	}
	if o.Code != core.ExitNotFound {
		t.Errorf("exit %d", o.Code)
	}
}
