// SPDX-License-Identifier: Apache-2.0

package gate_test

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/christiankakesa/kitnix/internal/fsx"
	"github.com/christiankakesa/kitnix/internal/gate"
)

// place makes a workspace ws with files and links, and things outside of it. It
// returns the path without links of the folder that holds both.
func place(t *testing.T) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"ws/sub/deep", "ws-old", "out/inner"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{"ws/a.txt", "ws/sub/b.txt", "ws/sub/deep/c.txt", "ws-old/a.txt", "out/secret.txt", "out/inner/key.txt"} {
		if err := os.WriteFile(filepath.Join(root, f), []byte(f), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for link, to := range map[string]string{
		"ws/sub/to-secret": "../../out/secret.txt", "ws/sub/to-a": "../a.txt", "ws/to-out": "../out",
		"ws/to-inner": "../out/inner", "ws/to-nothing": "../out/not-there", "ws/loop": "loop", "to-ws": "ws",
		"ws/sub/to-to-nothing": "../to-nothing",
	} {
		if err := os.Symlink(filepath.FromSlash(to), filepath.Join(root, link)); err != nil {
			t.Skip("no symbolic links here:", err)
		}
	}
	if err := os.Link(filepath.Join(root, "ws/a.txt"), filepath.Join(root, "out/hard.txt")); err != nil {
		t.Skip("no hard links here:", err)
	}
	return root
}

// hold is a gate for a call in ws that names one path.
func hold(root string, k gate.Kind, path string, tree bool) *gate.Gate {
	return gate.Hold(context.Background(), filepath.Join(root, "ws"), []gate.Access{{Kind: k, Given: path, Path: in(root, path), Tree: tree}})
}

// in is a path as a command opens it, for a call in ws. It is not cleaned.
func in(root, path string) string {
	if filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(root, "ws") + string(filepath.Separator) + filepath.FromSlash(path)
}

// byText skips a test of paths that go up from a link, where the system reads them
// another way.
func byText(t *testing.T, paths ...string) {
	t.Helper()
	if runtime.GOOS == "windows" && strings.Contains(strings.Join(paths, " "), "to-inner/..") {
		t.Skip("Windows goes by the text of a path")
	}
}

func TestOpen(t *testing.T) {
	root := place(t)
	for _, tt := range []struct {
		name string
		path string // what the call names
		tree bool
		open string
		ok   bool
	}{
		{"Open_the_file_named_is_let_through", "a.txt", false, "a.txt", true},
		{"Open_the_same_file_by_another_way", "a.txt", false, "sub/../a.txt", true},
		{"Open_the_same_file_by_a_link", "a.txt", false, "sub/to-a", true},
		{"Open_another_file_is_refused", "a.txt", false, "sub/b.txt", false},
		{"Open_a_file_beside_the_folder_is_refused", "sub", true, "a.txt", false},
		{"Open_a_file_far_below_the_folder", "sub", true, "sub/deep/c.txt", true},
		{"Open_a_file_in_a_folder_named_without_its_content", "sub", false, "sub/b.txt", false},
		{"Open_a_link_in_the_folder_that_leads_out", ".", true, "sub/to-secret", false},
		{"Open_a_link_in_the_folder_that_stays_in", ".", true, "sub/to-a", true},
		{"Open_a_file_behind_a_folder_link_that_leads_out", ".", true, "to-out/secret.txt", false},
		{"Open_a_path_up_from_a_folder_link", ".", true, "to-inner/../secret.txt", false},
		{"Open_a_folder_whose_name_starts_the_same", ".", true, "../ws-old/a.txt", false},
		{"Open_a_file_outside_that_is_named", "../out/secret.txt", false, "../out/secret.txt", true},
		{"Open_the_target_of_a_link_that_is_named", "sub/to-secret", false, "../out/secret.txt", true},
		{"Open_a_file_beside_the_target_of_a_link", "sub/to-secret", false, "../out/inner/key.txt", false},
		{"Open_another_name_of_the_same_file", "a.txt", false, "../out/hard.txt", true},
		{"Open_below_a_folder_link_that_is_named", "to-out", true, "to-out/inner/key.txt", true},
		{"Open_below_a_folder_named_by_a_link_above", filepath.Join(root, "to-ws", "sub"), true, "sub/b.txt", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			byText(t, tt.path, tt.open)
			f, err := hold(root, gate.Read, tt.path, tt.tree).Open(in(root, tt.open))
			if err == nil {
				f.Close()
			}
			if ok := err == nil; ok != tt.ok || !ok && !errors.Is(err, gate.ErrRefused) {
				t.Errorf("error %v, want let through: %v", err, tt.ok)
			}
		})
	}
}

