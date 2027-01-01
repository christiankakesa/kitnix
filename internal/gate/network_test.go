// SPDX-License-Identifier: Apache-2.0

package gate_test

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"testing"

	"github.com/christiankakesa/kitnix/internal/gate"
)

func TestReach(t *testing.T) {
	for _, tt := range []struct {
		declared, to string
		ok           bool
	}{
		{"https://example.com/a", "https://example.com/a", true},
		{"https://example.com/a", "https://example.com/b?c=d", true},
		{"https://example.com", "https://EXAMPLE.com:443/", true},
		{"http://example.com:80", "http://example.com/", true},
		{"http://example.com", "https://example.com/", true},
		{"http://example.com:80", "https://example.com:443/", true},
		{"http://Example.com", "https://example.COM/", true},
		{"https://example.com", "http://example.com/", false},
		{"http://example.com:8080", "https://example.com/", false},
		{"http://example.com:8080", "https://example.com:8080/", false},
		{"http://example.com", "https://example.com:8443/", false},
		{"https://example.com", "https://example.com:8443/", false},
		{"https://example.com", "https://www.example.com/", false},
		{"https://example.com", "https://example.com./", false},
		{"https://example.com", "https://example.com.evil.example/", false},
		{"https://example.com", "https://example.com@evil.example/", false},
		{"https://example.com", "https://evil.example/example.com", false},
		{"https://user:secret@example.com", "https://example.com/", true},
		{"http://[::1]:80", "http://[::1]/", true},
		{"http://[::1]", "http://[::2]/", false},
		{"http://127.0.0.1", "http://127.1/", false},
		{"http://k_x.test", "http://\u212a_x.test/", false}, // the Kelvin sign
		{"ws://example.com/a", "http://example.com/a", true},
		{"wss://example.com/a", "https://example.com/a", true},
		{"wss://example.com/a", "http://example.com/a", false},
		{"ws://example.com:9222/a", "http://example.com:9222/a", true},
	} {
		to, err := url.Parse(tt.to)
		if err != nil {
			t.Fatal(err)
		}
		g := gate.Hold(t.Context(), t.TempDir(), []gate.Access{{Kind: gate.Network, Given: tt.declared, Path: tt.declared}})
		var seen []bool
		g.Seen = func(k gate.Kind, target string, ok bool) {
			if k != gate.Network || target != to.String() {
				t.Errorf("seen kind %d, %s", k, target)
			}
			seen = append(seen, ok)
		}
		if err := g.Reach(to); (err == nil) != tt.ok || err != nil && !errors.Is(err, gate.ErrRefused) {
			t.Errorf("%s, then %s: %v, want ok %v", tt.declared, tt.to, err, tt.ok)
		}
		if len(seen) != 1 || seen[0] != tt.ok {
			t.Errorf("%s, then %s: seen %v", tt.declared, tt.to, seen)
		}
		if a := g.Accesses()[0]; a.Target != tt.declared || a.Inside {
			t.Errorf("%s: target %s, inside %v", tt.declared, a.Target, a.Inside)
		}
		if err := gate.Free(false).Reach(to); err != nil {
			t.Error(err)
		}
	}
}

// What may be written, read or started cannot be requested, and the other way round.
func TestReachIsOnlyForServers(t *testing.T) {
	root := place(t)
	u := &url.URL{Scheme: "http", Host: "example.com"}
	for _, k := range []gate.Kind{gate.Read, gate.Write, gate.Run} {
		g := gate.Hold(t.Context(), root, []gate.Access{{Kind: k, Path: u.String(), Tree: true}, {Kind: k, Path: root, Tree: true}})
		if err := g.Reach(u); !errors.Is(err, gate.ErrRefused) {
			t.Errorf("kind %d: %v, want ErrRefused", k, err)
		}
	}
	g := gate.Hold(t.Context(), root, []gate.Access{{Kind: gate.Network, Path: root + "/ws/a.txt", Tree: true}, {Kind: gate.Network, Path: "http://example.com", Tree: true}})
	if _, err := g.ReadFile(root+"/ws/a.txt", 100); !errors.Is(err, gate.ErrRefused) {
		t.Errorf("read: %v, want ErrRefused", err)
	}
	if err := (*gate.Gate)(nil).Reach(u); !errors.Is(err, gate.ErrRefused) {
		t.Errorf("no gate: %v, want ErrRefused", err)
	}
}

