// SPDX-License-Identifier: Apache-2.0

package pdffile

import (
	"bytes"
	"context"
	"encoding/binary"
	"strconv"
	"strings"
)

// What a font program says about its letters: only that is read, never the
// shapes.

// type1Encoding reads the encoding of a Type 1 font, which is in its first part,
// in plain text: "dup 65 /A put".
func type1Encoding(ctx context.Context, data []byte, names func(string) string) *encoding {
	if end := bytes.Index(data, []byte("eexec")); end >= 0 {
		data = data[:end]
	}
	at := bytes.Index(data, []byte("/Encoding"))
	if at < 0 {
		return nil
	}
	l := &lexer{ctx: ctx, b: data, pos: at + len("/Encoding")}
	var e encoding
	var code, glyph object
	for {
		t, err := l.token()
		if err != nil {
			return &e
		}
		switch t := t.(type) {
		case int64:
			code = t
		case name:
			glyph = t
		case word:
			if base, digits, ok := strings.Cut(string(t), "#"); ok { // a number such as 8#101
				code = nil
				if b, err := strconv.Atoi(base); err == nil && b >= 2 && b <= 36 {
					if v, err := strconv.ParseInt(digits, b, 32); err == nil {
						code = v
					}
				}
			}
			switch t {
			case "StandardEncoding":
				return standardEncoding()
			case "put":
				c, ok1 := code.(int64)
				g, ok2 := glyph.(name)
				if ok1 && ok2 && c >= 0 && c < 256 {
					e[c] = names(string(g))
				}
			case "def", "readonly":
				return &e
			}
		}
	}
}

const (
	silent = "\x00" // the text of a glyph that is known to stand for nothing
	maybe  = "\x01" // comes before a text that is a guess
)

// asGuess marks a text as a guess.
func asGuess(s string) string {
	if s == "" {
		return ""
	}
	return maybe + s
}

// nameText is what a glyph stands for, silent, or "" if nobody knows.
func nameText(name string) string {
	s, ok := glyphText(name)
	if ok && s == "" {
		return silent
	}
	return s
}

// namesOf is nameText for a font, whose name may say that its glyphs have names
// of their own.
func namesOf(base string) func(string) string {
	if !strings.Contains(base, "Dingbats") {
		return nameText
	}
	return func(name string) string {
		if s := dingbatNames()[name]; s != "" {
			return s
		}
		return nameText(name)
	}
}

// reader reads numbers from a font program. After the end it gives 0 and sets
// failed.
type reader struct {
	b      []byte
	pos    int
	failed bool
}

func (r *reader) take(n int) []byte {
	if n < 0 || r.pos < 0 || n > len(r.b)-r.pos {
		r.failed = true
		return nil
	}
	b := r.b[r.pos : r.pos+n]
	r.pos += n
	return b
}

func (r *reader) uint(n int) int {
	v := 0
	for _, c := range r.take(n) {
		v = v<<8 | int(c)
	}
	return v
}

// compactFont is what a CFF font says: the text of each glyph, and which glyph
// each code has.
type compactFont struct {
	glyphs   []string
	encoding *encoding
	byNumber bool // the glyphs have numbers, not names
	numbers  []int
}

// index reads an INDEX: a list of pieces of data.
func (r *reader) index(most int) [][]byte {
	n := r.uint(2)
	if n == 0 || r.failed {
		return nil
	}
	size := r.uint(1)
	if size < 1 || size > 4 {
		r.failed = true
		return nil
	}
	offsets := &reader{b: r.take((n + 1) * size)}
	start := r.pos - 1
	var out [][]byte
	from := offsets.uint(size)
	for range n {
		to := offsets.uint(size)
		if from < 1 || to < from || to > len(r.b)-start || r.failed || offsets.failed {
			r.failed = true
			return out
		}
		if len(out) < most {
			out = append(out, r.b[start+from:start+to])
		}
		from = to
	}
	r.pos = start + from
	return out
}

