// SPDX-License-Identifier: Apache-2.0

package httpget

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/netip"
	"net/url"
	"sync/atomic"
	"syscall"
	"time"
)

// guard keeps a public server from sending a request on to the user's machine
// or network. An address the caller gave is never refused, nor are redirects
// that start from a private one.
//
// The check is made on the address a connection goes to, once the name is
// resolved, so that no host name can hide it. Behind a proxy that address is
// not known here: only one written in the URL is checked.
type guard struct {
	private func(netip.AddrPort) bool
	proxy   func(*http.Request) (*url.URL, error)

	started bool        // the first connection is made
	public  bool        // and it went to a public address
	check   atomic.Bool // refuse private addresses; read by dialing goroutines
}

// privateError refuses an address that a redirect leads to.
type privateError struct {
	addr netip.Addr
}

func (e *privateError) Error() string {
	return fmt.Sprintf("redirect to the private address %s", e.addr)
}

// sharedNet is the address space between a provider and its customers
// (RFC 6598), which VPNs and some clouds use for their own services.
var sharedNet = netip.MustParsePrefix("100.64.0.0/10")

// isPrivate reports whether an address is this machine's or of a network that
// is not the public internet.
func isPrivate(ap netip.AddrPort) bool {
	a := ap.Addr().Unmap()
	return a.IsLoopback() || a.IsPrivate() || a.IsLinkLocalUnicast() || a.IsUnspecified() || sharedNet.Contains(a)
}

// client returns a client that follows redirects under the guard. It has its
// own connections, since one that an earlier call left open would be used
// without a check: close them after the request.
func (g *guard) client(timeout time.Duration) *http.Client {
	d := &net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second, Control: g.control}
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			Proxy:               g.proxy,
			DialContext:         d.DialContext,
			ForceAttemptHTTP2:   true, // off by default with a dialer of one's own
			TLSHandshakeTimeout: 10 * time.Second,
		},
		CheckRedirect: g.redirect,
	}
}

// watch returns a context that tells the guard where the first connection of
// req goes.
func (g *guard) watch(req *http.Request) context.Context {
	proxied := g.proxied(req)
	return httptrace.WithClientTrace(req.Context(), &httptrace.ClientTrace{GotConn: func(c httptrace.GotConnInfo) {
		if g.started {
			return
		}
		g.started = true
		if proxied {
			ap, ok := literal(req.URL)
			g.public = !ok || !g.private(ap)
			return
		}
		ap, err := netip.ParseAddrPort(c.Conn.RemoteAddr().String())
		g.public = err != nil || !g.private(ap)
	}})
}

func (g *guard) proxied(req *http.Request) bool {
	p, err := g.proxy(req)
	return err == nil && p != nil
}

func (g *guard) redirect(req *http.Request, via []*http.Request) error {
	if len(via) > MaxRedirects {
		return fmt.Errorf("more than %d redirects", MaxRedirects)
	}
	proxied := g.proxied(req)
	g.check.Store(g.public && !proxied) // the proxy itself may well be private
	if ap, ok := literal(req.URL); ok && proxied && g.public && g.private(ap) {
		return &privateError{addr: ap.Addr()}
	}
	return nil
}

// control is called with the address of each connection before it is made.
func (g *guard) control(_, address string, _ syscall.RawConn) error {
	if !g.check.Load() {
		return nil
	}
	ap, err := netip.ParseAddrPort(address)
	if err != nil {
		return fmt.Errorf("check the address of a redirect: %w", err)
	}
	if g.private(ap) {
		return &privateError{addr: ap.Addr()}
	}
	return nil
}

// literal returns the IP address written in a URL, if its host is one.
func literal(u *url.URL) (netip.AddrPort, bool) {
	a, err := netip.ParseAddr(u.Hostname())
	return netip.AddrPortFrom(a, 0), err == nil
}
