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
	"github.com/christiankakesa/kitnix/internal/pdf/pdftest"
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
		"/terms": {"text/html; charset=utf-8", "<title>Terms</title><ul><li>Home</li><li>About</li></ul><h1>Terms</h1><p>Welcome.</p><p>You may not&nbsp;use the <b>Licensed\n  Material</b> for commercial purposes.</p>" +
			"<p>It’s “as is”.</p><p>No war&shy;ranty.</p><p>Bye.</p><pre>a\u200bb</pre>"},
		"/one-line": {"text/plain; charset=utf-8", strings.Repeat("é", 2500) + "first" + strings.Repeat("a", 2500) + "second" + strings.Repeat("一", 2500) + "\n"},
		"/empty":    {"text/html", ""},
		"/bom":      {"text/html; charset=utf-8", "\ufeff<!doctype html><html><head><title>App</title></head><body><script></script></body></html>"},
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
	mux.HandleFunc("/challenge", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Header().Set("Cf-Mitigated", "challenge")
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprint(w, "<title>Just a moment...</title><script></script>")
	})
	mux.HandleFunc("/challenge-by-script", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(http.StatusNonAuthoritativeInfo)
		fmt.Fprint(w, `<title>example.com</title><script>const challengeId = "x";</script><p>Disclosure policy</p>`)
	})
	mux.HandleFunc("/moved/links", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/guide/links", http.StatusFound) })
	mux.HandleFunc("/guide/links", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<title>Links</title><nav><a href="/">Home</a></nav><p>The <a href="terms.html?v=2&amp;x=1">full terms</a>, <a href="//example.com/a b ">spaced </a>out.</p>`+
			`<ul><li><a href="../up">up</a></li><li><a href="#here">here</a></li><li><a href="javascript:go()">go</a></li><li><a href="/icon"><svg></svg></a>icon</li></ul>`+
			`<a href="/card"><h3>Card</h3><p>Its text</p></a><a href="/logo"><img alt="Logo" src="l.png"></a><pre>see <a href="/pre">this</a>
next</pre><p><a href="mailto:a@example.com">Write</a> to <a>nobody</a> or <a href="http://[bad">a wrong one</a>.</p>`)
	})
	mux.HandleFunc("/frames", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, "<title>Moves</title>")
		for i := range 20 {
			fmt.Fprintf(w, "<h4>Move %d</h4><div class=startup>%d</div><div class=damage>%d.0/8.0</div><div class=lag>%d—10</div>", i, i, i, i)
		}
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
	mux.HandleFunc("/pdf", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain") // the bytes count, not the name
		_, _ = w.Write([]byte("%PDF-1.4\n1 0 obj\n"))
	})
	report, trailer := pdftest.Document([]pdftest.Page{
		{Content: "BT /F1 12 Tf 14 TL 72 720 Td (Loudness) Tj 0 -28 Td (The loudness was measured) Tj T* (twice, on two days.) Tj ET"},
		{Content: "0 0 100 100 re f"},
		{Content: pdftest.Text("End")},
	}, "")
	scan, scanTrailer := pdftest.Document([]pdftest.Page{{Content: "0 0 100 100 re f"}}, "")
	var pages []pdftest.Page
	for p := range 30 {
		lines := "BT /F1 12 Tf 14 TL 72 800 Td "
		for l := range 50 {
			lines += fmt.Sprintf("(row %d %s) Tj T* ", p*50+l, strings.Repeat("x", 60))
		}
		pages = append(pages, pdftest.Page{Content: lines + "ET"})
	}
	book, bookTrailer := pdftest.Document(pages, "")
	crowd, crowdTrailer := pdftest.Document([]pdftest.Page{{Content: "BT /F1 12 Tf 72 720 Td 0 Tz (" + strings.Repeat("a", 2_100_000) + ") Tj ET"}, {}}, "")
	sealed, err := os.ReadFile(filepath.Join("..", "pdf", "pdffile", "testdata", "encrypted", "r6.pdf"))
	if err != nil {
		t.Fatal(err)
	}
	for path, body := range map[string][]byte{
		"/report.pdf": report.Classic(trailer),
		"/scan.pdf":   scan.Classic(scanTrailer),
		"/junk.pdf":   append([]byte("\x00\x01junk\n"), report.Classic(trailer)...),
		"/sealed.pdf": sealed,
		"/locked.pdf": scan.Classic(scanTrailer + " /Encrypt << /Filter /Standard >>"),
		"/book.pdf":   book.Classic(bookTrailer),
		"/crowd.pdf":  crowd.Classic(crowdTrailer),
	} {
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/pdf")
			w.Header().Set("Content-Length", strconv.Itoa(len(body)))
			if r.URL.RawQuery == "gone" {
				w.WriteHeader(http.StatusGone)
			}
			_, _ = w.Write(body)
		})
	}
	mux.HandleFunc("/long-url.pdf", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/report.pdf?q="+strings.Repeat("x", 400), http.StatusFound)
	})
	mux.HandleFunc("/moved.pdf", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/report.pdf", http.StatusFound) })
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

// A page with too much text is refused. This is much work: with the time and the memory that a call has,
// a busy machine can come to one of these limits first.
func TestTooMuchText(t *testing.T) {
	u := server(t).URL + "/crowd.pdf"
	o := core.Exec(t.Context(), app.Registry(), []string{"http", "get", u, "-t", "5m"}, core.Env{MaxMemory: 6 << 30})
	want := "error: " + u + ", page 1: too large: over 2000000 letters or 16 MB of text\nnext: save it with -o <file>.pdf, and kx pdf text <file>.pdf --pages 1:100 shows a part\n"
	if o.Code != core.ExitLimit || o.Stderr != want || o.Stdout != "" {
		t.Errorf("exit %d\n%s%s", o.Code, o.Stdout, o.Stderr)
	}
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
		{Name: "html_challenge", Args: []string{"http", "get", u + "/challenge"}},
		{Name: "html_challenge_by_script", Args: []string{"http", "get", u + "/challenge-by-script"}},
		{Name: "html_challenge_json", Args: []string{"http", "get", u + "/challenge-by-script", "--json"}},
		{Name: "html_bare_numbers", Args: []string{"http", "get", u + "/frames", "--limit", "5"}},
		{Name: "links", Args: []string{"http", "get", u + "/moved/links", "--links"}},
		{Name: "links_find", Args: []string{"http", "get", u + "/guide/links", "--links", "--find", "terms", "-q"}},
		{Name: "links_and_source", Args: []string{"http", "get", u + "/guide/links", "--links", "--html"}},
		{Name: "links_and_jq", Args: []string{"http", "get", u + "/json", "--links", "--jq", "."}},
		{Name: "links_head", Args: []string{"http", "head", u + "/guide/links", "--links"}},
		{Name: "html_no_text", Args: []string{"http", "get", u + "/no-text"}},
		{Name: "html_empty", Args: []string{"http", "get", u + "/empty"}},
		{Name: "html_invisible", Args: []string{"http", "get", u + "/terms"}},
		{Name: "find", Args: []string{"http", u + "/terms", "--find", "(?i)commercial|warranty", "-C", "1"}},
		{Name: "find_default_context", Args: []string{"http", u + "/text", "--find", "^line 1[05]$", "-q"}},
		{Name: "find_paged", Args: []string{"http", u + "/text", "--find", "line 1.0", "-C", "0", "--limit", "3", "--offset", "3"}},
		{Name: "find_paged_quiet", Args: []string{"http", u + "/text", "--find", "line 1.0", "-C", "0", "--limit", "3", "-q"}},
		{Name: "find_past_end", Args: []string{"http", u + "/text", "--find", "line 1.0", "-C", "0", "--offset", "90"}},
		{Name: "find_json", Args: []string{"http", u + "/terms", "--find", "war", "-C", "1", "--json"}},
		{Name: "find_one_line", Args: []string{"http", u + "/one-line", "--find", "first|second", "--width", "40"}},
		{Name: "find_one_line_default", Args: []string{"http", u + "/one-line", "--find", "second"}},
		{Name: "find_minified", Args: []string{"http", u + "/minified", "--find", `f\(1\)`, "--limit", "2"}},
		{Name: "find_small_output_whole", Args: []string{"http", u + "/paragraphs", "--find", "Paragraph 3:"}},
		{Name: "find_long_lines", Args: []string{"http", u + "/paragraphs", "--find", "the end", "--limit", "2"}},
		{Name: "find_html_source", Args: []string{"http", u + "/html", "--html", "--find", "<h1>", "-C", "0"}},
		{Name: "find_in_json", Args: []string{"http", u + "/json", "--find", `"n"`, "-C", "1"}},
		{Name: "find_none", Args: []string{"http", u + "/text", "--find", "zzz", "-q"}},
		{Name: "find_none_json", Args: []string{"http", u + "/terms", "--find", "it's", "--json"}},
		{Name: "find_none_empty_match", Args: []string{"http", u + "/text", "--find", "z*"}},
		{Name: "find_none_typeset", Args: []string{"http", u + "/terms", "--find", `(?i)it's "as is"`}},
		{Name: "find_none_no_text", Args: []string{"http", u + "/by-script", "--find", "zzz"}},
		{Name: "find_none_cut_body", Args: []string{"http", u + "/big", "--find", "zzz", "--max-size", "1KB"}},
		{Name: "find_not_found", Args: []string{"http", u + "/missing", "--find", "such"}},
		{Name: "find_none_not_found", Args: []string{"http", u + "/missing", "--find", "zzz"}},
		{Name: "find_binary", Args: []string{"http", u + "/png", "--find", "x"}},
		{Name: "html_byte_order_mark", Args: []string{"http", "get", u + "/bom"}},
		{Name: "text_paged", Args: []string{"http", "get", u + "/text", "--limit", "5", "--offset", "10"}},
		{Name: "max_size_json", Args: []string{"http", "get", u + "/big", "--max-size", "20B", "--json"}},
		{Name: "max_size", Args: []string{"http", "get", u + "/big", "--max-size", "1KB", "--limit", "2"}},
		{Name: "max_size_out", Args: []string{"http", "get", u + "/big", "--max-size", "1KB", "-o", "big.txt"}},
		{Name: "binary", Args: []string{"http", "get", u + "/png"}},
		{Name: "pdf", Args: []string{"http", "get", u + "/report.pdf"}},
		{Name: "pdf_quiet", Args: []string{"http", "get", u + "/moved.pdf", "-q"}},
		{Name: "pdf_moved", Args: []string{"http", "get", u + "/moved.pdf", "--limit", "2", "--offset", "2"}},
		{Name: "pdf_json", Args: []string{"http", "get", u + "/report.pdf", "--json"}},
		{Name: "pdf_find", Args: []string{"http", "get", u + "/report.pdf", "--find", "measured twice", "-C", "0"}},
		{Name: "pdf_find_none", Args: []string{"http", "get", u + "/report.pdf", "--find", "quiet"}},
		{Name: "pdf_find_json", Args: []string{"http", "get", u + "/report.pdf", "--find", "twice", "-C", "1", "--json"}},
		{Name: "pdf_wide", Args: []string{"http", "get", u + "/moved.pdf", "--width", "8", "-q"}},
		{Name: "pdf_error_page", Args: []string{"http", "get", u + "/report.pdf?gone"}},
		{Name: "pdf_scan", Args: []string{"http", "get", u + "/scan.pdf"}},
		{Name: "pdf_after_other_bytes", Args: []string{"http", "get", u + "/junk.pdf", "--limit", "1"}},
		{Name: "pdf_find_none_long_url", Args: []string{"http", "get", u + "/long-url.pdf", "--find", "zebra"}},
		{Name: "pdf_no_password", Args: []string{"http", "get", u + "/sealed.pdf"}},
		{Name: "pdf_encrypted", Args: []string{"http", "get", u + "/locked.pdf"}},
		{Name: "pdf_encrypted_error_page", Args: []string{"http", "get", u + "/locked.pdf?gone"}},
		{Name: "pdf_encrypted_json", Args: []string{"http", "get", u + "/locked.pdf", "--json"}},
		{Name: "pdf_cut", Args: []string{"http", "get", u + "/book.pdf", "--max-size", "1KB"}},
		{Name: "pdf_out", Args: []string{"http", "get", u + "/report.pdf", "-o", "report.pdf"}},
		{Name: "pdf_damaged", Args: []string{"http", "get", u + "/pdf"}},
		{Name: "pdf_damaged_find", Args: []string{"http", "get", u + "/pdf", "--find", "obj"}},
		{Name: "binary_out", Args: []string{"http", "get", u + "/png", "-o", "img.png"}},
		{Name: "not_found", Args: []string{"http", "get", u + "/missing"}},
		{Name: "redirect", Args: []string{"http", "get", u + "/redirect"}},
		{Name: "redirect_loop", Args: []string{"http", "get", u + "/loop"}},
		{Name: "latin1", Args: []string{"http", "get", u + "/latin1"}},
		{Name: "timeout", Args: []string{"http", "get", u + "/slow", "-t", "1s"}},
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

// What cannot work is refused before anything is fetched.
func TestFindUsage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("fetched") }))
	defer srv.Close()
	for name, args := range map[string][]string{
		"Find_bad_regex_is_refused":       {"get", srv.URL, "--find", "a("},
		"Find_with_jq_is_refused":         {"get", srv.URL, "--find", "a", "--jq", "."},
		"Find_with_out_is_refused":        {"get", srv.URL, "--find", "a", "-o", "f"},
		"Find_with_head_is_refused":       {"head", srv.URL, "--find", "a"},
		"Find_negative_lines_are_refused": {"get", srv.URL, "--find", "a", "-C", "-1"},
		"Context_alone_is_refused":        {"get", srv.URL, "-C", "1"},
	} {
		t.Run(name, func(t *testing.T) {
			o := testutil.Exec(t, app.Registry(), t.TempDir(), append([]string{"http"}, args...)...)
			if o.Code != core.ExitUsage || !strings.Contains(o.Stderr, "\nnext: ") {
				t.Errorf("exit %d: %s", o.Code, o.Stderr)
			}
		})
	}
}

