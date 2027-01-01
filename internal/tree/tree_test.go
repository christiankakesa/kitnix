// SPDX-License-Identifier: Apache-2.0

package tree_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/christiankakesa/kitnix/internal/app"
	"github.com/christiankakesa/kitnix/internal/testutil"
)

func TestGolden(t *testing.T) {
	dir := testutil.Sample(t)
	testutil.RunGolden(t, app.Registry(), dir, []testutil.Case{
		{Name: "default", Args: []string{"tree"}},
		{Name: "depth1", Args: []string{"tree", "--depth", "1"}},
		{Name: "deep", Args: []string{"tree", "-d", "5"}},
		{Name: "dirs", Args: []string{"tree", "--dirs", "-d", "5"}},
		{Name: "subdir", Args: []string{"tree", "util"}},
		{Name: "max_entries", Args: []string{"tree", "--max-entries", "3", "-d", "1"}},
		{Name: "max_entries_json", Args: []string{"tree", "--max-entries", "3", "-d", "1", "--json"}},
		{Name: "hidden_noignore", Args: []string{"tree", "--hidden", "--no-ignore", "-d", "1"}},
		{Name: "paged", Args: []string{"tree", "--limit", "4"}},
		{Name: "several", Args: []string{"tree", "util/deep/", "util/", "-d", "1"}},
		{Name: "several_one_bad", Args: []string{"tree", "util/deep", "nope", "main.go"}},
		{Name: "several_all_bad", Args: []string{"tree", "main.go", "nope"}},
		{Name: "several_json", Args: []string{"tree", "util/deep", "util", "nope", "--json", "-d", "1"}},
		{Name: "several_glob", Args: []string{"tree", "util/deep", "util", "nope", "-g", "*"}},
		{Name: "several_glob_json", Args: []string{"tree", "util/deep", "util", "nope", "-g", "*.go", "--json"}},
		{Name: "file", Args: []string{"tree", "main.go"}},
		{Name: "missing", Args: []string{"tree", "nope"}},
		{Name: "json", Args: []string{"tree", "util", "--json", "-d", "1"}},
	}, nil)
}