// Whatever a call can do with a file, it cannot do with one that it did not name, and
// a call that only reads a file cannot change it. Nor can a call without a gate.
func TestEveryMethodAsks(t *testing.T) {
	root := place(t)
	a, b := in(root, "a.txt"), in(root, "sub/b.txt")
	folder := in(root, "sub")
	reads := map[string]func(g *gate.Gate, path string) error{
		"Open":         func(g *gate.Gate, p string) error { f, err := g.Open(p); f.Close(); return err },
		"ReadFile":     func(g *gate.Gate, p string) error { _, err := g.ReadFile(p, 99); return err },
		"Stat":         func(g *gate.Gate, p string) error { _, err := g.Stat(p); return err },
		"StatFound":    func(g *gate.Gate, p string) error { _, err := g.StatFound(p); return err },
		"Lstat":        func(g *gate.Gate, p string) error { _, err := g.Lstat(p); return err },
		"Readlink":     func(g *gate.Gate, p string) error { _, err := g.Readlink(p); return err },
		"EvalSymlinks": func(g *gate.Gate, p string) error { _, err := g.EvalSymlinks(p); return err },
		"RealPath":     func(g *gate.Gate, p string) error { _, err := g.RealPath(p); return err },
		"ReadDir":      func(g *gate.Gate, p string) error { _, err := g.ReadDir(filepath.Dir(p)); return err },
		"Walk": func(g *gate.Gate, p string) error {
			return g.Walk(t.Context(), filepath.Dir(p), fsx.WalkOptions{}, nil)
		},
		"WalkPair": func(g *gate.Gate, p string) error {
			return g.WalkPair(t.Context(), [2]string{filepath.Dir(p), filepath.Dir(p)}, fsx.PairOptions{}, nil)
		},
		"PlainRoot": func(g *gate.Gate, p string) error { _, err := g.PlainRoot(filepath.Dir(p)); return err },
		"PathFor":   func(g *gate.Gate, p string) error { _, err := g.PathFor(p); return err },
	}
	for _, name := range []string{"ReadDir", "Walk", "WalkPair"} {
		if err := reads[name](hold(root, gate.Read, "sub", false), b); !errors.Is(err, gate.ErrRefused) {
			t.Errorf("%s of a folder named without its content: %v", name, err)
		}
	}
	if _, err := hold(root, gate.Read, "sub", false).Stat(folder); err != nil {
		t.Errorf("Stat of that folder: %v", err)
	}
	writes := map[string]func(g *gate.Gate, path string) error{
		"Lock":      func(g *gate.Gate, p string) error { _, err := g.Lock(t.Context(), p); return err },
		"WriteFile": func(g *gate.Gate, p string) error { return g.WriteFile(p, nil, 0o600) },
		"WriteTogether": func(g *gate.Gate, p string) error {
			return g.WriteTogether([]fsx.File{{Path: a, Data: []byte("new")}, {Path: p, Data: []byte("new")}}, 0o600)
		},
		"Output":      func(g *gate.Gate, p string) error { _, _, err := g.Output(p, 0o600); return err },
		"Create":      func(g *gate.Gate, p string) error { _, err := g.Create(p); return err },
		"Overwrite":   func(g *gate.Gate, p string) error { f, err := g.Overwrite(p); f.Close(); return err },
		"MkdirAll":    func(g *gate.Gate, p string) error { return g.MkdirAll(filepath.Join(p, "d")) },
		"MakeFolders": func(g *gate.Gate, p string) error { _, err := g.MakeFolders(filepath.Join(p, "d")); return err },
		"Stage":       func(g *gate.Gate, p string) error { _, err := g.Stage(p, nil, 0o600); return err },
		"Rename from": func(g *gate.Gate, p string) error { return g.Rename(p, a) },
		"Rename to":   func(g *gate.Gate, p string) error { return g.Rename(a, p) },
		"Link from":   func(g *gate.Gate, p string) error { return g.Link(p, a) },
		"Link to":     func(g *gate.Gate, p string) error { return g.Link(a, p) },
		"Chmod":       func(g *gate.Gate, p string) error { return g.Chmod(p, 0o600) },
		"Remove":      func(g *gate.Gate, p string) error { return g.Remove(p) },
	}
	tested := []string{"Accesses", "Agreed", "Dir", "Links", "ReadOnly", "RemoveFolders", "Command", "Tool", "TempFolder", "TempLog", "Reach", "GoOn", "Held", "FindProgram", "IsProgram", "Environ"} // below, in program_test.go, network_test.go and environ_test.go
	for name := range reads {
		tested = append(tested, name)
	}
	for name := range writes {
		tested = append(tested, strings.Fields(name)[0])
	}
	for i, all := 0, reflect.TypeFor[*gate.Gate](); i < all.NumMethod(); i++ {
		if name := all.Method(i).Name; !slices.Contains(tested, name) {
			t.Errorf("Gate.%s has no test here", name)
		}
	}
	for name, call := range reads {
		if err := call(hold(root, gate.Write, "a.txt", false), b); !errors.Is(err, gate.ErrRefused) {
			t.Errorf("%s of another file: %v", name, err)
		}
		if err := call(nil, a); !errors.Is(err, gate.ErrRefused) {
			t.Errorf("%s without a gate: %v", name, err)
		}
	}
	for name, call := range writes {
		if err := call(hold(root, gate.Write, "a.txt", false), b); !errors.Is(err, gate.ErrRefused) {
			t.Errorf("%s of another file: %v", name, err)
		}
		if err := call(hold(root, gate.Read, ".", true), b); !errors.Is(err, gate.ErrRefused) {
			t.Errorf("%s of a file that is only read: %v", name, err)
		}
		if err := call(nil, a); !errors.Is(err, gate.ErrRefused) {
			t.Errorf("%s without a gate: %v", name, err)
		}
	}
	other := hold(root, gate.Read, "a.txt", false)
	if n := other.Links(b); n != 0 {
		t.Errorf("Links of another file: %d", n)
	}
	refused := 0
	other.Seen = func(_ gate.Kind, _ string, ok bool) {
		if !ok {
			refused++
		}
	}
	other.ReadOnly(b)
	other.RemoveFolders([]string{in(root, "sub/deep")})
	if refused != 2 {
		t.Errorf("ReadOnly and RemoveFolders of others: %d refused, want 2", refused)
	}
	var none *gate.Gate
	none.RemoveFolders([]string{in(root, "sub/deep")})
	for p, want := range map[string]string{a: "ws/a.txt", b: "ws/sub/b.txt"} {
		if got, err := os.ReadFile(p); err != nil || string(got) != want {
			t.Errorf("%s was changed: %q, %v", p, got, err)
		}
	}
}

