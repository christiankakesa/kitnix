// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/christiankakesa/kitnix/internal/app"
	"github.com/christiankakesa/kitnix/internal/testutil"
)

// ungated are the packages that open files without a gate, and undeclared the commands that
// do not say what they touch. These are for kx alone, and not for other programs (ADR 0003).
// exttool looks for ffmpeg and whisper.cpp, and asks them for their version for doctor.
var (
	ungated    = strings.Fields("doctor exttool script")
	undeclared = strings.Fields("doctor eval mcp")
)

// harmless are the names that a command may use from the packages which can also
// open files: those not listed are refused, new ones included.
var harmless = map[string][]string{
	"os": strings.Fields("DevNull File Interrupt IsPathSeparator ModeNamedPipe ModeSymlink Pipe SameFile Signal"),
	"path/filepath": strings.Fields(`Abs Base Clean Dir Ext FromSlash IsAbs IsLocal Join Match Rel Separator SkipAll SkipDir Split
		ToSlash VolumeName`),
	// NewLinksOut looks at links that Walk found, to leave them out. PlainPath looks at
	// those on the way to a file, as the gate does for each path that is declared.
	"github.com/christiankakesa/kitnix/internal/fsx": strings.Fields(`ContentType Display Entry ErrOtherComputer ErrSpecial ErrTooFar GlobHelp HumanSize
		ErrNotUndone File IsBinary IsPipeName IsSpecial LinksOut NewLinksOut Pair PairOptions ParseGlobs PlainPath ReadAll SizeError SkipDir SniffLen Split WalkOptions Whole`),
	// No client, no transport and no proxy: package gate/web has these.
	"net/http": strings.Fields(`DetectContentType ErrUseLastResponse Header MethodGet MethodHead NewRequestWithContext Request Response
		StatusAccepted StatusForbidden StatusNonAuthoritativeInfo StatusServiceUnavailable StatusSwitchingProtocols StatusText
		StatusTooManyRequests StatusUnauthorized`),
	"net":       strings.Fields("Addr DNSError Error IPNet InterfaceAddrs"), // the last one asks the system
	"mime":      {"ParseMediaType"},                                         // others read the system's list of types
	"go/parser": {"ParseFile", "SkipObjectResolution"},                      // ParseFile opens a file only when it is given no text
	"os/exec":   {"ExitError"}, "syscall": {"EISDIR", "RawConn", "SIGHUP", "SIGTERM"}, "io/ioutil": {},
	// These two open files, and read the environment, when an option says so: a loader of
	// modules, and alias data. No query and no YAML text can.
	"github.com/itchyny/gojq":                              strings.Fields("Code Compile HaltError Marshal Parse WithVariables"),
	"go.yaml.in/yaml/v4":                                   strings.Fields("NewDecoder"),
	"github.com/christiankakesa/kitnix/internal/gitignore": {},
	"github.com/mewkiz/flac":                               {"New"}, // others take a path
	"runtime/debug":                                        strings.Fields("BuildInfo Module ReadBuildInfo Stack"),
	"os/signal":                                            {"Ignored"},
	// No Version, which starts the tool.
	"github.com/christiankakesa/kitnix/internal/exttool": strings.Fields("Access ErrBatch ErrNotFound FFmpeg FFprobe Find InOwnFolder Next Tool Whisper"),
	// No Free and no Hold: a command uses the gate that it is given.
	"github.com/christiankakesa/kitnix/internal/gate": strings.Fields("Access Environ ErrRefused Gate Kind Missing Network NotAgreed Read Run Write"),
}