// timed makes a folder whose files have known times, in a zone that is not that
// of the machine. Two of them have the same time, and two the same second.
func timed(t *testing.T) string {
	t.Helper()
	zone := time.Local
	time.Local = time.FixedZone("", 2*60*60)
	t.Cleanup(func() { time.Local = zone })
	dir := t.TempDir()
	start := time.Date(2026, 3, 1, 23, 30, 0, 0, time.UTC)
	for name, minutes := range map[string]float64{"z.go": 50.01, "old.go": 0, "tie_b.go": 10, "tie_a.go": 10, "src/new.go": 50, "src/deep/far/newest.txt": 60, "src/deep/x.go": 20} {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("text\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		at := start.Add(time.Duration(minutes * float64(time.Minute)))
		if err := os.Chtimes(p, at, at); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestTimes(t *testing.T) {
	dir := timed(t)
	testutil.RunGolden(t, app.Registry(), dir, []testutil.Case{
		{Name: "times", Args: []string{"tree", "--times"}},
		{Name: "times_below_depth", Args: []string{"tree", "--times", "-d", "1", "--dirs"}},
		{Name: "times_max_entries", Args: []string{"tree", "--times", "-d", "1", "--max-entries", "1"}},
		{Name: "times_several", Args: []string{"tree", "src/deep", "empty", "--times"}},
		{Name: "times_json", Args: []string{"tree", "--times", "-d", "1", "--json"}},
		{Name: "times_glob", Args: []string{"tree", "--times", "-g", "*.go"}},
		{Name: "times_glob_paged", Args: []string{"tree", "--times", "-g", "*.go", "--limit", "2", "--offset", "2"}},
		{Name: "times_glob_json", Args: []string{"tree", "src", "--times", "-g", "*", "--json"}},
		{Name: "times_glob_none", Args: []string{"tree", "--times", "-g", "*.rs"}},
	}, func(s string) string {
		return testutil.Mask(s, `now \d{4}-\d\d-\d\d \d\d:\d\d:\d\d \+0200`, "now NOW", `"now":"\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(\.\d+)?\+02:00"`, `"now":"NOW"`)
	})
}

// A link has no time: its own says nothing about the file it leads to.
func TestTimesLink(t *testing.T) {
	dir := timed(t)
	if err := os.Symlink("old.go", filepath.Join(dir, "link.go")); err != nil {
		t.Skip("no symlinks here:", err)
	}
	for _, args := range [][]string{{"tree", "--times"}, {"tree", "--times", "-g", "*.go"}} {
		o := testutil.Exec(t, app.Registry(), dir, args...)
		if !strings.Contains(o.Stdout, "link.go@\n") {
			t.Errorf("%q: %s", args, o.Stdout)
		}
	}
}

// Version control directories are never walked, and the output must say so,
// with --hidden too.
func TestVCSReported(t *testing.T) {
	dir := t.TempDir()
	for _, d := range []string{".svn", "src/.svn", "src/.git"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"tree"}, {"tree", "--hidden"}, {"tree", "--limit", "1"}} {
		out := testutil.Exec(t, app.Registry(), dir, args...)
		if want := "not shown: .git, .svn (in 2 directories)\n"; !strings.Contains(out.Stdout, want) {
			t.Errorf("%v: no %q in:\n%s", args, want, out.Stdout)
		}
	}
	if out := testutil.Exec(t, app.Registry(), dir, "tree", "--json"); !strings.Contains(out.Stdout, `"vcs_skipped":{".git":1,".svn":2}`) {
		t.Errorf("--json does not report them: %s", out.Stdout)
	}
}

// Following the next: hints lists every entry, also those beyond
// --max-entries.
func TestPagesPastMaxEntries(t *testing.T) {
	dir := t.TempDir()
	want := map[string]bool{}
	for _, d := range []string{"a", "b"} {
		if err := os.Mkdir(filepath.Join(dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
		for i := range 12 {
			name := fmt.Sprintf("%s%02d", d, i)
			want[name] = true
			if err := os.WriteFile(filepath.Join(dir, d, name), nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, first := range [][]string{
		{"tree", "--max-entries", "5", "--limit", "6"},
		{"tree", "a", "b", "--max-entries", "5", "--limit", "6"},
	} {
		args, got := first, map[string]int{}
		for calls := 0; args != nil; calls++ {
			if calls == 20 {
				t.Fatalf("%q: the next: hints do not end", first)
			}
			out := testutil.Exec(t, app.Registry(), dir, args...)
			args = nil
			for line := range strings.Lines(out.Stdout) {
				name, _, _ := strings.Cut(strings.TrimSpace(line), " ")
				if want[name] {
					got[name]++
				}
				if _, next, ok := strings.Cut(strings.TrimSpace(line), "next: kx "); ok {
					args = strings.Fields(next)
				}
			}
		}
		for name := range want {
			if got[name] == 0 {
				t.Errorf("%q: %s is on no page", first, name)
			}
		}
	}
}

// The totals over several folders count what is below two of them once.
func TestTotalsOfSeveral(t *testing.T) {
	dir := t.TempDir()
	for f, s := range map[string]string{".gitignore": "out/\n", "a/b/x": "1", "a/b/c/y": "22", "a/z": "333", "d/w": "4444", "out/gen": "55555"} {
		p := filepath.Join(dir, f)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		name              string
		args              []string
		files, dirs, size int
	}{
		{"list_separate_folders_adds", []string{"a", "d"}, 4, 2, 10},
		{"list_inner_folder_after_counts_once", []string{"a", "a/b"}, 3, 2, 6},
		{"list_inner_folder_before_counts_once", []string{"a/b", "a"}, 3, 2, 6},
		{"list_same_folder_counts_once", []string{"a", "./a/", filepath.Join(dir, "a")}, 3, 2, 6},
		{"list_ignored_folder_by_name_adds", []string{".", "out"}, 5, 4, 15},
	} {
		t.Run(c.name, func(t *testing.T) {
			out := testutil.Exec(t, app.Registry(), dir, append([]string{"tree", "--json", "-d", "1"}, c.args...)...)
			var got struct {
				Data struct{ Files, Dirs, Size int }
			}
			if err := json.Unmarshal([]byte(out.Stdout), &got); err != nil {
				t.Fatalf("%v in %s", err, out.Stdout)
			}
			if d := got.Data; d.Files != c.files || d.Dirs != c.dirs || d.Size != c.size {
				t.Errorf("%d files, %d dirs, %d bytes; want %d, %d, %d", d.Files, d.Dirs, d.Size, c.files, c.dirs, c.size)
			}
		})
	}
}

// A folder given by its name and by a link to it is the same folder.
func TestLinkedFolder(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "real"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "real", "f"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("real", filepath.Join(dir, "link")); err != nil {
		t.Skip("no symbolic links here: ", err)
	}
	for _, args := range [][]string{{"tree", "link", "real", "--json"}, {"tree", "link", "real", "--json", "-g", "*"}} {
		if out := testutil.Exec(t, app.Registry(), dir, args...); !strings.Contains(out.Stdout, `"files":1,"partial":false,"roots":["link","real"],"size":1}`) {
			t.Errorf("%q: f is not counted once: %s", args, out.Stdout)
		}
	}
}

// link/.. is the folder that holds the target of the link, not the one that holds
// the link: files with the same names there are others. On Windows it is the one that holds
// the link, and has the same files.
func TestFolderUpFromALink(t *testing.T) {
	dir := t.TempDir()
	for _, f := range []string{"ws/same.txt", "other/same.txt", "other/sub/x.md"} {
		p := filepath.Join(dir, filepath.FromSlash(f))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(dir, "ws", "link")
	if err := os.Symlink(filepath.Join("..", "other", "sub"), link); err != nil {
		t.Skip("no symbolic links here:", err)
	}
	up := link + string(filepath.Separator) + ".."
	o := testutil.Exec(t, app.Registry(), dir, "tree", "-g", "*.txt", "ws", up)
	want := "2 files"
	if runtime.GOOS == "windows" {
		want = "1 file"
	}
	if !strings.HasPrefix(o.Stdout, want) {
		t.Errorf("exit %d, want %s:\n%s%s", o.Code, want, o.Stdout, o.Stderr)
	}
}

// The default --max-entries keeps a tree short: no hint leads past it.
func TestDefaultMaxEntriesEnds(t *testing.T) {
	dir := t.TempDir()
	for i := range 40 {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("f%02d", i)), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	out := testutil.Exec(t, app.Registry(), dir, "tree", "--offset", "20")
	if !strings.Contains(out.Stdout, "(--max-entries 40 shows all)") || strings.Contains(out.Stdout, "next:") {
		t.Errorf("%s", out.Stdout)
	}
}

func TestGlob(t *testing.T) {
	dir := t.TempDir()
	for f, s := range map[string]string{"a/b/c/deep.mjs": "x", "empty.mjs": "", "a/main.go": "x", "a/x.go": "x", ".gitignore": "out/\n", "out/gen.mjs": "xy"} {
		p := filepath.Join(dir, f)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		args []string
		code int
		want string
	}{
		{[]string{"-g", "*.mjs"}, 0, "2 files, 1 B\na/b/c/deep.mjs 1 B\nempty.mjs 0 B\n"},
		{[]string{"-g", "*.mjs", "--no-ignore"}, 0, "3 files, 3 B\na/b/c/deep.mjs 1 B\nempty.mjs 0 B\nout/gen.mjs 2 B\n"},
		{[]string{"a", "-g", "*.mjs"}, 0, "1 file, 1 B\na/b/c/deep.mjs 1 B\n"},
		{[]string{"-g", "*.mjs", "--depth", "1"}, 0, "1 file, 0 B\nempty.mjs 0 B\n"},
		{[]string{"-g", "!*.mjs"}, 0, "2 files, 2 B\na/main.go 1 B\na/x.go 1 B\n"},
		{[]string{"-g", "*.mjs", "--limit", "1"}, 0, "next: kx tree --glob '*.mjs' --limit 1 --offset 1"},
		{[]string{"-g", "*.js"}, 1, "no file passes --glob *.js; files there: .go (2), .mjs (2)\n"},
		{[]string{"a", "-g", "!a/b/**"}, 0, "2 files, 2 B\na/main.go 1 B\na/x.go 1 B\n"},
		{[]string{"-g", "mains*"}, 1, "; files there: .go (2), .mjs (2)\nsimilar: a/main.go\n"},
		// Only from the second folder does the glob fit; the first has the file, too.
		{[]string{".", "a", "-g", "b/**/*.mjs"}, 0, "1 file, 1 B\na/b/c/deep.mjs 1 B\n"},
		{[]string{".", "a", "-g", "*.mjs"}, 0, "2 files, 1 B\na/b/c/deep.mjs 1 B\nempty.mjs 0 B\n"},
		// A folder above the listed one does not count.
		{[]string{filepath.Join(dir, "a", "b"), "-g", "!**/a/**"}, 0, "1 file, 1 B\n"},
		{[]string{filepath.Join(dir, "a", "b"), "-g", "**/a/**"}, 1, "files there: .mjs (1)\n"},
		{[]string{"-g", "[", "a"}, 2, "bad --glob"},
		{[]string{"-g", "*.go", "--dirs"}, 2, "--limit and --offset: kx tree --glob '*.go'\n"},
		{[]string{"a", "-g", "*.go", "--max-entries", "50"}, 2, "--limit and --offset: kx tree a --glob '*.go' --limit 50\n"},
	} {
		out := testutil.Exec(t, app.Registry(), dir, append([]string{"tree"}, c.args...)...)
		if got := out.Stdout + out.Stderr; out.Code != c.code || !strings.Contains(got, c.want) {
			t.Errorf("%q: exit %d, want %d with:\n%s\ngot:\n%s", c.args, out.Code, c.code, c.want, got)
		}
	}
}

// A directory that cannot be listed is not shown as empty.
func TestUnreadable(t *testing.T) {
	dir := t.TempDir()
	locked := filepath.Join(dir, "a", "locked")
	if err := os.MkdirAll(filepath.Join(locked, "in"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a", "x.go"), []byte("package a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "f.go"), []byte("package f\n\nfunc F() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(locked, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })
	if _, err := os.ReadDir(locked); err == nil {
		t.Skip("file modes do not stop this user")
	}
	for _, c := range []struct {
		args []string
		code int
		want string
	}{
		{[]string{"tree"}, 0, "locked/ not readable"},
		{[]string{"tree", "--json"}, 0, `"unreadable":true`},
		{[]string{"tree", "-g", "*.go"}, 0, "1 not readable: a/locked/"},
		{[]string{"tree", "a", "-g", "*.rs"}, 1, "1 not readable: a/locked/"},
		{[]string{"tree", "a/locked"}, 3, "a/locked: permission denied"},
		{[]string{"tree", "a/locked", "a"}, 0, "skipped: a/locked: permission denied"},
		{[]string{"tree", "a/locked", "a", "-g", "*.go"}, 0, "skipped: a/locked: permission denied"},
		{[]string{"symbols", "."}, 0, "skipped: a/locked: permission denied"},
		{[]string{"symbols", "a/locked"}, 3, "a/locked: permission denied"},
		{[]string{"symbols", "a/locked", "f.go"}, 0, "func F()"},
		{[]string{"symbols", "a/locked", "f.go"}, 0, "skipped: a/locked: permission denied"},
		{[]string{"img", "info", "a/locked", "a"}, 1, "skipped: a/locked: permission denied"},
	} {
		out := testutil.Exec(t, app.Registry(), dir, c.args...)
		if got := out.Stdout + out.Stderr; out.Code != c.code || !strings.Contains(got, c.want) {
			t.Errorf("%q: exit %d, want %d with %q:\n%s", c.args, out.Code, c.code, c.want, got)
		}
	}
}