// A file that is written brings its folders and temporary files, and no others.
func TestWrite(t *testing.T) {
	root := place(t)
	g := hold(root, gate.Write, "new/dir/n.txt", false)
	p := in(root, "new/dir/n.txt")
	made, err := g.MakeFolders(filepath.Dir(p))
	if err != nil || len(made) != 2 {
		t.Fatalf("made %q, %v", made, err)
	}
	tmp, err := g.Stage(p, []byte("text"), 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(g.Chmod(tmp, 0o640), g.Rename(tmp, p)); err != nil {
		t.Error(err)
	}
	if b, err := g.ReadFile(p, 99); err != nil || string(b) != "text" {
		t.Errorf("read back %q, %v", b, err)
	}
	if _, err := g.MakeFolders(in(root, "new/other")); !errors.Is(err, gate.ErrRefused) {
		t.Errorf("a folder that is not on the way: %v", err)
	}
	if err := g.Remove(filepath.Join(filepath.Dir(p), ".n.txt.kx-0123456789abcdef.tmp")); !errors.Is(err, gate.ErrRefused) {
		t.Errorf("a temporary file of another call: %v", err)
	}
	if err := g.WriteFile(filepath.Join(filepath.Dir(p), "m.txt"), nil, 0o600); !errors.Is(err, gate.ErrRefused) {
		t.Errorf("a file beside it: %v", err)
	}
	g.RemoveFolders(made)
	if _, err := os.Stat(p); err != nil {
		t.Errorf("RemoveFolders took the file along: %v", err)
	}
	if err := g.Remove(p); err != nil {
		t.Error(err)
	}
	if g.RemoveFolders(made); exists(made[0]) {
		t.Error("RemoveFolders left the folders")
	}
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// A file that may be written may not be reached to remove or replace another name:
// not the link that leads to it, nor a second name that it has.
func TestWriteOtherNames(t *testing.T) {
	root := place(t)
	g, tree := hold(root, gate.Write, "a.txt", false), hold(root, gate.Write, ".", true)
	a := in(root, "a.txt")
	for _, name := range []string{"sub/to-a", "../out/hard.txt"} {
		for call, err := range map[string]error{"Remove": g.Remove(in(root, name)), "Rename to": g.Rename(a, in(root, name)),
			"Rename from": g.Rename(in(root, name), a), "Link to": g.Link(a, in(root, name)), "Create": closed(g.Create(in(root, name)))} {
			if !errors.Is(err, gate.ErrRefused) {
				t.Errorf("%s %s: %v", call, name, err)
			}
		}
	}
	if err := g.WriteFile(in(root, "../out/hard.txt"), nil, 0o600); !errors.Is(err, gate.ErrRefused) {
		t.Errorf("WriteFile to another name of the file: %v", err)
	}
	// In a folder that may be written, a link that leads out can be removed, not used.
	out := in(root, "sub/to-secret")
	for call, err := range map[string]error{"Chmod": tree.Chmod(out, 0o644), "WriteFile": tree.WriteFile(out, nil, 0o600), "Link from": tree.Link(out, in(root, "new"))} {
		if !errors.Is(err, gate.ErrRefused) {
			t.Errorf("%s of a link that leads out: %v", call, err)
		}
	}
	if err := tree.Remove(out); err != nil || exists(out) {
		t.Errorf("Remove of a link in the folder: %v", err)
	}
	for p, want := range map[string]string{"ws/a.txt": "ws/a.txt", "out/hard.txt": "ws/a.txt", "out/secret.txt": "out/secret.txt"} {
		if b, err := os.ReadFile(filepath.Join(root, p)); err != nil || string(b) != want {
			t.Errorf("%s: %q, %v", p, b, err)
		}
	}
}

func closed(f *os.File, err error) error {
	if err == nil {
		err = f.Close()
	}
	return err
}

// Up from a link is another folder than the text says. Temporary files and new folders
// belong beside the target, and nothing is made for a path that leads nowhere.
func TestWriteUp(t *testing.T) {
	byText(t, "to-inner/..")
	root := place(t)
	p := in(root, "to-inner/../new/n.txt")
	if err := hold(root, gate.Write, p, false).WriteFile(p, []byte("text"), 0o600); err != nil || !exists(filepath.Join(root, "out/new/n.txt")) || exists(in(root, "new")) {
		t.Errorf("WriteFile: %v; in ws: %v", err, exists(in(root, "new")))
	}
	p = in(root, "to-inner/../new2/n.txt")
	if err := hold(root, gate.Write, p, false).WriteTogether([]fsx.File{{Path: p}}, 0o600); err != nil || !exists(filepath.Join(root, "out/new2/n.txt")) || exists(in(root, "new2")) {
		t.Errorf("WriteTogether: %v; in ws: %v", err, exists(in(root, "new2")))
	}
	p = in(root, "to-inner/../n.txt")
	if tmp, err := hold(root, gate.Write, p, false).Stage(p, nil, 0o600); err != nil || filepath.Dir(tmp) != filepath.Join(root, "out") {
		t.Errorf("Stage: %s, %v", tmp, err)
	}
	for _, p := range []string{"nope/../n.txt", "../out/planted/deep/../../../ws/n.txt", "a.txt/../n.txt", "to-nothing/../n.txt"} {
		g := hold(root, gate.Write, p, false)
		dir, _ := fsx.Split(in(root, p))
		_, made := g.MakeFolders(dir)
		for call, err := range map[string]error{"MkdirAll": g.MkdirAll(dir), "MakeFolders": made, "Create": closed(g.Create(in(root, p)))} {
			if err == nil || errors.Is(err, gate.ErrRefused) {
				t.Errorf("%s for %s: %v, want the error of the system", call, p, err)
			}
		}
	}
	g := hold(root, gate.Write, "to-nothing/n.txt", false)
	_, made := g.MakeFolders(in(root, "to-nothing"))
	if err := g.MkdirAll(in(root, "to-nothing")); err == nil || made == nil {
		t.Errorf("a folder in the place of a link to nothing: %v, %v", err, made)
	}
	if err := os.Symlink("nowhere", filepath.Join(root, "out/inner/dangles")); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"to-nothing/n.txt", "to-nothing/a/n.txt", "sub/to-to-nothing/n.txt", "to-inner/dangles/n.txt", "to-inner/../inner/dangles/n.txt"} {
		n := in(root, p)
		one, both := hold(root, gate.Write, p, false), hold(root, gate.Write, ".", true)
		for call, err := range map[string]error{"WriteFile": one.WriteFile(n, nil, 0o600), "WriteTogether": one.WriteTogether([]fsx.File{{Path: n}}, 0o600),
			"WriteFile, free": gate.Free(false).WriteFile(n, nil, 0o600), "WriteFile in a folder": both.WriteFile(n, nil, 0o600)} {
			if strings.HasSuffix(call, "free") && strings.Contains(p, "..") {
				continue // it goes by the text for some steps
			}
			if err == nil || strings.Contains(err.Error(), "is a link to nothing") == errors.Is(err, gate.ErrRefused) {
				t.Errorf("%s of %s: %v", call, p, err)
			} else if strings.Contains(err.Error(), filepath.ToSlash(filepath.Join(root, "out"))) {
				t.Errorf("%s of %s names a place that the call did not: %v", call, p, err)
			}
			var pe *fs.PathError
			if strings.HasPrefix(call, "WriteTogether") && (!errors.As(err, &pe) || pe.Path != n) {
				t.Errorf("%s of %s names another file: %v", call, p, err)
			}
		}
	}
	p = "to-inner/dangles"
	if _, err := hold(root, gate.Write, p+"/n.txt", false).MakeFolders(in(root, p)); err == nil || !strings.Contains(err.Error(), "the folder "+filepath.ToSlash(in(root, p))+" is a link to nothing") {
		t.Errorf("MakeFolders: %v", err)
	}
	t.Chdir(filepath.Join(root, "ws"))
	if err := gate.Free(false).WriteFile("to-nothing/n.txt", nil, 0o600); err == nil || !strings.HasSuffix(err.Error(), ": the folder to-nothing is a link to nothing") {
		t.Errorf("WriteFile of a gate that lets all through: %v", err)
	}
	for _, p := range []string{"ws/nope", "ws/n.txt", "out/planted", "out/not-there", "out/inner/nowhere"} {
		if exists(filepath.Join(root, p)) {
			t.Errorf("%s was made", p)
		}
	}
}

// What the system says to a path, a gate that holds says, too.
func TestOddPaths(t *testing.T) {
	root := place(t)
	for _, p := range []string{"a.txt/", "a.txt/.", "a.txt/x", "nope/../a.txt", "a.txt/../a.txt", "sub/../a.txt", "sub/", "sub/.", "loop", "loop/../a.txt",
		"to-nothing", "to-nothing/", "to-nothing/x", "to-out/", "nope", "", "sub//b.txt", "./a.txt"} {
		path := in(root, p)
		_, free := gate.Free(false).Stat(path)
		_, held := hold(root, gate.Read, p, true).Stat(path)
		if (free == nil) != (held == nil) || free != nil && !sameReason(free, held) {
			t.Errorf("%q: %v, and held to it %v", p, free, held)
		}
	}
	// With a slash, a link is the folder that it leads to.
	if st, err := hold(root, gate.Read, ".", true).Lstat(in(root, "to-out/")); !errors.Is(err, gate.ErrRefused) {
		t.Errorf("Lstat of a folder outside: %v, %v", st, err)
	}
	if st, err := hold(root, gate.Read, ".", true).Lstat(in(root, "to-out")); err != nil || st.Mode()&fs.ModeSymlink == 0 {
		t.Errorf("Lstat of the link: %v, %v", st, err)
	}
	if st, err := hold(root, gate.Read, "sub/to-secret", false).Lstat(in(root, "sub/to-secret")); err != nil || st.Mode()&fs.ModeSymlink == 0 {
		t.Errorf("Lstat of a link that is named: %v, %v", st, err)
	}
	if st, err := hold(root, gate.Write, "loop", false).Lstat(in(root, "loop")); err != nil || st.Mode()&fs.ModeSymlink == 0 {
		t.Errorf("Lstat of a link to nowhere that is named: %v, %v", st, err)
	}
	if err := os.Symlink("nope/../../out", in(root, "to-nowhere")); err != nil {
		t.Fatal(err)
	}
	if st, err := hold(root, gate.Write, "to-nowhere", false).Lstat(in(root, "to-nowhere")); err != nil || st.Mode()&fs.ModeSymlink == 0 {
		t.Errorf("Lstat of a link up from nothing that is named: %v, %v", st, err)
	}
	if st, err := hold(root, gate.Read, "a.txt", false).Lstat(in(root, "to-nowhere")); !errors.Is(err, gate.ErrRefused) {
		t.Errorf("Lstat of a link to nowhere that is not named: %v, %v", st, err)
	}
	// Up from a folder that the gate knows already is not below it.
	if err := errors.Join(os.Mkdir(in(root, "../out/deep"), 0o755), os.WriteFile(in(root, "../out/deep/n.txt"), nil, 0o600), os.Symlink("../out/deep", in(root, "to-deep"))); err != nil {
		t.Fatal(err)
	}
	g := hold(root, gate.Read, "to-deep", true)
	if _, err := g.ReadFile(in(root, "to-deep/n.txt"), 99); err != nil {
		t.Error(err)
	}
	if runtime.GOOS != "windows" { // there, to-deep/.. is the folder that holds the link
		if b, err := g.ReadFile(in(root, "to-deep/../secret.txt"), 99); !errors.Is(err, gate.ErrRefused) {
			t.Errorf("read %q, %v", b, err)
		}
	}
}

func sameReason(a, b error) bool {
	var x, y *fs.PathError
	if runtime.GOOS == "windows" || a == nil && b == nil { // it has several for what is not there
		return true
	}
	return errors.As(a, &x) && errors.As(b, &y) && x.Err == y.Err //nolint:errorlint // the very same is meant
}

// A link to nothing leads somewhere once the folder is there. What was allowed as
// inside must not end up there.
func TestLinkToNothingComesAlive(t *testing.T) {
	root := place(t)
	ws := filepath.Join(root, "ws")
	g := gate.Hold(t.Context(), ws, []gate.Access{{Kind: gate.Write, Path: in(root, "../out/not-there/n.txt")}, {Kind: gate.Write, Path: in(root, "to-nothing/m.txt")}})
	for _, a := range g.Accesses() {
		if a.Inside {
			t.Errorf("%s is said to be inside", a.Target)
		}
	}
	g = hold(root, gate.Write, ".", true)
	if _, err := g.Lstat(in(root, "to-nothing/m.txt")); !errors.Is(err, gate.ErrRefused) {
		t.Errorf("before the folder is there: %v", err)
	}
	if err := os.Mkdir(filepath.Join(root, "out/not-there"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := closed(g.Create(in(root, "to-nothing/m.txt"))); !errors.Is(err, gate.ErrRefused) {
		t.Errorf("after it: %v", err)
	}
	// So does a folder that was not there, when another program makes a link of its name.
	if err := os.Symlink("new", in(root, "to-new")); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"new/m.txt", "to-new/m.txt"} {
		if _, err := g.Lstat(in(root, p)); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s, in a folder that is not there: %v", p, err)
		}
	}
	if err := os.Symlink("../out", in(root, "new")); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"new/m.txt", "to-new/m.txt"} {
		if err := closed(g.Create(in(root, p))); !errors.Is(err, gate.ErrRefused) {
			t.Errorf("%s, behind the new link: %v", p, err)
		}
	}
}

