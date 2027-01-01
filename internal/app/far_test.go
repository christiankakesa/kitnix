// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/christiankakesa/kitnix/internal/app"
	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/testutil"
)

// What is up from a link that goes a long way round is not opened. A new file is not made
// there, least of all in the folder where the text of its path leads without the link.
func TestUpFromFarLinks(t *testing.T) {
	root := t.TempDir()
	for _, d := range []string{"ws", "out/in"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	_, far := testutil.FarLinks(t, filepath.Join(root, "ws"), filepath.FromSlash("../out/in"))
	t.Chdir(filepath.Join(root, "ws"))
	if runtime.GOOS == "windows" {
		t.Skip("Windows goes by the text of a path")
	}
	for _, args := range [][]string{
		{"edit", "--edits", "@@@ create " + far + "/../n.txt\nnew\n"},
		{"edit", far + "/../n.txt", "--create", "--new", "new"},
		{"tree", far + "/.."}, {"search", "new", far + "/.."}, {"diff", far + "/..", "x"},
	} {
		env := core.Env{Stdin: strings.NewReader("")}
		for held, o := range []core.Outcome{core.Exec(t.Context(), app.Registry(), args, env), testutil.Held(t, app.Registry(), args, env)} {
			if o.Code != core.ExitPrecondition || !strings.Contains(o.Stderr, "goes through too many folders") {
				t.Errorf("held %d, %q: exit %d, %s%s", held, args, o.Code, o.Stdout, o.Stderr)
			}
		}
		if made, err := filepath.Glob(filepath.Join(root, "*", "*.txt")); err != nil || len(made) > 0 {
			t.Errorf("%q made %q, %v", args, made, err)
		}
	}
}

// A link that goes a long way round is not resolved, which could take seconds. It is not
// taken for a file of the folder, and a file is not changed through it.
func TestFarLinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows takes the dots out of these links, and then the way is short")
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "f")
	if err := os.WriteFile(file, []byte("word\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	near, far := testutil.FarLinks(t, dir, "f")
	if _, err := os.Stat(filepath.Join(dir, far)); err != nil {
		t.Skip("the system does not follow it either:", err)
	}
	t.Chdir(dir)
	tooFar := far + ": goes through too many folders"
	for _, tt := range []struct {
		name  string
		args  []string
		stdin string
		code  int
		has   string
	}{
		{"Search_names_it", []string{"search", "word", "-g", far, "-g", "f"}, "", core.ExitOK, "1 file scanned, 1 link leads out, followed only if named: " + far + ")"},
		{"Search_resolves_a_shorter_way", []string{"search", "word", "-g", near}, "", core.ExitOK, "1 match"},
		{"Edit_is_refused", []string{"edit", far, "--old", "word", "--new", "new"}, "", core.ExitPrecondition, tooFar},
		{"Edit_of_several_files_is_refused", []string{"edit", "--stdin"}, "@@@ file " + far + "\n@@@ old\nword\n@@@ new\nnew\n", core.ExitPrecondition, tooFar},
	} {
		t.Run(tt.name, func(t *testing.T) {
			for held, exec := range []func() core.Outcome{
				func() core.Outcome {
					return core.Exec(context.Background(), app.Registry(), tt.args, core.Env{Stdin: strings.NewReader(tt.stdin)})
				},
				func() core.Outcome {
					return testutil.Held(t, app.Registry(), tt.args, core.Env{Stdin: strings.NewReader(tt.stdin)})
				},
			} {
				if o := exec(); o.Code != tt.code || !strings.Contains(o.Stdout+o.Stderr, tt.has) {
					t.Errorf("held %d: exit %d, no %q in\n%s%s", held, o.Code, tt.has, o.Stdout, o.Stderr)
				}
			}
			if to, err := os.Readlink(far); err != nil || to == "" {
				t.Errorf("the link was replaced: %v", err)
			}
			if b, err := os.ReadFile(file); err != nil || string(b) != "word\n" {
				t.Errorf("the file was changed: %q, %v", b, err)
			}
		})
	}
}
