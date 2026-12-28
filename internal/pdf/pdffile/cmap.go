// SPDX-License-Identifier: Apache-2.0

package pdffile

import (
	"cmp"
	"context"
	"errors"
	"io"
	"slices"
	"unicode/utf16"
)

// charMap tells what the codes of a font stand for: a text, or the number of a
// glyph. Codes have 1 to 4 bytes.
type charMap struct {
	spaces   []codeSpace
	ranges   []codeRange
	vertical bool
}

type codeSpace struct {
	n      int // bytes
	lo, hi uint32
}

// codeRange maps lo to first, lo+1 to first+1, and so on. A text counts up in
// its last unit. It is never spread out: a small file can have huge ones.
type codeRange struct {
	lo, hi uint32
	text   []uint16
	cid    int
	around int // the nearest range before this one that goes on after it, or -1
}

const maxMapRanges = 1 << 20

// readCharMap reads a map: that of ToUnicode, or one from codes to glyphs.
func readCharMap(ctx context.Context, data []byte) (*charMap, error) {
	m := &charMap{}
	l := &lexer{ctx: ctx, b: data}
	var args []object
	for {
		o, err := l.next()
		if errors.Is(err, io.EOF) {
			break
		}
		if stopped(err) {
			return nil, err
		}
		w, isWord := o.(word)
		if err != nil || !isWord {
			if len(args) < 1<<16 {
				args = append(args, o)
			}
			continue
		}
		switch w {
		case "endcodespacerange":
			for ; len(args) >= 2; args = args[2:] {
				lo, n := codeOf(args[0])
				hi, _ := codeOf(args[1])
				if n > 0 && len(m.spaces) < 1000 {
					m.spaces = append(m.spaces, codeSpace{n, lo, hi})
				}
			}
		case "endbfchar", "endcidchar":
			for ; len(args) >= 2; args = args[2:] {
				lo, n := codeOf(args[0])
				m.add(n, lo, lo, args[1])
			}
		case "endbfrange", "endcidrange":
			for ; len(args) >= 3; args = args[3:] {
				lo, n := codeOf(args[0])
				hi, _ := codeOf(args[1])
				a, isList := args[2].(array)
				if !isList {
					m.add(n, lo, hi, args[2])
					continue
				}
				for i, o := range a { // a text for each code
					if uint32(i) > hi-lo || hi < lo {
						break
					}
					m.add(n, lo+uint32(i), lo+uint32(i), o)
				}
			}
		case "def":
			if len(args) >= 2 && args[len(args)-2] == name("WMode") {
				m.vertical = args[len(args)-1] == int64(1)
			}
		}
		args = args[:0]
	}
	// The last one of two with the same start counts.
	slices.SortStableFunc(m.ranges, func(a, b codeRange) int { return cmp.Compare(a.lo, b.lo) })
	var open []int
	for i := range m.ranges {
		r := &m.ranges[i]
		for len(open) > 0 && m.ranges[open[len(open)-1]].hi <= r.hi {
			open = open[:len(open)-1]
		}
		r.around = -1
		if len(open) > 0 {
			r.around = open[len(open)-1]
		}
		open = append(open, i)
	}
	return m, nil
}

func codeOf(o object) (code uint32, n int) {
	t, _ := o.(text)
	if len(t) > 4 {
		return 0, 0
	}
	for _, c := range t {
		code = code<<8 | uint32(c)
	}
	return code, len(t)
}

func (m *charMap) add(n int, lo, hi uint32, to object) {
	if n == 0 || hi < lo || len(m.ranges) >= maxMapRanges {
		return
	}
	r := codeRange{lo: lo, hi: hi}
	switch to := to.(type) {
	case text:
		if len(to) == 1 { // some writers leave out the first byte
			r.text = []uint16{uint16(to[0])}
		}
		for i := 0; i+1 < len(to) && i < 1024; i += 2 {
			r.text = append(r.text, uint16(to[i])<<8|uint16(to[i+1]))
		}
	case int64:
		if to < 0 || to > maxNumber/2 {
			return
		}
		r.cid = int(to)
	default:
		return
	}
	m.ranges = append(m.ranges, r)
}

// find gives the range that a code is in.
func (m *charMap) find(code uint32) (codeRange, bool) {
	i, _ := slices.BinarySearchFunc(m.ranges, code, func(r codeRange, c uint32) int {
		if r.lo <= c {
			return -1
		}
		return 1
	})
	// Ranges may lie in one another, though seldom, and never deeply.
	for k, left := i-1, 100; k >= 0 && left > 0; k, left = m.ranges[k].around, left-1 {
		if m.ranges[k].hi >= code {
			return m.ranges[k], true
		}
	}
	return codeRange{}, false
}

// textOf is the text of a code.
func (m *charMap) textOf(code uint32) (string, bool) {
	r, ok := m.find(code)
	if !ok || r.text == nil {
		return "", false
	}
	units := r.text
	if code != r.lo {
		units = slices.Clone(units)
		units[len(units)-1] += uint16(code - r.lo)
	}
	if len(units) == 1 && units[0] == 0 { // some writers mean by it that they do not know
		return "", false
	}
	return utf16Text(units), true
}

// next takes a code from the start of a string: the bytes of the first space
// that has it.
func (m *charMap) next(s []byte) (code uint32, n int) {
	shortest := 4
	for n := 1; n <= 4 && n <= len(s); n++ {
		code = code<<8 | uint32(s[n-1])
		for _, sp := range m.spaces {
			if sp.n == n && inSpace(code, sp) {
				return code, n
			}
		}
	}
	for _, sp := range m.spaces {
		shortest = min(shortest, sp.n)
	}
	if m.spaces == nil {
		shortest = 2
	}
	shortest = min(shortest, len(s))
	code = 0
	for _, c := range s[:shortest] {
		code = code<<8 | uint32(c)
	}
	return code, shortest
}

// inSpace checks each byte on its own, as the specification has it.
func inSpace(code uint32, s codeSpace) bool {
	for i := range s.n {
		c, lo, hi := uint8(code>>(8*i)), uint8(s.lo>>(8*i)), uint8(s.hi>>(8*i))
		if c < lo || c > hi {
			return false
		}
	}
	return true
}

func utf16Text(units []uint16) string { return string(utf16.Decode(units)) }
