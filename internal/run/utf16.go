// SPDX-License-Identifier: Apache-2.0

package run

import (
	"bufio"
	"bytes"
	"io"
	"unicode/utf16"
	"unicode/utf8"
)

// Some Windows programs, such as wsl.exe, write their messages in UTF-16LE,
// also into the same output as the UTF-8 text of another program.

// lookahead is how much of the output decides about the encoding of a line.
const lookahead = 4 << 10

// utf16Reader passes the output of a program on, with the lines that are in
// UTF-16LE turned into UTF-8. It decides for each line, as the two can be mixed.
type utf16Reader struct {
	br    *bufio.Reader
	out   []byte // decoded or passed on, not read yet
	state lineState
}

type lineState int

const (
	lineStart lineState = iota
	inPlain             // in a line that is passed on as it is
	inUTF16
)

func newUTF16Reader(r io.Reader) *utf16Reader {
	return &utf16Reader{br: bufio.NewReaderSize(r, 64<<10)}
}

func (u *utf16Reader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	for len(u.out) == 0 {
		var err error
		if u.state == inUTF16 {
			err = u.decode()
		} else {
			err = u.pass()
		}
		if err != nil && len(u.out) == 0 {
			return 0, err
		}
	}
	n := copy(p, u.out)
	u.out = u.out[n:]
	return n, nil
}

// pass takes the next plain bytes, up to where UTF-16 begins.
func (u *utf16Reader) pass() error {
	// This waits for more output, or its end. Nothing is shown before the
	// program ends, so nothing is late.
	w, err := u.br.Peek(lookahead)
	if len(w) == 0 {
		return err
	}
	n, skip, next := len(w), 0, inPlain
	if u.state == inPlain {
		if i := bytes.IndexByte(w, '\n'); i >= 0 {
			n, next = i+1, lineStart
		}
	} else {
		n, skip, next = plainPrefix(w)
	}
	u.out = append(u.out[:0], w[:n]...)
	u.state = next
	_, err = u.br.Discard(n + skip)
	return err
}

// plainPrefix is how much of w, which starts with a line, to pass on as it is,
// how much to leave out after that, and what follows.
func plainPrefix(w []byte) (n, skip int, next lineState) {
	nul := bytes.IndexByte(w, 0)
	if nul < 0 { // by far the most common
		if i := bytes.LastIndexByte(w, '\n'); i >= 0 {
			return i + 1, 0, lineStart
		}
		return len(w), 0, inPlain
	}
	// The NUL is the second byte of the first ASCII character in UTF-16.
	first := max(nul-1, 0)
	// A plain line can end without a newline before the UTF-16 begins. Text of
	// some length that is valid UTF-8 is not UTF-16 by chance.
	mixed := false
	if first > 0 && w[first] != '\n' && bytes.IndexByte(w[:first], '\n') < 0 {
		is, whole := isUTF16(w[first:])
		mixed = is && whole
	}
	if mixed && first >= 4 && utf8.Valid(w[:first]) {
		return first, 0, inUTF16
	}
	if is, _ := isUTF16(w); is {
		return 0, 0, inUTF16
	}
	if nul == 0 {
		// The second half of a newline whose first half ended a plain line.
		if is, _ := isUTF16(w[1:]); is {
			return 0, 1, inUTF16
		}
	}
	if i := bytes.LastIndexByte(w[:first], '\n'); i >= 0 {
		return i + 1, 0, lineStart
	}
	if mixed {
		return first, 0, inUTF16
	}
	if i := bytes.IndexByte(w, '\n'); i >= 0 {
		return i + 1, 0, lineStart
	}
	return len(w), 0, inPlain
}

// isUTF16 reports whether w starts with a line in UTF-16LE, and whether w has
// the whole line with its newline. Names with a NUL after each, as git ls-files
// -z prints them, are not UTF-16. Names of one character cannot be told apart.
func isUTF16(w []byte) (is, whole bool) {
	n, narrow := 0, 0 // code units, and those below U+0100
	high := false     // the last one was the first half of a surrogate pair
	for ; 2*n+1 < len(w); n++ {
		c := rune(w[2*n]) | rune(w[2*n+1])<<8
		low := c >= 0xdc00 && c <= 0xdfff
		if low != high {
			return false, false
		}
		high = c >= 0xd800 && c <= 0xdbff
		switch {
		case c == '\n':
			text := w[:2*n]
			return n == 0 || narrow > 0 || !utf8.Valid(text), true
		case c < 0x20 && c != '\t' && c != '\r' && c != 0x1b:
			return false, false
		case c < 0x100:
			narrow++
		case narrow == 0 && (c&0xff == '\n' || c>>8 == '\n'):
			// The newline of a plain line, or a character such as U+4E0A.
			text := w[:2*n+bytes.IndexByte(w[2*n:], '\n')]
			if utf8.Valid(text) || bytes.HasSuffix(text, []byte("\r")) {
				return false, false
			}
		case c&0xff == 0 && c < 0x3000:
			return false, false
		}
	}
	if narrow == 0 {
		return false, false
	}
	// Without a newline there is less to go by.
	return narrow == n || !utf8.Valid(wholeRunes(w[:2*n])), false
}

// wholeRunes is b without a character that is cut at its end.
func wholeRunes(b []byte) []byte {
	for i := len(b) - 1; i >= 0 && i >= len(b)-utf8.UTFMax; i-- {
		if utf8.RuneStart(b[i]) {
			if !utf8.FullRune(b[i:]) {
				return b[:i]
			}
			break
		}
	}
	return b
}

// decode turns UTF-16LE into UTF-8, up to the end of the line or a few KB.
func (u *utf16Reader) decode() error {
	u.out = u.out[:0]
	for len(u.out) < lookahead {
		b, err := u.br.Peek(2)
		if len(b) < 2 {
			if len(b) == 1 {
				u.out = append(u.out, b[0]) // half a character: the output was cut
				_, err = u.br.Discard(1)
			}
			return err
		}
		c := rune(b[0]) | rune(b[1])<<8
		size := 2
		if utf16.IsSurrogate(c) {
			// U+FFFD, with the next unit left alone, unless it completes the pair.
			pair, _ := u.br.Peek(4)
			c2 := rune(utf8.RuneError)
			if len(pair) == 4 {
				c2 = utf16.DecodeRune(c, rune(pair[2])|rune(pair[3])<<8)
			}
			if c = c2; c != utf8.RuneError {
				size = 4
			}
		}
		if _, err := u.br.Discard(size); err != nil {
			return err
		}
		if c != 0xfeff { // the byte order mark
			u.out = utf8.AppendRune(u.out, c)
		}
		if c == '\n' {
			u.state = lineStart
			return nil
		}
	}
	return nil
}
