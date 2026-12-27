// SPDX-License-Identifier: Apache-2.0

package httpget_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/christiankakesa/kitnix/internal/app"
	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/httpget"
	"github.com/christiankakesa/kitnix/internal/testutil"
)

const page = `<!doctype html><html><head><title> Demo  page </title><style>body{}</style>
<script>alert(1)</script></head><body>
<nav><a href="/">Home</a> <a href="/docs">Docs</a></nav>
<h1>Welcome</h1>
<p>Some <b>bold</b> text and a <a href="/x">link</a>.</p>
<div hidden>secret</div><div style="display: none">gone</div>
<ul><li>one</li><li>two <em>items</em></li></ul>
<pre>line 1
  indented 2</pre>
<table><tr><th>k</th><th>v</th></tr><tr><td>a</td><td>1</td></tr></table>
<img src="x.png" alt="a cat">
</body></html>`

func server(t *testing.T) *httptest.Server {
	mux := http.NewServeMux()
	mux.HandleFunc("/json", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"name":"kx","tags":["a","b"],"n":3}`)
	})
	mux.HandleFunc("/long", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		one := `"` + strings.Repeat("word ", 100) + `"`
		fmt.Fprint(w, "["+strings.Repeat(one+",", 299)+one+"]")
	})
	mux.HandleFunc("/paragraphs", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		for i := 1; i <= 12; i++ {
			fmt.Fprintf(w, "<p>Paragraph %d: %s the end.</p>\n", i, strings.TrimSpace(strings.Repeat("word ", 75)))
		}
	})
	mux.HandleFunc("/objects", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		for i := range 30 {
			fmt.Fprintf(w, `{"name":%q,"text":%q}`+"\n", strings.Repeat("n", 120), strings.Repeat("t", 40+20*i))
		}
	})
	mux.HandleFunc("/wide", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		fmt.Fprintf(w, "%s。\n%s。\nlast\n", strings.Repeat("一", 9000), strings.Repeat("二", 9000))
	})
	mux.HandleFunc("/long-json-url", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/json?q="+strings.Repeat("x", 900), http.StatusFound)
	})
	mux.HandleFunc("/long-missing", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprint(w, strings.Repeat("gone ", 5000))
	})
	mux.HandleFunc("/minified", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/javascript")
		fmt.Fprint(w, strings.Repeat("f(1);", 5000))
	})
	mux.HandleFunc("/long-url", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/text?q="+strings.Repeat("x", 5000), http.StatusFound)
	})
	mux.HandleFunc("/html", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, page)
	})
	for path, p := range map[string]struct{ ctype, body string }{
		"/twice":     {"text/html,text/html; charset=utf-8", page},
		"/form":      {"text/html", "<title>T</title><body><form action=/s><p>All of it</p><input name=q><button>Go</button></form></body>"},
		"/by-script": {"text/html", "<title>App</title><body><div id=root></div><script src=a.js></script></body>"},
		"/no-text":   {"text/html", "<body><img src=a.png></body>"},
		"/empty":     {"text/html", ""},
		"/bom":       {"text/html; charset=utf-8", "\ufeff<!doctype html><html><head><title>App</title></head><body><script></script></body></html>"},
	} {
		mux.HandleFunc(path, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", p.ctype)
			fmt.Fprint(w, p.body)
		})
	}
	mux.HandleFunc("/bot-check", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprint(w, "<title>Just a moment...</title><script></script>")
	})
	mux.HandleFunc("/text", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		for i := 1; i <= 300; i++ {
			fmt.Fprintf(w, "line %d\n", i)
		}
	})
	mux.HandleFunc("/big", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		fmt.Fprint(w, strings.Repeat("abcdefghi\n", 300))
	})
	mux.HandleFunc("/png", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte("\x89PNG\r\n\x1a\n\x00\x00\x00\x0dIHDR"))
	})
	mux.HandleFunc("/missing", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprint(w, "no such thing\n")
	})
	mux.HandleFunc("/redirect", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/json", http.StatusFound)
	})
	mux.HandleFunc("/loop", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/loop", http.StatusFound)
	})
	mux.HandleFunc("/latin1", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=iso-8859-1")
		_, _ = w.Write([]byte("caf\xe9\n"))
	})
	mux.HandleFunc("/slow", func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(3 * time.Second):
		case <-r.Context().Done():
		}
	})
	mux.HandleFunc("/echo", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"x_test":%q,"accept":%q,"ua_kx":%t}`, r.Header.Get("X-Test"), r.Header.Get("Accept"),
			strings.HasPrefix(r.Header.Get("User-Agent"), "kx/"))
	})
	mux.HandleFunc("/head", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		w.Header().Set("X-Custom", "yes")
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func TestGolden(t *testing.T) {
	srv := server(t)
	u := srv.URL
	dir := t.TempDir()
	cases := []testutil.Case{
		{Name: "json", Args: []string{"http", "get", u + "/json"}},
		{Name: "jq", Args: []string{"http", "get", u + "/json", "--jq", ".tags[]", "-r"}},
		{Name: "width_default", Args: []string{"http", "get", u + "/paragraphs", "--limit", "11"}},
		{Name: "width_small_output_whole", Args: []string{"http", "get", u + "/paragraphs", "--limit", "2"}},
		{Name: "width_wide_next_keeps_it", Args: []string{"http", "get", u + "/paragraphs", "--limit", "11", "--width", "405"}},
		{Name: "width_minified", Args: []string{"http", "get", u + "/minified"}},
		{Name: "width_quiet_hidden_url", Args: []string{"http", "get", u + "/long-url", "--limit", "2", "-q"}},
		{Name: "width_jq", Args: []string{"http", "get", u + "/json", "--jq", `[range(12)|"word"*90]`, "--width", "100", "--limit", "3"}},
		{Name: "width_zero", Args: []string{"http", "get", u + "/json", "--width", "0"}},
		{Name: "width_jq_url", Args: []string{"http", "get", u + "/long-json-url", "--jq", ".n"}},
		{Name: "width_not_saved", Args: []string{"http", "get", u + "/long-missing"}},
		{Name: "quiet", Args: []string{"http", "get", u + "/json", "--jq", ".tags[0]", "-r", "-q"}},
		{Name: "quiet_paged", Args: []string{"http", "get", u + "/text", "--limit", "3", "-q"}},
		{Name: "quiet_redirect", Args: []string{"http", "get", u + "/redirect", "-q"}},
		{Name: "quiet_not_found", Args: []string{"http", "get", u + "/missing", "-q"}},
		{Name: "quiet_no_result", Args: []string{"http", "get", u + "/json", "--jq", "empty", "-q"}},
		{Name: "jq_long", Args: []string{"http", "get", u + "/long", "--jq", ".[0]"}},
		{Name: "jq_long_many", Args: []string{"http", "get", u + "/long", "--jq", ".[:8][]", "--limit", "2"}},
		{Name: "jq_not_json", Args: []string{"http", "get", u + "/html", "--jq", "."}},
		{Name: "html", Args: []string{"http", "get", u + "/html"}},
		{Name: "html_source", Args: []string{"http", "get", u + "/html", "--html", "--limit", "3"}},
		{Name: "html_type_twice", Args: []string{"http", "get", u + "/twice", "--limit", "3"}},
		{Name: "html_form", Args: []string{"http", "get", u + "/form"}},
		{Name: "html_by_script", Args: []string{"http", "get", u + "/by-script"}},
		{Name: "html_by_script_json", Args: []string{"http", "get", u + "/by-script", "--json"}},
		{Name: "html_by_script_quiet", Args: []string{"http", "get", u + "/by-script", "-q"}},
		{Name: "html_by_script_source", Args: []string{"http", "get", u + "/by-script", "--html"}},
		{Name: "html_bot_check_quiet", Args: []string{"http", "get", u + "/bot-check", "-q"}},
		{Name: "html_no_text", Args: []string{"http", "get", u + "/no-text"}},
		{Name: "html_empty", Args: []string{"http", "get", u + "/empty"}},
		{Name: "html_byte_order_mark", Args: []string{"http", "get", u + "/bom"}},
		{Name: "text_paged", Args: []string{"http", "get", u + "/text", "--limit", "5", "--offset", "10"}},
		{Name: "max_size", Args: []string{"http", "get", u + "/big", "--max-size", "1KB", "--limit", "2"}},
		{Name: "max_size_out", Args: []string{"http", "get", u + "/big", "--max-size", "1KB", "-o", "big.txt"}},
		{Name: "binary", Args: []string{"http", "get", u + "/png"}},
		{Name: "binary_out", Args: []string{"http", "get", u + "/png", "-o", "img.png"}},
		{Name: "not_found", Args: []string{"http", "get", u + "/missing"}},
		{Name: "redirect", Args: []string{"http", "get", u + "/redirect"}},
		{Name: "redirect_loop", Args: []string{"http", "get", u + "/loop"}},
		{Name: "latin1", Args: []string{"http", "get", u + "/latin1"}},
		{Name: "timeout", Args: []string{"http", "get", u + "/slow", "-t", "100ms"}},
		{Name: "headers_sent", Args: []string{"http", "get", u + "/echo", "-H", "X-Test: hi", "--jq", "."}},
		{Name: "head", Args: []string{"http", "head", u + "/head"}},
		{Name: "bad_method", Args: []string{"http", "post", u + "/json"}},
		{Name: "bad_url", Args: []string{"http", "get", "ftp://example.com/x"}},
		{Name: "bad_size", Args: []string{"http", "get", u + "/json", "--max-size", "lots"}},
	}
	testutil.RunGolden(t, app.Registry(), dir, cases, func(s string) string {
		s = strings.ReplaceAll(s, u, "$URL")
		return testutil.Mask(s,
			` in \d+(\.\d+)?(ms|s|µs)\b`, " in DUR", `"ms":\d+`, `"ms":N`,
			`(?m)^(Date|Content-Length): .*\n`, "",
		)
	})
	b, err := os.ReadFile(filepath.Join(dir, "img.png"))
	if err != nil || !strings.HasPrefix(string(b), "\x89PNG") {
		t.Errorf("img.png not saved: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "big.txt")); err == nil {
		t.Error("big.txt saved although over --max-size")
	}
}

// The OS error text differs per platform, so only the exit code is checked.
// The width a hint names shows the lines of that page whole.
func TestWidthHintIsTrue(t *testing.T) {
	u := server(t).URL
	width := regexp.MustCompile(`--width (\d+) shows them whole`)
	for _, args := range [][]string{
		{u + "/paragraphs"},
		{u + "/paragraphs", "-q"},
		{u + "/paragraphs", "--offset", "1"},
		{u + "/paragraphs", "--headers", "--limit", "11"},
		{u + "/objects", "--jq", "."},
		{u + "/objects", "--jq", ".text", "-r", "--offset", "15"},
	} {
		args = append([]string{"http", "get"}, args...)
		o := testutil.Exec(t, app.Registry(), t.TempDir(), args...)
		m := width.FindStringSubmatch(o.Stdout)
		if m == nil {
			t.Errorf("%q: no hint in %.300s", args, o.Stdout)
			continue
		}
		o = testutil.Exec(t, app.Registry(), t.TempDir(), append(args, "--width", m[1])...)
		if strings.Contains(o.Stdout, " chars)") || strings.Contains(o.Stdout, "hint:") || strings.Count(o.Stdout, "\n") < 10 {
			t.Errorf("%q --width %s: %.300s", args, m[1], o.Stdout)
		}
	}

	// A wider layout has fewer lines, so the same offset can be past its end.
	o := testutil.Exec(t, app.Registry(), t.TempDir(), "http", "get", u+"/objects", "--jq", ".", "--offset", "30", "--limit", "60")
	if !strings.Contains(o.Stdout, "start again without --offset") {
		t.Errorf("laid out, with an offset: %s", o.Stdout)
	}
}

// Lines that do not fit one output together are on pages of their own.
func TestWideLinesArePaged(t *testing.T) {
	u := server(t).URL
	for _, quiet := range []string{"--quiet", "--quiet=false"} {
		var got strings.Builder
		for offset := range 3 {
			o := testutil.Exec(t, app.Registry(), t.TempDir(), "http", "get", u+"/wide", "--width", "9100", quiet, "--offset", strconv.Itoa(offset), "--limit", "3")
			got.WriteString(o.Stdout)
			if strings.Contains(o.Stdout, " chars)") {
				t.Errorf("%s, offset %d: a line is clipped", quiet, offset)
			}
			if next := fmt.Sprintf("--offset %d", offset+1); offset == 0 && !strings.Contains(o.Stdout, next) {
				t.Errorf("%s: no next page %q", quiet, next)
			}
		}
		for _, end := range []string{"一。\n", "二。\n", "last\n"} {
			if !strings.Contains(got.String(), end) {
				t.Errorf("%s: no page shows %q", quiet, end)
			}
		}
	}
}

func TestRefused(t *testing.T) {
	o := testutil.Exec(t, app.Registry(), t.TempDir(), "http", "get", "http://127.0.0.1:1/x")
	if o.Code != 7 || !strings.Contains(o.Stderr, "127.0.0.1:1") {
		t.Errorf("code %d, stderr %q", o.Code, o.Stderr)
	}
}

func TestParseSize(t *testing.T) {
	for in, want := range map[string]int64{"512": 512, "1KB": 1024, "1.5k": 1536, "10MB": 10 << 20, "2 GB": 2 << 30, "7b": 7, "9999999999GB": 1 << 50, "0.1": 1} {
		got, err := httpget.ParseSize(in)
		if err != nil || got != want {
			t.Errorf("ParseSize(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "x", "-1", "0", "nan", "inf", "-inf", "infGB"} {
		if _, err := httpget.ParseSize(bad); err == nil {
			t.Errorf("ParseSize(%q) accepted", bad)
		}
	}
}

// Following next: after the byte cap must show every result once, although
// each page starts with the status line.
func TestJQBytesCapSkipsNothing(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, "["+strings.Repeat(`"`+strings.Repeat("x", 250)+`",`, 199)+`"end"]`)
	}))
	defer srv.Close()
	out := testutil.Exec(t, app.Registry(), t.TempDir(), "http", "get", srv.URL, "--jq", ".[]").Stdout
	shown := strings.Count(out, `"xxx`)
	if want := fmt.Sprintf("--offset %d", shown); !strings.Contains(out, "output cut at") || !strings.HasSuffix(strings.TrimSpace(out), want) {
		t.Errorf("%d results shown, want a cut ending in %q; got the end %q", shown, want, out[max(0, len(out)-300):])
	}
}

