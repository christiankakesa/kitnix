// SPDX-License-Identifier: Apache-2.0

package fsx

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// The folder of another user cannot be written to.
func TestTempLog(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("needs a folder without write access")
	}
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	if err := os.Mkdir(filepath.Join(dir, "kx-runs"), 0o500); err != nil {
		t.Fatal(err)
	}
	f, err := TempLog(os.TempDir(), "run")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if !strings.HasPrefix(f.Name(), filepath.Join(dir, "kx-runs-")) {
		t.Errorf("the log is %s", f.Name())
	}
}

// Only kx's own logs go, and only when both their name and their last change
// are old.
func TestOldLogsGo(t *testing.T) {
	tmp := t.TempDir()
	for _, v := range []string{"TMPDIR", "TMP", "TEMP"} { // Unix, Windows
		t.Setenv(v, tmp)
	}
	dir := filepath.Join(tmp, "kx-runs")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	old, recent := now.Add(-TempLogAge-time.Hour), now.Add(-TempLogAge+time.Hour)
	name := func(kind string, at time.Time) string { return kind + "-" + at.Format(tempLogTime) + "-123.log" }
	want := map[string]bool{} // name: still there
	for _, c := range []struct {
		name    string
		changed time.Time
		stays   bool
	}{
		{name("run", old), old, false},
		{name("ws", old), old, false},
		{name("run", recent), recent, true},
		{name("ws", old.Add(time.Minute)), now, true}, // a program that ran for days
		{name("eval", old), old, true},
		{"notes.log", old, true},
		{"run-notes.log", old, true},
		{name("run", old) + ".txt", old, true},
		{"run-99999999-999999-1.log", old, true},
	} {
		p := filepath.Join(dir, c.name)
		if err := os.WriteFile(p, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, c.changed, c.changed); err != nil {
			t.Fatal(err)
		}
		want[c.name] = c.stays
	}
	folder := "run-" + old.Format(tempLogTime) + "-1.log"
	if err := os.Mkdir(filepath.Join(dir, folder), 0o700); err != nil {
		t.Fatal(err)
	}
	want[folder] = true
	if runtime.GOOS != "windows" { // links need a privilege there
		link := "run-" + old.Format(tempLogTime) + "-2.log"
		if err := os.Symlink("notes.log", filepath.Join(dir, link)); err != nil {
			t.Fatal(err)
		}
		want[link] = true
	}

	f, err := TempLog(os.TempDir(), "run")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	want[filepath.Base(f.Name())] = true
	if !tempLogName.MatchString(filepath.Base(f.Name())) {
		t.Errorf("%s would never be removed", f.Name())
	}
	for n, stays := range want {
		if _, err := os.Lstat(filepath.Join(dir, n)); (err == nil) != stays {
			t.Errorf("%s: there %t, want %t", n, err == nil, stays)
		}
	}
}