// Following next: shows each line of a PDF once, whatever cuts the parts.
func TestPDFPartsSkipNothing(t *testing.T) {
	u := server(t).URL + "/book.pdf"
	for _, args := range [][]string{
		{"--limit", "70"}, {"--limit", "70", "-q"}, {"--limit", "2000"}, {"--limit", "2000", "-q"}, {"--limit", "2000", "--headers"}, {"--limit", "2000", "--json"},
	} {
		offset, row, parts := "0", 0, 0
		for ; offset != ""; parts++ {
			o := testutil.Exec(t, app.Registry(), t.TempDir(), append([]string{"http", "get", u, "--offset", offset}, args...)...)
			for _, m := range regexp.MustCompile(`\brow (\d+) x`).FindAllStringSubmatch(o.Stdout, -1) {
				if m[1] != strconv.Itoa(row) {
					t.Fatalf("%q from %s: row %s, want %d", args, offset, m[1], row)
				}
				row++
			}
			offset = ""
			if m := regexp.MustCompile(`(?:--offset |"offset":")(\d+)`).FindStringSubmatch(o.Stdout); m != nil {
				offset = m[1]
			}
		}
		if row != 1500 || parts < 2 {
			t.Errorf("%q: %d rows of 1500 in %d parts", args, row, parts)
		}
	}
}

