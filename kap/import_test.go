// SPDX-License-Identifier: Apache-2.0

package kap_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"go/ast"
	"go/doc"
	"go/format"
	"go/parser"
	"go/printer"
	"go/token"
	"image"
	"image/color"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"golang.org/x/net/websocket"

	"github.com/christiankakesa/kitnix/internal/pdf/pdftest"
	"github.com/christiankakesa/kitnix/internal/psd/psdtest"
	"github.com/christiankakesa/kitnix/internal/testutil"
	"github.com/christiankakesa/kitnix/kap"
	"github.com/christiankakesa/kitnix/kap/data"
	"github.com/christiankakesa/kitnix/kap/files"
	"github.com/christiankakesa/kitnix/kap/media"
	"github.com/christiankakesa/kitnix/kap/run"
	"github.com/christiankakesa/kitnix/kap/symbols"
)

const module = "github.com/christiankakesa/kitnix/"

// A program in a module of its own builds with kap, without the build tags of kx, and works.
func TestHost(t *testing.T) {
	t.Parallel()
	_, ws := workspace(t)
	host, err := os.ReadFile(filepath.Join("testdata", "host", "main.go"))
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), buildHost(t, host), ws)
	cmd.Env = append(os.Environ(), "HOST_KEY=hidden")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	testutil.Golden(t, "host", strings.ReplaceAll(testutil.Mask(string(out)), filepath.ToSlash(ws), "WORKSPACE"))
	if text, err := os.ReadFile(filepath.Join(ws, "a.go")); err != nil || !strings.Contains(string(text), "// DONE: more") {
		t.Errorf("the file has %q, %v", text, err)
	}
}

// The program in the guide builds, and does what the guide says.
func TestGuide(t *testing.T) {
	t.Parallel()
	code := guideCode(t, "package main\n")
	if formatted, err := format.Source([]byte(code)); err != nil || string(formatted) != code {
		t.Errorf("the program is not formatted: %v", err)
	}
	const call = guideCall
	if !strings.Contains(code, call) {
		t.Fatal("the program has another call")
	}
	for name, tt := range map[string]struct{ call, answer, want string }{
		"search":      {call, "", "1 match"},
		"a yes":       {"\"edit\", []byte(`{\"file\": \"a.go\", \"old\": \"TODO\", \"new\": \"DONE\"}`)", "y\n", "ok a.go"},
		"a no":        {"\"edit\", []byte(`{\"file\": \"a.go\", \"create\": true, \"new\": \"x\"}`)", "n\n", "the user said no"},
		"the change":  {"\"edit\", []byte(`{\"file\": \"a.go\", \"old\": \"TODO\", \"new\": \"REPLACED\"}`)", "n\n", "REPLACED"},
		"no program":  {"\"run\", []byte(`{\"cmd\": [\"go\", \"version\"]}`)", "", "the user said no"},
		"outside":     {"\"read\", []byte(`{\"file\": \"../out/secret.txt\"}`)", "\n", "the user said no"},
		"in the dark": {"\"read\", []byte(`{\"file\": \"a.go\"}`)", "", "package a"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, ws := workspace(t)
			cmd := exec.CommandContext(t.Context(), buildHost(t, []byte(strings.Replace(code, call, tt.call, 1))))
			cmd.Dir, cmd.Stdin = ws, strings.NewReader(tt.answer)
			if out, err := cmd.CombinedOutput(); err != nil || !strings.Contains(string(out), tt.want) {
				t.Errorf("%v: no %q in\n%s", err, tt.want, out)
			}
		})
	}
}

// guideCall is the call that the program in the guide makes.
const guideCall = "\"search\", []byte(`{\"pattern\": \"TODO\", \"glob\": [\"*.go\"]}`)"

// guideCode returns the Go code of the guide that begins with a text.
func guideCode(t *testing.T, begin string) string {
	t.Helper()
	guide, err := os.ReadFile(filepath.Join(testutil.RepoRoot(), "docs", "library.md"))
	if err != nil {
		t.Fatal(err)
	}
	_, code, found := strings.Cut(strings.ReplaceAll(string(guide), "\r\n", "\n"), "```go\n"+begin)
	code, _, ended := strings.Cut(code, "```\n")
	if !found || !ended {
		t.Fatalf("the guide has no code that begins with %q", begin)
	}
	return begin + code
}

