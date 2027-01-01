// SPDX-License-Identifier: Apache-2.0

// Package web makes the connections of a call. It asks the gate of the call before each
// request, also before one that follows a redirect. It is apart from package gate, so that
// what only reads files does not depend on it.
package web

import (
	"cmp"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"syscall"
	"time"
	"unicode"

	"golang.org/x/net/http/httpproxy"
	"golang.org/x/net/idna"

	"github.com/christiankakesa/kitnix/internal/gate"
)

// Access is the access to a server, for Command.Access. given is the URL as the call has it,
// u the same, parsed, and host the header Host if the call sets one. A server with several
// sites goes by that: so the site is told, too. A name that is none is told as it is, and
// Client.Do refuses it.
func Access(given string, u *url.URL, host string) []gate.Access {
	to, err := target(u)
	list := []gate.Access{{Kind: gate.Network, Given: given, Path: to.String()}}
	if err != nil {
		return list
	}
	if s, err := site(to, host); err == nil && s.Host != to.Host {
		list = append(list, gate.Access{Kind: gate.Network, Given: "Host: " + host, Path: s.String()})
	}
	return list
}

// target is u as a call that is held requests it, with the name in ASCII: letters of other
// alphabets can look like those of another name. net/http would turn them into ASCII, too, but
// in one way to look the name up and in another to send it, and by tables of its own. So it is
// to get what the host was told. The fragment is not sent.
func target(u *url.URL) (*url.URL, error) {
	t := *u
	t.Fragment, t.RawFragment = "", ""
	name := u.Hostname()
	if !isASCII(name) {
		ascii, err := idna.Lookup.ToASCII(name)
		if err != nil {
			return &t, fmt.Errorf("%q is not a host name: %w", name, err)
		}
		t.Host = strings.Replace(u.Host, name, ascii, 1)
	}
	t.Host = strings.TrimSuffix(t.Host, ":")
	name = t.Hostname()
	if name == "" || !isASCII(t.Host) { // without a name, it would go to this machine
		return &t, fmt.Errorf("%q has no host name", u.Host)
	}
	if strings.ContainsAny(name, `%"<>[]`) { // net/http drops some of these, and a proxy may decode %
		if _, err := netip.ParseAddr(name); err != nil { // with a zone, as fe80::1%eth0
			return &t, fmt.Errorf("%q is not a host name", name)
		}
	}
	return &t, nil
}

// site is u at the site that the header Host names: u itself if there is none, or the same.
func site(u *url.URL, host string) (*url.URL, error) {
	if host == "" || host == u.Host { // http.NewRequest sets it, too
		return u, nil
	}
	h, err := url.Parse("http://" + host)
	if err != nil || h.Host != host {
		return nil, fmt.Errorf("the header Host has %q, which is not a host name", host)
	}
	if h, err = target(h); err != nil {
		return nil, fmt.Errorf("the header Host: %w", err)
	}
	if strings.EqualFold(h.Host, u.Host) { // both are ASCII: no other letters are the same
		return u, nil
	}
	s := *u
	s.Host = h.Host
	return &s, nil
}

func isASCII(s string) bool {
	return strings.IndexFunc(s, func(r rune) bool { return r > unicode.MaxASCII }) < 0
}

// Options say how a client works.
type Options struct {
	Timeout  time.Duration // of a request, with its redirects and the body; 0 for none
	Proxy    func(*http.Request) (*url.URL, error)
	Redirect func(req *http.Request, via []*http.Request) error // as http.Client.CheckRedirect; required

	// Control, if set, is asked before each connection, as net.Dialer.Control.
	Control func(network, address string, c syscall.RawConn) error
}

// Client sends the requests of one call. It has its own connections: close them at the end.
type Client struct {
	gate *gate.Gate
	http http.Client
}

// Proxy returns a function that gives the proxy which the environment names for a request, or nil.
// That of the process is read once and then kept, as net/http does it.
func Proxy(e gate.Environ) func(*http.Request) (*url.URL, error) {
	if e == nil {
		return http.ProxyFromEnvironment
	}
	proxy := (&httpproxy.Config{ // in the order of net/http
		HTTPProxy:  cmp.Or(e.Get("HTTP_PROXY"), e.Get("http_proxy")),
		HTTPSProxy: cmp.Or(e.Get("HTTPS_PROXY"), e.Get("https_proxy")),
		NoProxy:    cmp.Or(e.Get("NO_PROXY"), e.Get("no_proxy")),
		CGI:        e.Get("REQUEST_METHOD") != "",
	}).ProxyFunc()
	return func(req *http.Request) (*url.URL, error) { return proxy(req.URL) }
}

// New returns a client that reaches what g lets it.
func New(g *gate.Gate, o Options) *Client {
	t := &http.Transport{
		Proxy:               o.Proxy,
		TLSHandshakeTimeout: o.Timeout,
		// Closing the idle connections misses one whose request has just
		// timed out; it would stay open as long as the server likes.
		IdleConnTimeout: time.Second,
	}
	if o.Control != nil {
		// Every limit is that of the request, or it would end sooner than it says.
		d := &net.Dialer{Timeout: o.Timeout, KeepAlive: 30 * time.Second, Control: o.Control}
		t.DialContext = d.DialContext
		t.ForceAttemptHTTP2 = true // off by default with a dialer of one's own
	}
	return &Client{gate: g, http: http.Client{Timeout: o.Timeout, Transport: t, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if err := o.Redirect(req, via); err != nil {
			return err
		}
		return reach(g, req)
	}}}
}

// reach asks the gate for the server of a request, and for the site there. If the call is
// held, it puts the names in the request that the host was told.
func reach(g *gate.Gate, req *http.Request) error {
	if !g.Held() {
		return nil
	}
	to, err := target(req.URL)
	if err != nil {
		return err
	}
	s, err := site(to, req.Host)
	if err != nil {
		return err
	}
	for _, u := range []*url.URL{to, s} {
		if err := g.Reach(u); err != nil {
			return err
		}
	}
	u := *req.URL
	u.Host = to.Host
	req.URL, req.Host = &u, s.Host
	return nil
}

// Do is http.Client.Do. The error is gate.ErrRefused for a server that the call did not
// declare, and an *url.Error, too, if another one redirects there.
func (c *Client) Do(req *http.Request) (*http.Response, error) {
	req = req.WithContext(req.Context()) // a copy
	if err := reach(c.gate, req); err != nil {
		return nil, err
	}
	return c.http.Do(req)
}

// CloseIdleConnections is that of http.Client.
func (c *Client) CloseIdleConnections() { c.http.CloseIdleConnections() }
