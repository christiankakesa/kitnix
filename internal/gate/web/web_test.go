// SPDX-License-Identifier: Apache-2.0

package web

import (
	"bytes"
	"cmp"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/christiankakesa/kitnix/internal/gate"
)

func follow(*http.Request, []*http.Request) error { return nil }

func parse(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func TestAccess(t *testing.T) {
	for _, tt := range []struct {
		name, given, host string
		want              []string
	}{
		{"Access_as_given", "https://example.com/a?b=c", "example.com", []string{"https://example.com/a?b=c"}},
		{"Access_fragment_is_not_sent", "http://example.com:8080/a#b", "", []string{"http://example.com:8080/a"}},
		{"Access_name_before_the_at_is_not_the_server", "https://trusted.example@example.com/", "example.com", []string{"https://trusted.example@example.com/"}},
		{"Access_letters_of_another_alphabet", "https://еxample.com:444/", "", []string{"https://xn--xample-2of.com:444/"}},
		{"Access_wide_letters_are_plain_ones", "https://\uff45xample\u3002com/", "", []string{"https://example.com/"}},
		{"Access_escaped_letters", "https://%D0%B5xample.com/", "", []string{"https://xn--xample-2of.com/"}},
		{"Access_IPv6", "ws://[::1]:9222/x", "", []string{"ws://[::1]:9222/x"}},
		{"Access_same_site", "https://example.com/", "EXAMPLE.com", []string{"https://example.com/"}},
		{"Access_other_site_of_the_server", "https://example.com/a", "other.example", []string{"https://example.com/a", "https://other.example/a"}},
		{"Access_other_site_with_a_port", "http://127.0.0.1:1/a", "other.example:80", []string{"http://127.0.0.1:1/a", "http://other.example:80/a"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var got []string
			for _, a := range Access(tt.given, parse(t, tt.given), tt.host) {
				if a.Kind != gate.Network {
					t.Errorf("kind %d", a.Kind)
				}
				got = append(got, a.Path)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

// What the host is told is what is looked up, what the server gets, and what a proxy is asked
// for. Or nothing is sent.
func TestToldIsWhatIsSent(t *testing.T) {
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { got = append(got, r.Host, r.URL.Host) }))
	defer srv.Close()
	for _, tt := range []struct {
		host, header string
		want         string // the names told; empty: nothing is sent
	}{
		{"example.com", "", "example.com"},
		{"EXAMPLE.com:80", "", "EXAMPLE.com:80"},
		{"example.com.", "", "example.com."},
		{"example.com:", "", "example.com"},
		{"0x7f.1", "", "0x7f.1"},
		{"[::1]", "", "[::1]"},
		{"[fe80::1%lo]:81", "", "[fe80::1%lo]:81"},
		{"[fe80::1%lo]:81", "[fe80::1%lo]:81", "[fe80::1%lo]:81"},
		{"[::1%lo]", "", ""},
		{"[::1%.example.com]", "", ""},
		{"[fe80::1%.example.com]", "", ""},
		{"[::ffff:169.254.169.254%.example.com]", "", ""},
		{"[::ffff:169.254.169.254%lo]", "", ""},
		{"[fe80::1%\"00]", "", ""},
		{"[fe80::1%a b]", "", ""},
		{"a.test", "[::1%lo]", ""},
		{"a%2eb.test", "", ""},
		{"%EF%BD%85vil.test", "a.test", ""},
		{"a<b", "", ""},
		{"a.test", "a<b", ""}, {"a.test", `a"b`, ""},
		{"b\u00fccher.example", "", "xn--bcher-kva.example"},
		{"stra\u00dfe.example", "", "xn--strae-oqa.example"},
		{"\uff4cocalhost:81", "", "localhost:81"},
		{"a\u3002b", "", "a.b"},
		{"\u212aitnix.test", "", "kitnix.test"},
		{"a\u00adb.test", "", "ab.test"},
		{"localhost\u3002xn--", "", ""},
		{"\u2100.test", "", ""},
		{"a\uff0fb.test", "", ""},
		{"a\u200db.test", "", ""},
		{"-\u00fc.test", "", ""},
		{"\U0001f600.test", "", "xn--e28h.test"},
		{":80", "", ""},
		{"\u00ad:80", "", ""},
		{"a.test", "b.test", "a.test b.test"},
		{"a.test", "a.test:80", "a.test a.test:80"},
		{"a.test", "A.test", "a.test"},
		{"localhost", "localho\u017ft", "localhost"},
		{"kitnix.test", "\u212aitnix.test", "kitnix.test"},
		{"a.test", "\uff45xample.com", "a.test example.com"},
		{"a.test", "\u0435xample.com:81", "a.test xn--xample-2of.com:81"},
		{"a.test", "a:b", ""}, {"a.test", "a b", ""}, {"a.test", "a/b", ""}, {"a.test", "me@b", ""}, {"a.test", "::1", ""}, {"a.test", ":81", ""},
		{"a.test", "a:80:90", ""}, {"a.test", "a\r\nX: y", ""}, {"a.test", "\u2100.test", ""}, {"a.test", "a%2eb", ""},
	} {
		for _, proxy := range []bool{false, true} {
			t.Run(fmt.Sprintf("%q_%q_%v", tt.host, tt.header, proxy), func(t *testing.T) {
				req := (&http.Request{Method: http.MethodGet, URL: &url.URL{Scheme: "http", Host: tt.host, Path: "/"}, Host: tt.header}).WithContext(t.Context())
				list := Access("", req.URL, req.Host)
				var names []string
				for _, a := range list {
					names = append(names, parse(t, a.Path).Host)
				}
				o := Options{Redirect: follow, Timeout: 10 * time.Second}
				if proxy {
					o.Proxy = func(*http.Request) (*url.URL, error) { return url.Parse(srv.URL) }
				}
				c := New(gate.Hold(t.Context(), t.TempDir(), list), o)
				defer c.Close()
				dialed := ""
				c.http.Transport.(*http.Transport).DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
					dialed = addr
					return (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
				}
				got = nil
				resp, err := c.Do(req)
				if tt.want == "" {
					if err == nil || dialed != "" || got != nil {
						t.Errorf("told %q, looked up %q, sent %q, error %v; want nothing sent", names, dialed, got, err)
					}
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				resp.Body.Close()
				if strings.Join(names, " ") != tt.want {
					t.Errorf("told %q, want %q", names, tt.want)
				}
				site := strings.Replace(names[len(names)-1], "%lo", "", 1) // a zone is of this machine, and not sent
				if got[0] != site || proxy && got[1] != site {
					t.Errorf("told %q, sent %q", names, got)
				}
				if u := (&url.URL{Host: names[0]}); !proxy && dialed != net.JoinHostPort(u.Hostname(), cmp.Or(u.Port(), "80")) {
					t.Errorf("told %q, looked up %s", names, dialed)
				}
			})
		}
	}
}

// A name that is told can be read again, and is the same then: that is how a gate compares.
func FuzzAccess(f *testing.F) {
	for _, s := range []string{"example.com", "a<b", "%25EF%25BD%2585vil.test", "[fe80::1%25eth0]", "\uff4cocalhost:81", "localhost\u3002xn--", "[::1%25a]:80", ":80", "a\"b<c", "a%C3%BC.b", "\u212a_x.test"} {
		f.Add(s, "")
		f.Add("a.test:8080", s)
	}
	f.Fuzz(func(t *testing.T, host, header string) {
		u, err := url.Parse("http://" + host + "/")
		if err != nil || u.Host == "" {
			t.Skip("not a URL")
		}
		list := Access("", u, header)
		req := &http.Request{URL: u, Host: header}
		if reach(gate.Hold(t.Context(), "", list), req, gate.Hold(t.Context(), "", list).Reach) != nil {
			return
		}
		told := map[string]bool{}
		for _, a := range list {
			told[parse(t, a.Path).Host] = true
		}
		if !told[req.URL.Host] || !told[req.Host] || !isASCII(req.URL.Host+req.Host) || req.URL.Hostname() == "" {
			t.Errorf("%q, %q: told %v, asks %q for %q", host, header, told, req.URL.Host, req.Host)
		}
		site := req.Host
		if i, j := strings.IndexByte(site, '%'), strings.LastIndexByte(site, ']'); 0 < i && i < j {
			site = site[:i] + site[j:] // a zone is not sent
		}
		req.Method = http.MethodGet
		for i, write := range []func(io.Writer) error{req.Write, req.WriteProxy} {
			var b bytes.Buffer
			if err := write(&b); err != nil {
				t.Fatalf("%q, %q: %v", host, header, err)
			}
			line, rest, _ := strings.Cut(b.String(), "\r\n")
			if first, _, _ := strings.Cut(rest, "\r\n"); first != "Host: "+site || i == 1 && line != "GET http://"+site+req.URL.RequestURI()+" HTTP/1.1" {
				t.Errorf("%q, %q: told %v, sends %q, %q", host, header, told, line, first)
			}
		}
	})
}

// Each request is checked, also one that a server or a proxy is asked for later.
func TestClientAsksTheGate(t *testing.T) {
	var reached atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		reached.Add(1)
		fmt.Fprint(w, "other")
	}))
	defer other.Close()
	mux := http.NewServeMux()
	mux.HandleFunc("/to", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", r.URL.Query().Get("u"))
		w.WriteHeader(http.StatusFound)
	})
	mux.HandleFunc("/page", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "page for ", r.Host) })
	srv := httptest.NewServer(mux)
	defer srv.Close()
	at, elsewhere := strings.TrimPrefix(srv.URL, "http://"), strings.TrimPrefix(other.URL, "http://")
	viaProxy := func(*http.Request) (*url.URL, error) { return url.Parse(other.URL) }

	for _, tt := range []struct {
		name     string
		declared string
		url      string
		proxy    func(*http.Request) (*url.URL, error)
		body     string // empty: refused
	}{
		{"Client_declared_server", srv.URL + "/page", srv.URL + "/page", nil, "page for " + at},
		{"Client_undeclared_server", srv.URL + "/page", other.URL, nil, ""},
		{"Client_nothing_declared", "", srv.URL + "/page", nil, ""},
		{"Client_redirect_to_another_page", srv.URL, srv.URL + "/to?u=/page", nil, "page for " + at},
		{"Client_redirect_by_the_whole_address", srv.URL, srv.URL + "/to?u=" + srv.URL + "/page", nil, "page for " + at},
		{"Client_redirect_to_another_port", srv.URL, srv.URL + "/to?u=" + other.URL, nil, ""},
		{"Client_redirect_without_a_scheme", srv.URL, srv.URL + "/to?u=//" + elsewhere + "/page", nil, ""},
		{"Client_redirect_to_another_name", srv.URL, srv.URL + "/to?u=" + strings.Replace(srv.URL, "127.0.0.1", "localhost", 1) + "/page", nil, ""},
		{"Client_redirect_to_TLS_at_another_port", srv.URL, srv.URL + "/to?u=https://" + at + "/page", nil, ""},
		{"Client_second_redirect", srv.URL, srv.URL + "/to?u=/to%3Fu=" + other.URL, nil, ""},
		{"Client_proxy_for_a_declared_server", "http://name.example/", "http://name.example/x", viaProxy, "other"},
		{"Client_proxy_for_an_undeclared_server", srv.URL, "http://name.example/x", viaProxy, ""},
		{"Client_proxy_itself_is_not_declared", other.URL, "http://name.example/x", viaProxy, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			reached.Store(0)
			var list []gate.Access
			if tt.declared != "" {
				list = Access(tt.declared, parse(t, tt.declared), "")
			}
			c := New(gate.Hold(t.Context(), t.TempDir(), list), Options{Proxy: tt.proxy, Redirect: follow, Timeout: 10 * time.Second})
			defer c.Close()
			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, tt.url, nil)
			if err != nil {
				t.Fatal(err)
			}
			resp, err := c.Do(req)
			if tt.body == "" {
				if !errors.Is(err, gate.ErrRefused) || reached.Load() != 0 {
					t.Errorf("error %v, %d requests at the other server; want ErrRefused, and none", err, reached.Load())
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			if b, err := io.ReadAll(resp.Body); err != nil || string(b) != tt.body {
				t.Errorf("%q, %v, want %q", b, err, tt.body)
			}
		})
	}
}

