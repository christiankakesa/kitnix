// SPDX-License-Identifier: Apache-2.0

package fsx

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

func names(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

func text(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestWriteTogether(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	at := func(p string) string { return filepath.Join(dir, filepath.FromSlash(p)) }
	if err := os.WriteFile(at("old.txt"), []byte("before"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := WriteTogether([]File{{at("old.txt"), []byte("after")}, {at("deep/er/new.txt"), []byte("new")}}, 0o644); err != nil {
		t.Fatal(err)
	}
	if a, b := text(t, at("old.txt")), text(t, at("deep/er/new.txt")); a != "after" || b != "new" {
		t.Errorf("got %q and %q", a, b)
	}
	if got := names(t, dir); !slices.Equal(got, []string{"deep", "old.txt"}) {
		t.Errorf("left %v", got)
	}
	if st, err := os.Stat(at("old.txt")); runtime.GOOS != "windows" && (err != nil || st.Mode().Perm() != 0o600) {
		t.Errorf("permissions %v, %v", st.Mode(), err)
	}
}

// Whatever goes wrong, and when: the folder is as it was.
func TestWriteTogetherFails(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name  string
		files []string
		is    error
	}{
		{"WriteTogether_folder_in_the_way", []string{"new/a.txt", "old.txt", "folder"}, nil},
		{"WriteTogether_parent_is_a_file", []string{"old.txt", "old.txt/x"}, nil},
		// Fails late, when the first two are in their places.
		{"WriteTogether_the_same_new_file_twice", []string{"old.txt", "new.txt", "new.txt"}, fs.ErrExist},
		{"WriteTogether_the_same_old_file_twice", []string{"new.txt", "old.txt", "old.txt"}, fs.ErrExist},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			if err := errors.Join(os.WriteFile(filepath.Join(dir, "old.txt"), []byte("before"), 0o600), os.Mkdir(filepath.Join(dir, "folder"), 0o755)); err != nil {
				t.Fatal(err)
			}
			var files []File
			for _, f := range tt.files {
				files = append(files, File{filepath.Join(dir, filepath.FromSlash(f)), []byte("after")})
			}
			err := WriteTogether(files, 0o644)
			var pe *fs.PathError
			if !errors.As(err, &pe) || pe.Path != files[len(files)-1].Path || (tt.is != nil && !errors.Is(err, tt.is)) {
				t.Errorf("got %v", err)
			}
			if got := names(t, dir); !slices.Equal(got, []string{"folder", "old.txt"}) || text(t, filepath.Join(dir, "old.txt")) != "before" {
				t.Errorf("left %v", got)
			}
		})
	}
}
