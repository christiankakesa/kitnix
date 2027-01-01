// SPDX-License-Identifier: Apache-2.0

// Package links makes folders on Windows that are full of links, to compare what kx takes a path
// for with what Windows does. It is for tests only, and apart from testutil since fsx uses it.
package links

import (
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Tree makes folders and files in root with links and junctions to each other, and gives paths in
// it. Most of them go through links, and many lead nowhere. The same r makes the same ones.
func Tree(t *testing.T, root string, r *rand.Rand) (paths []string) {
	t.Helper()
	dirs := []string{"", "a", "b", `a\a`, `a\b`, `b\a`, `b\b`}
	names := []string{"a", "b", "f", "s", "s", "t", "j", "j", "k"} // f is a file, s and t are links, j and k junctions
	some := func(n int) string {
		parts := make([]string, 1+r.IntN(n))
		for i := range parts {
			parts[i] = names[r.IntN(len(names))]
		}
		return strings.Join(parts, `\`)
	}
	texts := map[string]string{} // of the links
	var commands strings.Builder // os has no function to make a junction
	for _, dir := range dirs {
		dir = filepath.Join(root, dir)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "f"), []byte(dir), 0o600); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"s", "t"} {
			to := some(3)
			switch r.IntN(4) {
			case 0:
				to = `..\` + to
			case 1:
				to = some(2) + `\..\` + to
			case 2:
				to = filepath.Join(root, to)
			}
			texts[filepath.Join(dir, name)] = to
		}
		for _, name := range []string{"j", "k"} {
			fmt.Fprintf(&commands, "mklink /J \"%s\" \"%s\"\r\n", filepath.Join(dir, name), filepath.Join(root, some(3)))
		}
	}
	batch := filepath.Join(t.TempDir(), "links.cmd")
	if err := os.WriteFile(batch, []byte("@echo off\r\n"+commands.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	// It refuses some, such as those that lead round in a circle.
	if out, _ := exec.CommandContext(t.Context(), "cmd", "/c", batch).CombinedOutput(); strings.Count(string(out), "<<===>>") < len(dirs) { //nolint:errcheck // the count says more
		t.Fatalf("mklink: %s", out)
	}
	// Windows has links to files and links to folders. os.Symlink looks which one it has to be:
	// so each is made again when those that it goes through are there.
	for range 3 {
		for link, to := range texts {
			if err := os.Remove(link); err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
			if err := os.Symlink(to, link); err != nil {
				t.Skip("no links here:", err)
			}
		}
	}
	for range 300 {
		paths = append(paths, filepath.Join(root, some(4)))
	}
	return paths
}
