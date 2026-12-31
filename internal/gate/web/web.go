// SPDX-License-Identifier: Apache-2.0

// Package web makes the connections of a call. It asks the gate of the call before each
// request, also before one that follows a redirect. It is apart from package gate, so that
// what only reads files does not depend on it.
package web

import (
	"net"
	"net/http"
	"net/url"
	"strings"
	"syscall"
	"time"

	"golang.org/x/net/idna"

	"github.com/christiankakesa/kitnix/internal/gate"
)

// Access is the access to a server, for Command.Access. given is the URL as the call has it,
// u the same, parsed, and host the header Host if the call sets one. A server with several
// sites goes by that: so the site is told, too.
func Access(given string, u *url.URL, host string) []gate.Access {
	list := []gate.Access{{Kind: gate.Network, Given: given, Path: target(u).String()}}
	if s := site(u, host); s != nil {
		list = append(list, gate.Access{Kind: gate.Network, Given: "Host: " + host, Path: target(s).String()})
	}
	return list
}

// site is u at the site that the header Host names, or nil if that is the one of u.
func site(u *url.URL, host string) *url.URL {
	if host == "" || strings.EqualFold(host, u.Host) {
		return nil
	}
	s := *u
	s.Host = host
	return &s
}

// target is u as it is requested: a name in ASCII, as it is looked up, since letters of other
// alphabets can look like those of another name. The fragment is not sent.
func target(u *url.URL) *url.URL {
	t := *u
	t.Fragment, t.RawFragment = "", ""
	host := u.Hostname()
	if strings.IndexFunc(host, func(r rune) bool { return r > 127 }) < 0 {
		return &t
	}
	if ascii, err := idna.Lookup.ToASCII(host); err == nil { // else net/http takes it as it is, too
		t.Host = strings.Replace(u.Host, host, ascii, 1)
	}
	return &t
}

// Options say how a client works.
type Options struct {
	Timeout  time.Duration // of a request, with its redirects and the body; 0 for none
	Proxy    func(*http.Request) (*url.URL, error)
	Redirect func(req *http.Request, via []*http.Request) error // as http.Client.CheckRedirect

	// Control, if set, is asked before each connection, as net.Dialer.Control.
	Control func(network, address string, c syscall.RawConn) error
}

// Client sends the requests of one call. It has its own connections: close them at the end.
type Client struct {
	gate *gate.Gate
	http http.Client
}

// Proxy is the proxy that the environment names for a request, or nil.
func Proxy(req *http.Request) (*url.URL, error) { return http.ProxyFromEnvironment(req) }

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

// reach asks the gate for the server of a request, and for the site there.
func reach(g *gate.Gate, req *http.Request) error {
	if s := site(req.URL, req.Host); s != nil {
		if err := g.Reach(target(s)); err != nil {
			return err
		}
	}
	return g.Reach(target(req.URL))
}

// Do is http.Client.Do. The error is gate.ErrRefused for a server that the call did not
// declare, also if another one redirects there.
func (c *Client) Do(req *http.Request) (*http.Response, error) {
	if err := reach(c.gate, req); err != nil {
		return nil, err
	}
	return c.http.Do(req)
}

// CloseIdleConnections is that of http.Client.
func (c *Client) CloseIdleConnections() { c.http.CloseIdleConnections() }