// A call that is over holds on to nothing: neither its time limit, nor its context, which can be that
// of a program that runs for days.
func TestCloseEndsTheClock(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "x") }))
	defer srv.Close()
	c := New(gate.Free(false), Options{Redirect: follow, Timeout: time.Hour})
	var clocks []*clock
	for range 2 {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		if c.clock.Err() != nil {
			t.Error("the body is still to be read, and the clock has ended:", c.clock.Err())
		}
		clocks = append(clocks, c.clock)
		resp.Body.Close()
	}
	if clocks[0].Err() == nil {
		t.Error("the next request has not ended the one before")
	}
	c.Close()
	for i, clock := range clocks {
		if clock.Err() == nil || clock.timer.Stop() || clock.leave() {
			t.Errorf("request %d still has its timer, or waits for the end of the call", i)
		}
	}
}

func TestClientWithoutAGate(t *testing.T) {
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://127.0.0.1:1/", nil)
	if err != nil {
		t.Fatal(err)
	}
	if resp, err := New(nil, Options{Redirect: follow}).Do(req); !errors.Is(err, gate.ErrRefused) {
		if err == nil {
			resp.Body.Close()
		}
		t.Errorf("error %v, want ErrRefused", err)
	}
}

// A server that does not answer must not keep the connections of the calls
// that gave up: kx mcp runs for days.
func TestNoConnectionStaysOpen(t *testing.T) {
	var open atomic.Int32
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	srv.EnableHTTP2 = true
	srv.Config.ConnState = func(_ net.Conn, s http.ConnState) {
		switch s {
		case http.StateNew:
			open.Add(1)
		case http.StateClosed:
			open.Add(-1)
		case http.StateActive, http.StateIdle, http.StateHijacked:
		}
	}
	srv.StartTLS()
	defer srv.Close()
	roots := srv.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs

	for i := range 20 {
		ctx, cancel := context.WithCancel(t.Context())
		client := New(gate.Free(false), Options{Timeout: 100 * time.Millisecond, Proxy: Proxy(nil), Redirect: follow,
			Control: func(string, string, syscall.RawConn) error { return nil }})
		client.http.Transport.(*http.Transport).TLSClientConfig = &tls.Config{RootCAs: roots}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL, nil)
		if err != nil {
			t.Fatal(err)
		}
		if i%2 == 1 { // half of them are cancelled instead
			time.AfterFunc(50*time.Millisecond, cancel)
		}
		if resp, err := client.Do(req); err == nil {
			resp.Body.Close()
			t.Fatal("the server answered")
		}
		client.Close()
		cancel()
	}
	for end := time.Now().Add(10 * time.Second); open.Load() > 0; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("%d connections stay open", open.Load())
		}
	}
}

