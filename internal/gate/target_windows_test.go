// SPDX-License-Identifier: Apache-2.0

package gate_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/christiankakesa/kitnix/internal/gate"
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
