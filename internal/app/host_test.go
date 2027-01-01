// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"image"
	"image/color"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"golang.org/x/net/websocket"

	"github.com/christiankakesa/kitnix/internal/app"
	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/exttool"
	"github.com/christiankakesa/kitnix/internal/gate"
	"github.com/christiankakesa/kitnix/internal/pdf/pdftest"
	"github.com/christiankakesa/kitnix/internal/psd/psdtest"
	"github.com/christiankakesa/kitnix/internal/testutil"
)

// Another program may import the commands. Neither that nor a call changes what
// belongs to the program: its logger, its folder and its environment.
func TestHostIsLeftAlone(t *testing.T) {
	if log.Writer() != os.Stderr {
		t.Error("importing the commands changed where the log goes")
	}
	t.Chdir(testutil.Sample(t))
	page, trailer := pdftest.Document([]pdftest.Page{{Content: pdftest.Text("Hello")}}, "")
	red := psdtest.Fill(image.Rect(0, 0, 4, 4), color.NRGBA{R: 255, A: 255})
	for name, data := range map[string][]byte{
		"a.pdf": page.Classic(trailer),
		"a.psd": psdtest.File(4, 4, []psdtest.Layer{{Name: "red", Image: red}}, red),
		"a.svg": []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="4" height="4"><rect width="4" height="4"/></svg>`),
	} {
		if err := os.WriteFile(name, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/page", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "hello") })
	mux.Handle("/echo", websocket.Server{Handler: func(c *websocket.Conn) { _, _ = io.Copy(c, c) }})
	web := httptest.NewServer(mux)
	defer web.Close()
	files := filepath.Join(testutil.RepoRoot(), "testdata")
	calls := map[string][]string{
		"read": {"main.go"}, "search": {"main"}, "tree": nil, "edit": {"main.go", "--old", "package main", "--new", "package app"},
		"diff": {"main.go", "main.go"}, "symbols": nil,
		"json": {filepath.Join(files, "data", "package.json"), ".name"}, "yaml": {filepath.Join(files, "data", "ci.yml"), "keys"},
		"csv": {filepath.Join(files, "data", "sales.csv"), ".[0]"}, "pdf": {"text", "a.pdf"},
		"http": {"get", web.URL + "/page"}, "ws": {"ws" + strings.TrimPrefix(web.URL, "http") + "/echo", "-s", "1", "--jq", "."},
		"img": {"resize", filepath.Join(files, "img", "plain.png"), "--max", "2", "-o", "small.webp"}, "psd": {"export", "a.psd", "-o", "layers.png"},
		"video": {"probe", filepath.Join(files, "img", "anim.gif")}, "audio": {"info", filepath.Join(files, "audio", "tone.wav")},
		"svg": {"render", "a.svg", "-o", "a.png"}, "run": {"go", "version"}, "eval": {"1+1"}, "doctor": nil,
	}
	writer, flags := log.Writer(), log.Flags()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	env := os.Environ()
	for _, c := range app.Registry().Commands() {
		if c.Name == "mcp" { // it serves the process it is started as
			continue
		}
		args, ok := calls[c.Name]
		if !ok {
			t.Errorf("no call for kx %s", c.Name)
			continue
		}
		// The call must get to the work of the command.
		want := core.ExitOK
		if _, err := exttool.Find(gate.Free(false), exttool.FFprobe); c.Name == "video" && err != nil {
			want = core.ExitToolMissing
		}
		if o := testutil.Exec(t, app.Registry(), "", append([]string{c.Name}, args...)...); o.Code != want {
			t.Errorf("kx %s: exit %d, want %d\n%s%s", c.Name, o.Code, want, o.Stdout, o.Stderr)
		}
		if log.Writer() != writer || log.Flags() != flags {
			t.Errorf("kx %s changed the logger", c.Name)
		}
		if now, err := os.Getwd(); err != nil || now != dir {
			t.Errorf("kx %s changed the folder to %s (%v)", c.Name, now, err)
		}
		if !slices.Equal(os.Environ(), env) {
			t.Errorf("kx %s changed the environment", c.Name)
		}
	}
}

// A panic in a goroutine ends the program, whoever called the command. So each
// goroutine of a command has core.Guard or a recover, or a comment that says why
// it needs none: "// no guard: ...". The test sees go, the Go of a WaitGroup and
// AfterFunc. It does not see what a library starts, nor whether all of the
// goroutine is under the guard: that is for the reader.
func TestGoroutinesAreGuarded(t *testing.T) {
	root := testutil.RepoRoot()
	// These are kx itself, not commands that another program imports.
	own := []string{"cli", "mcpserver", "script", "testutil"}
	found := 0
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if slices.Contains(own, d.Name()) || d.Name() == "testdata" || filepath.Dir(p) == root && d.Name() != "internal" && d.Name() != "kap" {
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		set := token.NewFileSet()
		f, err := parser.ParseFile(set, p, nil, parser.ParseComments)
		if err != nil {
			return err
		}
		ast.Inspect(f, func(n ast.Node) bool {
			if !starts(n) {
				return true
			}
			found++
			if !guarded(f, n) {
				t.Errorf("%s: a goroutine without core.Guard", set.Position(n.Pos()))
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if found < 10 {
		t.Errorf("only %d goroutines found", found)
	}
}

// A command that names --timeout in an error about it uses core.TimeErr. A host can end a call sooner,
// and a model that is told to raise --timeout then only waits for longer.
func TestTimeoutsSayWhatElseHelps(t *testing.T) {
	root, found := filepath.Join(testutil.RepoRoot(), "internal"), 0
	wrong := regexp.MustCompile(`core\.Errf\(core\.ExitTimeout,[^\n]*--timeout`)
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		found += strings.Count(string(b), "core.TimeErr(")
		if line := wrong.Find(b); line != nil {
			t.Errorf("%s: use core.TimeErr for %s", p, line)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if found < 9 {
		t.Errorf("only %d uses of core.TimeErr found", found)
	}
}

// starts reports whether n starts a goroutine.
func starts(n ast.Node) bool {
	switch n := n.(type) {
	case *ast.GoStmt:
		return true
	case *ast.CallExpr:
		s, ok := n.Fun.(*ast.SelectorExpr)
		return ok && (s.Sel.Name == "Go" || s.Sel.Name == "AfterFunc")
	}
	return false
}

// guarded reports whether the goroutine that start starts has a guard, or a
// comment. One that it starts itself needs its own.
func guarded(f *ast.File, start ast.Node) bool {
	var inner []ast.Node
	found := false
	ast.Inspect(start, func(n ast.Node) bool {
		if n != start && starts(n) {
			inner = append(inner, n)
			return false
		}
		if c, ok := n.(*ast.CallExpr); ok {
			switch fun := c.Fun.(type) {
			case *ast.Ident:
				found = found || fun.Name == "recover" || fun.Name == "Guard"
			case *ast.SelectorExpr:
				found = found || fun.Sel.Name == "Guard"
			}
		}
		return true
	})
	in := func(n ast.Node, c *ast.CommentGroup) bool { return c.Pos() > n.Pos() && c.Pos() < n.End() }
	for _, c := range f.Comments {
		if in(start, c) && !slices.ContainsFunc(inner, func(n ast.Node) bool { return in(n, c) }) {
			found = found || strings.HasPrefix(c.Text(), "no guard: ")
		}
	}
	return found
}
