// SPDX-License-Identifier: Apache-2.0

package gate

import (
	"net/url"
	"slices"
	"strings"
)

// Reach says whether the call can send a request to u: nil, or an error that is ErrRefused.
// It can if it declared a URL of the same server, whatever the path, since a server can send a client on
// to another of its pages. Package web asks before each request.
func (g *Gate) Reach(u *url.URL) error {
	if g == nil || g.free {
		return g.unheld("connect", u.String())
	}
	ok := slices.ContainsFunc(g.allowed, func(a Access) bool {
		if a.Kind != Network {
			return false
		}
		declared, err := url.Parse(a.Target)
		return err == nil && goesOnTo(serverOf(declared), serverOf(u))
	})
	if g.see(Network, u.String(), ok); !ok {
		return refused("connect", u.String())
	}
	return nil
}

// server is what a URL says about where to connect.
type server struct {
	secure     bool // with TLS
	host, port string
}

func serverOf(u *url.URL) server {
	s := server{secure: u.Scheme == "https" || u.Scheme == "wss", host: strings.ToLower(u.Hostname()), port: u.Port()}
	if s.port == "" {
		s.port = map[bool]string{false: "80", true: "443"}[s.secure]
	}
	return s
}

// goesOnTo reports whether a call that declared one server can go to the other: the same one,
// or the same name with TLS, as many servers send their clients there.
func goesOnTo(from, to server) bool {
	return from == to || from == server{host: to.host, port: "80"} && to.secure && to.port == "443"
}
