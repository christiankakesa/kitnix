// SPDX-License-Identifier: Apache-2.0

package ws

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha1" //nolint:gosec // RFC 6455 asks for SHA-1; it protects nothing here
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/gate"
	"github.com/christiankakesa/kitnix/internal/gate/web"
	"github.com/christiankakesa/kitnix/internal/httpget"
)

// Frame opcodes (RFC 6455, section 5.2).
const (
	opContinuation = 0x0
	opText         = 0x1
	opBinary       = 0x2
	opClose        = 0x8
	opPing         = 0x9
	opPong         = 0xA
)

// Close codes sent or shown (section 7.4.1).
const (
	closeNormal   = 1000
	closeProtocol = 1002
	closeNoStatus = 1005 // never on the wire: the close frame had no code
	closeTooBig   = 1009
)

const maxControl = 125 // bytes in the payload of a control frame

// errTooBig: the messages exceed --max-size.
var errTooBig = errors.New("messages over the size limit")

// errTooMany: more messages than maxMessages.
var errTooMany = fmt.Errorf("too many messages: %w", errTooBig)

// closedError is a close frame from the server.
type closedError struct {
	code   int
	reason string
}

func (e *closedError) Error() string {
	s := "the server closed the connection"
	if e.code != closeNoStatus {
		s += fmt.Sprintf(" (code %d", e.code)
		if e.reason != "" {
			s += ": " + e.reason
		}
		s += ")"
	}
	return s
}

// protocolError is a frame that breaks RFC 6455.
type protocolError string

func (e protocolError) Error() string { return "bad frame from the server: " + string(e) }

// frame is one WebSocket frame, unmasked.
type frame struct {
	fin     bool
	op      byte
	payload []byte
}

// readFrame reads one frame sent by a server. The length is checked against
// limit before anything is allocated.
func readFrame(r *bufio.Reader, limit int64) (frame, error) {
	var h [8]byte
	if _, err := io.ReadFull(r, h[:2]); err != nil {
		return frame{}, err
	}
	f := frame{fin: h[0]&0x80 != 0, op: h[0] & 0x0F}
	if h[0]&0x70 != 0 {
		return frame{}, protocolError("reserved bits set, no extension was agreed")
	}
	if h[1]&0x80 != 0 {
		return frame{}, protocolError("masked")
	}
	n := uint64(h[1] & 0x7F)
	switch f.op {
	case opContinuation, opText, opBinary:
	case opClose, opPing, opPong:
		if !f.fin || n > maxControl {
			return frame{}, protocolError("fragmented or oversized control frame")
		}
	default:
		return frame{}, protocolError(fmt.Sprintf("unknown opcode %#x", f.op))
	}
	switch n {
	case 126:
		if _, err := io.ReadFull(r, h[:2]); err != nil {
			return frame{}, noEOF(err)
		}
		n = uint64(binary.BigEndian.Uint16(h[:2]))
	case 127:
		if _, err := io.ReadFull(r, h[:8]); err != nil {
			return frame{}, noEOF(err)
		}
		n = binary.BigEndian.Uint64(h[:8])
	}
	if f.op < opClose && n > uint64(max(limit, 0)) {
		return frame{}, errTooBig
	}
	// The buffer grows with what arrives, not with what the header says.
	var b bytes.Buffer
	b.Grow(int(min(n, 1<<20)))
	if _, err := io.CopyN(&b, r, int64(n)); err != nil {
		return frame{}, noEOF(err)
	}
	f.payload = b.Bytes()
	return f, nil
}

// noEOF: an end inside a frame is not a clean one.
func noEOF(err error) error {
	if errors.Is(err, io.EOF) {
		return io.ErrUnexpectedEOF
	}
	return err
}

// appendFrame appends a whole client frame, masked as the protocol requires.
func appendFrame(b []byte, op byte, payload []byte, mask [4]byte) []byte {
	b = append(b, 0x80|op)
	switch n := len(payload); {
	case n < 126:
		b = append(b, 0x80|byte(n))
	case n <= 0xFFFF:
		b = binary.BigEndian.AppendUint16(append(b, 0x80|126), uint16(n))
	default:
		b = binary.BigEndian.AppendUint64(append(b, 0x80|127), uint64(n))
	}
	b = append(b, mask[:]...)
	for i, c := range payload {
		b = append(b, c^mask[i&3])
	}
	return b
}

// maxMessages bounds the memory for messages without content, which --max-size
// does not count.
const maxMessages = 1_000_000

// message is one whole message, its fragments joined.
type message struct {
	binary bool
	data   []byte
}

// conn is the client side of an open WebSocket.
type conn struct {
	rwc  io.ReadWriteCloser
	br   *bufio.Reader
	left int64 // bytes of messages still accepted
	more int   // messages still accepted

	mu sync.Mutex // one frame written at a time
}

func newConn(rwc io.ReadWriteCloser, maxSize int64) *conn {
	return &conn{rwc: rwc, br: bufio.NewReader(rwc), left: maxSize, more: maxMessages}
}

func (c *conn) write(op byte, payload []byte) error {
	var mask [4]byte
	_, _ = rand.Read(mask[:]) // never fails (crypto/rand)
	b := appendFrame(make([]byte, 0, len(payload)+14), op, payload, mask)
	c.mu.Lock()
	defer c.mu.Unlock()
	_, err := c.rwc.Write(b)
	return err
}

