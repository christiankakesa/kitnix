// SPDX-License-Identifier: Apache-2.0

package httpget

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/netip"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/gate"
)

// A timeout says how far the request got.
func TestTimeoutSaysHowFar(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ name, scheme, answer, want string }{
		{"no_handshake", "https", "", "connected, but the TLS handshake is not done"},
		{"nothing", "http", "", "connected, but the server sent nothing"},
		{"part_of_the_headers", "http", "HTTP/1.1 200 OK\r\nServer: x\r\n", "the server began to answer, but did not finish its headers"},
		{"part_of_the_body", "http", "HTTP/1.1 200 OK\r\nContent-Length: 5000\r\n\r\n" + strings.Repeat("a", 2048), "200 OK and 2.0 KB of the body arrived"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			timesOut(t, c.scheme+"://"+stalls(t, c.answer)+"/", nil, ": no complete response after 1.5s: "+c.want)
		})
	}
}

// stalls returns the address of a server that sends answer, if there is one, and
// then nothing more.
func stalls(t *testing.T, answer string) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		conn, err := l.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		if answer != "" {
			_, _ = conn.Read(make([]byte, 4096)) // the request
			_, _ = io.WriteString(conn, answer)
		}
		_, _ = io.Copy(io.Discard, conn) // until the client gives up
	}()
	return l.Addr().String()
}

// timesOut fetches u, by a proxy if there is one, and checks the end of the error.
func timesOut(t *testing.T, u string, proxy *url.URL, want string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		t.Fatal(err)
	}
	g := &guard{private: func(netip.AddrPort) bool { return true }, proxy: func(*http.Request) (*url.URL, error) { return proxy, nil }}
	start := time.Now()
	_, err = fetch(context.Background(), gate.Free(false), req, 1500*time.Millisecond, 1<<20, g)
	if d := time.Since(start); d < 1400*time.Millisecond {
		t.Errorf("gave up after %v", d)
	}
	var e *core.Error
	if !errors.As(err, &e) || e.Code != core.ExitTimeout || !strings.HasSuffix(err.Error(), want) {
		t.Errorf("got %v, want %s", err, want)
	}
}

// Behind a proxy, it is the proxy that kx is connected to.
func TestTimeoutBehindProxy(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ name, scheme, url, want string }{
		{"socks", "socks5", "http://a.example/", "connected to the proxy, but not through it to the server"},
		{"connect", "http", "https://a.example/", "connected to the proxy, but not through it to the server"},
		{"plain", "http", "http://a.example/", "connected to the proxy, but no answer came"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			timesOut(t, c.url, &url.URL{Scheme: c.scheme, Host: stalls(t, "")}, c.url+": no complete response after 1.5s: "+c.want)
		})
	}
}

// After a redirect, the message names the server that did not answer.
func TestTimeoutAfterRedirect(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ name, answer, want string }{
		{"nothing", "", "connected, but the server sent nothing"},
		{"body", "HTTP/1.1 200 OK\r\nContent-Length: 9\r\n\r\nabc", "200 OK and 3 B of the body arrived"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			last := "http://" + stalls(t, c.answer) + "/b"
			first := "http://" + stalls(t, "HTTP/1.1 302 Found\r\nContent-Length: 0\r\nLocation: "+last+"\r\n\r\n") + "/a"
			timesOut(t, first, nil, first+" (redirected to "+last+"): no complete response after 1.5s: "+c.want)
		})
	}
}

// A slower dial does not take the request back, and a redirect begins anew.
func TestProgress(t *testing.T) {
	t.Parallel()
	var p progress
	trace := httptrace.ContextClientTrace(p.watch(context.Background()))
	is := func(want string) {
		t.Helper()
		if what, next := p.explain(false); what != want || next == "" {
			t.Errorf("got %q (%q), want %q", what, next, want)
		}
	}
	is("")
	proxied := func(want string) {
		t.Helper()
		if what, next := p.explain(true); what != want || want != "" && !strings.Contains(next, "HTTP_PROXY") {
			t.Errorf("proxy: got %q (%q), want %q", what, next, want)
		}
	}
	trace.GetConn("a:443")
	trace.DNSStart(httptrace.DNSStartInfo{Host: "a"})
	is("the host name is not resolved")
	proxied("the host name of the proxy is not resolved")
	trace.ConnectStart("tcp", "[::1]:443")
	trace.ConnectDone("tcp", "[::1]:443", errors.New("refused"))
	is("no connection to the server")
	proxied("no connection to the proxy")
	trace.ConnectDone("tcp", "127.0.0.1:443", nil)
	is("connected, but the TLS handshake is not done")
	trace.GotConn(httptrace.GotConnInfo{})
	trace.ConnectStart("tcp", "[::2]:443")
	is("connected, but the server sent nothing")
	trace.GotFirstResponseByte()
	is("the server began to answer, but did not finish its headers")
	trace.GetConn("b:443")
	is("")
}
