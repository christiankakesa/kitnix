// SPDX-License-Identifier: Apache-2.0

package diff_test

import (
	"bytes"
	"context"
	"encoding/json"
	"maps"
	"math/rand"
	"os"
	"path/filepath"
	"runtime"
	"slices"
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

// What only one folder ignores is a difference, whichever side it is on.
func TestFoldersIgnoredOnOneSide(t *testing.T) {
	for _, c := range []struct {
		name  string
		files map[string]string
		want  string
		code  int
	}{
		{"in_an_ignored_folder", map[string]string{"a/build/x": "x", "b/build/x": "x", "b/build/extra": "y", "b/.gitignore": "build/"},
			"differ: 1 only in b; 1 the same\nonly in b: build/extra (1 B)\nleft out: 1 path, ignored or dot files (--no-ignore, --hidden)\n", 1},
		{"nested_ignore_file", map[string]string{"a/s/t/f": "", "b/s/t/f": "", "b/s/t/x.log": "x", "b/s/.gitignore": "t/*.log\n!t/keep.log"},
			"differ: 1 only in b; 1 the same\nonly in b: s/t/x.log (1 B)\nleft out: 1 path, ignored or dot files (--no-ignore, --hidden)\n", 1},
		{"nested_ignore_files", map[string]string{"a/s/t/f": "", "b/s/t/f": "", "b/s/t/x.log": "x", "b/s/.gitignore": "t/*.log", "a/s/t/.gitignore": "*.log"},
			"identical: a and b (1 file)\nleft out: 3 paths, ignored or dot files (--no-ignore, --hidden)\n", 0},
		{"one_ignores_the_folder_one_the_file", map[string]string{"a/f": "", "b/f": "", "a/out/y": "", "b/out/y": "", "b/out/x": "x", "a/.gitignore": "out/", "b/.gitignore": "out/x"},
			"identical: a and b (2 files)\nleft out: 2 paths, ignored or dot files (--no-ignore, --hidden)\n", 0},
		{"late_difference", map[string]string{"a/big": strings.Repeat("line\n", 60_000) + "1", "b/big": strings.Repeat("line\n", 60_000) + "2"},
			"differ: 1 in both but not the same; 0 the same\ndiffers: big (-1 +1 lines)\n", 1},
		{"a_file", map[string]string{"a/f": "", "b/f": "", "b/out.log": "x", "b/.gitignore": "*.log"},
			"differ: 1 only in b; 1 the same\nonly in b: out.log (1 B)\nleft out: 1 path, ignored or dot files (--no-ignore, --hidden)\n", 1},
		{"both_ignore_it", map[string]string{"a/f": "", "b/f": "", "b/out.log": "x", "b/.gitignore": "*.log", "a/.gitignore": "*.log"},
			"identical: a and b (1 file)\nleft out: 2 paths, ignored or dot files (--no-ignore, --hidden)\n", 0},
		{"a_folder_only_there", map[string]string{"a/f": "", "b/f": "", "b/out/x": "x", "b/out/y/z": "x", "b/.gitignore": "out"},
			"differ: 1 only in b; 1 the same\nonly in b: out/ (2 files)\nleft out: 1 path, ignored or dot files (--no-ignore, --hidden)\n", 1},
		{"nothing_left", map[string]string{"a/.x": "1", "b/.x": "2"},
			"error: nothing to compare in a and b; left out: 1 path, ignored or dot files (--no-ignore, --hidden)\nnext: add --no-ignore and --hidden\n", 4},
		{"version_control", map[string]string{"a/f": "", "b/f": "", "a/.git/HEAD": "1", "b/.git/HEAD": "2"},
			"identical: a and b (1 file)\nnever compared: .git folders\n", 0},
		{"version_control_only", map[string]string{"a/.git/HEAD": "1", "b/x/.git/HEAD": "2"},
			"differ: 1 only in b; 0 the same\nonly in b: x/ (0 files)\nnever compared: .git folders\n", 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			write(t, dir, c.files)
			o := testutil.Exec(t, app.Registry(), dir, "diff", "a", "b")
			if got := o.Stdout + o.Stderr; got != c.want || o.Code != c.code {
				t.Errorf("exit %d\n%s\nwant %d\n%s", o.Code, got, c.code, c.want)
			}
			// The other way round, it is the same answer.
			if o := testutil.Exec(t, app.Registry(), dir, "diff", "b", "a"); o.Code != c.code {
				t.Errorf("b a: exit %d\n%s", o.Code, o.Stdout)
			}
		})
	}
}

