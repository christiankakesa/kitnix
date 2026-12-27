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

const (
	lookahead = 4 << 10 // how much of the output decides about the encoding of a line
	reserve   = 512     // how much of it a line has at least, if there is more output
)

// utf16Reader passes the output of a program on, with the lines that are in
// UTF-16LE turned into UTF-8. It decides for each line, as the two can be mixed.
type utf16Reader struct {
	br    *bufio.Reader
	out   []byte // decoded or passed on, not read yet
	state lineState
	after bool // the line before was in UTF-16
	begun bool // some of the line in UTF-16 is decoded
	high  byte // the second byte of the last unit decoded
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
		n, skip, next = plainPrefix(w, u.after)
	}
	u.out = append(u.out[:0], w[:n]...)
	u.state = next
	if n > 0 {
		u.after = false
	}
	_, err = u.br.Discard(n + skip)
	return err
}

// plainPrefix is how much of w, which starts with a line, to pass on as it is,
// how much to leave out after that, and what follows. After says that the line
// before was in UTF-16.
func plainPrefix(w []byte, after bool) (n, skip int, next lineState) {
	// A line that starts near the end of w is left for the next time, when more
	// of it can be seen.
	limit := len(w)
	if limit == lookahead {
		limit -= reserve
	}
	if bytes.IndexByte(w, 0) >= 0 {
		if n, skip, ok := findUTF16(w, limit, after); ok {
			return n, skip, inUTF16
		}
	}
	if i := bytes.LastIndexByte(w[:limit], '\n'); i >= 0 {
		return i + 1, 0, lineStart
	}
	if i := bytes.IndexByte(w, '\n'); i >= 0 {
		return i + 1, 0, lineStart
	}
	return len(w), 0, inPlain
}

// findUTF16 looks for the first line in UTF-16 that starts in w[:limit]: n is
// where it starts, and skip how many bytes to leave out there.
func findUTF16(w []byte, limit int, after bool) (n, skip int, ok bool) {
	for from := 0; from < limit; {
		// What is before a \r\n in UTF-16 is settled before what follows, also
		// when its line starts after the limit: it must not count for a line before.
		crlf, to := -1, limit
		if i := bytes.Index(w[from:], []byte("\r\x00\n\x00")); i >= 0 {
			crlf = from + i
			to = crlf + 2
		}
		if n, skip, ok := findIn(w, from, to, crlf, after); ok {
			return n, skip, n < limit
		}
		if crlf < 0 {
			break
		}
		from = crlf + 3 // after the \n
	}
	return 0, 0, false
}

// findIn is findUTF16 for the lines that start in w[from:to]; crlf is where the
// first \r\n in UTF-16 is, or -1.
func findIn(w []byte, from, to, crlf int, after bool) (n, skip int, ok bool) {
	fits := -1 // the last start of a line at an even distance from crlf
	prompt := -1
	for s := from; s < to; {
		t := w[s:]
		if p := promptEnd(t); p >= minPrompt {
			return s + p, 0, true
		} else if p > 0 && prompt < 0 {
			prompt = s + p
		}
		if isUTF16(t, true, 0) || isBlank(t, after && s == 0) {
			return s, 0, true
		}
		if s <= crlf && (crlf-s)%2 == 0 {
			fits = s
		}
		i := bytes.IndexByte(t, '\n')
		if i < 0 {
			break
		}
		s += i + 1
	}
	// A character such as U+4E0A has a byte like a newline. Where it stands
	// among the first ones of the line, it looks like the end of a plain line.
	if fits >= 0 && isUTF16(w[fits:], false, 0) {
		return fits, 0, true
	}
	if w[from] == 0 && isUTF16(w[from+1:], true, 0) {
		return from, 1, true // half of a newline is left from the line before
	}
	return prompt, 0, prompt >= 0
}

// minPrompt is how long plain text before UTF-16 in the same line must be to
// come before the other reading, that all of it is UTF-16: a few characters of
// Chinese can consist of ASCII bytes.
const minPrompt = 6

// promptEnd is where UTF-16 begins after a plain text without a newline at its
// end, such as a prompt, or 0.
func promptEnd(t []byte) int {
	nul := bytes.IndexByte(t, 0)
	if nul < 2 {
		return 0
	}
	text := t[:nul-1] // the NUL is the second byte of an ASCII character
	if bytes.IndexByte(text, '\n') >= 0 || !isPlain(text) || !utf8.Valid(text) || isOneScript(text) {
		return 0
	}
	if !isUTF16(t[nul-1:], true, -1) {
		return 0
	}
	return nul - 1
}