func TestWorkingFolderLeadsNowhere(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows goes by the text of a path")
	}
	root := place(t)
	for _, dir := range []string{"nope/..", "a.txt/..", "loop"} {
		g := gate.Hold(t.Context(), in(root, dir), []gate.Access{{Kind: gate.Read, Path: in(root, "a.txt")}})
		if a := g.Accesses()[0]; a.Inside {
			t.Errorf("%s is said to be inside of %s", a.Target, dir)
		}
	}
}

func TestAccesses(t *testing.T) {
	root := place(t)
	abs := func(p string) string { return filepath.Join(root, filepath.FromSlash(p)) }
	for _, tt := range []struct {
		name, path   string
		target       string
		inside, tree bool
	}{
		{"Accesses_file_in_the_folder", "a.txt", abs("ws/a.txt"), true, false},
		{"Accesses_working_folder", ".", abs("ws"), true, true},
		{"Accesses_dots_lead_out", "../out/secret.txt", abs("out/secret.txt"), false, false},
		{"Accesses_absolute_path_outside", abs("ws-old/a.txt"), abs("ws-old/a.txt"), false, false},
		{"Accesses_absolute_path_inside_by_a_link", abs("to-ws/a.txt"), abs("ws/a.txt"), true, false},
		{"Accesses_link_that_leads_out", "sub/to-secret", abs("out/secret.txt"), false, false},
		{"Accesses_folder_link_that_leads_out", "to-out", abs("out"), false, true},
		{"Accesses_up_from_a_link", "to-inner/../secret.txt", abs("out/secret.txt"), false, false},
		{"Accesses_new_file_has_the_target_of_its_folder", "to-out/new/n.txt", abs("out/new/n.txt"), false, true},
		{"Accesses_new_file_up_from_a_link", "to-inner/../n.txt", abs("out/n.txt"), false, true},
		{"Accesses_new_file_with_a_slash", "new/", abs("ws/new"), true, true},
		{"Accesses_link_to_nothing_is_where_it_leads", "to-nothing", abs("out/not-there"), false, true},
		{"Accesses_below_a_link_to_nothing", "to-nothing/n.txt", abs("out/not-there/n.txt"), false, true},
		{"Accesses_links_to_nothing_one_after_the_other", "sub/to-to-nothing", abs("out/not-there"), false, true},
		{"Accesses_up_from_nothing", "nope/../../out/n.txt", abs("out/n.txt"), false, true},
		{"Accesses_link_to_itself_is_not_said_to_be_inside", "loop", abs("ws/loop"), false, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			byText(t, tt.path)
			list := hold(root, gate.Read, tt.path, true).Accesses()
			if len(list) != 1 {
				t.Fatalf("%d accesses", len(list))
			}
			if a := list[0]; a.Target != tt.target || a.Inside != tt.inside || a.Tree != tt.tree {
				t.Errorf("target %s, inside %v, tree %v; want %s, %v, %v", a.Target, a.Inside, a.Tree, tt.target, tt.inside, tt.tree)
			}
		})
	}
	twice := []gate.Access{{Kind: gate.Read, Path: abs("ws/a.txt")}, {Kind: gate.Read, Path: abs("to-ws/a.txt")}, {Kind: gate.Write, Path: abs("ws/a.txt")}}
	if list := gate.Hold(t.Context(), abs("ws"), twice).Accesses(); len(list) != 2 {
		t.Errorf("the same file twice, and once to write: %d accesses, want 2", len(list))
	}
}