// Following next: shows each line with a match once, whatever cuts the pages.
func TestFindPagesSkipNothing(t *testing.T) {
	u := server(t).URL
	for _, c := range []struct {
		args []string
		want int // lines of output
	}{
		{[]string{u + "/text", "--find", "[05]$", "--limit", "7", "-C", "0"}, 60},
		{[]string{u + "/text", "--find", "[05]$", "--limit", "7", "-C", "1", "-q"}, 179},
		{[]string{u + "/wide", "--find", "。|last", "--width", "9100", "-q"}, 3},
		{[]string{u + "/minified", "--find", "f", "--width", "2000", "--headers"}, 0},
	} {
		offset, lines := "0", 0
		seen := map[string]bool{}
		for range 200 {
			o := testutil.Exec(t, app.Registry(), t.TempDir(), append([]string{"http", "get", "--offset", offset}, c.args...)...)
			for l := range strings.Lines(o.Stdout) {
				if !regexp.MustCompile(`^\d+[:-] `).MatchString(l) {
					continue
				}
				if seen[l] {
					t.Fatalf("%q: twice: %.80s", c.args, l)
				}
				seen[l] = true
				lines++
			}
			m := regexp.MustCompile(`next: .*--offset (\d+)`).FindStringSubmatch(o.Stdout)
			if m == nil {
				break
			}
			if m[1] != strconv.Itoa(lines) {
				t.Fatalf("%q: next offset %s after %d lines", c.args, m[1], lines)
			}
			offset = m[1]
		}
		if c.want > 0 && lines != c.want || lines < 3 {
			t.Errorf("%q: %d lines, want %d", c.args, lines, c.want)
		}
	}
}