// Where a server sends the call on to, the host is asked, once for each server. Nobody is asked
// for what the call declared.
func TestGoOn(t *testing.T) {
	u := func(s string) *url.URL {
		v, err := url.Parse(s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	no := errors.New("not there")
	var asked []string
	hold := func() *gate.Gate {
		g := gate.Hold(t.Context(), t.TempDir(), []gate.Access{{Kind: gate.Network, Path: "http://a.example/"}})
		g.Later = func(_ context.Context, list []gate.Access) error {
			for _, a := range list {
				if a.Kind != gate.Network || a.Given != a.Target || a.Path != a.Target {
					t.Errorf("asked about %+v", a)
				}
				asked = append(asked, a.Target)
				if strings.HasPrefix(a.Target, "http://no.") {
					return no
				}
			}
			return nil
		}
		return g
	}
	g := hold()
	for _, tt := range []struct {
		to    string // several, with a space between them
		asked string
		err   error
	}{
		{"http://a.example/x", "", nil},
		{"https://a.example/x", "", nil},
		{"http://b.example/x", "http://b.example/x", nil},
		{"http://b.example/y", "", nil},
		{"https://b.example/y", "", nil},
		{"https://c.example/x http://a.example/", "https://c.example/x", nil},
		{"http://c.example/x", "http://c.example/x", nil}, // without TLS, it is another
		{"http://b.example:81/", "http://b.example:81/", nil},
		{"http://d.example/ http://e.example/", "http://d.example/ http://e.example/", nil},
		{"http://f.example/ http://no.example/", "http://f.example/ http://no.example/", no},
		{"http://no.example/", "http://no.example/", no},
		{"http://f.example/", "http://f.example/", nil}, // it was not agreed with the other
	} {
		asked = nil
		var list []*url.URL
		for s := range strings.FieldsSeq(tt.to) {
			list = append(list, u(s))
		}
		err := g.GoOn(t.Context(), list...)
		if !errors.Is(err, tt.err) || strings.Join(asked, " ") != tt.asked {
			t.Errorf("%s: %v, asked about %q; want %v, %q", tt.to, err, asked, tt.err, tt.asked)
		}
		if tt.err == nil && g.Reach(list...) != nil {
			t.Errorf("%s: agreed, and not let through", tt.to)
		}
	}
	if err := g.Reach(u("http://no.example/")); !errors.Is(err, gate.ErrRefused) {
		t.Errorf("not agreed: %v", err)
	}

	asked = nil
	b := u("http://b.example/")
	if err := hold().Reach(b); !errors.Is(err, gate.ErrRefused) || asked != nil {
		t.Errorf("Reach: %v, asked about %q; what another call may, this one may not", err, asked)
	}
	nobody := hold()
	nobody.Later = nil
	for name, g := range map[string]*gate.Gate{"nobody to ask": nobody, "no gate": nil} {
		if err := g.GoOn(t.Context(), b); !errors.Is(err, gate.ErrRefused) {
			t.Errorf("%s: %v, want ErrRefused", name, err)
		}
	}
	if err := gate.Free(false).GoOn(t.Context(), b); err != nil {
		t.Errorf("free: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	late := hold()
	late.Later = func(context.Context, []gate.Access) error { cancel(); return nil }
	var not *gate.NotAgreed
	if err := late.GoOn(ctx, b); !errors.As(err, &not) || not.URL != b.String() || !errors.Is(err, context.Canceled) || late.Reach(b) == nil {
		t.Errorf("an answer after the end: %v", err)
	}
}