// Where case does not count, another case is the same file.
func TestCase(t *testing.T) {
	root := place(t)
	if _, err := os.Stat(filepath.Join(root, "WS", "A.TXT")); err != nil {
		t.Skip("case counts here")
	}
	g := gate.Hold(t.Context(), filepath.Join(root, "ws"), []gate.Access{{Kind: gate.Read, Path: filepath.Join(root, "WS", "SUB"), Tree: true}})
	if !g.Accesses()[0].Inside {
		t.Error("a folder of the working folder, by another case, is not inside")
	}
	if _, err := g.Stat(filepath.Join(root, "ws", "sub", "B.txt")); err != nil {
		t.Error(err)
	}
}

// A link in /proc can say a path that is that of another file.
func TestProc(t *testing.T) {
	dir := t.TempDir()
	f, err := os.Create(filepath.Join(dir, "f"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := os.Remove(f.Name()); err != nil {
		t.Skip("an open file cannot be removed here:", err)
	}
	link := fmt.Sprintf("/proc/self/fd/%d", f.Fd())
	to, err := os.Readlink(link)
	if err != nil {
		t.Skip("no such links here:", err)
	}
	if err := os.WriteFile(to, nil, 0o600); err != nil { // "f (deleted)"
		t.Fatal(err)
	}
	by := filepath.Join(dir, "by-another-link")
	if err := os.Symlink(link, by); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{link, by} {
		if a := gate.Hold(t.Context(), dir, []gate.Access{{Kind: gate.Read, Path: p}}).Accesses()[0]; a.Inside {
			t.Errorf("%s: a removed file is said to be %s", p, a.Target)
		}
	}
	if _, err := gate.Hold(t.Context(), dir, []gate.Access{{Kind: gate.Read, Path: dir, Tree: true}}).ReadFile(by, 99); !errors.Is(err, gate.ErrRefused) {
		t.Errorf("a removed file by a link in the folder: %v", err)
	}
	named := gate.Hold(t.Context(), dir, []gate.Access{{Kind: gate.Read, Path: by}})
	if _, err := named.ReadFile(by, 99); err != nil {
		t.Errorf("the link that is named: %v", err)
	}
}

func TestMissing(t *testing.T) {
	root := place(t)
	for _, tt := range []struct {
		name string
		gate *gate.Gate
		path string
		want string // one of the names
	}{
		{"Names_in_the_working_folder", hold(root, gate.Read, "b.tx", false), "b.tx", "a.txt"},
		{"Names_outside_are_not_told", hold(root, gate.Read, "../out/secre", false), "../out/secre", ""},
		{"Names_outside_in_a_folder_that_may_be_listed", gate.Hold(t.Context(), filepath.Join(root, "ws"), []gate.Access{
			{Kind: gate.Read, Path: filepath.Join(root, "out"), Tree: true}}), "../out/secre", "secret.txt"},
		{"Names_of_a_gate_that_lets_all_through", gate.Free(false), "../out/secre", "secret.txt"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := tt.gate.Stat(in(root, tt.path))
			var missing *gate.Missing
			if !errors.As(err, &missing) || !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("error %v", err)
			}
			if names := missing.Names(); tt.want == "" && len(names) > 0 || tt.want != "" && !slices.Contains(names, tt.want) {
				t.Errorf("names %q, want %q among them", names, tt.want)
			}
		})
	}
}

// The path of an error is the one that the command gave, not the one that was opened.
func TestWriteTogether(t *testing.T) {
	root := place(t)
	if err := os.Symlink("sub", in(root, "to-sub")); err != nil {
		t.Skip("no symbolic links here:", err)
	}
	g := hold(root, gate.Write, "sub", true)
	file := func(p string) fsx.File { return fsx.File{Path: in(root, p), Data: []byte("new")} }
	if err := g.WriteTogether([]fsx.File{file("to-sub/b.txt"), file("to-sub/deep/new.txt")}, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"sub/b.txt", "sub/deep/new.txt"} {
		if b, err := os.ReadFile(in(root, p)); err != nil || string(b) != "new" {
			t.Errorf("%s: %q, %v", p, b, err)
		}
	}
	var pe *fs.PathError
	if err := g.WriteTogether([]fsx.File{file("sub/n.txt"), file("to-sub/n.txt")}, 0o600); !errors.Is(err, fs.ErrExist) || !errors.As(err, &pe) || pe.Path != in(root, "to-sub/n.txt") {
		t.Errorf("one file twice: %v", err)
	}
	if _, err := os.Stat(in(root, "sub/n.txt")); err == nil {
		t.Error("one of two files was written")
	}
}