// numbersOf reads a DICT: the whole numbers of the operators asked for. An
// operator after a 12 has 1200 added.
func numbersOf(b []byte) map[int][]int {
	const most = 48 // operands, says the specification
	out := map[int][]int{}
	r := &reader{b: b}
	var args []int
	for r.pos < len(b) && !r.failed {
		if len(args) > most {
			args = args[1:]
		}
		switch c := r.uint(1); {
		case c == 12:
			out[1200+r.uint(1)] = args
			args = nil
		case c <= 21:
			out[c] = args
			args = nil
		case c == 28:
			args = append(args, int(int16(uint16(r.uint(2)))))
		case c == 29:
			args = append(args, int(int32(uint32(r.uint(4)))))
		case c == 30: // a fraction, which none of the operators needed has
			for r.uint(1)&0xf != 0xf && !r.failed {
			}
			args = append(args, 0)
		case c >= 32 && c <= 246:
			args = append(args, c-139)
		case c >= 247 && c <= 250:
			args = append(args, (c-247)*256+r.uint(1)+108)
		case c >= 251 && c <= 254:
			args = append(args, -(c-251)*256-r.uint(1)-108)
		}
	}
	return out
}

func readCompactFont(b []byte, names func(string) string) *compactFont {
	r := &reader{b: b}
	r.uint(2)
	r.pos = r.uint(1)
	r.index(1) // names
	tops := r.index(1)
	strs := r.index(1 << 16)
	if r.failed || len(tops) == 0 {
		return nil
	}
	top := numbersOf(tops[0])
	arg := func(op int) int {
		if v := top[op]; len(v) > 0 {
			return v[len(v)-1]
		}
		return 0
	}
	shapes := &reader{b: b, pos: arg(17)}
	n := shapes.uint(2)
	if shapes.failed || arg(17) <= 0 || n == 0 {
		return nil
	}
	f := &compactFont{glyphs: make([]string, n), numbers: make([]int, n)}
	_, f.byNumber = top[1230]
	for i, sid := range glyphNumbers(b, arg(15), n) {
		f.numbers[i] = sid
		switch std := cffStrings(); {
		case f.byNumber:
		case sid < len(std):
			f.glyphs[i] = std[sid]
		case sid >= 391 && sid-391 < len(strs):
			f.glyphs[i] = names(string(strs[sid-391]))
		}
	}
	f.encoding = f.readEncoding(b, arg(16))
	return f
}

// glyphNumbers reads the charset: a number for each glyph, which stands for a
// name.
func glyphNumbers(b []byte, at, n int) []int {
	out := make([]int, 1, max(n, 1))
	if at == 1 || at == 2 { // two known charsets of rare fonts, which kx does not have
		return out
	}
	if at <= 0 { // the one known to all
		for len(out) < n {
			out = append(out, len(out))
		}
		return out
	}
	r := &reader{b: b, pos: at}
	format := r.uint(1)
	for len(out) < n && !r.failed {
		first, more := r.uint(2), 0
		switch format {
		case 1:
			more = r.uint(1)
		case 2:
			more = r.uint(2)
		}
		for i := 0; i <= more && len(out) < n; i++ {
			out = append(out, first+i)
		}
	}
	return out[:min(len(out), n)]
}

func (f *compactFont) readEncoding(b []byte, at int) *encoding {
	var e encoding
	switch {
	case at <= 0:
		return standardEncoding()
	case at == 1: // that of the same rare fonts
		return &e
	}
	r := &reader{b: b, pos: at}
	format, glyph := r.uint(1), 1
	put := func(code int) {
		if code < 256 && glyph < len(f.glyphs) && !r.failed {
			e[code] = f.glyphs[glyph]
		}
		glyph++
	}
	for range r.uint(1) {
		first := r.uint(1)
		if format&0x7f == 0 {
			put(first)
			continue
		}
		for i := range r.uint(1) + 1 {
			put(first + i)
		}
	}
	if format&0x80 != 0 { // more codes for the same glyphs
		for range r.uint(1) {
			code, sid := r.uint(1), r.uint(2)
			for i, n := range f.numbers {
				if n == sid && !r.failed {
					e[code] = f.glyphs[i]
					break
				}
			}
		}
	}
	return &e
}

// trueTypeFont is what a TrueType font says.
type trueTypeFont struct {
	unicode map[int]rune // of a glyph
	has     [0x2200]bool // the letters that it has, as far as winEncoding goes
	names   map[int]string
	codes   map[int]int // the glyph of a code, in a font of symbols
	compact []byte      // the CFF table, if the shapes are of that kind
}