// The guide lets one program through without a question: only that one, only with its arguments, and not
// if it is a file that the model can have written. Here the program is go, which is there on each system.
func TestGuideLetsOneThrough(t *testing.T) {
	t.Parallel()
	goPath, err := exec.LookPath("go")
	if err != nil {
		t.Skip(err)
	}
	start, check, found := strings.Cut(guideCode(t, "// At the start."), "// In the check, before the other cases:\n")
	if !found {
		t.Fatal("the guide does not say what belongs in the check")
	}
	code := guideCode(t, "package main\n")
	for _, r := range [][2]string{
		{"\t\"os\"\n", "\t\"os\"\n\t\"os/exec\"\n\t\"path/filepath\"\n\t\"slices\"\n"},
		{"func main() {\n", "var mytool string\n\nfunc start() error {\n" + strings.Replace(start, "mytool := ", "mytool = ", 1) +
			"return nil\n}\n\nfunc main() {\nif err := start(); err != nil {\npanic(err)\n}\n"},
		{guideCall, `"run", []byte(os.Args[1])`},
		{"\t\tcase a.Kind == kap.Read && a.Inside:\n", check + "\t\tcase a.Kind == kap.Read && a.Inside:\n"},
	} {
		if strings.Count(code, r[0]) != 1 {
			t.Fatalf("not once in the program: %q", r[0])
		}
		code = strings.Replace(code, r[0], r[1], 1)
	}
	host := buildHost(t, []byte(strings.NewReplacer(`"mytool"`, `"go"`, `"--version"`, `"version"`).Replace(code)))
	for name, tt := range map[string]struct {
		call   string
		linked bool // the program is a link into the folder
		want   string
	}{
		"allowed":         {`{"cmd": ["go", "version"]}`, false, "go version go"},
		"other arguments": {`{"cmd": ["go", "version", "-m"]}`, false, "the user said no"},
		"a shell":         {`{"cmd": ["go", "version"], "shell": true}`, false, "the user said no"},
		"a new file":      {`{"cmd": ["go", "version"], "save": "new.txt"}`, false, "the user said no"},
		"another program": {`{"cmd": [` + strings.TrimSpace(quote(host)) + `, "version"]}`, false, "the user said no"},
		"in the folder":   {`{"cmd": ["go", "version"]}`, true, "the user said no"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root, ws := workspace(t)
			cmd := exec.CommandContext(t.Context(), host, tt.call)
			cmd.Dir, cmd.Env = ws, os.Environ()
			if tt.linked {
				// The file has another name: on Windows, a go.exe in the folder would be found first, and refused by Go itself.
				file, bin := filepath.Join(ws, "other"+filepath.Ext(goPath)), filepath.Join(root, "bin")
				if err := errors.Join(os.WriteFile(file, []byte("#!/bin/sh\n"), 0o755), os.Mkdir(bin, 0o755)); err != nil { //nolint:gosec // it has to look like a program
					t.Fatal(err)
				}
				if err := os.Symlink(file, filepath.Join(bin, filepath.Base(goPath))); err != nil {
					t.Skip("no symbolic links here:", err)
				}
				cmd.Env = append(cmd.Env, "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			}
			out, err := cmd.CombinedOutput()
			if asked := strings.Contains(string(out), "Allow it?"); err != nil || !strings.Contains(string(out), tt.want) || asked != (name != "allowed") {
				t.Errorf("%v: asked %v, no %q in\n%s", err, asked, tt.want, out)
			}
		})
	}
}

// buildHost builds a program in a module of its own, which needs this one.
func buildHost(t *testing.T, host []byte) (program string) {
	t.Helper()
	dir, root := t.TempDir(), testutil.RepoRoot()
	// As after go mod tidy, it names all modules. Otherwise go asks the network for some that nobody needs.
	mod, err := os.ReadFile(filepath.Join(root, "go.mod"))
	_, rest, _ := strings.Cut(string(mod), "\n")
	sum, err2 := os.ReadFile(filepath.Join(root, "go.sum"))
	if err := errors.Join(err, err2,
		os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/host\n"+rest+"\nrequire "+strings.TrimSuffix(module, "/")+" v0.0.0\n\nreplace "+
			strings.TrimSuffix(module, "/")+" => "+strings.TrimSpace(quote(root))+"\n"), 0o600),
		os.WriteFile(filepath.Join(dir, "go.sum"), sum, 0o600), os.WriteFile(filepath.Join(dir, "main.go"), host, 0o600)); err != nil {
		t.Fatal(err)
	}
	program = filepath.Join(dir, "host")
	if runtime.GOOS == "windows" {
		program += ".exe"
	}
	build := exec.CommandContext(t.Context(), "go", "build", "-o", program, ".")
	build.Dir, build.Env = dir, append(os.Environ(), "GOFLAGS=-mod=mod", "GOPROXY=off", "GOWORK=off", "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	return program
}