// next returns the next message, answering pings on the way. A close frame
// is a *closedError.
func (c *conn) next() (message, error) {
	var m message
	started := false
	for {
		f, err := readFrame(c.br, c.left)
		if err != nil {
			return message{}, err
		}
		switch f.op {
		case opPing:
			if err := c.write(opPong, f.payload); err != nil {
				return message{}, err
			}
			continue
		case opPong:
			continue
		case opClose:
			return message{}, closeFrame(f.payload)
		case opContinuation:
			if !started {
				return message{}, protocolError("continuation without a message")
			}
		default:
			if started {
				return message{}, protocolError("new message inside another")
			}
			started, m.binary = true, f.op == opBinary
		}
		c.left -= int64(len(f.payload))
		m.data = append(m.data, f.payload...)
		if f.fin {
			if c.more--; c.more < 0 {
				return message{}, errTooMany
			}
			return m, nil
		}
	}
}

func closeFrame(p []byte) error {
	switch {
	case len(p) == 0:
		return &closedError{code: closeNoStatus}
	case len(p) == 1 || !utf8.Valid(p[2:]):
		return protocolError("malformed close frame")
	}
	return &closedError{code: int(binary.BigEndian.Uint16(p)), reason: string(p[2:])}
}

// sendClose sends a close frame.
func (c *conn) sendClose(code uint16) {
	_ = c.write(opClose, binary.BigEndian.AppendUint16(nil, code))
}

// acceptKey is the answer a server must give to a Sec-WebSocket-Key.
func acceptKey(key string) string {
	sum := sha1.Sum([]byte(key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11")) //nolint:gosec // see the import
	return base64.StdEncoding.EncodeToString(sum[:])
}

// dial opens the WebSocket at u (ws or wss). ctx bounds the handshake only.
// No Origin is sent unless a header gives one: Chromium's DevTools endpoint
// refuses the origins it was not told to allow.
func dial(ctx context.Context, g *gate.Gate, u *url.URL, headers []string, timeout time.Duration, maxSize int64) (*conn, error) {
	req, err := request(ctx, u, headers)
	if err != nil {
		return nil, err
	}
	var nonce [16]byte
	_, _ = rand.Read(nonce[:])
	key := base64.StdEncoding.EncodeToString(nonce[:])
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", "websocket")
	req.Header.Set("Sec-WebSocket-Version", "13")
	req.Header.Set("Sec-WebSocket-Key", key)
	req.Header.Del("Sec-WebSocket-Extensions") // none is implemented

	// net/http does TLS and the proxy, and hands over the connection with
	// what it already read of it. No client Timeout: it would wrap the body
	// and hide its Write.
	client := web.New(g, web.Options{Proxy: web.Proxy(g.Environ()), Redirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }})
	resp, err := client.Do(req)
	if err != nil {
		client.Close() // or a handshake that hangs goes on without the request
		return nil, httpget.NetErr(u.String(), timeout, err)
	}
	if resp.StatusCode != http.StatusSwitchingProtocols {
		defer client.Close()
		defer func() { _ = resp.Body.Close() }()
		return nil, refused(u, req, resp)
	}
	rwc, ok := resp.Body.(io.ReadWriteCloser)
	if !ok {
		_ = resp.Body.Close()
		return nil, core.Errf(core.ExitInternal, "this is a kx bug; please report it", "%s: the connection cannot be written to", u)
	}
	if !strings.EqualFold(resp.Header.Get("Upgrade"), "websocket") || resp.Header.Get("Sec-WebSocket-Accept") != acceptKey(key) ||
		resp.Header.Get("Sec-WebSocket-Extensions") != "" {
		_ = rwc.Close()
		return nil, core.Errf(core.ExitFailed, "check that the URL is a WebSocket endpoint", "%s: the server's handshake is not valid", u)
	}
	return newConn(rwc, maxSize), nil
}

// request is the request that opens the WebSocket at u, with the headers of -H.
func request(ctx context.Context, u *url.URL, headers []string) (*http.Request, error) {
	hu := *u
	hu.Scheme = map[string]string{"ws": "http", "wss": "https"}[u.Scheme]
	hu.Fragment = ""
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, hu.String(), nil)
	if err != nil {
		return nil, core.UsageErr("", "bad request: %v", err)
	}
	return req, httpget.SetHeaders(req, headers)
}

// refused explains an answer that is not a WebSocket.
func refused(u *url.URL, req *http.Request, resp *http.Response) error {
	msg := fmt.Sprintf("%s: HTTP %d %s instead of a WebSocket", u, resp.StatusCode, http.StatusText(resp.StatusCode))
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
	if line, _, _ := strings.Cut(strings.TrimSpace(string(body)), "\n"); line != "" && utf8.ValidString(line) && line[0] != '<' {
		msg += ": " + core.ClipLine(strings.TrimSpace(line), core.MaxLineRunes)
	}
	next := "check the path of the URL"
	switch loc := resp.Header.Get("Location"); {
	case resp.StatusCode/100 == 3 && loc != "":
		next = "the server redirects to " + loc + "; use that address with ws:// or wss://"
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		next = "check the headers: the server may want -H 'Authorization: …', or another -H 'Origin: …' or none"
	case strings.HasPrefix(u.Path, "/devtools/"):
		next = "list the open targets and their webSocketDebuggerUrl: kx http " + core.Quote(req.URL.Scheme+"://"+u.Host+"/json")
	}
	return core.Errf(core.ExitFailed, next, "%s", msg)
}
