// SPDX-License-Identifier: Apache-2.0

package gate_test

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"math/rand"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/christiankakesa/kitnix/internal/fsx"
	"github.com/christiankakesa/kitnix/internal/gate"
)

// A folder from someone else can have links that lead to each other. None of them may
// take long: nothing can stop the look at a path before the call.
func TestLinksInACircle(t *testing.T) {
	for name, links := range map[string]map[string]string{
		"to itself":              {"l": "l"},
		"to itself with a dot":   {"l": "l/."},
		"to itself with dots":    {"l": "l/../l/."},
		"to itself, far below":   {"l": "l" + strings.Repeat("/x", 1500)},
		"two, and twice in each": {"l": "m/./m/.", "m": "l/./l/."},
		"each to the next twice": {"l": "a/../a", "a": "b/../b", "b": "c/../c", "c": "d/../d", "d": "e/../e", "e": "f/../f", "f": "."},
		"to nothing, in a row":   {"l": "a/x", "a": "b/x", "b": "c/x", "c": "nothing/l/l/l"},
	} {
		t.Run(name, func(t *testing.T) {
			dir, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			for link, to := range links {
				if err := os.Symlink(filepath.FromSlash(to), filepath.Join(dir, link)); err != nil {
					t.Skip("no such links here:", err)
				}
			}
			for _, p := range []string{"l", "l/.", "l/..", "l/x", strings.Repeat("l/", 500) + "x", strings.Repeat("n/", 1900) + "x", strings.Repeat("n/", 1e6), strings.Repeat("n/", 1e6) + "x"} {
				path := dir + "/" + p
				start := time.Now()
				g := gate.Hold(t.Context(), dir, []gate.Access{{Kind: gate.Read, Path: path}, {Kind: gate.Write, Path: path}})
				_, held := g.Stat(path)
				looked := time.Since(start)
				if _, free := os.Stat(path); (free == nil) != (held == nil) {
					t.Errorf("%.20s: %v, and held to it %v", p, free, held)
				}
				start = time.Now()
				if p[0] == 'l' || fsx.TooLong(path) != nil { // else it does make them, which is slow on Windows
					g.MkdirAll(path) //nolint:errcheck // only the time counts
				}
				if made := time.Since(start); max(looked, made) > 2*time.Second {
					t.Errorf("%.20s, %d bytes: looked for %v, and to make it took %v", p, len(p), looked, made)
				}
			}
		})
	}
}

// In random folders full of links, a path has the target where the system finds the
// file, and a gate opens that one or nothing.
func TestAsTheSystem(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has other links for folders than for files")
	}
	rng := rand.New(rand.NewSource(1))
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	parts := []string{"d0", "d1", "e0", "f0", "f1", "l0", "l1", "l2", "l3", "l4", "nope", "..", "..", ".", ""}
	some := func(n int) string {
		p := parts[rng.Intn(len(parts))]
		for range rng.Intn(n) {
			p += "/" + parts[rng.Intn(len(parts))]
		}
		return p
	}
	dirs := []string{"ws", "ws/d0", "ws/d0/e0", "ws/d1", "out", "out/d0", "out/d1", "out/d1/e0"}
	there, opened := 0, 0
	for round := range 150 {
		root := filepath.Join(base, "deep/enough/for/the/dots", fmt.Sprint(round))
		var made []string
		for _, d := range dirs {
			if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
				t.Fatal(err)
			}
			for _, f := range []string{"f0", "f1"} {
				if err := os.WriteFile(filepath.Join(root, d, f), nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
		}
		for range 12 {
			link, to := dirs[rng.Intn(len(dirs))]+fmt.Sprintf("/l%d", rng.Intn(5)), some(4)
			if rng.Intn(4) == 0 {
				to = root + "/" + dirs[rng.Intn(len(dirs))] + "/" + to
			}
			switch err := os.Symlink(to, filepath.Join(root, link)); {
			case err == nil:
				made = append(made, link+" -> "+to)
			case !errors.Is(err, fs.ErrExist) && to != "":
				t.Skip("no symbolic links here:", err)
			}
		}
		ws := root + "/ws"
		for range 12 {
			named := ws + "/" + some(5)
			g := gate.Hold(t.Context(), ws, []gate.Access{{Kind: gate.Read, Path: named, Tree: rng.Intn(2) == 0}})
			a := g.Accesses()[0]
			if st, err := os.Stat(named); err == nil {
				there++
				real, err := os.Lstat(a.Target)
				if err != nil || !os.SameFile(st, real) || a.Inside != (a.Target == ws || strings.HasPrefix(a.Target, ws+"/")) {
					t.Fatalf("round %d: %s has the target %s, inside %v; links %q", round, named, a.Target, a.Inside, made)
				}
			}
			for i, path := range []string{named, ws + "/" + some(5), ws + "/" + some(5), ws + "/" + some(5)} {
				want, free := os.Stat(path)
				f, err := g.Open(path)
				if i == 0 && !sameReason(free, err) {
					t.Fatalf("round %d: %s: %v, and held to it %v; links %q", round, path, free, err, made)
				}
				if err != nil {
					continue
				}
				opened++
				got, err := f.Stat()
				f.Close()
				if free != nil || err != nil || !os.SameFile(want, got) {
					t.Fatalf("round %d: %s opens another file, or one that the system refuses (%v); links %q", round, path, free, made)
				}
				if at, err := filepath.EvalSymlinks(path); err != nil || at != a.Target && (!a.Tree || !strings.HasPrefix(at, strings.TrimSuffix(a.Target, "/")+"/")) {
					t.Fatalf("round %d: held to %s, %s opens %s (%v); links %q", round, a.Target, path, at, err, made)
				}
			}
		}
	}
	if there < 200 || opened < 200 {
		t.Errorf("only %d paths exist and %d were opened: this tests too little", there, opened)
	}
}

