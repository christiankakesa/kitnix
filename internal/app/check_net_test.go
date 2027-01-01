// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/christiankakesa/kitnix/internal/app"
	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/gate"
)

// A host is told of each server and file before a call connects, and nothing reaches a
// server that it was not told of.
func TestCheckOfTheNetwork(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "ws")
	if err := errors.Join(os.Mkdir(dir, 0o755), os.WriteFile(filepath.Join(root, "in.txt"), []byte("text"), 0o600)); err != nil {
		t.Fatal(err)
	}
	var here, there atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		there.Add(1)
		_, _ = w.Write([]byte("other"))
	}))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		here.Add(1)
		if to := r.URL.Query().Get("to"); to != "" {
			w.Header().Set("Location", to)
			w.WriteHeader(http.StatusFound)
			return
		}
		_, _ = w.Write([]byte("page for " + r.Host))
	}))
	defer srv.Close()
	at, elsewhere := strings.TrimPrefix(srv.URL, "http://"), strings.TrimPrefix(other.URL, "http://")
	ws := "ws://" + at
	_, port, _ := strings.Cut(at, ":")

	for _, tt := range []struct {
		name  string
		args  []string
		told  []string // n: network, r: read, w: write; files from root
		code  int
		has   string // in what the call says, if it is let
		made  string // the file that is written then, from root
		calls int32  // requests that reach the server
	}{
		{"http", []string{"http", srv.URL}, []string{"n " + srv.URL}, core.ExitOK, "page for", "", 1},
		{"http_get_without_the_fragment", []string{"http", "get", srv.URL + "/a?b=c#d"}, []string{"n " + srv.URL + "/a?b=c"}, core.ExitOK, "page for", "", 1},
		{"http_password", []string{"http", "http://me:secret@" + at + "/"}, []string{"n http://me:secret@" + at + "/"}, core.ExitOK, "page for", "", 1},
		{"http_save", []string{"http", srv.URL, "-o", "../page.txt"}, []string{"n " + srv.URL, "w page.txt"}, core.ExitOK, "saved to", "page.txt", 1},
		{"http_head_saves_nothing", []string{"http", "head", srv.URL, "-o", "../page.txt"}, []string{"n " + srv.URL}, core.ExitOK, "200 OK", "", 1},
		{"http_other_site_of_the_server", []string{"http", srv.URL + "/a", "-H", "host: site.example"}, []string{"n " + srv.URL + "/a", "n http://site.example/a"}, core.ExitOK, "page for site.example", "", 1},
		{"http_redirect_to_a_page", []string{"http", srv.URL + "/?to=/b"}, []string{"n " + srv.URL + "/?to=/b"}, core.ExitOK, "final URL: " + srv.URL + "/b", "", 2},
		{"http_redirect_to_another_server", []string{"http", srv.URL + "/?to=" + other.URL + "/b"}, []string{"n " + srv.URL + "/?to=" + other.URL + "/b"}, core.ExitPrecondition,
			"not followed: it redirects to " + other.URL + "/b, which this call did not name\nnext: to follow it, make a new call with that address\n", "", 1},
		{"http_redirect_without_a_scheme", []string{"http", srv.URL + "/?to=//" + elsewhere, "-o", "p.txt"}, []string{"n " + srv.URL + "/?to=//" + elsewhere, "w ws/p.txt"}, core.ExitPrecondition, "not followed", "", 1},
		{"http_other_letters", []string{"http", "http://\uff4cocalhost:" + port + "/a#b"}, []string{"n http://localhost:" + port + "/a"}, core.ExitOK,
			"page for localhost:", "", 1},
		{"http_header_that_is_no_host", []string{"http", srv.URL, "-H", "Host: a b"}, []string{"n " + srv.URL}, core.ExitFailed, `the header Host has "a b", which is not a host name`, "", 0},
		{"http_no_host", []string{"http", "http://:80/"}, []string{"n http://:80/"}, core.ExitFailed, `":80" has no host name`, "", 0},
		{"http_bad_header", []string{"http", srv.URL, "-H", "host"}, nil, core.ExitUsage, "bad header", "", 0},
		{"http_bad_scheme", []string{"http", "file:///etc/passwd"}, nil, core.ExitUsage, "bad URL", "", 0},
		{"http_unknown_method", []string{"http", "post", srv.URL}, nil, core.ExitUsage, "", "", 0},
		{"ws", []string{"ws", ws + "/a#b", "-s", "x"}, []string{"n " + ws + "/a"}, core.ExitFailed, "200 OK", "", 1},
		{"ws_files", []string{"ws", ws, "--rawfile", "f=../in.txt", "-s", "$f", "-o", "../page.txt"}, []string{"n " + ws, "r in.txt", "w page.txt"}, core.ExitFailed, "200 OK", "", 1},
		{"ws_redirect", []string{"ws", ws + "/?to=" + other.URL, "-s", "x"}, []string{"n " + ws + "/?to=" + other.URL}, core.ExitFailed, "302", "", 1},
		{"ws_other_site_of_the_server", []string{"ws", ws, "-H", "Host: site.example", "-s", "x"}, []string{"n " + ws, "n ws://site.example"}, core.ExitFailed, "", "", 1},
		{"ws_bad_header", []string{"ws", ws, "-H", "bad", "--rawfile", "f=../in.txt", "-s", "$f"}, []string{"r in.txt"}, core.ExitUsage, "bad header", "", 0},
		{"ws_bad_scheme", []string{"ws", srv.URL}, nil, core.ExitUsage, "", "", 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var told []string
			call := func(answer error) core.Outcome {
				told = nil
				here.Store(0)
				there.Store(0)
				return core.Exec(t.Context(), app.Registry(), tt.args, core.Env{Dir: dir, Stdin: strings.NewReader(""), Check: func(_ context.Context, g *gate.Gate) error {
					for _, a := range g.Accesses() {
						what := a.Target
						if a.Kind != gate.Network {
							rel, err := filepath.Rel(root, what)
							if err != nil {
								t.Error(err)
							}
							what = filepath.ToSlash(rel)
						} else if a.Inside || a.Tree {
							t.Errorf("%s: inside %v, tree %v", what, a.Inside, a.Tree)
						}
						told = append(told, map[gate.Kind]string{gate.Read: "r ", gate.Write: "w ", gate.Network: "n "}[a.Kind]+what)
					}
					return answer
				}})
			}
			made := func() (list []string) {
				for _, f := range []string{"page.txt", "ws/p.txt"} {
					if os.Remove(filepath.Join(root, f)) == nil {
						list = append(list, f)
					}
				}
				return list
			}

			o := call(errors.New("the user said no"))
			if !slices.Equal(told, tt.told) {
				t.Errorf("told %q, want %q", told, tt.told)
			}
			if o.Code != core.ExitPrecondition || o.Stderr != "error: the user said no\n" || o.Stdout != "" {
				t.Errorf("refused: exit %d, %q, %q", o.Code, o.Stdout, o.Stderr)
			}
			if n, m := here.Load(), made(); n+there.Load() != 0 || m != nil {
				t.Errorf("refused: %d requests, wrote %q", n+there.Load(), m)
			}

			o = call(nil)
			if o.Code != tt.code || !strings.Contains(o.Stdout+o.Stderr, tt.has) {
				t.Errorf("exit %d, want %d with %q:\n%s%s", o.Code, tt.code, tt.has, o.Stdout, o.Stderr)
			}
			if here.Load() != tt.calls || there.Load() != 0 {
				t.Errorf("%d requests, want %d; %d at the other server, want none", here.Load(), tt.calls, there.Load())
			}
			if m := strings.Join(made(), " "); m != tt.made {
				t.Errorf("wrote %q, want %q", m, tt.made)
			}
		})
	}

	// kx itself follows the redirect, as before.
	o := core.Exec(t.Context(), app.Registry(), []string{"http", srv.URL + "/?to=" + other.URL}, core.Env{Dir: dir})
	if o.Code != core.ExitOK || !strings.Contains(o.Stdout, "final URL: "+other.URL+"\nother") {
		t.Errorf("without a check: exit %d\n%s%s", o.Code, o.Stdout, o.Stderr)
	}
}