// The same with --json, where the 64 KiB cap shortens the results.
func TestJQJSONCapSkipsNothing(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, "50000")
	}))
	defer srv.Close()
	o := testutil.Exec(t, app.Registry(), t.TempDir(), "http", srv.URL, "--jq", "range(.)", "--json", "--limit", "50000", "--offset", "100")
	var r struct {
		Data struct{ Results struct{ Results []int } }
		Page struct {
			Start, End, Total int
			Next              string
		}
	}
	if err := json.Unmarshal([]byte(o.Stdout), &r); err != nil {
		t.Fatalf("%v:\n%.300s%s", err, o.Stdout, o.Stderr)
	}
	got, p := r.Data.Results.Results, r.Page
	if len(got) == 0 || got[0] != 100 || p.End != 100+len(got) || p.End >= p.Total || !strings.Contains(p.Next, fmt.Sprintf("--offset %d", p.End)) {
		t.Errorf("%d results on page %+v", len(got), p)
	}
}

// The method is get when only a URL is given, in the CLI and over MCP.
func TestDefaultMethod(t *testing.T) {
	srv := server(t)
	reg := app.Registry()
	u := srv.URL + "/text"
	for _, c := range []struct {
		args []string
		code int
		want string
	}{
		{[]string{u, "--limit", "5"}, core.ExitOK, "next: kx http get " + u + " --limit 5 --offset 5"},
		{[]string{"--limit", "5", u}, core.ExitOK, "line 1\n"},
		{[]string{u, u}, core.ExitUsage, "takes one URL"},
		{[]string{"get"}, core.ExitUsage, "missing argument <url>"},
		{[]string{"example.com"}, core.ExitUsage, `unsupported method "example.com"`},
		{nil, core.ExitUsage, "missing argument <url>"},
		{[]string{"ftp://example.com/x"}, core.ExitUsage, "bad URL"},
	} {
		o := testutil.Exec(t, reg, t.TempDir(), append([]string{"http"}, c.args...)...)
		if o.Code != c.code || !strings.Contains(o.Stdout+o.Stderr, c.want) {
			t.Errorf("%q: exit %d, want %d with %q:\n%s%s", c.args, o.Code, c.code, c.want, o.Stdout, o.Stderr)
		}
	}
	in, err := core.ParseParams(reg.Get("http"), map[string]any{"url": u})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(in.Args, " "); got != "get "+u {
		t.Errorf("MCP arguments = %q", got)
	}
}

func TestHostHeader(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "host "+r.Host) }))
	defer srv.Close()
	if o := testutil.Exec(t, app.Registry(), t.TempDir(), "http", srv.URL, "-H", "host: app.test"); !strings.Contains(o.Stdout, "host app.test") {
		t.Errorf("%s%s", o.Stdout, o.Stderr)
	}
}
