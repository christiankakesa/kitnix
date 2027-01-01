// SPDX-License-Identifier: Apache-2.0

// Package web makes the connections of a call. It asks the gate of the call before each
// request, also before one that follows a redirect. It is apart from package gate, so that
// what only reads files does not depend on it.
package web

import (
	"cmp"
	"context"
	"errors"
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
	if strings.ContainsAny(name, `%"<>[]`) && !inZone(name) { // net/http drops some of these, and a proxy may decode %
		return &t, fmt.Errorf("%q is not a host name", name)
	}
	return &t, nil
}

// inZone reports whether name is an address with a zone, such as fe80::1%eth0. Only one of the local
// network has a use for that. There is no dot in it: ::1%.example.com is this machine, and looks like a
// name in example.com. An interface such as eth0.100 has a number, too.
func inZone(name string) bool {
	a, err := netip.ParseAddr(name)
	return err == nil && a.IsLinkLocalUnicast() && !a.Is4In6() && !strings.ContainsFunc(a.Zone(), func(r rune) bool {
		plain := 'a' <= r && r <= 'z' || 'A' <= r && r <= 'Z' || '0' <= r && r <= '9'
		return !plain && !strings.ContainsRune("_-", r)
	})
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
	Timeout  time.Duration // of a request, with its redirects and the body, but not the time in which the host is asked; 0 for none
	Proxy    func(*http.Request) (*url.URL, error)
	Redirect func(req *http.Request, via []*http.Request) error // as http.Client.CheckRedirect; required

	// Control, if set, is asked before each connection, as net.Dialer.Control.
	Control func(network, address string, c syscall.RawConn) error

	// Watch, if set, adds to the context of a request what follows its course. The host does not get
	// that when it is asked: a request of its own would be taken for one of the call.
	Watch func(context.Context) context.Context
}

// Client sends the requests of one call, one after the other. It has its own connections: close
// it at the end.
type Client struct {
	gate    *gate.Gate
	http    http.Client
	options Options
	clock   *clock // of the last request, or nil
}

// unreadable takes the place of the address of a proxy that cannot be read.
const unreadable = "unreadable.invalid"

// Proxy returns a function that gives the proxy which the environment names for a request, or nil.
// That of the process is read once and then kept, as net/http does it, which goes past a proxy whose
// address it cannot read. With an environment of its own, a call that needs such a one fails.
func Proxy(e gate.Environ) func(*http.Request) (*url.URL, error) {
	if e == nil {
		return http.ProxyFromEnvironment
	}
	c := &httpproxy.Config{ // in the order of net/http
		HTTPProxy:  cmp.Or(e.Get("HTTP_PROXY"), e.Get("http_proxy")),
		HTTPSProxy: cmp.Or(e.Get("HTTPS_PROXY"), e.Get("https_proxy")),
		NoProxy:    cmp.Or(e.Get("NO_PROXY"), e.Get("no_proxy")),
		CGI:        e.Get("REQUEST_METHOD") != "",
	}
	for _, at := range []*string{&c.HTTPProxy, &c.HTTPSProxy} {
		_, whole := url.Parse(*at)
		if _, name := url.Parse("http://" + *at); whole != nil && name != nil { // httpproxy takes both
			*at = "http://" + unreadable
		}
	}
	proxy := c.ProxyFunc()
	return func(req *http.Request) (*url.URL, error) {
		u, err := proxy(req.URL)
		// From http://me:pass word@p.example, httpproxy makes http://http://me:pass word@p.example,
		// in which "http:" is the computer and the rest is a path.
		if u != nil && (u.Host == unreadable || u.Hostname() == "" || strings.HasSuffix(u.Host, ":") && len(u.Path) > 1) {
			return nil, errors.New("the address of the proxy in the environment cannot be read") // it can have a password
		}
		return u, err
	}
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
	return &Client{gate: g, options: o, http: http.Client{Transport: t}}
}

// follow says whether a request that a server sends the call on to can be made. ask runs the question
// to the host. Of what the host is not told, such a request has no more than the call itself has given.
func (c *Client) follow(req *http.Request, via []*http.Request, ask func(func(context.Context) error) error) error {
	err := c.options.Redirect(req, via)
	if !c.gate.Held() || errors.Is(err, http.ErrUseLastResponse) { // the caller reads that answer
		return err
	}
	// net/http reads on in this answer before it goes on, and after an error, too. It may have no end.
	_ = req.Response.Body.Close()
	if err != nil {
		return err
	}
	if s := req.URL.Scheme; s != "http" && s != "https" {
		return fmt.Errorf("unsupported protocol scheme %q", s) // as net/http says it, but after the question
	}
	if via[0].Header.Get("Referer") == "" {
		req.Header.Del("Referer") // of net/http: the whole address of the last page, with a key that is in it
	}
	if !strings.EqualFold(req.URL.Host, via[len(via)-1].URL.Host) {
		req.Host = "" // net/http keeps the header Host if the address has no scheme, as //example.com
	}
	return reach(c.gate, req, func(list ...*url.URL) error {
		return ask(func(ctx context.Context) error { return c.gate.GoOn(ctx, list...) })
	})
}

// reach asks the gate for the server of a request, and for the site there, by may. If the call
// is held, it puts the names in the request that the host was told.
func reach(g *gate.Gate, req *http.Request, may func(...*url.URL) error) error {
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
	list := []*url.URL{to}
	if s != to {
		list = append(list, s)
	}
	if err := may(list...); err != nil {
		return err
	}
	u := *req.URL
	u.Host = to.Host
	req.URL, req.Host = &u, s.Host
	return nil
}

// Do is http.Client.Do. The error is gate.ErrRefused for a server that the call did not
// declare. If another one redirects there, it is an *url.Error, too, with that or with a
// *gate.NotAgreed in it. The next request ends this one, also its body.
//
//nolint:contextcheck // the context is that of the request
func (c *Client) Do(req *http.Request) (*http.Response, error) {
	call := req.Context()
	req = req.WithContext(call) // a copy
	if err := reach(c.gate, req, c.gate.Reach); err != nil {
		return nil, err
	}
	c.stop()
	ctx, ask := call, func(f func(context.Context) error) error { return f(call) }
	if c.options.Timeout > 0 {
		c.clock = newClock(call, c.options.Timeout)
		ctx, ask = c.clock, c.clock.during
	}
	if c.options.Watch != nil {
		ctx = c.options.Watch(ctx)
	}
	c.http.CheckRedirect = func(req *http.Request, via []*http.Request) error { return c.follow(req, via, ask) }
	return c.http.Do(req.WithContext(ctx))
}

// Waited is how long the host was asked during the last request.
func (c *Client) Waited() time.Duration {
	if c.clock == nil {
		return 0
	}
	c.clock.mu.Lock()
	defer c.clock.mu.Unlock()
	return c.clock.waited
}

func (c *Client) stop() {
	if c.clock != nil {
		c.clock.stop(context.Canceled)
	}
}

// Close ends the last request, unless it has no time limit, and closes the connections that
// nobody uses.
func (c *Client) Close() {
	c.stop()
	c.http.CloseIdleConnections()
}
