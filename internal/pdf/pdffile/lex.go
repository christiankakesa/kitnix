// SPDX-License-Identifier: Apache-2.0

package pdffile

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
)

// The objects of a PDF. Beside these types, an object is nil, a bool, an
// int64 or a float64.
type (
	object any
	name   string
	text   []byte // a string of the file, of whatever encoding
	array  []object
	dict   map[name]object
	ref    struct{ num, gen int }
	// word is what is not an object: an operator, or a mark such as "obj".
	word string
)

// stream is a dictionary with data, still encoded.
type stream struct {
	dict
	data   []byte
	id     ref
	sealed bool // the data is encrypted
}

const (
	maxDepth = 100     // arrays and dictionaries in one another
	checkAt  = 1 << 12 // tokens between two looks at the context
)

// errSyntax is an object that makes no sense. Its place decides what that
// means.
var errSyntax = errors.New("no object")

// lexer reads tokens and objects, from a file or from the content of a page.
type lexer struct {
	ctx  context.Context // of the call that the lexer lives in
	b    []byte
	pos  int
	refs bool // "1 0 R" is a reference; not so in the content of a page
	n    int
	left *int // objects that may still be read; nil: as many as there are
}

func isSpace(c byte) bool {
	return c == ' ' || c == '\n' || c == '\r' || c == '\t' || c == '\f' || c == 0
}

func isDelimiter(c byte) bool {
	switch c {
	case '(', ')', '<', '>', '[', ']', '{', '}', '/', '%':
		return true
	}
	return false
}

// space skips white space and comments.
func (l *lexer) space() {
	for l.pos < len(l.b) {
		switch c := l.b[l.pos]; {
		case isSpace(c):
			l.pos++
		case c == '%':
			i := bytes.IndexAny(l.b[l.pos:], "\r\n")
			if i < 0 {
				l.pos = len(l.b)
				return
			}
			l.pos += i
		default:
			return
		}
	}
}

// token reads the next token: an object that is not made of others, or a word.
// At the end it returns io.EOF.
func (l *lexer) token() (object, error) {
	if l.n++; l.n%checkAt == 0 && l.ctx.Err() != nil {
		return nil, l.ctx.Err()
	}
	if l.left != nil {
		if *l.left--; *l.left < 0 {
			return nil, fmt.Errorf("%w: over %d million objects", ErrLimit, maxObjects/1_000_000)
		}
	}
	l.space()
	if l.pos >= len(l.b) {
		return nil, io.EOF
	}
	switch c := l.b[l.pos]; c {
	case '(':
		return l.literal()
	case '/':
		l.pos++
		return name(unescapeName(l.run())), nil
	case '<', '>':
		if l.pos+1 < len(l.b) && l.b[l.pos+1] == c {
			l.pos += 2
			return word([]byte{c, c}), nil
		}
		l.pos++
		if c == '<' {
			return l.hex()
		}
		return word(">"), nil
	case '[', ']', '{', '}', ')':
		l.pos++
		return word([]byte{c}), nil
	}
	s := l.run()
	if v, ok := number(s); ok {
		return v, nil
	}
	return word(s), nil
}

// run reads up to the next white space or delimiter.
func (l *lexer) run() []byte {
	from := l.pos
	for l.pos < len(l.b) && !isSpace(l.b[l.pos]) && !isDelimiter(l.b[l.pos]) {
		l.pos++
	}
	return l.b[from:l.pos]
}

// number reads an integer or a number with a point. PDF knows no exponents.
func number(s []byte) (object, bool) {
	i, negative := 0, false
	for i < len(s) && (s[i] == '+' || s[i] == '-') { // some writers put two
		negative = negative || s[i] == '-'
		i++
	}
	if i == len(s) || i > 2 {
		return nil, false
	}
	whole, value, scale, digits := true, 0.0, 1.0, 0
	for ; i < len(s); i++ {
		switch c := s[i]; {
		case c == '.' && whole:
			whole = false
		case c >= '0' && c <= '9':
			digits++
			value = value*10 + float64(c-'0')
			if !whole {
				scale *= 10
			}
		default:
			return nil, false
		}
	}
	if digits == 0 {
		return nil, false
	}
	value /= scale
	if negative {
		value = -value
	}
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return int64(0), true
	}
	if whole && math.Abs(value) < 1<<53 { // so far a float64 is exact
		return int64(value), true
	}
	return value, true
}

func unescapeName(s []byte) []byte {
	if bytes.IndexByte(s, '#') < 0 {
		return s
	}
	var out []byte
	for i := 0; i < len(s); i++ {
		if s[i] == '#' && i+2 < len(s) {
			if a, b := digit(s[i+1]), digit(s[i+2]); a >= 0 && b >= 0 {
				out = append(out, uint8(a<<4|b))
				i += 2
				continue
			}
		}
		out = append(out, s[i])
	}
	return out
}

// digit is the value of a hexadecimal digit, or -1.
func digit(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10
	case c >= 'A' && c <= 'F':
		return int(c-'A') + 10
	}
	return -1
}

// hex reads a string in hexadecimal digits, after its "<".
func (l *lexer) hex() (object, error) {
	end := bytes.IndexByte(l.b[l.pos:], '>')
	if end < 0 {
		l.pos = len(l.b)
		return nil, errSyntax
	}
	s := l.b[l.pos : l.pos+end]
	l.pos += end + 1
	return text(unhex(s)), nil
}

