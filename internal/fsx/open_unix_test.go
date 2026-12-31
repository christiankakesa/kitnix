// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package fsx_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/christiankakesa/kitnix/internal/app"
	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/fsx"
	"github.com/christiankakesa/kitnix/internal/testutil"
)

func readFile(path string, limit int64, pipes bool) ([]byte, error) {
	f, err := fsx.Open(path, pipes)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return fsx.ReadAll(f, limit)
}

func TestReadAll(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "f")
	if err := os.WriteFile(p, []byte("12345"), 0o600); err != nil {
		t.Fatal(err)
	}
	if b, err := readFile(p, 5, false); err != nil || string(b) != "12345" {
		t.Errorf("at the limit: %q, %v", b, err)
	}
	var size *fsx.SizeError
	if _, err := readFile(p, 4, false); !errors.As(err, &size) || core.PathErr("f", err).Code != core.ExitLimit {
		t.Errorf("over the limit: %v", err)
	}
	if b, err := readFile(os.DevNull, 5, false); err != nil || len(b) != 0 {
		t.Errorf("null device: %q, %v", b, err)
	}
	if _, err := readFile(dir, 5, false); err == nil {
		t.Error("a directory: no error")
	}
	// The size of files in /proc is 0.
	if _, err := os.Stat("/proc/self/status"); err == nil {
		if b, err := readFile("/proc/self/status", 1<<20, false); err != nil || len(b) == 0 {
			t.Errorf("/proc: %d bytes, %v", len(b), err)
		}
		if _, err := readFile("/proc/self/status", 3, false); !errors.As(err, &size) {
			t.Errorf("/proc over the limit: %v", err)
		}
	}
	// A pipe of the shell, <(command), is read; not in the MCP server.
	pipe := func() string {
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { r.Close() })
		if _, err := w.WriteString("piped"); err != nil {
			t.Fatal(err)
		}
		w.Close()
		return fmt.Sprintf("/dev/fd/%d", r.Fd())
	}
	if b, err := readFile(pipe(), 9, true); err != nil || string(b) != "piped" {
		t.Errorf("a pipe: %q, %v", b, err)
	}
	if _, err := readFile(pipe(), 9, false); !errors.Is(err, fsx.ErrSpecial) {
		t.Errorf("a pipe in the server: %v", err)
	}
}

// No command waits for a named pipe or reads a device without end.
func TestSpecialFiles(t *testing.T) {
	dir := t.TempDir()
	for _, ext := range []string{"txt", "json", "csv", "yaml", "go", "py", "png", "wav", "svg", "mp4"} {
		if err := syscall.Mkfifo(filepath.Join(dir, "pipe."+ext), 0o600); err != nil {
			t.Skip("no named pipes here: ", err)
		}
		if err := os.Symlink("/dev/zero", filepath.Join(dir, "zero."+ext)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte("package a\n\nfunc F() {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ignored := filepath.Join(dir, "ignored")
	if err := os.Mkdir(ignored, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(ignored, ".gitignore"), 0o600); err != nil {
		t.Fatal(err)
	}
	reg := app.Registry()
	run := func(args ...string) core.Outcome {
		t.Helper()
		done := make(chan core.Outcome, 1)
		go func() { done <- testutil.Exec(t, reg, dir, args...) }()
		select {
		case o := <-done:
			return o
		case <-time.After(20 * time.Second):
			t.Fatalf("%q does not return", args)
			panic("unreachable")
		}
	}
	for _, kind := range []string{"pipe", "zero"} {
		for _, args := range [][]string{
			{"read", kind + ".txt"}, {"read", kind + ".txt", "--section", "a"}, {"json", kind + ".json"},
			{"csv", kind + ".csv"}, {"yaml", kind + ".yaml"}, {"search", "x", kind + ".txt"},
			{"symbols", kind + ".go"}, {"symbols", kind + ".py"}, {"img", "info", kind + ".png"},
			{"img", "resize", kind + ".png", "--max", "9", "-o", "o.png"}, {"img", "stack", kind + ".png", kind + ".png", "-o", "o.png"},
			{"audio", "info", kind + ".wav"}, {"svg", "render", kind + ".svg", "-o", "o.png"},
			{"video", "info", kind + ".mp4"}, {"video", "convert", kind + ".mp4", "-o", "o.gif"},
			{"edit", kind + ".txt", "--old", "a", "--new", "b"}, {"eval", "--file", kind + ".txt"},
			{"edit", "a.go", "--old-file", kind + ".txt", "--new", "b"},
			{"edit", "--edits", "@@@ file " + kind + ".txt\n@@@ old\na\n@@@ new\nb\n"},
		} {
			o := run(args...)
			if out := o.Stdout + o.Stderr; o.Code == core.ExitOK || !strings.Contains(out, "a device, pipe or socket, not a file") {
				t.Errorf("%q: exit %d: %s", args, o.Code, out)
			}
		}
	}
	for _, args := range [][]string{{"search", "func F", "."}, {"symbols", "a.go", "."}, {"tree"}, {"img", "info", "."}} {
		if o := run(args...); o.Code != core.ExitOK && args[0] != "img" {
			t.Errorf("%q: exit %d: %s%s", args, o.Code, o.Stdout, o.Stderr)
		}
	}
}