// isBlank reports whether t starts with an empty line in UTF-16. The NUL after
// a newline can also be the one between two plain texts, as in git log -z.
func isBlank(t []byte, after bool) bool {
	if len(t) < 2 || t[0] != '\n' || t[1] != 0 {
		return false
	}
	// The NUL can also be the first byte of a character such as U+4E00.
	return isUTF16(t[2:], true, 0) || after && !isUTF16(t[1:], false, 0)
}

// isUTF16 reports whether t starts with a line in UTF-16LE. Strict, it also
// wants that no plain line ends in it.
//
// Plain text with a NUL after each name, as git ls-files -z prints it, has the
// same bytes in places. But only UTF-16 has three ASCII characters in a row with
// a NUL after each, unless the names have one character, or a \r\n with NULs.
// Run counts the ones in a row. It starts at -1 where the first can be the last
// letter of a name.
func isUTF16(t []byte, strict bool, run int) bool {
	var (
		e    evidence
		high bool // the last unit was the first half of a surrogate pair
		n    int
	)
	for ; n+1 < len(t); n += 2 {
		lo, hi := t[n], t[n+1]
		c := rune(lo) | rune(hi)<<8
		if low := c >= 0xdc00 && c <= 0xdfff; low != high {
			return false
		}
		high = c >= 0xd800 && c <= 0xdbff
		// Three runs are five ASCII characters: fewer can be short names.
		if e.runs >= 3 && hi != 0 && isPlainFrom(t[n:], t[n-1], false) {
			return e.enough(t[:n]) // the line ends without a newline
		}
		if c == '\n' {
			if run >= 2 {
				e.runs++
			}
			crlf := n >= 2 && t[n-2] == '\r' && t[n-1] == 0
			if crlf && e.shifted <= e.narrow && e.ascii <= 8+4*e.runs+e.wide {
				return true
			}
			return e.runs > 0 && e.enough(t[:n])
		}
		if strict && (lo == '\n' || hi == '\n') {
			end := n
			if lo != '\n' {
				end++
			}
			if bytes.HasSuffix(t[:end], []byte("\r")) || !e.enough(t[:end]) {
				return false
			}
		}
		if c < 0x100 {
			if isControl(lo) {
				return false
			}
			e.narrow++
			if run++; run >= 3 {
				e.runs++
			}
			continue
		}
		run = -1 // if this is part of a name, its last letter can follow
		switch {
		case c == 0x2500, c == 0x2550, c == 0x4e00, hi == 0x30, hi == 0x09: // ─, ═, 一, kana, Hindi
		case lo == 0:
			e.shifted++
			e.ascii++
		case lo < utf8.RuneSelf && hi < utf8.RuneSelf && !isControl(lo) && !isControl(hi):
			e.ascii++
		default:
			e.wide++
		}
	}
	return e.runs > 0 && e.enough(t[:n])
}

// isPlainFrom reports whether t, the rest of a line in UTF-16, is plain text
// instead: a program wrote its message without a newline, and another one goes
// on in UTF-8. Before is the byte before t, and end says that the output ends
// with t.
//
// The bytes of Chinese characters can be ASCII, too, or even look like UTF-8. So
// all is counted by how much more likely it is in plain text, about as a power
// of 2, until there is enough. A byte that is not UTF-8 counts against plain
// text, which can still be in an old code page.
func isPlainFrom(t []byte, before byte, end bool) bool {
	const enough = 24
	atEnd := 0          // the score that is enough at the end
	score, read := 0, 0 // t[:read] is counted as UTF-8
	for n := 0; n < len(t); n += 2 {
		for read < min(n+2, len(t)) {
			c, size := utf8.DecodeRune(t[read:])
			switch {
			case c == 0 || c != '\n' && c < utf8.RuneSelf && isControl(byte(c)):
				return false
			case c == utf8.RuneError && size == 1:
				score -= 6
			case c >= 0xa0 && c < 0x180, c >= 0x370 && c < 0x500: // Latin, Greek, Cyrillic
				score += 3
			case c >= 0x2000 && c < 0xa000: // symbols, kana, Chinese
				score += 4
			case size == 2:
				score -= 2
			}
			read += size
		}
		if score < -enough/2 {
			return false
		}
		if n+1 == len(t) {
			return end && score >= 0 // half a character is not how UTF-16 ends
		}
		if t[n] == '\r' && t[n+1] == '\n' { // U+0A0D is no character
			return true
		}
		if before == '\n' && t[n+1] == '\n' && isIndic(t[n]) {
			score -= 4
			atEnd = enough / 2
		} else if score += asciiOdds(t[n], t[n+1]); score >= enough {
			return true
		}
		before = t[n+1]
	}
	// Nor does UTF-16 end with a newline of one byte.
	return end && score >= atEnd && before == '\n'
}

