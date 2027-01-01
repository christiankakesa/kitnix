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
	"time"

	"github.com/christiankakesa/kitnix/internal/fsx"
	"github.com/christiankakesa/kitnix/internal/gate"
)

// nobody is an address for examples, where no computer is. To look for a file there takes
// Windows 20 seconds, but not the second time: so it is another one for each test run.
var nobody = fmt.Sprintf(`\\198.51.100.%d\share`, 1+rand.IntN(254))

// quick fails the test if f takes the time to ask another computer.
func quick(t *testing.T, what string, f func()) {
	t.Helper()
	start := time.Now()
	if f(); time.Since(start) > 3*time.Second {
		t.Errorf("%s took %v: another computer was asked", what, time.Since(start))
	}
}

// A path on another computer is told as it is, before anything is asked of that computer.
func TestOtherComputerIsNotAsked(t *testing.T) {
	root := place(t)
	paths := map[string]string{ // what is told, by what is given
		nobody + `\a\b.txt`:                  nobody + `\a\b.txt`,
		filepath.ToSlash(nobody) + `/a/../b`: nobody + `\b`,
		`\\?\UNC` + nobody[1:] + `\a`:        `\\?\UNC` + nobody[1:] + `\a`,
	}
	for name, to := range map[string]string{"to-file": nobody + `\a.txt`, "to-folder": nobody} {
		link := filepath.Join(root, "ws", name)
		// os.Symlink would look for the target.
		if out, err := exec.CommandContext(t.Context(), "cmd", "/c", "mklink", link, to).CombinedOutput(); err != nil {
			t.Logf("without links: %v: %s", err, out)
			continue
		}
		paths[link] = filepath.Clean(to)
		paths[link+`\more`] = filepath.Join(to, "more")
	}
	for given, told := range paths {
		for _, k := range []gate.Kind{gate.Read, gate.Write} {
			quick(t, given, func() {
				a := hold(root, k, given, true).Accesses()[0]
				if a.Target != told || a.Inside {
					t.Errorf("%s: told %s, inside %v; want %s", given, a.Target, a.Inside, told)
				}
			})
		}
	}
	quick(t, "a folder with links", func() {
		g := hold(root, gate.Read, ".", true)
		g.Agreed()
		links := fsx.NewLinksOut(filepath.Join(root, "ws"), []string{filepath.Join(root, "ws")})
		err := g.Walk(t.Context(), filepath.Join(root, "ws"), fsx.WalkOptions{}, func(e fsx.Entry) error {
			if links.ToNoFile(e) && strings.HasPrefix(e.Rel, "to-f") {
				t.Errorf("%s: known to be no file", e.Rel)
			}
			links.LeadOut(e, e.Rel)
			return nil
		})
		if err != nil {
			t.Error(err)
		}
		if len(paths) > 3 && !strings.Contains(links.Note(), "to-file -> "+filepath.ToSlash(nobody)+"/a.txt") {
			t.Errorf("the note is %q", links.Note())
		}
		if _, err := g.ReadFile(filepath.Join(root, "ws", "to-file"), 99); err == nil {
			t.Error("the file was read")
		}
	})
}

// Once the call may begin, the path is looked up. It has to be the one that was told.
func TestOtherComputerAgreed(t *testing.T) {
	root := place(t)
	share := `\\localhost\` + strings.Replace(root, ":", "$", 1)
	if _, err := os.Stat(share); err != nil {
		t.Skip("this computer does not share its disk with itself:", err)
	}
	file := share + `\WS\A.txt` // not as the system has it
	g := hold(root, gate.Read, file, false)
	if a := g.Accesses()[0]; a.Target != file || a.Inside {
		t.Errorf("told before the call may begin: %+v", a)
	}
	if _, err := g.ReadFile(file, 99); err == nil {
		t.Error("read before the call may begin")
	}
	if g.Agreed(); len(g.Accesses()) != 1 || !strings.EqualFold(g.Accesses()[0].Target, file) {
		t.Errorf("accesses: %+v", g.Accesses())
	}
	if b, err := g.ReadFile(file, 99); err != nil || len(b) == 0 {
		t.Errorf("%q, %v", b, err)
	}
	if _, err := g.ReadFile(share+`\out\secret.txt`, 99); !errors.Is(err, gate.ErrRefused) {
		t.Errorf("another file there: %v", err)
	}
	made := hold(root, gate.Write, share+`\ws\new.txt`, false)
	made.Agreed()
	if err := made.WriteFile(share+`\ws\new.txt`, []byte("new"), 0o600); err != nil {
		t.Error(err)
	}

	if err := os.Symlink(filepath.Join(root, "out", "secret.txt"), filepath.Join(root, "ws", "leads-on")); err != nil {
		t.Skip("no symbolic links here:", err)
	}
	g = hold(root, gate.Read, share+`\ws\leads-on`, false)
	g.Agreed()
	if b, err := g.ReadFile(share+`\ws\leads-on`, 99); err == nil {
		t.Errorf("a link there led to a file that was not told: %q", b)
	}

	home := gate.Hold(t.Context(), share+`\ws`, []gate.Access{{Kind: gate.Read, Path: share + `\ws\a.txt`}})
	if a := home.Accesses()[0]; !a.Inside {
		t.Errorf("a working folder on another computer: %+v", a)
	}
}
