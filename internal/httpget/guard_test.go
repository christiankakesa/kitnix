// SPDX-License-Identifier: Apache-2.0

package httpget

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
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
		"100.100.100.200": true, "0.0.0.0": true, "::": true, "fec0::5": true,
		"64:ff9b::10.0.0.5": true, "64:ff9b::169.254.169.254": true, "64:ff9b:1::1": true, "64:ff9b::8.8.8.8": false,
		"8.8.8.8": false, "172.32.0.1": false, "192.169.0.1": false, "100.128.0.1": false, "2606:4700::1111": false,
	} {
		if got := isPrivate(netip.AddrPortFrom(netip.MustParseAddr(addr), 80)); got != want {
			t.Errorf("%s: private %t, want %t", addr, got, want)
		}
	}
}

// A public address can be this machine's own, or in its IPv6 network.
func TestIsOwn(t *testing.T) {
	var own []net.Addr
	for _, s := range []string{"203.0.113.7/24", "2001:db8:1:2::7/128"} {
		ip, n, err := net.ParseCIDR(s)
		if err != nil {
			t.Fatal(err)
		}
		own = append(own, &net.IPNet{IP: ip, Mask: n.Mask})
	}
	for addr, want := range map[string]bool{
		"203.0.113.7": true, "2001:db8:1:2::7": true, "2001:db8:1:2::99": true,
		"203.0.113.8": false, "2001:db8:1:3::7": false,
	} {
		if got := isOwn(netip.MustParseAddr(addr), own); got != want {
			t.Errorf("%s: own %t, want %t", addr, got, want)
		}
	}
}

func TestPrivateHost(t *testing.T) {
	g := &guard{private: isPrivate}
	for host, want := range map[string]bool{
		"10.0.0.1": true, "169.254.169.254.": true, "[::1]": true, "2852039166": true, "0xa9fea9fe": true, "0x7f.1": true,
		"0251.0376.0251.0376": true, "127.1": true, "localhost.": true, "LocalHost": true, "a.localhost": true,
		"8.8.8.8": false, "example.com": false, "example.com.": false, "3com.com": false, "10.0.0.1.example": false,
	} {
		if got := g.privateHost(&url.URL{Scheme: "http", Host: host}); got != want {
			t.Errorf("%s: private %t, want %t", host, got, want)
		}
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
		g := &guard{private: isPrivate, proxy: http.ProxyFromEnvironment}
		client := g.client(100 * time.Millisecond)
		client.Transport.(*http.Transport).TLSClientConfig = &tls.Config{RootCAs: roots}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL, nil)
		if err != nil {
			t.Fatal(err)
		}
		if i%2 == 1 { // half of them are cancelled instead
			time.AfterFunc(50*time.Millisecond, cancel)
		}
		if resp, err := client.Do(req.WithContext(g.watch(ctx, req))); err == nil {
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
		{"proxy, public to another spelling", to("http://a.example", "http://2852039166/"), isPrivate, viaProxy, ""},
		{"proxy, public to public", to("http://a.example", "http://b.example/"), isPrivate, viaProxy, "via proxy"},
		{"proxy, private to private", to("http://10.0.0.2", "http://10.0.0.1/"), isPrivate, viaProxy, "via proxy"},
	} {
		t.Run(c.name, func(t *testing.T) {
			reached.Store(false)
			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, c.url, nil)
			if err != nil {
				t.Fatal(err)
			}
			r, err := fetch(t.Context(), req, 10*time.Second, 1<<20, &guard{private: c.private, proxy: c.proxy})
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
