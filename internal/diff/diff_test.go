// SPDX-License-Identifier: Apache-2.0

package diff_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/christiankakesa/kitnix/internal/app"
	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/testutil"
)

func write(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, data := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// numbered is "line 1" to "line n", with some of them replaced.
func numbered(n int, other map[int]string) string {
	var b strings.Builder
	for i := 1; i <= n; i++ {
		if l, ok := other[i]; ok {
			b.WriteString(l)
			continue
		}
		b.WriteString("line " + strconv.Itoa(i) + "\n")
	}
	return b.String()
}

func TestFiles(t *testing.T) {
	dir := t.TempDir()
	a := numbered(30, nil)
	long := strings.Repeat("é12345678,", 200)
	write(t, dir, map[string]string{
		"a.txt": a, "copy.txt": a,
		"b.txt":    numbered(30, map[int]string{10: "line ten\n", 13: "", 25: "line 25 \n", 30: "line 30\nmore\n"}),
		"crlf.txt": strings.ReplaceAll(a, "\n", "\r\n"), "mark.txt": "\ufeff" + a, "open.txt": strings.TrimSuffix(a, "\n"),
		"both.txt": strings.Replace(strings.ReplaceAll(a, "\n", "\r\n"), "line 3\r\n", "line three\r\n", 1),
		"empty":    "", "one.json": long + "a" + long, "two.json": long + "b" + long,
		"x.bin": "ab\x00cd", "y.bin": "ab\x00ce!", "sub/a.txt": a,
		"x.png": "\x89PNG\r\n\x1a\n\x00\x00", "y.png": "\x89PNG\r\n\x1a\n\x00\x01",
	})
	testutil.RunGolden(t, app.Registry(), dir, []testutil.Case{
		{Name: "same", Args: []string{"diff", "a.txt", "copy.txt"}},
		{Name: "same_file", Args: []string{"diff", "x.bin", "x.bin"}},
		{Name: "changed", Args: []string{"diff", "a.txt", "b.txt"}},
		{Name: "context0", Args: []string{"diff", "a.txt", "b.txt", "-C", "0"}},
		{Name: "context_all", Args: []string{"diff", "a.txt", "b.txt", "-C", "9223372036854775807", "--limit", "3"}},
		{Name: "brief", Args: []string{"diff", "-q", "a.txt", "b.txt"}},
		{Name: "habits", Args: []string{"diff", "-ru", "a.txt", "b.txt", "--limit", "1"}},
		{Name: "paged", Args: []string{"diff", "a.txt", "b.txt", "--limit", "4", "--offset", "3"}},
		{Name: "json", Args: []string{"diff", "a.txt", "b.txt", "--json", "-C", "1", "--limit", "5"}},
		{Name: "empty", Args: []string{"diff", "empty", "open.txt", "--limit", "2"}},
		{Name: "line_endings", Args: []string{"diff", "a.txt", "crlf.txt"}},
		{Name: "line_endings_and_text", Args: []string{"diff", "both.txt", "a.txt"}},
		{Name: "mark", Args: []string{"diff", "mark.txt", "a.txt"}},
		{Name: "last_newline", Args: []string{"diff", "a.txt", "open.txt", "--json"}},
		{Name: "long_line", Args: []string{"diff", "one.json", "two.json", "--width", "60"}},
		{Name: "binary", Args: []string{"diff", "x.bin", "y.bin"}},
		{Name: "binary_json", Args: []string{"diff", "x.bin", "y.bin", "--json"}},
		{Name: "images", Args: []string{"diff", "x.png", "y.png"}},
		{Name: "stdin", Args: []string{"diff", "-", "b.txt", "--limit", "2"}, Stdin: a},
		{Name: "stdin_same", Args: []string{"diff", "a.txt", "-"}, Stdin: a},
		{Name: "stdin_twice", Args: []string{"diff", "-", "-"}},
		{Name: "missing", Args: []string{"diff", "a.txt", "nope"}},
		{Name: "one", Args: []string{"diff", "a.txt"}},
		{Name: "bad_context", Args: []string{"diff", "a.txt", "b.txt", "-C", "-1"}},
		{Name: "file_and_folder", Args: []string{"diff", "a.txt", "sub"}},
		{Name: "folder_and_other", Args: []string{"diff", "sub", "b.txt"}},
	}, nil)
}

func TestFolders(t *testing.T) {
	dir := t.TempDir()
	a := numbered(30, nil)
	write(t, dir, map[string]string{
		"old/same": a, "new/same": a,
		"old/s/a.go": a, "new/s/a.go": numbered(30, map[int]string{4: "", 9: "nine\n"}),
		"old/s.go": a, "new/s.go": strings.Replace(a, "line 7", "LINE 7", 1), // as long as the other
		"old/crlf": a, "new/crlf": strings.ReplaceAll(a, "\n", "\r\n"),
		"old/lib/x": "x", "new/lib": "a file",
		"new/more/1": "1", "new/more/deep/2": "2", "new/more.txt": "3", "old/gone": "4",
		"old/b.bin": "\x00a", "new/b.bin": "\x00bc",
		// Ignored in one folder only: it is still in both.
		"old/.gitignore": "out.log\nkept.log\n", "old/.git/HEAD": "", "old/out.log": "1", "new/out.log": "2", "old/kept.log": "3", "new/kept.log": "3",
		"new/.env": "x", "copy/same": a,
		"only/same": a,
	})
	testutil.RunGolden(t, app.Registry(), dir, []testutil.Case{
		{Name: "folders", Args: []string{"diff", "old", "new"}},
		{Name: "folders_all", Args: []string{"diff", "old/", "./new", "--hidden", "--no-ignore", "--limit", "3"}},
		{Name: "folders_brief", Args: []string{"diff", "old", "new", "-q"}},
		{Name: "folders_paged", Args: []string{"diff", "old", "new", "--limit", "2", "--offset", "4"}},
		{Name: "folders_json", Args: []string{"diff", "old", "new", "--json"}},
		{Name: "folders_same", Args: []string{"diff", "copy", "only"}},
		{Name: "folders_itself", Args: []string{"diff", "new", "new"}},
	}, nil)
}

func TestFoldersLinksAndUnreadable(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, map[string]string{"a/f": "1", "b/f": "1", "a/locked/x": "1", "b/locked/x": "2", "b/far": "1"})
	for link, to := range map[string]string{"a/same": "f", "b/same": "f", "a/moved": "f", "b/moved": "locked", "a/far": "f"} {
		if err := os.Symlink(to, filepath.Join(dir, filepath.FromSlash(link))); err != nil {
			t.Skip("no symlinks here:", err)
		}
	}
	o := testutil.Exec(t, app.Registry(), dir, "diff", "a", "b")
	want := "differ: 3 in both but not the same; 2 the same\n" +
		"other type: far (link in a, file in b)\n" +
		"differs: locked/x (-1 +1 lines)\n" +
		"differs: moved (links to f and locked)\n"
	if o.Stdout != want || o.Code != core.ExitNoMatch {
		t.Errorf("exit %d\n%s\nwant\n%s", o.Code, o.Stdout, want)
	}

	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("nothing is unreadable here")
	}
	locked := filepath.Join(dir, "b", "locked")
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })
	for _, name := range []string{"far", "moved"} {
		_ = os.Remove(filepath.Join(dir, "a", name))
		_ = os.Remove(filepath.Join(dir, "b", name))
	}
	o = testutil.Exec(t, app.Registry(), dir, "diff", "a", "b")
	want = "no difference found, but 1 not compared; 2 the same\nnot compared: locked (b: permission denied)\n"
	if o.Stdout != want || o.Code != core.ExitNotFound {
		t.Errorf("exit %d\n%s\nwant\n%s", o.Code, o.Stdout, want)
	}
}

