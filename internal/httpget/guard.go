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
	"strings"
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

	last *http.Request // sent, after redirects

	started bool        // the first connection is made
	public  bool        // and it went to a public address
	check   atomic.Bool // refuse private addresses; read by dialing goroutines
}

// privateError refuses an address that a redirect leads to.
type privateError struct {
	addr string
}

func (e *privateError) Error() string {
	return "redirect to the private address " + e.addr
}

// privateNets are networks that are not the public internet and that netip has
// no method for.
var privateNets = []netip.Prefix{
	// Between a provider and its customers (RFC 6598); VPNs and some clouds use
	// it for their own services.
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("fec0::/10"),      // the older form of fc00::/7
	netip.MustParsePrefix("64:ff9b:1::/48"), // NAT64 inside one network (RFC 8215)
}

// nat64 holds IPv4 addresses, in the last 4 bytes, for networks with IPv6 only.
var nat64 = netip.MustParsePrefix("64:ff9b::/96")

// isPrivate reports whether an address is one of this machine or of a network
// that is not the public internet.
func isPrivate(ap netip.AddrPort) bool {
	a := ap.Addr().Unmap().WithZone("")
	if nat64.Contains(a) {
		b := a.As16()
		a = netip.AddrFrom4([4]byte(b[12:]))
	}
	if a.IsLoopback() || a.IsPrivate() || a.IsLinkLocalUnicast() || a.IsUnspecified() {
		return true
	}
	for _, p := range privateNets {
		if p.Contains(a) {
			return true
		}
	}
	own, _ := net.InterfaceAddrs() // without them, the ranges above still hold
	return isOwn(a, own)
}

// isOwn reports whether a is one of own, the addresses of this machine, or in
// the same IPv6 network: a public address there can still be behind the user's
// firewall.
func isOwn(a netip.Addr, own []net.Addr) bool {
	for _, o := range own {
		n, ok := o.(*net.IPNet)
		if !ok {
			continue
		}
		ip, ok := netip.AddrFromSlice(n.IP)
		if !ok {
			continue
		}
		ip = ip.Unmap()
		bits := ip.BitLen()
		if ip.Is6() {
			bits = 64
		}
		if netip.PrefixFrom(ip, bits).Contains(a) {
			return true
		}
	}
	return false
}

// client returns a client that follows redirects under the guard. It has its
// own connections, since one that an earlier call left open would be used
// without a check: close them after the request.
func (g *guard) client(timeout time.Duration) *http.Client {
	// Every limit is that of the request, or it would end sooner than it says.
	d := &net.Dialer{Timeout: timeout, KeepAlive: 30 * time.Second, Control: g.control}
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			Proxy:               g.proxy,
			DialContext:         d.DialContext,
			ForceAttemptHTTP2:   true, // off by default with a dialer of one's own
			TLSHandshakeTimeout: timeout,
			// Closing the idle connections misses one whose request has just
			// timed out; it would stay open as long as the server likes.
			IdleConnTimeout: time.Second,
		},
		CheckRedirect: g.redirect,
	}
}

// watch returns a context, for req, that tells the guard where the first
// connection goes.
func (g *guard) watch(ctx context.Context, req *http.Request) context.Context {
	proxied := g.proxied(req)
	return httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{GotConn: func(c httptrace.GotConnInfo) {
		if g.started {
			return
		}
		g.started = true
		if proxied {
			g.public = !g.privateHost(req.URL)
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
	if g.public && proxied && g.privateHost(req.URL) {
		return &privateError{addr: req.URL.Hostname()}
	}
	g.last = req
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
		return &privateError{addr: ap.Addr().String()}
	}
	return nil
}

// privateHost reports whether the host written in a URL is a private address,
// for a proxy, which resolves it: also in a spelling that only some resolvers
// know, such as 2852039166 or 0x7f.1, whatever its value. No public name ends
// in a number.
func (g *guard) privateHost(u *url.URL) bool {
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if a, err := netip.ParseAddr(host); err == nil {
		return g.private(netip.AddrPortFrom(a, 0))
	}
	last := host[strings.LastIndexByte(host, '.')+1:]
	return last == "localhost" || strings.HasPrefix(last, "0x") || last != "" && strings.Trim(last, "0123456789") == ""
}