// The proxy is that of the environment of the call.
func TestProxy(t *testing.T) {
	for _, name := range []string{"HTTP_PROXY", "http_proxy", "HTTPS_PROXY", "https_proxy"} {
		t.Setenv(name, "http://process.example:1")
	}
	for _, tt := range []struct {
		name, url, want string
		e               gate.Environ
		fails           bool
	}{
		{name: "Proxy_none", url: "http://a.example/", e: gate.Environ{}},
		{name: "Proxy_for_http", url: "http://a.example/", e: gate.Environ{"HTTP_PROXY=http://p.example:3128"}, want: "http://p.example:3128"},
		{name: "Proxy_for_http_is_not_for_https", url: "https://a.example/", e: gate.Environ{"HTTP_PROXY=http://p.example:3128"}},
		{name: "Proxy_for_https", url: "https://a.example/", e: gate.Environ{"https_proxy=p.example:3128"}, want: "http://p.example:3128"},
		{name: "Proxy_large_letters_first", url: "http://a.example/", e: gate.Environ{"http_proxy=http://small.example", "HTTP_PROXY=http://large.example"}, want: "http://large.example"},
		{name: "Proxy_not_for_this_name", url: "http://a.example/", e: gate.Environ{"HTTP_PROXY=http://p.example", "no_proxy=b.example,a.example"}},
		{name: "Proxy_not_for_this_computer", url: "http://127.0.0.1:8080/", e: gate.Environ{"HTTP_PROXY=http://p.example"}},
		{name: "Proxy_in_a_web_server_fails", url: "http://a.example/", e: gate.Environ{"HTTP_PROXY=http://p.example", "REQUEST_METHOD=GET"}, fails: true},
		{name: "Proxy_unreadable_fails", url: "http://a.example/", e: gate.Environ{"HTTP_PROXY=http://me:sec%ret@p.example"}, fails: true},
		{name: "Proxy_unreadable_for_https_fails", url: "https://a.example/", e: gate.Environ{"https_proxy=me:sec%ret@p.example"}, fails: true},
		{name: "Proxy_with_a_space_fails", url: "http://a.example/", e: gate.Environ{"HTTP_PROXY=http://me:sec ret@p.example"}, fails: true},
		{name: "Proxy_with_one_slash_fails", url: "http://a.example/", e: gate.Environ{"HTTP_PROXY=http:/p.example:3128"}, fails: true},
		{name: "Proxy_without_a_name_fails", url: "http://a.example/", e: gate.Environ{"HTTP_PROXY=http://me:secret@"}, fails: true},
		{name: "Proxy_name_alone", url: "http://a.example/", e: gate.Environ{"HTTP_PROXY=me:secret@p.example:3128"}, want: "http://me:secret@p.example:3128"},
		{name: "Proxy_with_an_empty_port", url: "http://a.example/", e: gate.Environ{"HTTP_PROXY=http://p.example:/"}, want: "http://p.example:/"},
		{name: "Proxy_number_alone", url: "http://a.example/", e: gate.Environ{"HTTP_PROXY=192.0.2.1:3128"}, want: "http://192.0.2.1:3128"},
		{name: "Proxy_unreadable_for_others", url: "http://a.example/", e: gate.Environ{"HTTPS_PROXY=http://me:sec%ret@p.example"}},
		{name: "Proxy_unreadable_not_for_this_name", url: "http://a.example/", e: gate.Environ{"HTTP_PROXY=http://me:sec%ret@p.example", "NO_PROXY=a.example"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if runtime.GOOS == "windows" && tt.name == "Proxy_large_letters_first" {
				t.Skip("the two are one variable here")
			}
			got, err := Proxy(tt.e)(&http.Request{URL: parse(t, tt.url)})
			text := ""
			if got != nil {
				text = got.String()
			}
			if text != tt.want || (err != nil) != tt.fails {
				t.Errorf("%q, error %v, want %q", text, err, tt.want)
			}
			if err != nil && strings.Contains(err.Error(), "sec") {
				t.Errorf("the error shows the password: %v", err)
			}
		})
	}
}