// closed are the other packages that a command with a gate may import. They open
// nothing, or are looked at here, too.
var closed = strings.Fields(`bufio bytes cmp context encoding/json errors fmt io io/fs maps math path regexp regexp/syntax runtime slices sort
	strconv strings sync time unicode unicode/utf16 unicode/utf8
	embed go/ast go/token sync/atomic
	compress/zlib crypto/aes crypto/cipher crypto/md5 crypto/rc4 crypto/sha256 crypto/sha512 encoding/ascii85 encoding/binary encoding/csv
	github.com/christiankakesa/kitnix/internal/core github.com/christiankakesa/kitnix/kap
	encoding/xml image image/color image/color/palette image/draw image/gif image/jpeg image/png
	golang.org/x/image/draw golang.org/x/image/font golang.org/x/image/font/basicfont golang.org/x/image/font/sfnt
	golang.org/x/image/math/fixed golang.org/x/image/webp github.com/HugoSmits86/nativewebp
	github.com/kolesa-team/go-webp/v2/decoder github.com/kolesa-team/go-webp/v2/encoder
	math/bits math/cmplx runtime/metrics github.com/christiankakesa/kitnix/internal/video
	github.com/jfreymuth/oggvorbis github.com/tphakala/go-mp3 github.com/tphakala/go-opus/oggopus
	github.com/christiankakesa/kitnix/internal/img github.com/christiankakesa/kitnix/internal/psd/cut
	github.com/christiankakesa/kitnix/internal/psd/psdfile
	crypto/rand crypto/sha1 encoding/base64 golang.org/x/net/html golang.org/x/net/html/atom net/http/httptrace net/netip net/url
	github.com/christiankakesa/kitnix/internal/gate/web github.com/christiankakesa/kitnix/internal/httpget
	github.com/christiankakesa/kitnix/internal/pdf github.com/christiankakesa/kitnix/internal/query
	github.com/christiankakesa/kitnix/internal/find github.com/christiankakesa/kitnix/internal/pdf/pdffile
	github.com/christiankakesa/kitnix/internal/symbols/blood github.com/christiankakesa/kitnix/internal/symbols/rattle`)

// grammars is the library that symbols parses with. It opens files in one case, which no
// call can bring about: the variable GOTREESITTER_GRAMMARGEN_BLOB_DIR of the process
// names a folder with other grammars.
const grammars = "github.com/odvcencio/gotreesitter"

// once is what a package may do in one place.
var once = map[string][]string{
	"core": {"gate.Free", "gate.Settings"}, // it makes the gate
	// The folders that the host gives it, the settings for the gates, and DefaultEnv.
	"kap": {"gate.Folder", "os.Stat", "gate.Settings", "gate.Logs", "os.Environ"},
}

