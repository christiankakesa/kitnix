// SPDX-License-Identifier: Apache-2.0

package gate

import (
	"context"
	"net/url"
	"slices"
	"strings"
)

// Held reports whether the gate holds a call to what it declared.
func (g *Gate) Held() bool { return g == nil || !g.free }

// Reach says whether the call can send a request to all of these: nil, or an error that is
// ErrRefused. It can if it declared a URL of the same server, whatever the path, since a server can
// send a client on to another of its pages. Package web asks before each request.
func (g *Gate) Reach(list ...*url.URL) error {
	for _, u := range list {
		if g == nil || g.free {
			if err := g.unheld("connect", u.String()); err != nil {
				return err
			}
			continue
		}
		ok := g.reaches(u)
		if g.see(Network, u.String(), ok); !ok {
			return refused("connect", u.String())
		}
	}
	return nil
}

func (g *Gate) reaches(u *url.URL) bool {
	g.agreed.Lock()
	defer g.agreed.Unlock()
	leads := func(a Access) bool {
		if a.Kind != Network {
			return false
		}
		declared, err := url.Parse(a.Target)
		return err == nil && goesOnTo(serverOf(declared), serverOf(u))
	}
	return slices.ContainsFunc(g.allowed, leads) || slices.ContainsFunc(g.agreed.list, leads)
}

// GoOn is Reach for a request that another server sends the call to. What the call did not
// declare, the host is asked about, by Later. If it agrees, the call can go there from then on.
func (g *Gate) GoOn(ctx context.Context, list ...*url.URL) error {
	if g == nil || g.free || g.Later == nil {
		return g.Reach(list...)
	}
	var ask []Access
	for _, u := range list {
		if !g.reaches(u) {
			ask = append(ask, Access{Kind: Network, Given: u.String(), Path: u.String(), Target: u.String()})
		}
	}
	if len(ask) == 0 {
		return g.Reach(list...)
	}
	err := g.Later(ctx, slices.Clone(ask))
	if ctx.Err() != nil { // it can have waited for a person, and ended with ctx
		err = ctx.Err()
	}
	if err != nil {
		g.see(Network, ask[0].Target, false)
		return &NotAgreed{URL: ask[0].Target, Err: err}
	}
	g.agreed.Lock()
	g.agreed.list = append(g.agreed.list, ask...)
	g.agreed.Unlock()
	return g.Reach(list...)
}

// NotAgreed is the error of GoOn when the host does not agree, or when the call has ended
// before it did.
type NotAgreed struct {
	URL string
	Err error // that of the host, or of the context
}

func (e *NotAgreed) Error() string { return e.Err.Error() }

// Unwrap is the error of the host, or of the context.
func (e *NotAgreed) Unwrap() error { return e.Err }

// server is what a URL says about where to connect.
type server struct {
	secure     bool // with TLS
	host, port string
}

func serverOf(u *url.URL) server {
	s := server{secure: u.Scheme == "https" || u.Scheme == "wss", host: lower(u.Hostname()), port: u.Port()}
	if s.port == "" {
		s.port = map[bool]string{false: "80", true: "443"}[s.secure]
	}
	return s
}

// lower is s in small letters. Others than those of ASCII stay as they are: a few would become
// one of these, and so another name, as the Kelvin sign.
func lower(s string) string {
	return strings.Map(func(r rune) rune {
		if 'A' <= r && r <= 'Z' {
			r += 'a' - 'A'
		}
		return r
	}, s)
}

// goesOnTo reports whether a call that declared one server can go to the other: the same one,
// or the same name with TLS, as many servers send their clients there.
func goesOnTo(from, to server) bool {
	return from == to || from == server{host: to.host, port: "80"} && to.secure && to.port == "443"
}