// isIndic reports whether U+0A00 + lo is a usual character of Punjabi or
// Gujarati. In a word of these, each second byte is a newline. U+0A0A is one, but
// two newlines of plain text are more usual.
func isIndic(lo byte) bool {
	return lo != '\n' && (lo < 0x5f || lo == 0x70 || lo == 0x71 || lo >= 0x80)
}

// asciiOdds is what the ASCII bytes of a unit count for in isPlainFrom.
func asciiOdds(lo, hi byte) int {
	isText := func(c byte) bool { return c == ' ' || c == '\n' || c >= 'a' && c <= 'z' }
	odds := 0
	switch {
	case hi < ' ' && hi != '\n', // Hindi and other scripts
		hi >= 0x24 && hi <= 0x27,                 // symbols, lines
		hi == 0x30,                               // kana
		hi == 0x20 && (lo == 0x22 || lo == 0x26): // • and …
		return -2
	case hi == '\n' && lo >= utf8.RuneSelf: // Gujarati
	case hi < 0x4e: // rare in UTF-16
		odds = 8
	case !isText(hi) && hi < utf8.RuneSelf: // much more usual in Chinese
		odds = -3
	}
	switch {
	case isText(lo):
		odds += 3
	case lo >= utf8.RuneSelf:
	case lo >= '0' && lo <= '9', lo >= 'A' && lo <= 'Z', bytes.IndexByte([]byte(`.,:;-/_()"'=`), lo) >= 0:
		odds++
	default:
		odds -= 2
	}
	return odds
}

// evidence is what the code units of a text say about it.
type evidence struct {
	narrow  int  // below U+0100: a character with a NUL after it
	runs    int  // the narrow ones that follow two others
	ascii   int  // two bytes of ASCII text, so more likely plain
	wide    int  // other characters
	shifted int  // a NUL, then a byte: UTF-16 read from the wrong byte
	broken  bool // the text is not plain, and so is no longer one
}

// enough reports whether there is more to say that text is UTF-16 than that it
// is plain.
func (e *evidence) enough(text []byte) bool {
	if e.shifted > e.narrow {
		return false
	}
	if 4*e.runs > e.ascii {
		return true
	}
	if 4*e.runs+e.wide <= e.ascii {
		return false
	}
	e.broken = e.broken || !isPlain(text)
	return e.broken
}

// isPlain reports whether b is UTF-8 without control characters but NUL.
func isPlain(b []byte) bool {
	for _, c := range b {
		if c != 0 && c != '\n' && isControl(c) {
			return false
		}
	}
	return utf8.Valid(wholeRunes(b))
}

func isControl(c byte) bool {
	return c < 0x20 && (c < '\a' || c > '\r' || c == '\n') && c != 0x1b || c == 0x7f
}

// isOneScript reports whether b can be text in one script such as Japanese kana
// or Hindi, whose bytes in UTF-16 look like S0n0 or have a tab in every second.
func isOneScript(b []byte) bool {
	for i := 1; i < len(b); i += 2 {
		if b[i] != b[1] {
			return false
		}
	}
	return len(b)%2 == 0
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

// decode turns UTF-16LE into UTF-8, up to the end of the line, to plain text in
// it, or a few KB.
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
		if u.begun && b[0] != 0 && b[1] != 0 {
			// This Peek can move what b points to.
			if w, _ := u.br.Peek(lookahead); isPlainFrom(w, u.high, len(w) < lookahead) {
				u.state, u.after, u.begun = lineStart, false, false
				return nil
			}
		}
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
		if c != 0xfeff || u.begun { // the byte order mark
			u.out = utf8.AppendRune(u.out, c)
		}
		u.begun, u.high = c != '\n', byte(c>>8)
		if c == '\n' {
			u.state, u.after = lineStart, true
			return nil
		}
	}
	return nil
}