func quote(s string) string {
	b, _ := json.Marshal(filepath.ToSlash(s)) //nolint:errchkjson // a string
	return string(b)
}

// What a program pays for: with the tools for files, one small library.
func TestImports(t *testing.T) {
	t.Parallel()
	for pkg, want := range map[string]string{
		"kap":         "github.com/bmatcuk/doublestar/v4",
		"kap/files":   "github.com/bmatcuk/doublestar/v4",
		"kap/symbols": "github.com/bmatcuk/doublestar/v4 github.com/odvcencio/gotreesitter",
		"kap/run":     "github.com/bmatcuk/doublestar/v4",
		"kap/data": "github.com/bmatcuk/doublestar/v4 github.com/itchyny/gojq github.com/itchyny/timefmt-go" +
			" go.yaml.in/yaml/v4 golang.org/x/net golang.org/x/text",
		"kap/media": "github.com/HugoSmits86/nativewebp github.com/bmatcuk/doublestar/v4 github.com/icza/bitio github.com/jfreymuth/oggvorbis" +
			" github.com/kolesa-team/go-webp/v2 github.com/mewkiz/flac github.com/mewkiz/pkg github.com/mewpkg/term github.com/tphakala/go-mp3" +
			" github.com/tphakala/go-opus github.com/tphakala/simd golang.org/x/image golang.org/x/sys golang.org/x/text",
	} {
		for _, system := range systems {
			want := want
			if system == "windows" { // job objects, for the programs that are started
				list := append(strings.Fields(want), "golang.org/x/sys")
				slices.Sort(list)
				want = strings.Join(slices.Compact(list), " ")
			}
			var got []string
			for _, d := range deps(t, system, pkg) {
				name := d.ImportPath
				if slices.Contains(strings.Fields("app mcpserver script doctor"), strings.TrimPrefix(name, module+"internal/")) {
					t.Errorf("%s needs %s", pkg, name)
				}
				if d.Module != "" && !strings.HasPrefix(name, module) {
					got = append(got, d.Module)
				}
			}
			slices.Sort(got)
			if s := strings.Join(slices.Compact(got), " "); s != want {
				t.Errorf("%s needs %s on %s, want %s", pkg, s, system, want)
			}
		}
	}
}

// systems are those that the releases of kx are for.
var systems = []string{"linux", "darwin", "windows"}

type dep struct {
	ImportPath, Module, Dir string
	Files                   []string
}

// deps lists the packages that pkg needs on a system, without those of Go.
func deps(t *testing.T, system, pkg string) (list []dep) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "go", "list", "-deps",
		"-f", `{{if not .Standard}}{{.ImportPath}}|{{with .Module}}{{.Path}}{{end}}|{{.Dir}}|{{join .GoFiles " "}}{{end}}`, "./"+pkg)
	cmd.Dir, cmd.Env = testutil.RepoRoot(), append(os.Environ(), "GOOS="+system, "CGO_ENABLED=0")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("go list: %v\n%s", err, stderr.String())
	}
	for line := range strings.Lines(string(out)) {
		if f := strings.Split(strings.TrimSpace(line), "|"); len(f) == 4 {
			list = append(list, dep{f[0], f[1], f[2], strings.Fields(f[3])})
		}
	}
	if len(list) == 0 {
		t.Fatalf("no packages for %s", pkg)
	}
	return list
}

// ofTheProcess are the functions that change what belongs to the whole program.
var ofTheProcess = map[string][]string{
	"os":            strings.Fields("Setenv Unsetenv Clearenv Chdir Exit Stdin Stdout Stderr"),
	"os/signal":     strings.Fields("Notify NotifyContext Ignore Reset"),
	"log":           strings.Fields("SetOutput SetFlags SetPrefix Default Fatal Fatalf Fatalln Print Printf Println Panic Panicf Panicln"),
	"log/slog":      strings.Fields("SetDefault"),
	"runtime/debug": strings.Fields("SetGCPercent SetMemoryLimit SetMaxStack SetMaxThreads SetPanicOnFault SetTraceback SetCrashOutput"),
	"syscall":       strings.Fields("Setenv Unsetenv Clearenv Chdir Exit Umask Setrlimit Setpriority"),
	"net/http":      strings.Fields("DefaultClient DefaultTransport DefaultServeMux Handle HandleFunc"),
	"golang.org/x/sys/windows": strings.Fields(`Setenv Unsetenv Clearenv Chdir Exit ExitProcess SetCurrentDirectory SetEnvironmentVariable SetStdHandle
		SetConsoleCtrlHandler SetErrorMode SetPriorityClass`),
}

