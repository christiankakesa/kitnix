// SPDX-License-Identifier: Apache-2.0

package spy_test

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/diff"
	"github.com/christiankakesa/kitnix/internal/search"
	"github.com/christiankakesa/kitnix/internal/symbols"
	"github.com/christiankakesa/kitnix/internal/tree"
	"github.com/christiankakesa/kitnix/kap"
	"github.com/christiankakesa/kitnix/kap/files"
	kapsymbols "github.com/christiankakesa/kitnix/kap/symbols"
	"github.com/christiankakesa/kitnix/kap/testdata/spy"
)

var server string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "spy")
	if err == nil {
		dir, err = filepath.EvalSymlinks(dir)
	}
	if err != nil {
		panic(err)
	}
	spy.Net = filepath.Join(dir, "net")
	server = filepath.Join(spy.Net, "server", "share")
	code := m.Run()
	os.RemoveAll(dir) //nolint:errcheck // it is a temporary one
	os.Exit(code)
}

// repo is a folder with repo/ws, where the calls are made, repo/ws2 and repo/other. links are
// made in it, by name; what they lead to can have SERVER in it, and WS for the folder of the calls.
func repo(t *testing.T, links map[string]string) (root, ws string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{"repo/ws/a.go": "package a\n\n// TODO: more\n", "repo/ws/sub/b.go": "package b\n\n// TODO b\n", "repo/ws2/a.go": "package a\n", "repo/other/near": "// TODO\n", "repo/other/d/b.go": "package d\n"} {
		p := filepath.Join(root, name)
		if err := errors.Join(os.MkdirAll(filepath.Dir(p), 0o755), os.WriteFile(p, []byte(text), 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	for name, to := range links {
		p := filepath.Join(root, "repo", name)
		if err := errors.Join(os.MkdirAll(filepath.Dir(p), 0o755), os.Symlink(strings.NewReplacer("SERVER", server, "WS", filepath.Join(root, "repo", "ws")).Replace(to), p)); err != nil {
			t.Fatal(err)
		}
	}
	return root, filepath.Join(root, "repo", "ws")
}

func box(t *testing.T, ws string, check func(context.Context, kap.Call) error) *kap.Box {
	t.Helper()
	b, err := kap.New(kap.Options{Dir: ws, Check: check}, files.All(), kapsymbols.All())
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// chain has n links, one to the next. The last one leads to the other computer.
func chain(n int) map[string]string {
	links := map[string]string{"ws/c1": "SERVER/a.go"}
	for i := 2; i <= n; i++ {
		links[fmt.Sprintf("ws/c%d", i)] = fmt.Sprintf("c%d", i-1)
	}
	return links
}

// dots lead to ws/near on Windows, and to other/near on Linux, as x is a link. With behind, the
// link is found behind a junction: then it starts from there. to is for ws/near.
func dots(link, to string) map[string]string {
	return map[string]string{"ws/x": "../other/d", link: "x/../near", "ws/near": to}
}

func behind(link, to string) map[string]string {
	return map[string]string{"ws/junction": "WS/../other/d", "other/d/" + link: "../near", "ws/near": to}
}

// A path that the call names is told, and nothing is asked before the host has agreed.
func TestNamed(t *testing.T) {
	type named struct {
		path  string
		links map[string]string
	}
	paths := map[string]named{
		"path":               {server + "/a.go", nil},
		"server alone":       {filepath.Dir(server), nil},
		"link":               {"l", map[string]string{"ws/l": "SERVER/a.go"}},
		"link to a link":     {"l", map[string]string{"ws/l": "l1", "ws/l1": "SERVER/a.go"}},
		"below a link":       {"l/x/a.go", map[string]string{"ws/l": "SERVER"}},
		"up from a link":     {"l/../a.go", map[string]string{"ws/l": "SERVER/x"}},
		"link up from one":   {"l/a.go", map[string]string{"ws/l": "sub/l1/../z", "ws/sub/l1": "SERVER/x"}},
		"link after nothing": {"l/a.go", map[string]string{"ws/l": "nope/../l1", "ws/l1": "SERVER/x"}},
		"new below links":    {"l/new/a.go", map[string]string{"ws/l": "l1", "ws/l1": "SERVER"}},
	}
	for name, more := range map[string]named{
		"dots by the text":               {"l", dots("ws/l", "SERVER/a.go")},
		"behind a junction":              {"junction/l", behind("l", "SERVER/a.go")},
		"junction to a link":             {"junction/a.go", map[string]string{"ws/junction": "WS/l", "ws/l": "SERVER"}},
		"behind a junction and a link":   {"junction/l", map[string]string{"ws/junction": "WS/l", "ws/l": "../other/d", "other/d/l": "../l1", "other/l1": "SERVER/a.go"}},
		"behind a junction to another":   {"junction/l", map[string]string{"ws/junction": "WS/../other/junction", "other/junction": "WS/../other/d", "other/d/l": "../l1", "ws/l1": "SERVER/a.go"}},
		"name with a dot":                {"l", map[string]string{"ws/l": "near.", "ws/near": "a.go", "ws/near.": "SERVER/a.go"}},
		"folder with a dot":              {"l/a.go", map[string]string{"ws/l": "near.", "ws/near": "sub", "ws/near.": "SERVER"}},
		"folder with a space":            {"near /a.go", map[string]string{"ws/near": "sub", "ws/near ": "SERVER"}},
		"what comes after a bad link":    {"junction/l/a.go", map[string]string{"ws/junction": "WS/c1/l", "ws/c1": "c1", "ws/l": "SERVER"}},
		"what comes after a bad name":    {"junction/l/a.go", map[string]string{"ws/junction": "WS/" + strings.Repeat("x", 300), "ws/l": "SERVER"}},
		"what comes after a file":        {"junction/l/a.go", map[string]string{"ws/junction": "WS/a.go/l", "ws/l": "SERVER"}},
		"many links, and then a folder":  {"c41/q/r.go", chain(41)},
		"more links, and then a folder":  {"c42/q/r.go", chain(42)},
		"many links, and a path in them": {"mid", merged(chain(41), map[string]string{"ws/mid": "c40/q/r.go"})},
	} {
		paths[name] = more
	}
	for _, n := range []int{39, 40, 41, 42, 62} {
		paths[fmt.Sprint(n, " links")] = named{fmt.Sprint("c", n), chain(n)}
	}
	for name, tt := range paths {
		for _, call := range [][2]string{
			{"read", `{"file": "P"}`}, {"search", `{"pattern": "TODO", "path": "P"}`}, {"tree", `{"path": "P"}`}, {"symbols", `{"path": "P"}`},
			{"diff", `{"a": "a.go", "b": "P"}`}, {"edit", `{"file": "P", "old": "TODO", "new": "x"}`}, {"edit", `{"file": "P", "create": true, "new": "x"}`},
			{"edit", `{"file": "a.go", "old": "TODO", "new_file": "P"}`}, {"edit", `{"edits": "@@@ create P\nx\n"}`}, {"edit", `{"edits": "@@@ create P/../q\nx\n"}`},
		} {
			_, ws := repo(t, tt.links)
			spy.Asked()
			told := ""
			res := box(t, ws, func(_ context.Context, c kap.Call) error {
				told = fmt.Sprintf("%+v", c.Access)
				return errors.New("no")
			}).Do(t.Context(), call[0], []byte(strings.ReplaceAll(call[1], "P", tt.path)))
			if asked := spy.Asked(); len(asked) > 0 || res.Exit != 4 {
				t.Errorf("%s, %s: exit %d, %d looks, such as %.90q; told %.300s", name, call, res.Exit, len(asked), asked[:min(1, len(asked))], told)
			}
		}
	}

	// When the host agrees, the call goes there. This also shows that a look is noted.
	_, ws := repo(t, merged(dots("ws/dots", "SERVER/a.go"), behind("l", "SERVER/a.go"), map[string]string{"ws/l": "SERVER/a.go", "ws/junction-far": "WS/far", "ws/far": "SERVER"}))
	for _, path := range []string{"l", server + "/a.go", "dots", "junction/l", "junction-far/a.go"} {
		b := box(t, ws, func(_ context.Context, c kap.Call) error {
			if len(c.Access) != 1 || c.Access[0].Target != server+"/a.go" || c.Access[0].Inside {
				t.Errorf("%s: told %+v", path, c.Access)
			}
			return nil
		})
		spy.Asked()
		if b.Do(t.Context(), "read", []byte(`{"file": "`+path+`"}`)); len(spy.Asked()) == 0 {
			t.Errorf("%s: it was agreed, and nobody has looked", path)
		}
	}
}

// To compare, diff looks at what it finds in two places.
func TestDiff(t *testing.T) {
	kx := core.NewRegistry(diff.Command())
	for name, tt := range map[string]struct {
		links map[string]string
		a, b  string
		exit  int
		want  string
	}{
		"a file and a folder":     {map[string]string{"ws2/b.go": "SERVER/a.go"}, "sub/b.go", "../ws2", 2, "compare two files"},
		"a folder and a file":     {map[string]string{"ws2/b.go": "SERVER/a.go"}, "../ws2", "sub/b.go", 2, "compare two files"},
		"with a near file":        {map[string]string{"ws2/b.go": "a.go"}, "sub/b.go", "../ws2", 2, "kx diff sub/b.go ../ws2/b.go"},
		"the same junctions":      {map[string]string{"ws/junction": "WS/.l", "ws/.l": "SERVER", "ws2/junction": "WS/.l"}, ".", "../ws2", 1, "a.go"},
		"two junctions":           {map[string]string{"ws/junction": "WS/.l", "ws/.l": "SERVER", "ws2/junction": "WS/sub"}, ".", "../ws2", 1, "links to"},
		"a junction and a folder": {map[string]string{"ws/junction": "WS/.l", "ws/.l": "SERVER", "ws2/junction/l": "SERVER"}, ".", "../ws2", 1, "junction"},
	} {
		_, ws := repo(t, tt.links)
		b := box(t, ws, func(context.Context, kap.Call) error { return nil })
		spy.Asked()
		res := b.Do(t.Context(), "diff", []byte(fmt.Sprintf(`{"a": %q, "b": %q}`, tt.a, tt.b)))
		if asked := spy.Asked(); len(asked) > 0 || res.Exit != tt.exit {
			t.Errorf("kap, %s: exit %d, %q: %s", name, res.Exit, asked, res.Text)
		}
		o := core.Exec(t.Context(), kx, []string{"diff", tt.a, tt.b}, core.Env{Dir: ws})
		if asked := spy.Asked(); len(asked) > 0 || o.Code != tt.exit || !strings.Contains(o.Stdout+o.Stderr, tt.want) {
			t.Errorf("kx, %s: exit %d, %q: %s%s", name, o.Code, asked, o.Stdout, o.Stderr)
		}
	}
}

// There is a limit for the folders that are gone through, too. Behind it nobody looks.
func TestFar(t *testing.T) {
	deep := ".deep/" + strings.Repeat("d/", 119)
	links := map[string]string{"ws/junction": "WS", "ws/l.go": "WS/" + deep + "1"}
	for i := 1; i < 36; i++ { // less than the limit for links
		links["ws/"+deep+fmt.Sprint(i)] = "WS/" + deep + fmt.Sprint(i+1)
	}
	links["ws/"+deep+"36"] = "SERVER/a.go"
	_, ws := repo(t, links)
	refused := box(t, ws, func(context.Context, kap.Call) error { return errors.New("no") })
	agreed := box(t, ws, func(context.Context, kap.Call) error { return nil })
	spy.Asked()
	for name, call := range map[string]func() int{
		"named":             func() int { return refused.Do(t.Context(), "read", []byte(`{"file": "l.go"}`)).Exit - 4 },
		"behind a junction": func() int { return refused.Do(t.Context(), "read", []byte(`{"file": "junction/l.go"}`)).Exit - 4 },
		"found by kap":      func() int { return agreed.Do(t.Context(), "search", []byte(`{"pattern": "TODO"}`)).Exit },
		"found by kx": func() int {
			return core.Exec(t.Context(), core.NewRegistry(search.Command()), []string{"search", "TODO"}, core.Env{Dir: ws}).Code
		},
	} {
		if exit, asked := call(), spy.Asked(); exit != 0 || len(asked) > 0 {
			t.Errorf("%s: exit off by %d, %d looks, such as %.90q", name, exit, len(asked), asked[:min(1, len(asked))])
		}
	}
}

func merged(all ...map[string]string) map[string]string {
	links := map[string]string{}
	for _, m := range all {
		maps.Copy(links, m)
	}
	return links
}

// Nobody has named a link that is found on the way. This is true for kx, too.
func TestFound(t *testing.T) {
	kx := core.NewRegistry(search.Command(), tree.Command(), symbols.Command(), diff.Command())
	for name, links := range map[string]map[string]string{
		"file":                         {"ws/l.go": "SERVER/a.go"},
		"folder":                       {"ws/l": "SERVER"},
		"link to a link":               {"ws/l.go": ".l1", "ws/.l1": "SERVER/a.go"},
		"link through a folder":        {"ws/l.go": ".d/a.go", "ws/.d": "SERVER"},
		"50 links":                     chain(50),
		"62 links":                     chain(62),
		"dots by the text":             dots("ws/l.go", "SERVER/a.go"),
		"behind a junction":            merged(behind("l.go", "SERVER/a.go"), map[string]string{"ws/to.go": "junction/l.go"}),
		"junction to a link":           {"ws/junction": "WS/.l", "ws/.l": "SERVER"},
		"behind a junction and a link": {"ws/junction": "WS/.l", "ws/.l": "../other/d", "other/d/l.go": "../l1", "other/l1": "SERVER/a.go", "ws/to.go": "junction/l.go"},
		"name with a dot":              {"ws/l.go": "near.", "ws/near": "a.go", "ws/near.": "SERVER/a.go"},
		".git, name with a dot":        {"ws/.git": "near.", "ws/near": "sub", "ws/near.": "SERVER/g"},
		".gitignore, dots":             dots("ws/.gitignore", "SERVER/i"),
		".gitignore, a junction":       merged(behind("i", "SERVER/i"), map[string]string{"ws/.gitignore": "junction/i"}),
		".git, dots":                   dots("ws/.git", "SERVER/g"),
		".git, a junction":             {"ws/junction": "WS/.l", "ws/.l": "SERVER", "ws/.git": "junction"},
		".gitignore":                   {"ws/.gitignore": "SERVER/i"},
		".ignore":                      {"ws/.ignore": "SERVER/i"},
		".gitignore below":             {"ws/sub/.gitignore": "SERVER/i"},
		".gitignore above":             {".git/HEAD": "nothing", ".gitignore": "SERVER/i"},
		".ignore above":                {".git/HEAD": "nothing", ".ignore": "SERVER/i"},
		".gitignore above, a link":     {".git/HEAD": "nothing", ".gitignore": "i1", "i1": "SERVER/i"},
		".git":                         {"ws/.git": "SERVER/g"},
		".git above":                   {".git": "SERVER/g"},
		".git above, a link":           {".git": "g1", "g1": "SERVER/g"},
		".git/info":                    {"ws/.git/info": "SERVER/g"},
		".git/info above":              {".git/info": "SERVER/g"},
		".git/info/exclude":            {"ws/.git/info/exclude": "SERVER/g"},
		".git/info/exclude above":      {".git/info/exclude": "SERVER/g"},
	} {
		for _, call := range []struct {
			args string
			argv []string
		}{
			{`{"pattern": "TODO"}`, []string{"search", "TODO"}}, {`{"pattern": "TODO", "hidden": true}`, []string{"search", "TODO", "--hidden"}},
			{"", []string{"tree"}}, {`{"hidden": true, "no_ignore": true}`, []string{"tree", "--hidden", "--no-ignore"}},
			{"", []string{"symbols"}}, {`{"a": ".", "b": "../ws2"}`, []string{"diff", ".", "../ws2"}}, {`{"a": "../ws2", "b": "."}`, []string{"diff", "../ws2", "."}},
		} {
			_, ws := repo(t, links)
			b := box(t, ws, func(context.Context, kap.Call) error { return nil })
			spy.Asked()
			if res := b.Do(t.Context(), call.argv[0], []byte(call.args)); res.Exit > 1 {
				t.Errorf("kap, %s, %s: exit %d: %s", name, call.argv, res.Exit, res.Text)
			}
			inKap := spy.Asked()
			if o := core.Exec(t.Context(), kx, call.argv, core.Env{Dir: ws}); o.Code > 1 {
				t.Errorf("kx, %s, %s: exit %d: %s", name, call.argv, o.Code, o.Stderr)
			}
			for who, asked := range map[string][]string{"kap": inKap, "kx": spy.Asked()} {
				if len(asked) > 0 {
					t.Errorf("%s, %s, %s: %d looks, such as %s", who, name, call.argv, len(asked), asked[0])
				}
			}
		}
	}
}

// The user names a folder on another computer by a link, and the host agrees. What is in it is
// then read as if the user had named the other computer: links and ignore files, too.
func TestAgreed(t *testing.T) {
	for name, text := range map[string]string{"p/a.go": "package a // TODO real\n", "p/sub/b.go": "package b\n", "p/ignored.go": "package a // TODO ignored\n", "p/rules": "ignored.go\n"} {
		p := filepath.Join(server, name)
		if err := errors.Join(os.MkdirAll(filepath.Dir(p), 0o755), os.WriteFile(p, []byte(text), 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(os.Symlink("../a.go", server+"/p/sub/l.go"), os.Symlink(server+"/p/a.go", server+"/p/sub/whole.go"), os.Symlink("rules", server+"/p/.gitignore"), os.Symlink(filepath.Join(spy.Net, "evil", "share", "x.go"), server+"/p/evil.go")); err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(server) //nolint:errcheck // it is in the temporary folder
	_, ws := repo(t, map[string]string{"ws/nas": "SERVER/p"})
	b := box(t, ws, func(context.Context, kap.Call) error { return nil })
	kx := core.NewRegistry(search.Command())
	for _, path := range []string{"nas", server + "/p"} {
		spy.Asked()
		o := core.Exec(t.Context(), kx, []string{"search", "TODO", path}, core.Env{Dir: ws})
		res := b.Do(t.Context(), "search", []byte(`{"pattern": "TODO", "path": "`+path+`"}`))
		for who, text := range map[string]string{"kx": o.Stdout + o.Stderr, "kap": res.Text} {
			if strings.Count(text, "TODO real") != 3 || strings.Contains(text, "TODO ignored") {
				t.Errorf("%s, %s:\n%s", who, path, text)
			}
		}
		for _, look := range spy.Asked() {
			if strings.Contains(look, "evil") && !strings.HasPrefix(look, "Lstat ") && !strings.HasPrefix(look, "Readlink ") { // of the link itself
				t.Errorf("%s: the third computer was asked: %s", path, look)
			}
		}
	}
}

// The user of the host can have the folder behind a junction.
func TestFolderBehindAJunction(t *testing.T) {
	root, _ := repo(t, map[string]string{"junction": "WS", "junction-above": "WS/..", "ws/junction-in": "WS/sub", "ws/junction-out": "WS/../ws2"})
	for _, dir := range []string{"ws", "junction", "junction-above/ws"} {
		b, err := kap.New(kap.Options{Dir: filepath.Join(root, "repo", dir)}, files.All())
		if err != nil {
			t.Errorf("%s: %v", dir, err)
			continue
		}
		for file, want := range map[string]int{"a.go": 0, "junction-in/b.go": 0, "junction-out/a.go": 4, "../ws2/a.go": 4} {
			if res := b.Do(t.Context(), "read", []byte(`{"file": "`+file+`"}`)); res.Exit != want {
				t.Errorf("%s, %s: exit %d, want %d: %s", dir, file, res.Exit, want, res.Text)
			}
		}
	}
}

// The folder of a Box can be replaced by such a link.
func TestFolder(t *testing.T) {
	_, ws := repo(t, nil)
	b := box(t, ws, nil)
	if err := errors.Join(os.Rename(ws, ws+"-moved"), os.Symlink(server, ws)); err != nil {
		t.Fatal(err)
	}
	spy.Asked()
	if res := b.Do(t.Context(), "search", []byte(`{"pattern": "TODO"}`)); res.Exit != 4 {
		t.Errorf("exit %d: %s", res.Exit, res.Text)
	}
	if asked := spy.Asked(); len(asked) > 0 {
		t.Errorf("%d looks, such as %s", len(asked), asked[0])
	}
}