// The text of a link can be so long that the system does not take it with the folder
// before it. The link works all the same.
func TestLinkWithALongText(t *testing.T) {
	root := place(t)
	for _, n := range []int{100, 1000, 2000, 2030, 2036} {
		link := in(root, fmt.Sprint("long", n))
		if err := os.Symlink(strings.Repeat("./", n)+"../out/secret.txt", link); err != nil {
			t.Skip("no such links here:", err)
		}
		if _, err := os.Stat(link); err != nil {
			t.Skip("no such links here:", err)
		}
		if a := hold(root, gate.Read, link, false).Accesses()[0]; a.Inside || a.Target != filepath.Join(root, "out", "secret.txt") {
			t.Errorf("%d: target %s, inside %v", n, a.Target, a.Inside)
		}
		if b, err := hold(root, gate.Read, ".", true).ReadFile(link, 99); !errors.Is(err, gate.ErrRefused) {
			t.Errorf("%d: read %q, %v", n, b, err)
		}
	}
}

// Each link of a row can have a text as long as a path. In a deep folder, that is many
// slow looks: such a path leads nowhere, before it takes long.
func TestManyLinksWithLongTexts(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("elsewhere paths are shorter")
	}
	ws, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	deep := ws + strings.Repeat("/d", (3900-len(ws))/2)
	if err := os.MkdirAll(deep+"/x", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(deep+"/f", nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for l, row := range map[string]struct {
		texts  string
		inside bool
	}{"short": {strings.Repeat("x/../", 2), true}, "long": {strings.Repeat("x/../", 800), false}} {
		to := "f"
		for i := range 19 { // when a folder changes meanwhile, Linux can count links twice, up to 40
			name := fmt.Sprint(l, i)
			if err := os.Symlink(row.texts+to, deep+"/"+name); err != nil {
				t.Fatal(err)
			}
			to = name
		}
		if _, err := os.Stat(deep + "/" + to); err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		if a := hold(filepath.Dir(ws), gate.Read, deep+"/"+to, false).Accesses()[0]; a.Inside {
			t.Error("inside of a folder that is not there")
		}
		g := gate.Hold(t.Context(), ws, []gate.Access{{Kind: gate.Read, Path: deep + "/" + to}})
		if a := g.Accesses()[0]; a.Inside != row.inside {
			t.Errorf("%s texts: inside is %v", l, a.Inside)
		}
		if _, err := g.ReadFile(deep+"/"+to, 9); (err == nil) != row.inside {
			t.Errorf("%s texts: %v", l, err)
		}
		if d := time.Since(start); d > 5*time.Second {
			t.Errorf("%s texts: took %v", l, d)
		}
	}
	// One link that takes most of the looks, and then many that are a folder each.
	if err := errors.Join(os.Symlink(strings.Repeat("x/../", 800)+".", deep+"/big"), os.Symlink(".", deep+"/l")); err != nil {
		t.Fatal(err)
	}
	file := deep + "/big" + strings.Repeat("/l", 18) + "/f"
	start := time.Now()
	g := gate.Hold(t.Context(), ws, []gate.Access{{Kind: gate.Read, Path: file}})
	one := time.Since(start)
	if _, err := g.ReadFile(file, 9); err != nil {
		t.Error(err)
	}
	if d := time.Since(start) - one; d > 9*one {
		t.Errorf("one full look takes %v, and to open the file %v", one, d)
	}
}

// When the call is over, the gate does not go on looking, and lets nothing through.
func TestHoldEndsWithTheCall(t *testing.T) {
	root := place(t)
	ctx, stop := context.WithCancel(t.Context())
	stop()
	file := in(root, "a.txt")
	g := gate.Hold(ctx, filepath.Join(root, "ws"), []gate.Access{{Kind: gate.Read, Path: file}})
	if b, err := g.ReadFile(file, 99); !errors.Is(err, gate.ErrRefused) || len(g.Accesses()) > 0 {
		t.Errorf("read %q, %v; %d accesses", b, err, len(g.Accesses()))
	}
}

// A folder can have a path that is too long for the system, or a locked folder above it,
// and be reached by a shorter one. What cannot be looked at must not pass as a file
// that is yet to be made: here, it is a link that leads out.
func TestWhatCannotBeLookedAt(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has other limits")
	}
	refuse := func(t *testing.T, root, ws, link string) {
		t.Helper()
		if _, err := os.Stat(link + "/secret.txt"); err != nil {
			t.Skip("the system does not find it either:", err)
		}
		out := filepath.Join(root, "out", "secret.txt")
		for _, named := range []string{link, link + "/secret.txt", "."} {
			g := gate.Hold(t.Context(), ws, []gate.Access{{Kind: gate.Read, Path: named, Tree: true}, {Kind: gate.Write, Path: named, Tree: true}})
			if a := g.Accesses()[0]; named != "." && a.Inside && a.Target != out && a.Target != filepath.Dir(out) {
				t.Errorf("told that %.40s is inside", named)
			}
			for _, p := range []string{link + "/secret.txt", out} {
				if b, err := g.ReadFile(p, 99); err == nil && named == "." {
					t.Errorf("held to the folder, read %q", b)
				}
			}
			listed := 0
			err := g.Walk(t.Context(), link, fsx.WalkOptions{}, func(fsx.Entry) error { listed++; return nil })
			if err == nil || listed > 0 {
				t.Errorf("held to %.40s, %d files listed outside, %v", named, listed, err)
			}
			if err := g.WriteFile(link+"/secret.txt", nil, 0o600); err == nil {
				t.Errorf("held to %.40s, a file outside was written", named)
			}
		}
	}
	t.Run("too long", func(t *testing.T) {
		root := place(t)
		ws := filepath.Join(root, "ws")
		n := (3950 - len(ws)) / 201
		deep := strings.TrimSuffix(strings.Repeat(strings.Repeat("d", 200)+"/", n), "/")
		if err := os.MkdirAll(filepath.Join(ws, deep), 0o755); err != nil {
			t.Skip("no such folders here:", err)
		}
		if err := os.Symlink(deep, filepath.Join(ws, "short")); err != nil {
			t.Skip("no such links here:", err)
		}
		link := filepath.Join(ws, "short", strings.Repeat("l", 250))
		if err := os.Symlink(strings.Repeat("../", n+1)+"out", link); err != nil {
			t.Skip("no such links here:", err)
		}
		refuse(t, root, ws, link)
	})
	t.Run("locked", func(t *testing.T) {
		root := place(t)
		t.Chdir(filepath.Join(root, "ws"))
		if err := os.Chmod(root, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.Chmod(root, 0o700) }) //nolint:errcheck,gosec // TempDir says so if it cannot be removed
		if _, err := os.Lstat(root + "/ws"); err == nil {
			t.Skip("nothing is locked for this user")
		}
		if err := os.Symlink("sub/deep", "in"); err != nil {
			t.Fatal(err)
		}
		g := gate.Hold(t.Context(), ".", []gate.Access{{Kind: gate.Read, Path: "in", Tree: true}})
		if a := g.Accesses()[0]; a.Inside {
			t.Errorf("told that %s is inside", a.Target)
		}
		if err := g.Walk(t.Context(), "in", fsx.WalkOptions{}, func(fsx.Entry) error { return nil }); err == nil {
			t.Error("a folder was listed whose place is not known")
		}
	})
}

// The working folder can be gone. A path below it then leads nowhere.
func TestWithoutAWorkingFolder(t *testing.T) {
	gone := filepath.Join(t.TempDir(), "gone")
	if err := os.Mkdir(gone, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(gone)
	if err := os.Remove(gone); err != nil {
		t.Skip("the working folder cannot be removed here:", err)
	}
	for _, p := range []string{"a.txt", ".", "", "../a.txt", "a/b/c.txt"} { // held to it, nothing else is let through either
		g := gate.Hold(t.Context(), "", []gate.Access{{Kind: gate.Write, Path: p, Tree: true}})
		if _, err := g.Stat(filepath.Dir(gone)); !errors.Is(err, gate.ErrRefused) {
			t.Errorf("held to %q, the folder above can be read: %v", p, err)
		}
		if _, err := g.Open(p); err == nil {
			t.Errorf("%q was opened", p)
		}
	}
	if g := gate.Hold(t.Context(), "", []gate.Access{{Kind: gate.Read, Path: os.DevNull}}); g.Accesses()[0].Inside {
		t.Error("a path elsewhere is inside a folder that is gone")
	}
}