// No tool names one of these, and neither does a library. What the calls do is in
// TestLeavesTheHostAlone.
func TestNothingChangesTheProcess(t *testing.T) {
	t.Parallel()
	seen := map[string]bool{}
	for _, pkg := range []string{"kap/files", "kap/symbols", "kap/run", "kap/data", "kap/media"} {
		for _, d := range append(deps(t, "linux", pkg), deps(t, "windows", pkg)...) {
			if d.Module == "golang.org/x/sys" { // it is a list of what Windows has
				continue
			}
			for _, name := range d.Files {
				if name = filepath.Join(d.Dir, name); seen[name] {
					continue
				}
				seen[name] = true
				set := token.NewFileSet()
				f, err := parser.ParseFile(set, name, nil, parser.SkipObjectResolution)
				if err != nil {
					t.Fatal(err)
				}
				from := map[string][]string{}
				for _, i := range f.Imports {
					p := strings.Trim(i.Path.Value, `"`)
					as := p[strings.LastIndex(p, "/")+1:]
					if i.Name != nil {
						as = i.Name.Name
					}
					from[as] = ofTheProcess[p]
				}
				ast.Inspect(f, func(n ast.Node) bool {
					if s, ok := n.(*ast.SelectorExpr); ok {
						x, ok := s.X.(*ast.Ident)
						if d.Module == "github.com/odvcencio/gotreesitter" && s.Sel.Name == "Stderr" {
							return true // it writes there if a variable for its own tests says so, GOT_DEBUG_EXTERNAL_BINDING
						}
						if d.Module == "github.com/mewkiz/flac" && s.Sel.Name == "Printf" {
							return true // for some sample rates, which the documentation of kap/media says
						}
						if d.Module == "github.com/kolesa-team/go-webp/v2" && s.Sel.Name == "SetMemoryLimit" {
							return true // with -1, which only asks
						}
						if ok && slices.Contains(from[x.Name], s.Sel.Name) {
							t.Errorf("%s: %s.%s", set.Position(s.Pos()), x.Name, s.Sel.Name)
						}
					}
					return true
				})
			}
		}
	}
	if len(seen) < 100 {
		t.Errorf("only %d files read", len(seen))
	}
}

