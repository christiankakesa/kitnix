// SPDX-License-Identifier: Apache-2.0

package gate_test

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/christiankakesa/kitnix/internal/gate"
	"github.com/christiankakesa/kitnix/internal/testutil/links"
)

// A junction is a link to a folder that needs no rights to make, and that Go does not
// call a link.
func TestJunction(t *testing.T) {
	root := place(t)
	link := filepath.Join(root, "ws", "junction")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, filepath.Join(root, "out")).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	named := hold(root, gate.Read, "junction/secret.txt", false)
	if a := named.Accesses()[0]; a.Inside || a.Target != filepath.Join(root, "out", "secret.txt") {
		t.Errorf("target %s, inside %v", a.Target, a.Inside)
	}
	if b, err := named.ReadFile(filepath.Join(link, "secret.txt"), 99); err != nil || string(b) != "out/secret.txt" {
		t.Errorf("a file that is named: %q, %v", b, err)
	}
	folder := hold(root, gate.Read, ".", true)
	if _, err := folder.ReadFile(filepath.Join(link, "secret.txt"), 99); !errors.Is(err, gate.ErrRefused) {
		t.Errorf("a file outside, by a junction in the folder: %v", err)
	}
	if _, err := os.Stat(filepath.Join(link, "secret.txt")); err != nil {
		t.Errorf("the junction does not lead there, so this tests nothing: %v", err)
	}
}

// What a host is told is the file that Windows opens, by its real path: see the test of fsx with
// this name.
func TestLinksLikeWindows(t *testing.T) {
	t.Parallel()
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	there, wrong := 0, 0
	for seed := range uint64(4) {
		root := filepath.Join(top, fmt.Sprint(seed))
		for _, path := range links.Tree(t, root, rand.New(rand.NewPCG(seed, 1))) {
			st, want := os.Stat(path)
			g := gate.Hold(t.Context(), filepath.Join(root, "a"), []gate.Access{{Kind: gate.Read, Path: path}})
			a := g.Accesses()[0]
			_, err := g.Stat(path)
			bad := (want == nil) != (err == nil)
			if want == nil {
				found, err := os.Stat(a.Target)
				real, err2 := filepath.EvalSymlinks(a.Target) // which finds no way through a junction
				in := strings.HasPrefix(real+`\`, filepath.Join(root, "a")+`\`)
				bad = bad || err != nil || !os.SameFile(st, found) || err2 != nil || real != a.Target || in != a.Inside
				if a.Target != path {
					there++
				}
			}
			if bad {
				if wrong++; wrong < 5 {
					t.Errorf("tree %d, %s: %s, inside %v, %v; Windows: %v", seed, path[len(top):], a.Target, a.Inside, err, want)
				}
			}
		}
	}
	if there < 30 || wrong > 0 {
		t.Errorf("%d paths through links that lead somewhere, %d wrong", there, wrong)
	}
}

// A file has the same name in capitals.
func TestOtherCase(t *testing.T) {
	root := place(t)
	for _, k := range []gate.Kind{gate.Read, gate.Write} {
		g := hold(root, k, "SUB/B.TXT", false)
		if a := g.Accesses()[0]; !a.Inside || a.Target != filepath.Join(root, "ws", "sub", "b.txt") {
			t.Errorf("target %s, inside %v", a.Target, a.Inside)
		}
		for _, p := range []string{"SUB/B.TXT", "sub/b.txt", "Sub/b.TXT"} {
			if _, err := g.ReadFile(in(root, p), 99); err != nil {
				t.Errorf("%s: %v", p, err)
			}
			if err := g.WriteFile(in(root, p), []byte("new"), 0o600); (k == gate.Write) != (err == nil) {
				t.Errorf("%s: written, held to kind %d: %v", p, k, err)
			}
		}
	}
}

// A path can be a volume and nothing else.
func TestVolumeAlone(t *testing.T) {
	root := place(t)
	for _, p := range []string{"NUL", `\\.\NUL`, `C:\`, "C:", `\\?\C:\`, `\\?\C:`, `\\localhost\nothing`, `\\`, `\`} {
		for _, k := range []gate.Kind{gate.Read, gate.Write} {
			g := gate.Hold(t.Context(), filepath.Join(root, "ws"), []gate.Access{{Kind: k, Path: p, Tree: true}})
			if a := g.Accesses()[0]; a.Inside || a.Target == "" {
				t.Errorf("%s: target %q, inside %v", p, a.Target, a.Inside)
			}
			g.Stat(p) //nolint:errcheck // it only must not panic
		}
	}
	null := gate.Hold(t.Context(), filepath.Join(root, "ws"), []gate.Access{{Kind: gate.Read, Path: "NUL"}})
	if b, err := null.ReadFile("NUL", 99); err != nil || len(b) > 0 {
		t.Errorf("NUL: %q, %v", b, err)
	}
}
