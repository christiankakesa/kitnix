// SPDX-License-Identifier: Apache-2.0

package web

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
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

// The name that a host is told is the one that is looked up.
func TestToldIsWhatIsLookedUp(t *testing.T) {
	names := []string{"example.com", "EXAMPLE.com", "example.com.", "127.1", "0x7f.1", "[::1]", "b\u00fccher.example", "stra\u00dfe.example", "\u0435xample.com",
		"\uff45\uff58ample.com", "a\u3002b", "a\u200db.com", "\u2460.com", "xn--a.com", "a_b.com", "\u05d0.com", "-\u00fc.com", "\u00fc-.com", "a..\u00fc", "\U0001f600.com", "\u0130.com"}
	for _, name := range names {
		u := &url.URL{Scheme: "http", Host: name, Path: "/"}
		c := New(gate.Free(false), Options{Redirect: follow})
		dialed := ""
		c.http.Transport.(*http.Transport).DialContext = func(_ context.Context, _, addr string) (net.Conn, error) {
			dialed = addr
			return nil, errors.New("not in a test")
		}
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, u.String(), nil)
		if err != nil {
			t.Fatal(name, err)
		}
		if resp, err := c.Do(req); err == nil {
			resp.Body.Close()
			t.Fatal("there was an answer")
		}
		if want := net.JoinHostPort(target(req.URL).Hostname(), "80"); dialed != want {
			t.Errorf("%q: told %s, looked up %s", name, want, dialed)
		}
	}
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
			defer c.CloseIdleConnections()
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
		client := New(gate.Free(false), Options{Timeout: 100 * time.Millisecond, Proxy: Proxy, Redirect: follow,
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
		client.CloseIdleConnections()
		cancel()
	}
	for end := time.Now().Add(10 * time.Second); open.Load() > 0; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("%d connections stay open", open.Load())
		}
	}
}