// A match is in the output also when the line is larger than an output can be.
func TestFindShowsTheMatch(t *testing.T) {
	line := strings.Repeat("一", 40_000) + "TARGET" + strings.Repeat("b", 40_000)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("X-Long", strings.Repeat("h", 1500))
		fmt.Fprint(w, line)
	}))
	defer srv.Close()
	for _, width := range []string{"10", "300", "9000", "40000", "200000", "9223372036854775807"} {
		o := testutil.Exec(t, app.Registry(), t.TempDir(), "http", srv.URL, "--find", "TARGET", "--width", width)
		if o.Code != core.ExitOK || !strings.Contains(o.Stdout, "TARGET") {
			t.Errorf("--width %s: exit %d, no match in %d bytes", width, o.Code, len(o.Stdout))
		}
	}
	for _, find := range []string{"TARGET", "zzz"} {
		o := testutil.Exec(t, app.Registry(), t.TempDir(), "http", srv.URL, "--headers", "--find", find, "--width", "2000")
		if !strings.Contains(o.Stdout, "X-Long: "+strings.Repeat("h", 1500)+"\n") {
			t.Errorf("--find %s: the header is cut", find)
		}
	}

	// A script gets whole lines, with a page of its own too, unless it asks for a width.
	for name, c := range map[string]struct {
		more  []string
		whole bool
	}{
		"Find_script_gets_whole_lines":               {nil, true},
		"Find_script_with_a_limit_gets_whole_lines":  {[]string{"--limit", "5"}, true},
		"Find_script_with_a_width_gets_shorter_ones": {[]string{"--width", "50"}, false},
	} {
		t.Run(name, func(t *testing.T) {
			args := append([]string{"http", "get", srv.URL, "--json", "--find", "TARGET"}, c.more...)
			o := core.Exec(t.Context(), app.Registry(), args, core.Env{Dir: t.TempDir(), Mode: core.ModeScript, Whole: true})
			if strings.Contains(o.Stdout, line) != c.whole || !strings.Contains(o.Stdout, "TARGET") {
				t.Errorf("exit %d, %d bytes: %.200s", o.Code, len(o.Stdout), o.Stderr)
			}
		})
	}
}

