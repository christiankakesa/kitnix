// SPDX-License-Identifier: Apache-2.0

package symbols_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/christiankakesa/kitnix/internal/app"
	"github.com/christiankakesa/kitnix/internal/testutil"
)

func TestGolden(t *testing.T) {
	dir := testutil.Copy(t, "code")
	// A Go file with a syntax error: symbols before the error still show.
	b, err := os.ReadFile(filepath.Join(dir, "broken.go.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "broken.go"), b, 0o644); err != nil {
		t.Fatal(err)
	}
	cases := []testutil.Case{
		{Name: "dir", Args: []string{"symbols"}},
		{Name: "all", Args: []string{"symbols", "example.go", "--all"}},
		{Name: "kind", Args: []string{"symbols", "-k", "method", "-k", "func"}},
		{Name: "name", Args: []string{"symbols", "--name", "^(area|Area)$"}},
		{Name: "paged", Args: []string{"symbols", "--limit", "5", "--offset", "3"}},
		{Name: "paged_json", Args: []string{"symbols", "example.go", "--json", "--limit", "2", "--offset", "3"}},
		{Name: "broken", Args: []string{"symbols", "broken.go"}},
		{Name: "unsupported", Args: []string{"symbols", "broken.go.txt"}},
		{Name: "mixed", Args: []string{"symbols", "example.py", "broken.go.txt"}},
		{Name: "one_missing", Args: []string{"symbols", "example.py", "nope.py"}},
		{Name: "all_missing", Args: []string{"symbols", "nope.py", "nada.py"}},
		{Name: "all_unsupported", Args: []string{"symbols", "broken.go.txt", "nope.py"}},
		{Name: "kind_type", Args: []string{"symbols", "example.go", "example.rs", "-k", "type"}},
		{Name: "no_match", Args: []string{"symbols", "--name", "zzz"}},
		{Name: "bad_name", Args: []string{"symbols", "--name", "("}},
		{Name: "json", Args: []string{"symbols", "example.rb", "--json"}},
		{Name: "cpp_bare_name", Args: []string{"symbols", "example.cpp", "--name", "^~?Shape$"}},
		{Name: "cpp_constructor", Args: []string{"symbols", "example.hpp", "example.cpp", "-k", "constructor"}},
	}
	cases = append(cases, testutil.Case{Name: "rattle_all", Args: []string{"symbols", "example.rt", "--all"}})
	for _, f := range []string{"example.go", "example.py", "example.rb", "example.rs", "example.ts", "example.js", "Example.java", "Example.cs", "example.php", "example.c", "example.hpp", "example.cpp", "example.zig", "example.blood", "example.rt"} {
		cases = append(cases, testutil.Case{Name: "file_" + f, Args: []string{"symbols", f}})
	}
	testutil.RunGolden(t, app.Registry(), dir, cases, nil)
}

// A page that ends at the size cap, before --limit, says so.
func TestJSONCap(t *testing.T) {
	dir := t.TempDir()
	src := "package a\n" + strings.Repeat("\nfunc F() {}\n", 1500)
	for _, name := range []string{"a.go", "b.go"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"--limit", "100000"}, {"--limit", "100000", "--offset", "1400"}, {"--limit", "100"}, {"--limit", "100000", "--offset", "2990"}} {
		o := testutil.Exec(t, app.Registry(), dir, append([]string{"symbols", "--json"}, args...)...)
		var r struct {
			Truncated bool
			Data      struct{ Files []struct{ Symbols []any } }
			Page      struct{ Next string }
			Notes     []string
		}
		if err := json.Unmarshal([]byte(o.Stdout), &r); err != nil {
			t.Fatal(err)
		}
		here := 0
		for _, f := range r.Data.Files {
			here += len(f.Symbols)
		}
		want, truncated := "[]", true
		switch args[len(args)-1] {
		case "100":
		case "2990":
			truncated = false
		default:
			want = fmt.Sprintf("[output cut at 64 KiB: it has %d of 3000 symbols. next: the call in page.next, or kx.Data in kx eval, without --limit and --offset, which gets all]", here)
		}
		if got := fmt.Sprint(r.Notes); got != want || r.Truncated != truncated || (r.Page.Next != "") != truncated {
			t.Errorf("%q: notes %s, truncated %t, next %q; want %s", args, got, r.Truncated, r.Page.Next, want)
		}
	}
}

// Lines are those of the file, whatever a //line comment of a generator says.
func TestLineComments(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte("package a\n\n//line other.go:900\nfunc G() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if o := testutil.Exec(t, app.Registry(), dir, "symbols", "a.go"); !strings.Contains(o.Stdout, "\n4 func G() {}\n") {
		t.Errorf("%s", o.Stdout)
	}
}

// A folder with code in other languages only says so; an empty one, or one
// where the filter matches nothing, does not.
func TestUnsupportedFolder(t *testing.T) {
	const note = "note: 2 files, none in a supported language (blood, c, cpp, csharp, go, "
	dir := t.TempDir()
	for _, name := range []string{"other/a.swift", "other/b.kt", "mixed/a.swift", "mixed/b.go"} {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("package a\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		args []string
		want bool
	}{
		{[]string{"symbols", "other"}, true},
		{[]string{"symbols", "other", "--json"}, true},
		{[]string{"symbols", "mixed"}, false},
		{[]string{"symbols", "empty"}, false},
	} {
		o := testutil.Exec(t, app.Registry(), dir, tc.args...)
		if got := strings.Contains(o.Stdout, note); got != tc.want || o.Code != 1 {
			t.Errorf("%v: note %t, want %t; exit %d\n%s", tc.args, got, tc.want, o.Code, o.Stdout)
		}
	}
}
