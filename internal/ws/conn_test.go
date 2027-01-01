// SPDX-License-Identifier: Apache-2.0

package ws

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/christiankakesa/kitnix/internal/gate"
	"github.com/christiankakesa/kitnix/internal/gate/web"
)

// The example of RFC 6455, section 1.3.
func TestAcceptKey(t *testing.T) {
	if got := acceptKey("dGhlIHNhbXBsZSBub25jZQ=="); got != "s3pPLMBiTxaQ9kYGzzhZRbK+xOo=" {
		t.Errorf("accept = %s", got)
	}
}

// The masked "Hello" of section 5.7, and the three forms of the length.
func TestAppendFrame(t *testing.T) {
	got := appendFrame(nil, opText, []byte("Hello"), [4]byte{0x37, 0xfa, 0x21, 0x3d})
	want := []byte{0x81, 0x85, 0x37, 0xfa, 0x21, 0x3d, 0x7f, 0x9f, 0x4d, 0x51, 0x58}
	if !bytes.Equal(got, want) {
		t.Errorf("frame = % x, want % x", got, want)
	}
	for n, header := range map[int]int{125: 6, 126: 8, 65535: 8, 65536: 14} {
		if got := len(appendFrame(nil, opText, make([]byte, n), [4]byte{})); got != n+header {
			t.Errorf("%d bytes: frame of %d, want %d", n, got, n+header)
		}
	}
}

func TestReadFrameRefuses(t *testing.T) {
	cases := []struct {
		name, in string
		check    func(error) bool
	}{
		{"reserved bit", "\xc1\x00", isProtocol},
		{"masked", "\x81\x81\x00\x00\x00\x00a", isProtocol},
		{"unknown opcode", "\x83\x00", isProtocol},
		{"fragmented ping", "\x09\x00", isProtocol},
		{"long ping", "\x89\x7e\x00\x80", isProtocol},
		// Refused on its length alone: nothing that size is allocated.
		{"huge", "\x82\x7f\x7f\xff\xff\xff\xff\xff\xff\xff", func(err error) bool { return errors.Is(err, errTooBig) }},
		{"negative as int64", "\x82\x7f\xff\xff\xff\xff\xff\xff\xff\xff", func(err error) bool { return errors.Is(err, errTooBig) }},
		{"cut in the length", "\x81\x7e\x01", func(err error) bool { return errors.Is(err, io.ErrUnexpectedEOF) }},
		{"cut in the payload", "\x81\x05Hel", func(err error) bool { return errors.Is(err, io.ErrUnexpectedEOF) }},
		{"end between frames", "", func(err error) bool { return errors.Is(err, io.EOF) }},
	}
	for _, c := range cases {
		if _, err := readFrame(bufio.NewReader(strings.NewReader(c.in)), 1000); !c.check(err) {
			t.Errorf("%s: err = %v", c.name, err)
		}
	}
}

func isProtocol(err error) bool {
	var p protocolError
	return errors.As(err, &p)
}

type fakeConn struct {
	io.Reader
	io.Writer
}

func (fakeConn) Close() error { return nil }

// Whatever a server sends, the messages stay within the limit and the reader
// ends with an error, not a panic.
func FuzzNext(f *testing.F) {
	f.Add([]byte("\x81\x05Hello\x88\x02\x03\xe8"))
	f.Add([]byte("\x01\x03Hel\x89\x01x\x80\x02lo"))
	f.Add([]byte("\x82\x7e\x01\x00"))
	f.Fuzz(func(t *testing.T, data []byte) {
		const limit = 4096
		c := newConn(fakeConn{bytes.NewReader(data), io.Discard}, limit)
		total := 0
		for {
			m, err := c.next()
			if err != nil {
				return
			}
			if total += len(m.data); total > limit {
				t.Fatalf("%d bytes accepted, limit %d", total, limit)
			}
		}
	})
}

// The memory for a frame grows with what arrives, whatever its header says.
func TestReadFrameHugeLimit(t *testing.T) {
	in := "\x82\x7f\x00\x03\xff\xff\xff\xff\xff\xffabc"
	if _, err := readFrame(bufio.NewReader(strings.NewReader(in)), 1<<50); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("err = %v", err)
	}
}

// Messages without content count, too.
func TestEmptyMessages(t *testing.T) {
	c := newConn(fakeConn{strings.NewReader(strings.Repeat("\x81\x00", maxMessages+1)), io.Discard}, 1000)
	for range maxMessages {
		if _, err := c.next(); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := c.next(); !errors.Is(err, errTooBig) {
		t.Errorf("err = %v", err)
	}
}

// A server that does not finish the handshake of TLS, or a proxy that hangs, leaves nothing behind.
func TestHangingHandshakeLeavesNothing(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	var open atomic.Int32
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			open.Add(1)
			go func() {
				defer open.Add(-1)
				defer c.Close()
				_, _ = io.Copy(io.Discard, c) // until the client ends it
			}()
		}
	}()
	dials := func() int {
		b := make([]byte, 4<<20)
		return strings.Count(string(b[:runtime.Stack(b, true)]), "net/http.(*Transport).dialConn(")
	}
	dir, own := t.TempDir(), gate.Environ{"HTTP_PROXY=socks5://" + ln.Addr().String()}
	for _, tt := range []struct {
		raw string
		env gate.Environ
	}{{"wss://" + ln.Addr().String(), gate.Environ{}}, {"ws://a.example", own}} {
		u, err := url.Parse(tt.raw)
		if err != nil {
			t.Fatal(err)
		}
		for range 3 {
			ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
			g := gate.Settings{Environ: tt.env}.Hold(ctx, dir, web.Access(tt.raw, u, ""))
			if _, err := dial(ctx, g, u, nil, time.Second, 1000); err == nil {
				t.Errorf("%s: a connection", tt.raw)
			}
			cancel()
		}
	}
	for end := time.Now().Add(10 * time.Second); open.Load() > 0 || dials() > 0; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("%d connections and %d dials are left", open.Load(), dials())
		}
	}
}

// A server that refuses leaves nothing behind in the MCP server.
func TestRefusedLeavesNothing(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	u, err := url.Parse("ws" + strings.TrimPrefix(srv.URL, "http"))
	if err != nil {
		t.Fatal(err)
	}
	count := func() int {
		b := make([]byte, 4<<20)
		return strings.Count(string(b[:runtime.Stack(b, true)]), "net/http.(*persistConn)")
	}
	for range 20 {
		if _, err := dial(context.Background(), gate.Free(false), u, nil, time.Second, 1000); err == nil {
			t.Fatal("a 404 is taken for a WebSocket")
		}
	}
	for end := time.Now().Add(10 * time.Second); count() > 0; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("%d goroutines of connections are left", count())
		}
	}
}
