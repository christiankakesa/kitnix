// SPDX-License-Identifier: Apache-2.0

package app_test

import (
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