// Files that are too large to compare by line still get a sure answer.
func TestLarge(t *testing.T) {
	dir := t.TempDir()
	big := bytes.Repeat([]byte("0123456789abcde\n"), 700_000) // 10.7 MB
	other := bytes.Clone(big)
	other[16*600_000+3] = 'X'
	many := bytes.Repeat([]byte("\n"), 600_000)
	write(t, dir, map[string]string{"big": string(big), "big2": string(big), "other": string(other), "longer": string(big) + "x",
		"many": string(many), "fewer": string(many[1:])})
	for _, c := range []struct {
		b, want string
		code    int
	}{
		{"big2", "identical: big and big2 (10.7 MB)\n", 0},
		{"other", "differ: big (10.7 MB) and other (10.7 MB), first at line 600001, byte 9600004\nnot compared by line: over 10.0 MB or 500000 lines; to see the place: kx read big other --lines 599999:+5\n", 1},
		{"longer", "first at line 700001, byte 11200001\n", 1},
	} {
		if o := testutil.Exec(t, app.Registry(), dir, "diff", "big", c.b); o.Code != c.code || !strings.Contains(o.Stdout, c.want) {
			t.Errorf("%s: exit %d, %s", c.b, o.Code, o.Stdout)
		}
	}
	if o := testutil.Exec(t, app.Registry(), dir, "diff", "many", "fewer"); o.Code != 1 || !strings.Contains(o.Stdout, "first at line 600000, byte 600000\n") {
		t.Errorf("many lines: exit %d, %s", o.Code, o.Stdout)
	}
	piped := core.Exec(context.Background(), app.Registry(), []string{"diff", "-", "longer"}, core.Env{Dir: dir, Stdin: bytes.NewReader(big)})
	if want := "differ: stdin (10.7 MB) and longer (10.7 MB), first at line 700001, byte 11200001\nnot compared by line: over 10.0 MB or 500000 lines\n"; piped.Stdout != want {
		t.Errorf("piped: %s", piped.Stdout)
	}
}