// Some MCP clients send every optional field, empty.
func TestFindEmptyValues(t *testing.T) {
	u := server(t).URL
	o := testutil.Exec(t, app.Registry(), t.TempDir(), "http", "get", u+"/text", "--find", "line 5$", "--jq", "", "--out", "")
	if o.Code != core.ExitOK || !strings.Contains(o.Stdout, "5: line 5\n") {
		t.Errorf("exit %d: %s%s", o.Code, o.Stdout, o.Stderr)
	}
	o = testutil.Exec(t, app.Registry(), t.TempDir(), "http", "get", u+"/text", "--find", "", "--context", "0")
	if o.Code != core.ExitOK || !strings.Contains(o.Stdout, "\nline 1\n") {
		t.Errorf("without a regex: exit %d: %.200s%s", o.Code, o.Stdout, o.Stderr)
	}
}

// No hint names a width when no line is cut.
func TestFindNoFalseHint(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		for range 20 {
			fmt.Fprintln(w, "x"+strings.Repeat("a", 327))
		}
	}))
	defer srv.Close()
	o := testutil.Exec(t, app.Registry(), t.TempDir(), "http", srv.URL, "--find", "x")
	if strings.Contains(o.Stdout, "chars)") || strings.Contains(o.Stdout, "hint:") {
		t.Errorf("%.400s", o.Stdout[max(0, len(o.Stdout)-400):])
	}
}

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
		{u + "/paragraphs", "--find", "the end"},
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

// The OS error text differs per platform, so only the exit code is checked.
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