// A command opens files and connections only with the gate that it was given: another
// program may hold it to what its user allowed. So its package, and those it uses, name
// nothing that opens one by itself.
func TestOnlyTheGateOpensFiles(t *testing.T) {
	root := testutil.RepoRoot()
	// These make up the gate, are kx itself, or are for tests.
	own := []string{"fsx", "gate", "gitignore", "app", "cli", "mcpserver", "testutil", "testdata"}
	found := map[string]int{}
	seen := map[string]bool{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if slices.Contains(own, d.Name()) || filepath.Dir(p) == root && d.Name() != "internal" && d.Name() != "kap" {
				return fs.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(root, p)
		rel = strings.TrimPrefix(rel, "internal"+string(filepath.Separator))
		if err != nil || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return err
		}
		pkg, _, _ := strings.Cut(filepath.ToSlash(rel), "/")
		if strings.HasSuffix(path.Dir(filepath.ToSlash(rel)), "test") { // pdf/pdftest and psd/psdtest
			return nil
		}
		if rel == filepath.Join("search", "stdin_windows.go") { // asks the system whether there is piped text
			return nil
		}
		for _, use := range uses(t, p) {
			found[pkg]++
			if _, name, _ := strings.Cut(use, ": "); !seen[pkg+name] && slices.Contains(once[pkg], name) {
				seen[pkg+name] = true
				continue
			}
			if !slices.Contains(ungated, pkg) {
				t.Errorf("%s: goes around the gate", use)
			}
		}
		if !slices.Contains(ungated, pkg) {
			for _, i := range imports(t, p) {
				if pkg == "symbols" && (i == grammars || strings.HasPrefix(i, grammars+"/grammars/")) {
					continue
				}
				if pkg == "kap" && strings.HasPrefix(i, "github.com/christiankakesa/kitnix/internal/") {
					continue // the commands, which are looked at here
				}
				if _, ok := harmless[i]; !ok && !slices.Contains(closed, i) {
					t.Errorf("%s: imports %s, which may open files: add it to harmless or closed", p, i)
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, pkg := range ungated {
		if found[pkg] == 0 {
			t.Errorf("internal/%s goes around the gate nowhere: take it off the list", pkg)
		}
	}
}

func imports(t *testing.T, file string) (list []string) {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.ImportsOnly)
	if err != nil {
		t.Fatal(err)
	}
	for _, i := range f.Imports {
		p, err := strconv.Unquote(i.Path.Value)
		if err != nil {
			t.Fatal(err)
		}
		list = append(list, p)
	}
	return list
}

// uses lists what a file takes from the packages in harmless that is not harmless,
// with its place.
func uses(t *testing.T, file string) []string {
	t.Helper()
	return selectors(t, file, harmless, false)
}

// selectors lists what a file takes from the packages of a table, with its place: the names that
// are in the table, or those that are not.
func selectors(t *testing.T, file string, table map[string][]string, in bool) (list []string) {
	t.Helper()
	set := token.NewFileSet()
	f, err := parser.ParseFile(set, file, nil, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]string{} // of the imports, with their paths
	for _, imp := range f.Imports {
		p, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := table[p]; !ok {
			continue
		}
		name := path.Base(p)
		if ok, _ := path.Match("v[0-9]", name); ok { // the version, not the name
			name = path.Base(path.Dir(p))
		}
		if imp.Name != nil {
			name = imp.Name.Name
		}
		if name == "." {
			list = append(list, set.Position(imp.Pos()).String()+": import . "+p)
		}
		names[name] = p
	}
	ast.Inspect(f, func(n ast.Node) bool {
		s, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		if x, ok := s.X.(*ast.Ident); ok && names[x.Name] != "" && slices.Contains(table[names[x.Name]], s.Sel.Name) == in {
			list = append(list, set.Position(s.Pos()).String()+": "+x.Name+"."+s.Sel.Name)
		}
		return true
	})
	return list
}

func TestUsesSeesWhatOpensFiles(t *testing.T) {
	file := filepath.Join(t.TempDir(), "a.go")
	src := `package a

import (
	system "os"
	"path/filepath"

	"go.yaml.in/yaml/v4"
)

var open = system.Open // as a value, under another name
var _, _ = filepath.EvalSymlinks("a")
var _ = filepath.Join("a", system.DevNull)
var _ = yaml.WithAliasData
`
	if err := os.WriteFile(file, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := uses(t, file); len(got) != 3 || !strings.HasSuffix(got[0], "system.Open") || !strings.HasSuffix(got[1], "filepath.EvalSymlinks") || !strings.HasSuffix(got[2], "yaml.WithAliasData") {
		t.Errorf("found %q", got)
	}
}

// environment has what reads the variables of the process or its temporary folder, starts a program
// with them, or connects by its proxies.
var environment = map[string][]string{
	"os": strings.Fields(`Clearenv CreateTemp Environ Expand ExpandEnv Getenv LookupEnv MkdirTemp Setenv StartProcess TempDir
		Unsetenv UserCacheDir UserConfigDir UserHomeDir`),
	"os/exec":                         strings.Fields("Command CommandContext LookPath"),
	"os/user":                         strings.Fields("Current Lookup LookupId"),
	"syscall":                         strings.Fields("Environ Getenv ForkExec StartProcess"),
	"net/http":                        strings.Fields("DefaultClient DefaultTransport Get Head Post PostForm ProxyFromEnvironment"),
	"golang.org/x/net/http/httpproxy": {"FromEnvironment"},
}

// A call can have an environment of its own, in gate.Environ. So nothing that can be in such a call
// reads that of the process, but for the places here, which are made for it or give what they
// start the right one. The commands themselves cannot, see harmless.
func TestOnlyEnvironReadsTheEnvironment(t *testing.T) {
	want := map[string][]string{
		"env.go":              {"os.Environ"}, // kap.DefaultEnv
		"gate/environ.go":     strings.Fields("os.LookupEnv os.UserHomeDir os.TempDir exec.LookPath"),
		"gate/program.go":     strings.Fields("exec.CommandContext exec.LookPath os.MkdirTemp"), // in Gate.command and TempFolder
		"gate/web/web.go":     {"http.ProxyFromEnvironment"},
		"exttool/exttool.go":  {"exec.CommandContext"},                    // Version
		"fsx/lock_windows.go": strings.Fields("os.TempDir os.CreateTemp"), // all processes need the same folder
		"fsx/templog.go":      {"os.CreateTemp"},                          // in the folder that it is given
	}
	got, made := map[string][]string{}, []string{}
	for _, top := range []string{"internal", "kap"} {
		root := filepath.Join(testutil.RepoRoot(), top)
		err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() && slices.Contains(strings.Fields("app cli doctor mcpserver script testdata testutil"), d.Name()) {
				return fs.SkipDir
			}
			if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
				return nil
			}
			rel, err := filepath.Rel(root, p)
			if err != nil {
				return err
			}
			for _, use := range ofTheProcess(t, p) {
				if made = append(made, use); rel != "kap.go" || len(made) > 1 { // New makes that of the host
					t.Errorf("%s: nil is the environment of the process", use)
				}
			}
			for _, use := range selectors(t, p, environment, true) {
				_, name, _ := strings.Cut(use, ": ")
				if rel = filepath.ToSlash(rel); !slices.Contains(want[rel], name) {
					t.Errorf("%s: reads the environment of the process", use)
				}
				got[rel] = append(got[rel], name)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	for file, list := range want {
		for _, name := range list {
			if !slices.Contains(got[file], name) {
				t.Errorf("%s has no %s: take it off the list", file, name)
			}
		}
	}
}

// ofTheProcess lists the places where a file makes a gate.Environ, gives nil to a function that
// takes one, or leaves it out of the options of a query.
func ofTheProcess(t *testing.T, file string) (list []string) {
	t.Helper()
	set := token.NewFileSet()
	f, err := parser.ParseFile(set, file, nil, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	taking := strings.Fields(`exttool.Access exttool.BinDir exttool.Find exttool.Version findTool query.Text web.Proxy`)
	add := func(n ast.Node, name string) { list = append(list, set.Position(n.Pos()).String()+": "+name) }
	ast.Inspect(f, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.CallExpr:
			name := types.ExprString(n.Fun)
			if name == "gate.Environ" {
				add(n, name)
			}
			for _, arg := range n.Args {
				if slices.Contains(taking, name) && types.ExprString(arg) == "nil" {
					add(n, name)
				}
			}
		case *ast.CompositeLit:
			if n.Type == nil {
				break
			}
			name := types.ExprString(n.Type)
			given := slices.ContainsFunc(n.Elts, func(e ast.Expr) bool {
				kv, ok := e.(*ast.KeyValueExpr)
				return ok && types.ExprString(kv.Key) == "Environ" && types.ExprString(kv.Value) != "nil"
			})
			if name == "gate.Environ" || name == "query.Options" && !given {
				add(n, name)
			}
		case *ast.ValueSpec:
			if n.Type != nil && types.ExprString(n.Type) == "gate.Environ" {
				add(n, "gate.Environ")
			}
		}
		return true
	})
	return list
}

func TestOfTheProcess(t *testing.T) {
	file := filepath.Join(t.TempDir(), "a.go")
	src := `package a

var none gate.Environ
var a = gate.Environ(nil).Home()
var b = gate.Environ{}
var c, _ = exttool.Find(nil, exttool.FFmpeg)
var d = web.Proxy(nil)
var e, _ = exttool.Find(in.Environ, exttool.FFmpeg)
var o = []query.Options{{}, query.Options{Query: "."}, query.Options{Environ: nil}, query.Options{Environ: in.Environ}}

func f(e gate.Environ) { g(nil) }
`
	if err := os.WriteFile(file, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := ofTheProcess(t, file); len(got) != 7 {
		t.Errorf("found %q", got)
	}
}

func TestCommandsDeclareWhatTheyTouch(t *testing.T) {
	for _, c := range app.Registry().Commands() {
		if listed := slices.Contains(undeclared, c.Name); listed == (c.Access != nil) {
			t.Errorf("kx %s: declares what it touches %v, listed as one that does not %v", c.Name, c.Access != nil, listed)
		}
	}
}
