// SPDX-License-Identifier: Apache-2.0

// Package testutil holds helpers shared by kx tests: a hermetic copy of the
// sample tree, a command runner and golden-file comparison.
//
// Golden files are the output contract. Regenerate them deliberately with
//
//	go test ./... -update
//
// and review the diff.
package testutil

import (
	"context"
	"flag"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/christiankakesa/kitnix/internal/core"
)

var update = flag.Bool("update", false, "rewrite golden files")

// pkgDir is the package directory of the running test, captured before any
// test changes the working directory.
var pkgDir, _ = os.Getwd()

// RepoRoot returns the repository root.
func RepoRoot() string {
	_, file, _, _ := runtime.Caller(0)
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", ".."))
}

// SelfAs makes path, with .exe, a copy of the program that runs this test, and returns its path. Only so does
// a test on Windows get a program that is no batch file. What it does is up to TestMain, which goes
// by Name.
func SelfAs(t testing.TB, path string) string {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+".exe", b, 0o755); err != nil { //nolint:gosec // it has to be started
		t.Fatal(err)
	}
	return path + ".exe"
}

// AtHome puts a script in the place of a tool, by the variable that names the tool. The script starts the
// real one, but only if it runs in its own folder.
func AtHome(t testing.TB, variable, tool string) {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\n[ \"$(pwd -P)\" = '" + dir + "' ] || { echo \"started in $(pwd -P)\" >&2; exit 1; }\nexec '" + tool + "' \"$@\"\n"
	path := filepath.Join(dir, filepath.Base(tool))
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil { //nolint:gosec // it has to be started
		t.Fatal(err)
	}
	t.Setenv(variable, path)
}

// Name is the name that this program runs under, without .exe and what Windows leaves out after it: a copy
// that does not know its name would run the tests again.
func Name() string {
	return strings.TrimSuffix(strings.TrimRight(strings.ToLower(filepath.Base(os.Args[0])), ". "), ".exe")
}

// Sample copies testdata/sample into a fresh temporary directory and returns
// its path. "gitignore" is renamed to ".gitignore" (a real one would hide
// sample files from git), and an empty directory "emptydir" is added.
func Sample(t testing.TB) string {
	t.Helper()
	dst := Copy(t, "sample")
	if err := os.MkdirAll(filepath.Join(dst, "emptydir"), 0o755); err != nil {
		t.Fatal(err)
	}
	return dst
}

// Copy copies testdata/<name> into a fresh temporary directory (renaming
// "gitignore" files to ".gitignore") and returns its path.
func Copy(t testing.TB, name string) string {
	t.Helper()
	src := filepath.Join(RepoRoot(), "testdata", name)
	dst := filepath.Join(t.TempDir(), name)
	err := filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if d.Name() == "gitignore" {
			target = filepath.Join(filepath.Dir(target), ".gitignore")
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(target, b, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
	return dst
}

// Exec runs a kx command line in dir, as the CLI would, but holds it to what it
// declares.
func Exec(t testing.TB, reg *core.Registry, dir string, args ...string) core.Outcome {
	t.Helper()
	return Held(t, reg, args, core.Env{Dir: dir, Mode: core.ModeCLI, Stdin: strings.NewReader("")})
}

// Transcript formats an outcome for a golden file: the command, stdout,
// stderr and the exit code.
func Transcript(args []string, o core.Outcome) string {
	var b strings.Builder
	b.WriteString("$ kx")
	for _, a := range args {
		b.WriteString(" " + core.Quote(a))
	}
	b.WriteString("\n")
	b.WriteString(o.Stdout)
	if o.Stderr != "" {
		b.WriteString("[stderr]\n" + o.Stderr)
	}
	b.WriteString("[exit " + strconv.Itoa(o.Code) + "]\n")
	return b.String()
}

// Golden compares got with testdata/<name>.golden in the package under test.
func Golden(t testing.TB, name, got string) {
	t.Helper()
	path := filepath.Join(pkgDir, "testdata", name+".golden")
	if *update {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("missing golden file %s (run go test -update): %v", path, err)
	}
	if string(want) != got {
		t.Errorf("output differs from %s (run go test -update after checking):\n--- want\n%s--- got\n%s", path, want, got)
	}
}

// Mask replaces every match of each pattern with the given placeholder, for
// volatile values like durations and temp paths.
func Mask(s string, pairs ...string) string {
	for i := 0; i+1 < len(pairs); i += 2 {
		s = regexp.MustCompile(pairs[i]).ReplaceAllString(s, pairs[i+1])
	}
	return s
}

// Case is one golden command line.
type Case struct {
	Name  string
	Args  []string
	Stdin string // fed to the command
}

// clone copies a folder, with the times of the files.
func clone(t testing.TB, from, to string) {
	t.Helper()
	if err := os.CopyFS(to, os.DirFS(from)); err != nil {
		t.Fatal(err)
	}
	err := filepath.WalkDir(from, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		st, err := d.Info()
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(from, p)
		if err != nil {
			return err
		}
		return os.Chtimes(filepath.Join(to, rel), st.ModTime(), st.ModTime())
	})
	if err != nil {
		t.Fatal(err)
	}
}

// RunGolden runs each case in dir and compares its transcript with a golden file.
// mask, if non-nil, normalises volatile output first. A command that declares what
// it touches runs once more, in a copy of dir and held to that, with the same result.
func RunGolden(t *testing.T, reg *core.Registry, dir string, cases []Case, mask func(string) string) {
	t.Helper()
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			env := func(dir string) core.Env {
				return core.Env{Dir: dir, Mode: core.ModeCLI, Stdin: strings.NewReader(c.Stdin)}
			}
			transcript := func(dir string, o core.Outcome) string {
				out := strings.ReplaceAll(Transcript(c.Args, o), dir, "$SAMPLE")
				if mask != nil {
					out = mask(out)
				}
				return out
			}
			again := ""
			cmd := reg.Get(c.Args[0])
			if cmd != nil && cmd.Access != nil {
				again = filepath.Join(t.TempDir(), "again")
				clone(t, dir, again)
			}
			held := make(chan string, 1)
			hold := func() { held <- transcript(again, Held(t, reg, c.Args, env(again))) }
			// Some cases of these wait for seconds. Others need memory, whose limit is for both.
			together := c.Args[0] == "http" || c.Args[0] == "ws"
			if again != "" && together {
				go hold()
			}
			want := transcript(dir, core.Exec(context.Background(), reg, c.Args, env(dir)))
			if again != "" {
				if !together {
					hold()
				}
				if got := <-held; got != want {
					t.Errorf("held to what it declares, the output differs:\n--- free\n%s--- held\n%s", want, got)
				}
			}
			Golden(t, c.Name, want)
		})
	}
}