// unhex decodes hexadecimal digits, and skips what is none.
func unhex(s []byte) []byte {
	out := make([]byte, 0, len(s)/2+1)
	high := -1
	for _, c := range s {
		d := digit(c)
		switch {
		case d < 0:
		case high < 0:
			high = d
		default:
			out, high = append(out, uint8(high<<4|d)), -1
		}
	}
	if high >= 0 { // the last digit may be left out if it is 0
		out = append(out, uint8(high<<4))
	}
	return out
}

// literal reads a string in parentheses, which may hold others.
func (l *lexer) literal() (object, error) {
	l.pos++
	var out []byte
	for depth := 1; l.pos < len(l.b); l.pos++ {
		if l.pos%(1<<16) == 0 && l.ctx.Err() != nil {
			return nil, l.ctx.Err()
		}
		c := l.b[l.pos]
		switch c {
		case '(':
			depth++
		case ')':
			if depth--; depth == 0 {
				l.pos++
				return text(out), nil
			}
		case '\r': // a line ends with \n in a string, however it is written
			if l.pos+1 < len(l.b) && l.b[l.pos+1] == '\n' {
				l.pos++
			}
			c = '\n'
		case '\\':
			if l.pos++; l.pos == len(l.b) {
				return nil, errSyntax
			}
			var skip bool
			if c, skip = l.escape(); skip {
				continue
			}
		}
		out = append(out, c)
	}
	return nil, errSyntax
}

// escape reads what follows a backslash, up to its last byte. skip is a line
// that goes on.
func (l *lexer) escape() (c byte, skip bool) {
	c = l.b[l.pos]
	switch c {
	case 'n':
		return '\n', false
	case 'r':
		return '\r', false
	case 't':
		return '\t', false
	case 'b':
		return '\b', false
	case 'f':
		return '\f', false
	case '\n':
		return 0, true
	case '\r':
		if l.pos+1 < len(l.b) && l.b[l.pos+1] == '\n' {
			l.pos++
		}
		return 0, true
	}
	if c < '0' || c > '7' {
		return c, false
	}
	v := int(c - '0')
	for range 2 {
		if l.pos+1 >= len(l.b) || l.b[l.pos+1] < '0' || l.b[l.pos+1] > '7' {
			break
		}
		l.pos++
		v = v<<3 | int(l.b[l.pos]-'0')
	}
	return uint8(v), false
}

// next reads the next object, or a word that is not part of one.
func (l *lexer) next() (object, error) { return l.object(0) }

func (l *lexer) object(depth int) (object, error) {
	if depth > maxDepth {
		return nil, fmt.Errorf("%w: objects nested more than %d deep", ErrLimit, maxDepth)
	}
	t, err := l.token()
	if err != nil {
		return nil, err
	}
	switch t := t.(type) {
	case int64:
		if l.refs {
			return l.reference(t), nil
		}
	case word:
		switch t {
		case "[":
			return l.array(depth)
		case "<<":
			return l.dict(depth)
		case "true":
			return true, nil
		case "false":
			return false, nil
		case "null":
			return nil, nil
		}
	}
	return t, nil
}

// reference reads the rest of "1 0 R", if that is what it is.
func (l *lexer) reference(num int64) object {
	from := l.pos
	if gen, ok := l.plainInt(); ok && num >= 0 && num <= maxNumber && gen <= maxNumber {
		l.space()
		if l.pos < len(l.b) && l.b[l.pos] == 'R' && (l.pos+1 == len(l.b) || isSpace(l.b[l.pos+1]) || isDelimiter(l.b[l.pos+1])) {
			l.pos++
			return ref{int(num), gen}
		}
	}
	l.pos = from
	return num
}

// plainInt reads digits only. What is larger than any place in a file becomes
// maxNumber.
func (l *lexer) plainInt() (int, bool) {
	l.space()
	from, v := l.pos, int64(0)
	for l.pos < len(l.b) && l.b[l.pos] >= '0' && l.b[l.pos] <= '9' && l.pos-from < 12 {
		v = v*10 + int64(l.b[l.pos]-'0')
		l.pos++
	}
	return int(min(v, maxNumber)), l.pos > from
}

func (l *lexer) array(depth int) (object, error) {
	a := array{}
	for {
		o, err := l.object(depth + 1)
		if err != nil {
			return nil, inside(err)
		}
		if w, ok := o.(word); ok {
			if w == "]" {
				return a, nil
			}
			return nil, errSyntax
		}
		a = append(a, o)
	}
}

func (l *lexer) dict(depth int) (object, error) {
	d := dict{}
	for {
		k, err := l.token()
		if err != nil {
			return nil, inside(err)
		}
		if k == word(">>") {
			return d, nil
		}
		key, ok := k.(name)
		if !ok {
			return nil, errSyntax
		}
		from := l.pos
		v, err := l.object(depth + 1)
		if err != nil {
			return nil, inside(err)
		}
		if w, ok := v.(word); ok {
			if w != ">>" { // a key without a value at the end is harmless
				return nil, errSyntax
			}
			l.pos = from
			continue
		}
		d[key] = v
	}
}

// inside is an error within an object: there, the end is one, too.
func inside(err error) error {
	if errors.Is(err, io.EOF) {
		return errSyntax
	}
	return err
}