// With everything included, two random folders are the same exactly when they have
// the same files, and each path that is not the same is listed or below one that is.
func TestFoldersRandom(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	names := []string{"a", "a.x", "b", "a/a", "a/b", "a/c/a", "a-b/x", "c/a", "c/c/c", ".d", "README", ".gitignore"}
	for n := range 300 {
		dir := t.TempDir()
		var sides [2]map[string]string
		for i := range sides {
			sides[i] = map[string]string{}
			for _, name := range names {
				if rng.Intn(8) == 0 {
					continue
				}
				if _, isFile := sides[i]["a"]; isFile && strings.HasPrefix(name, "a/") {
					continue
				}
				data := "x\n"
				if rng.Intn(9) == 0 {
					data = "y\n"
				}
				if name == "a" && rng.Intn(3) > 0 {
					continue
				}
				sides[i][name] = data
			}
			for name, data := range sides[i] {
				write(t, dir, map[string]string{string(rune('1'+i)) + "/" + name: data})
			}
			if err := os.MkdirAll(filepath.Join(dir, string(rune('1'+i))), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		o := testutil.Exec(t, app.Registry(), dir, "diff", "1", "2", "--hidden", "--no-ignore", "--json")
		var r struct {
			Data struct {
				Same    bool
				Entries []struct{ Path string }
			}
		}
		if err := json.Unmarshal([]byte(o.Stdout), &r); err != nil {
			t.Fatal(err)
		}
		if same := maps.Equal(sides[0], sides[1]); r.Data.Same != same || (o.Code == 0) != same {
			t.Fatalf("%d: %v\n%v\nsame %v, exit %d", n, sides[0], sides[1], r.Data.Same, o.Code)
		}
		for _, name := range names {
			x, inA := sides[0][name]
			y, inB := sides[1][name]
			listed := slices.ContainsFunc(r.Data.Entries, func(e struct{ Path string }) bool {
				return e.Path == name || strings.HasPrefix(name, e.Path+"/")
			})
			if differs := inA != inB || x != y; differs && !listed {
				t.Fatalf("%d: %v\n%v\n%s is not listed: %s", n, sides[0], sides[1], name, o.Stdout)
			}
		}
	}
}

func TestNotUTF8(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, map[string]string{"a": "caf\xe9\n", "b": "caf\xe8\n", "c": "caf\xe9 \n", "-a": "x", "d/-a": "y"})
	o := testutil.Exec(t, app.Registry(), dir, "diff", "a", "b")
	if strings.Contains(o.Stdout, "only in spaces") || !strings.Contains(o.Stdout, "not UTF-8: 2 changed lines; different bytes can look the same here\n") {
		t.Errorf("%s", o.Stdout)
	}
	if o := testutil.Exec(t, app.Registry(), dir, "diff", "a", "c"); !strings.Contains(o.Stdout, "1 changed line differs only in spaces") {
		t.Errorf("%s", o.Stdout)
	}
	if o := testutil.Exec(t, app.Registry(), dir, "diff", "--", "-a", "d"); !strings.Contains(o.Stderr, "next: kx diff ./-a d/-a\n") {
		t.Errorf("%s", o.Stderr)
	}
}

// /sys gives a size that is not that of the content.
func TestFoldersSizeNotKnown(t *testing.T) {
	const sys = "/sys/kernel/mm/transparent_hugepage"
	data, err := os.ReadFile(sys + "/enabled")
	if err != nil {
		t.Skip("nothing of the kind here:", err)
	}
	dir := t.TempDir()
	write(t, dir, map[string]string{"enabled": string(data)})
	if o := testutil.Exec(t, app.Registry(), dir, "diff", sys, ".", "--limit", "500"); strings.Contains(o.Stdout, "differs: enabled") {
		t.Errorf("%s", o.Stdout)
	}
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
	want = "no difference found, but 1 not compared; 2 the same\nnot compared: locked (b/locked: permission denied)\n"
	if o.Stdout != want || o.Code != core.ExitNotFound {
		t.Errorf("exit %d\n%s\nwant\n%s", o.Code, o.Stdout, want)
	}

	// A folder that can be listed but not entered: the names are known, no sizes.
	if err := os.Chmod(locked, 0o444); err != nil {
		t.Fatal(err)
	}
	write(t, dir, map[string]string{"e/locked/y": "1"})
	o = testutil.Exec(t, app.Registry(), dir, "diff", "b/locked", "e/locked")
	if !strings.Contains(o.Stdout, "only in b/locked: x (it cannot be read)\n") || o.Code != core.ExitNoMatch {
		t.Errorf("exit %d\n%s", o.Code, o.Stdout)
	}
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}

	// That the other folder has nothing there, or a file, is a difference all the same.
	write(t, dir, map[string]string{"c/f": "1", "c/same": "", "d/f": "1", "d/locked": "file"})
	o = testutil.Exec(t, app.Registry(), dir, "diff", "b", "c")
	if !strings.Contains(o.Stdout, "only in b: locked/ (0 files, not all of it can be read)\n") || o.Code != core.ExitNoMatch {
		t.Errorf("exit %d\n%s", o.Code, o.Stdout)
	}
	o = testutil.Exec(t, app.Registry(), dir, "diff", "b", "d")
	if !strings.Contains(o.Stdout, "other type: locked (folder in b, file in d)\n") || o.Code != core.ExitNoMatch {
		t.Errorf("exit %d\n%s", o.Code, o.Stdout)
	}
}

// Names that differ in upper and lower case only are different names.
func TestFoldersCase(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, map[string]string{"a/README": "1", "b/readme": "1", "a/f": "", "b/f": ""})
	o := testutil.Exec(t, app.Registry(), dir, "diff", "a", "b")
	want := "differ: 1 only in a, 1 only in b; 1 the same\nonly in a: README (1 B)\nonly in b: readme (1 B)\n"
	if o.Stdout != want {
		t.Errorf("%s", o.Stdout)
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
