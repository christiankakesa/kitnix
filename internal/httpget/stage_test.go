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
)

// A timeout says how far the request got.
func TestTimeoutSaysHowFar(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ name, scheme, answer, want string }{
		{"no_handshake", "https", "", "connected, but the TLS handshake is not done"},
		{"nothing", "http", "", "connected, but the server sent nothing"},
		{"part_of_the_headers", "http", "HTTP/1.1 200 OK\r\nServer: x\r\n", "the server began to answer, but its headers have no end"},
		{"part_of_the_body", "http", "HTTP/1.1 200 OK\r\nContent-Length: 5000\r\n\r\n" + strings.Repeat("a", 2048), "200 OK and 2.0 KB of the body arrived"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			l, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer l.Close()
			go func() {
				conn, err := l.Accept()
				if err != nil {
					return
				}
				defer conn.Close()
				if c.answer != "" {
					_, _ = conn.Read(make([]byte, 4096)) // the request
					_, _ = io.WriteString(conn, c.answer)
				}
				_, _ = io.Copy(io.Discard, conn) // until the client gives up
			}()
			req, err := http.NewRequest(http.MethodGet, c.scheme+"://"+l.Addr().String()+"/", nil)
			if err != nil {
				t.Fatal(err)
			}
			g := &guard{private: func(netip.AddrPort) bool { return true }, proxy: func(*http.Request) (*url.URL, error) { return nil, nil }}
			_, err = fetch(context.Background(), req, 1500*time.Millisecond, 1<<20, g)
			var e *core.Error
			if !errors.As(err, &e) || e.Code != core.ExitTimeout || !strings.HasSuffix(err.Error(), "after 1.5s: "+c.want) {
				t.Errorf("got %v, want %s", err, c.want)
			}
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
		if what, next := p.explain(); what != want || next == "" {
			t.Errorf("got %q (%q), want %q", what, next, want)
		}
	}
	is("")
	trace.GetConn("a:443")
	trace.DNSStart(httptrace.DNSStartInfo{Host: "a"})
	is("the host name is not resolved")
	trace.ConnectStart("tcp", "[::1]:443")
	trace.ConnectDone("tcp", "[::1]:443", errors.New("refused"))
	is("no connection to the server")
	trace.ConnectDone("tcp", "127.0.0.1:443", nil)
	is("connected, but the TLS handshake is not done")
	trace.GotConn(httptrace.GotConnInfo{})
	trace.ConnectStart("tcp", "[::2]:443")
	is("connected, but the server sent nothing")
	trace.GotFirstResponseByte()
	is("the server began to answer, but its headers have no end")
	trace.GetConn("b:443")
	is("")
}
