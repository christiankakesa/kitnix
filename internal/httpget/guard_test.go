// SPDX-License-Identifier: Apache-2.0

package httpget

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/christiankakesa/kitnix/internal/core"
)

func TestIsPrivate(t *testing.T) {
	for addr, want := range map[string]bool{
		"127.0.0.1": true, "127.9.9.9": true, "::1": true, "::ffff:127.0.0.1": true,
		"10.0.0.1": true, "172.16.0.1": true, "172.31.255.255": true, "192.168.1.1": true, "fd00::1": true,
		"169.254.169.254": true, "::ffff:169.254.169.254": true, "fe80::1%eth0": true,
		"100.100.100.200": true, "0.0.0.0": true, "::": true,
		"8.8.8.8": false, "172.32.0.1": false, "192.169.0.1": false, "100.128.0.1": false, "2606:4700::1111": false,
	} {
		if got := isPrivate(netip.AddrPortFrom(netip.MustParseAddr(addr), 80)); got != want {
			t.Errorf("%s: private %t, want %t", addr, got, want)
		}
	}
}

// Every test server is on this machine, so the port says which one counts as
// public here.
func TestRedirectGuard(t *testing.T) {
	var reached atomic.Bool
	inside := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		reached.Store(true)
		fmt.Fprint(w, "inside")
	}))
	defer inside.Close()
	mux := http.NewServeMux()
	mux.HandleFunc("/to", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, r.URL.Query().Get("u"), http.StatusFound)
	})
	mux.HandleFunc("/page", func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "page") })
	outside := httptest.NewServer(mux)
	defer outside.Close()

	port := func(u string) string { return u[strings.LastIndexByte(u, ':')+1:] }
	byPort := func(ap netip.AddrPort) bool { return fmt.Sprint(ap.Port()) == port(inside.URL) }
	to := func(base, target string) string { return base + "/to?u=" + url.QueryEscape(target) }
	direct := func(*http.Request) (*url.URL, error) { return nil, nil }
	// A proxy that answers for every host, itself on a private address.
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u := r.URL.Query().Get("u"); u != "" {
			http.Redirect(w, r, u, http.StatusFound)
			return
		}
		reached.Store(true)
		fmt.Fprint(w, "via proxy")
	}))
	defer proxy.Close()
	viaProxy := func(*http.Request) (*url.URL, error) { return url.Parse(proxy.URL) }

	for _, c := range []struct {
		name    string
		url     string
		private func(netip.AddrPort) bool
		proxy   func(*http.Request) (*url.URL, error)
		body    string // "" when the redirect is refused
	}{
		{"private address given", inside.URL, byPort, direct, "inside"},
		{"public to private", to(outside.URL, inside.URL), byPort, direct, ""},
		{"public to a name of a private address", to(outside.URL, "http://localhost:"+port(inside.URL)), byPort, direct, ""},
		{"public to public to private", to(outside.URL, to(outside.URL, inside.URL)), byPort, direct, ""},
		{"public to public", to(outside.URL, "/page"), byPort, direct, "page"},
		{"private to private", to(outside.URL, inside.URL), func(netip.AddrPort) bool { return true }, direct, "inside"},
		{"proxy, public to private", to("http://a.example", "http://10.0.0.1/"), isPrivate, viaProxy, ""},
		{"proxy, public to public", to("http://a.example", "http://b.example/"), isPrivate, viaProxy, "via proxy"},
		{"proxy, private to private", to("http://10.0.0.2", "http://10.0.0.1/"), isPrivate, viaProxy, "via proxy"},
	} {
		t.Run(c.name, func(t *testing.T) {
			reached.Store(false)
			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, c.url, nil)
			if err != nil {
				t.Fatal(err)
			}
			r, err := fetch(req, 10*time.Second, 1<<20, &guard{private: c.private, proxy: c.proxy})
			if c.body != "" {
				if err != nil || string(r.body) != c.body {
					t.Fatalf("got %+v, %v; want %q", r, err, c.body)
				}
				return
			}
			if err == nil {
				t.Fatalf("followed: %s", r.body)
			}
			if e := core.AsError(err); e.Code != core.ExitPrecondition || !strings.Contains(e.Msg, "private address") {
				t.Errorf("exit %d: %s", e.Code, e.Msg)
			}
			if reached.Load() {
				t.Error("refused, but the server was asked")
			}
		})
	}
}
