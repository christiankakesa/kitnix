// SPDX-License-Identifier: Apache-2.0

package ws

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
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