func readTrueTypeFont(ctx context.Context, b []byte) *trueTypeFont {
	r := &reader{b: b, pos: 4}
	tables := map[string][]byte{}
	n := r.uint(2)
	r.take(6)
	for range n {
		tag := string(r.take(4))
		r.take(4)
		at, size := r.uint(4), r.uint(4)
		if r.failed {
			break
		}
		if at >= 0 && at <= len(b) {
			tables[tag] = b[at : at+min(len(b)-at, max(size, 0))]
		}
	}
	f := &trueTypeFont{unicode: map[int]rune{}, codes: map[int]int{}, compact: tables["CFF "]}
	f.readCodes(ctx, tables["cmap"])
	f.names = readPost(tables["post"])
	return f
}

func (f *trueTypeFont) readCodes(ctx context.Context, b []byte) {
	r := &reader{b: b, pos: 2}
	for range min(r.uint(2), 64) {
		platform, kind, at := r.uint(2), r.uint(2), r.uint(4)
		if r.failed || at < 0 || at >= len(b) || ctx.Err() != nil {
			return
		}
		isUnicode := platform == 0 || platform == 3 && (kind == 1 || kind == 10)
		eachCode(b[at:], func(code, glyph int) {
			switch {
			case glyph == 0:
			case isUnicode:
				if code < len(f.has) {
					f.has[code] = true
				}
				if old, ok := f.unicode[glyph]; !ok || rune(code) < old {
					f.unicode[glyph] = rune(code)
				}
			case platform == 3 && kind == 0: // symbols: at 0xf000 and up
				f.codes[code&0xff] = glyph
			default:
				if _, ok := f.codes[code]; !ok {
					f.codes[code] = glyph
				}
			}
		})
	}
}

// eachCode goes through one subtable of cmap.
func eachCode(b []byte, do func(code, glyph int)) {
	r := &reader{b: b}
	switch format := r.uint(2); format {
	case 0:
		r.take(4)
		for c := range 256 {
			do(c, r.uint(1))
		}
	case 4:
		r.take(4)
		n := r.uint(2) / 2
		r.take(6)
		ends, starts := r.take(2*n), []byte(nil)
		r.take(2)
		starts = r.take(2 * n)
		deltas := r.take(2 * n)
		at := r.pos
		offsets := r.take(2 * n)
		if r.failed {
			return
		}
		left := 1 << 17 // codes; the segments of a damaged font may overlap
		for i := range n {
			get := func(b []byte) int { return int(binary.BigEndian.Uint16(b[2*i:])) }
			offset := get(offsets)
			for c := get(starts); c <= get(ends) && c < 0xffff && left > 0; c++ {
				left--
				g := c
				if offset != 0 {
					p := at + 2*i + offset + 2*(c-get(starts))
					if p+2 > len(b) {
						break
					}
					if g = int(binary.BigEndian.Uint16(b[p:])); g == 0 {
						continue
					}
				}
				do(c, (g+get(deltas))&0xffff)
			}
		}
	case 6:
		r.take(4)
		first, n := r.uint(2), r.uint(2)
		for i := 0; i < n && !r.failed; i++ {
			do(first+i, r.uint(2))
		}
	case 12:
		r.take(10)
		left := 1 << 17
		for range min(r.uint(4), len(b)/12) {
			start, end, glyph := r.uint(4), r.uint(4), r.uint(4)
			for c := start; c <= end && c <= 0x10ffff && left > 0 && !r.failed; c++ {
				left--
				do(c, glyph+c-start)
			}
		}
	}
}

// readPost reads the names of the glyphs.
func readPost(b []byte) map[int]string {
	r := &reader{b: b}
	if r.uint(4) != 0x20000 {
		return nil
	}
	r.take(28)
	n := r.uint(2)
	numbers := make([]int, 0, min(n, len(b)/2))
	for i := 0; i < n && !r.failed; i++ {
		numbers = append(numbers, r.uint(2))
	}
	var strs []string
	for r.pos < len(b) && !r.failed && len(strs) < len(numbers) {
		strs = append(strs, string(r.take(r.uint(1))))
	}
	names := map[int]string{}
	for g, v := range numbers {
		if v >= 258 && v-258 < len(strs) {
			names[g] = nameText(strs[v-258])
		} else if v >= 3 && v <= 97 { // the first names known to all are ASCII
			names[g] = string(rune(v + 29))
		}
	}
	return names
}
