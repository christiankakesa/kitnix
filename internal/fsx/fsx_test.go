// SPDX-License-Identifier: Apache-2.0

package fsx

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestStageIsPrivateFromTheStart(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no mode bits on Windows")
	}
	name, err := Stage(filepath.Join(t.TempDir(), ".env"), []byte("SECRET=1\n"), 0o600)
	if err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(name)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Errorf("staged with mode %v, want 0600", st.Mode().Perm())
	}
}

// Folders missing on the way to a new file are made; a file in their place is
// an error and stays.
func TestMissingFoldersAreMade(t *testing.T) {
	write := map[string]func(string) error{
		"WriteFileAtomic": func(p string) error { return WriteFileAtomic(p, []byte("x"), 0o644) },
		"Output": func(p string) error {
			tmp, finish, err := Output(p, filepath.Ext(p), 0o644)
			if err != nil {
				return err
			}
			if err := os.WriteFile(tmp, []byte("x"), 0o644); err != nil {
				return err
			}
			return finish(true)
		},
	}
	for name, f := range write {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			p := filepath.Join(dir, "a", "b", "f.txt")
			if err := f(p); err != nil {
				t.Fatal(err)
			}
			if got, err := os.ReadFile(p); err != nil || string(got) != "x" {
				t.Errorf("got %q, %v", got, err)
			}
			if err := f(filepath.Join(p, "g.txt")); err == nil {
				t.Error("no error for a file in the place of a folder")
			}
			if got, err := os.ReadFile(p); err != nil || string(got) != "x" {
				t.Errorf("the file in the way is now %q, %v", got, err)
			}
		})
	}
}

// What was made for an output that fails goes again, and nothing else.
func TestDiscardedOutputLeavesNothing(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "there"), 0o755); err != nil {
		t.Fatal(err)
	}
	_, finish, err := Output(filepath.Join(dir, "there", "a", "b", "f.mp4"), ".mp4", 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if err := finish(false); err != nil {
		t.Fatal(err)
	}
	if left, err := os.ReadDir(filepath.Join(dir, "there")); err != nil || len(left) != 0 {
		t.Errorf("left %v, %v", left, err)
	}
}

// A link to a folder that is not there, such as an unmounted drive, stays.
func TestBrokenLinkStays(t *testing.T) {
	dir := t.TempDir()
	link := filepath.Join(dir, "out")
	if err := os.Symlink(filepath.Join(dir, "gone"), link); err != nil {
		t.Skip("no symbolic links here:", err)
	}
	for _, p := range []string{filepath.Join(link, "f.txt"), filepath.Join(link, "a", "f.txt")} {
		if err := WriteFileAtomic(p, []byte("x"), 0o644); err == nil || !strings.Contains(err.Error(), "is a link to nothing") {
			t.Errorf("%s: %v", p, err)
		}
		if _, _, err := Output(p, "", 0o644); err == nil {
			t.Errorf("%s: no error", p)
		}
		if _, err := os.Lstat(link); err != nil {
			t.Fatalf("the link is gone: %v", err)
		}
	}
}

// A read-only file is replaced, and stays read-only.
func TestWriteFileAtomicKeepsMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows refuses to replace a read-only file")
	}
	p := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(p, []byte("old"), 0o400); err != nil {
		t.Fatal(err)
	}
	if err := WriteFileAtomic(p, []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p); string(b) != "new" || st.Mode().Perm() != 0o400 {
		t.Errorf("%q, mode %v", b, st.Mode().Perm())
	}
}
