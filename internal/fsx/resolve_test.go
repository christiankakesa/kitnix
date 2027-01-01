// SPDX-License-Identifier: Apache-2.0

package fsx_test

import (
	"errors"
	"fmt"
	"io/fs"
	"math/rand"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/christiankakesa/kitnix/internal/fsx"
	"github.com/christiankakesa/kitnix/internal/testutil"
)

// In random folders full of links, a path is resolved as filepath.EvalSymlinks does it.
func TestEvalSymlinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Go goes up from where a link leads: TestLinksLikeWindows compares with the system")
	}
	rng := rand.New(rand.NewSource(1))
	parts := []string{"d0", "d1", "e0", "f0", "l0", "l1", "l2", "l3", "l4", "nope", "..", "..", ".", ""}
	some := func(n int) string {
		p := parts[rng.Intn(len(parts))]
		for range rng.Intn(n) {
			p += "/" + parts[rng.Intn(len(parts))]
		}
		return p
	}
	check := func(path string, made []string) bool {
		want, wantErr := filepath.EvalSymlinks(path)
		got, err := fsx.EvalSymlinks(path)
		if got != want || (err == nil) != (wantErr == nil) || err != nil && reason(err) != reason(wantErr) {
			t.Fatalf("%q: %q, %v, and by Go %q, %v; links %q", path, got, err, want, wantErr, made)
		}
		return err == nil
	}
	dirs := []string{".", "d0", "d0/e0", "d1"}
	resolved := 0
	for range 200 {
		root := t.TempDir()
		t.Chdir(root)
		for _, d := range dirs {
			if err := os.MkdirAll(d, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(d+"/f0", nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		var made []string
		for range 10 {
			link, to := dirs[rng.Intn(len(dirs))]+fmt.Sprintf("/l%d", rng.Intn(5)), some(4)
			if rng.Intn(4) == 0 {
				to = root + "/" + dirs[rng.Intn(len(dirs))] + "/" + to
			}
			switch err := os.Symlink(to, link); {
			case err == nil:
				made = append(made, link+" -> "+to)
			case !errors.Is(err, fs.ErrExist) && to != "":
				t.Skip("no symbolic links here:", err)
			}
		}
		for range 20 {
			p := some(5)
			for _, path := range []string{p, root + "/" + p} {
				if check(path, made) {
					resolved++
				}
			}
		}
	}
	if resolved < 1000 {
		t.Errorf("only %d paths were resolved: this tests too little", resolved)
	}
	for _, path := range []string{"", "/", "//", "/..", "/../..", "..", "../..", "../../.", filepath.VolumeName(t.TempDir()), `\`, "/proc/self/cwd", "/proc/self/cwd/..", "/proc/self/exe", "/dev/fd/0", "/dev/stdin"} {
		check(path, nil)
	}
}

// reason is an error without its path, of which Go's has some parts more.
func reason(err error) string {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		err = pe.Err
	}
	return err.Error()
}

// Links can take a path a long way round, but not any way. To write to one that goes
// too far is an error: it must not be replaced by a file.
func TestFarLinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows takes the dots out of these links, and then the way is short")
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	if err := os.WriteFile("f", []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	near, last := testutil.FarLinks(t, dir, "f")
	if got, err := fsx.EvalSymlinks(near); got != "f" || err != nil {
		t.Errorf("%q, %v", got, err)
	}
	if got, err := fsx.EvalSymlinks(last); got != "" || !errors.Is(err, fsx.ErrTooFar) {
		t.Errorf("%q, %v", got, err)
	}
	for name, write := range map[string]func() error{
		"WriteFileAtomic": func() error { return fsx.WriteFileAtomic(last, []byte("new"), 0o600) },
		"WriteTogether": func() error {
			return fsx.WriteTogether([]fsx.File{{Path: "other", Data: []byte("new")}, {Path: last, Data: []byte("new")}}, 0o600)
		},
		"Output": func() error {
			_, finish, err := fsx.Output(last, "", 0o600)
			if err == nil {
				err = finish(true)
			}
			return err
		},
	} {
		if err := write(); !errors.Is(err, fsx.ErrTooFar) {
			t.Errorf("%s: %v", name, err)
		}
		if to, err := os.Readlink(last); err != nil || to == "" {
			t.Errorf("%s replaced the link: %v", name, err)
		}
		if b, err := os.ReadFile("f"); err != nil || string(b) != "old" {
			t.Errorf("%s changed the file: %q, %v", name, b, err)
		}
		if entries, err := os.ReadDir("."); err != nil || len(entries) != 13 { // the links, x and f
			t.Errorf("%s left something: %v, %v", name, entries, err)
		}
	}
}