// A call of each tool leaves the logger, the folder and the environment as they are.
func TestLeavesTheHostAlone(t *testing.T) {
	_, ws := workspace(t)
	b, err := kap.New(kap.Options{Dir: ws, Check: all}, files.All(), symbols.All(), run.All(), data.All(), media.All())
	if err != nil {
		t.Fatal(err)
	}
	var logged bytes.Buffer
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{"a.json": `{"a": 1}`, "a.yaml": "a: 1\n", "a.csv": "a,b\n1,2\n", "a.wav": string(wav()),
		"a.svg": `<svg xmlns="http://www.w3.org/2000/svg" width="4" height="2"/>`} {
		if err := os.WriteFile(filepath.Join(ws, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	page, trailer := pdftest.Document([]pdftest.Page{{Content: pdftest.Text("Hello")}}, "")
	red := psdtest.Fill(image.Rect(0, 0, 4, 4), color.NRGBA{R: 255, A: 255})
	if err := errors.Join(os.WriteFile(filepath.Join(ws, "a.pdf"), page.Classic(trailer), 0o600), os.WriteFile(filepath.Join(ws, "a.psd"), psdtest.File(4, 4, []psdtest.Layer{{Name: "red", Image: red}}, red), 0o600)); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/", goesTo("the server"))
	mux.Handle("/ws", websocket.Server{Handler: func(c *websocket.Conn) { _, _ = io.Copy(c, c) }})
	s := newSite(t, mux.ServeHTTP)
	programs := media.Programs(t.Context(), nil)
	env, flags := os.Environ(), log.Flags()
	calls := map[string]string{"read": `{"file": "a.go"}`, "search": `{"pattern": "TODO"}`, "tree": "", "symbols": "",
		"edit": `{"file": "a.go", "old": "TODO", "new": "DONE"}`, "diff": `{"a": "a.go", "b": "sub/b.txt"}`,
		"run":  `{"cmd": "echo a", "shell": true, "cwd": "sub"}`,
		"json": `{"file": "a.json", "query": ".a"}`, "yaml": `{"file": "a.yaml", "query": ".a"}`, "csv": `{"file": "a.csv"}`,
		"pdf": `{"action": "text", "path": "a.pdf"}`, "http": `{"method": "get", "url": "` + s.URL + `/to?u=/x"}`,
		"ws":  `{"url": "ws` + strings.TrimPrefix(s.URL, "http") + `/ws", "send": ["a"]}`,
		"img": `{"action": "info", "path": ["."]}`, "psd": `{"action": "export", "path": "a.psd", "out": "a.png"}`, "audio": `{"action": "info", "path": ["a.wav"]}`,
		"svg": `{"action": "render", "path": "a.svg", "out": "b.png"}`, "video": `{"action": "probe", "path": "a.wav"}`}
	for _, tool := range b.Tools() {
		args, ok := calls[tool.Name]
		if res := b.Do(t.Context(), tool.Name, []byte(args)); !ok || res.Exit > 1 && (tool.Name != "video" || programs[1].Err == nil) {
			t.Errorf("%s: exit %d, %s", tool.Name, res.Exit, res.Text)
		}
		now, err := os.Getwd()
		if err != nil || now != dir || !slices.Equal(os.Environ(), env) || log.Writer() != io.Writer(&logged) || log.Flags() != flags || logged.Len() > 0 {
			t.Errorf("%s changed the process: folder %s, %v; log %q", tool.Name, now, err, logged.String())
		}
	}
}

// The public names are a promise: the golden file shows each change of them. None may have an
// internal type, which no other program could name.
func TestAPI(t *testing.T) {
	t.Parallel()
	var api strings.Builder
	for _, pkg := range []string{"kap", "kap/data", "kap/files", "kap/media", "kap/run", "kap/symbols"} {
		names, err := filepath.Glob(filepath.Join(testutil.RepoRoot(), filepath.FromSlash(pkg), "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		set := token.NewFileSet()
		var parsed []*ast.File
		internal := map[string]bool{} // the names of the imports that other programs cannot have
		for _, name := range names {
			if strings.HasSuffix(name, "_test.go") {
				continue
			}
			f, err := parser.ParseFile(set, name, nil, parser.ParseComments)
			if err != nil {
				t.Fatal(err)
			}
			parsed = append(parsed, f)
			for _, i := range f.Imports {
				if p := strings.Trim(i.Path.Value, `"`); strings.Contains(p, "/internal/") {
					internal[p[strings.LastIndex(p, "/")+1:]] = true
				}
			}
		}
		p, err := doc.NewFromFiles(set, parsed, module+pkg)
		if err != nil {
			t.Fatal(err)
		}
		api.WriteString("package " + pkg + "\n")
		show := func(d ast.Decl) {
			ast.Inspect(d, func(n ast.Node) bool {
				if s, ok := n.(*ast.SelectorExpr); ok {
					if x, ok := s.X.(*ast.Ident); ok && internal[x.Name] {
						t.Errorf("%s: public, with the internal type %s.%s", set.Position(s.Pos()), x.Name, s.Sel.Name)
					}
				}
				return true
			})
			var b bytes.Buffer
			if err := printer.Fprint(&b, set, d); err != nil {
				t.Fatal(err)
			}
			text, err := format.Source(regexp.MustCompile(`\n\s*\n`).ReplaceAll(b.Bytes(), []byte("\n")))
			if err != nil {
				t.Fatal(err)
			}
			api.WriteString("\n" + string(text) + "\n")
		}
		consts := func(list []*doc.Value) {
			for _, v := range list {
				show(bare(v.Decl))
			}
		}
		funcs := func(list []*doc.Func) {
			for _, f := range list {
				f.Decl.Body, f.Decl.Doc = nil, nil
				show(f.Decl)
			}
		}
		consts(slices.Concat(p.Consts, p.Vars))
		funcs(p.Funcs)
		for _, typ := range p.Types {
			show(bare(typ.Decl))
			consts(slices.Concat(typ.Consts, typ.Vars))
			funcs(slices.Concat(typ.Funcs, typ.Methods))
		}
		api.WriteString("\n")
	}
	testutil.Golden(t, "api", api.String())
}

// bare is a declaration without its comments.
func bare(d *ast.GenDecl) *ast.GenDecl {
	ast.Inspect(d, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.GenDecl:
			n.Doc = nil
		case *ast.TypeSpec:
			n.Doc, n.Comment = nil, nil
		case *ast.ValueSpec:
			n.Doc, n.Comment = nil, nil
		case *ast.Field:
			n.Doc, n.Comment = nil, nil
		}
		return true
	})
	return d
}
