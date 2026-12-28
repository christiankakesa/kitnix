// SPDX-License-Identifier: Apache-2.0

package pdffile

import (
	"bytes"
	"context"
	"math"
	"strings"
	"unicode/utf8"
)

// font tells what the codes in a string stand for, and how wide they are.
type font struct {
	// With one byte for each letter:
	texts  encoding
	known  [256]bool
	guess  [256]bool
	widths [256]float64 // in units of the font size

	// With more:
	composite bool
	codes     *charMap // from codes to glyphs; nil: two bytes are the number
	unicode   bool     // the codes are Unicode
	foreign   bool     // the codes are of a table that kx does not have
	toGlyph   []byte   // two bytes for each number
	program   func(cid int) (string, bool)
	wide      map[int]float64
	usual     float64
	vertical  bool

	toText *charMap // what the file says itself
	lost   bool     // it says something that cannot be read as a whole
	height float64  // of the letters, if not 1: in a font with drawn letters
}

// letter is a code of a string, with what it stands for.
type letter struct {
	text  string
	known bool
	guess bool // the text is no more than likely
	width float64
	space bool // word spacing applies: the byte 32
}

// next takes the next letter from a string.
func (f *font) next(s []byte) (letter, int) {
	if !f.composite {
		c := s[0]
		return letter{f.texts[c], f.known[c], f.guess[c], f.widths[c], c == ' '}, 1
	}
	code, n := uint32(0), 2
	switch {
	case f.codes != nil:
		code, n = f.codes.next(s)
	case f.foreign && f.toText != nil && f.toText.spaces != nil: // the lengths are the same
		code, n = f.toText.next(s)
	case len(s) == 1:
		code, n = uint32(s[0]), 1
	default:
		code = uint32(s[0])<<8 | uint32(s[1])
		if f.unicode && code&0xfc00 == 0xd800 && len(s) >= 4 { // half of a letter
			code, n = code<<16|uint32(s[2])<<8|uint32(s[3]), 4
		}
	}
	cid := int(code)
	if f.codes != nil {
		cid = 0
		if r, ok := f.codes.find(code); ok {
			cid = r.cid + int(code-r.lo)
		}
	}
	l := letter{width: f.usual, space: n == 1 && code == ' '}
	if w, ok := f.wide[cid]; ok {
		l.width = w
	}
	if f.toText != nil {
		l.text, l.known = f.toText.textOf(code)
	}
	switch {
	case l.known:
	case f.unicode && n == 4:
		l.text, l.known = utf16Text([]uint16{uint16(code >> 16), uint16(code)}), true
	case f.unicode:
		l.text, l.known = utf16Text([]uint16{uint16(code)}), true
	case f.program != nil:
		glyph := cid
		if f.toGlyph != nil && 2*cid+1 < len(f.toGlyph) {
			glyph = int(f.toGlyph[2*cid])<<8 | int(f.toGlyph[2*cid+1])
		}
		l.text, l.known = f.program(glyph)
		l.guess = l.known && f.lost
	}
	return l, n
}

// font reads a font, once.
func (f *File) font(ctx context.Context, o object) *font {
	r, isRef := o.(ref)
	if isRef {
		if t, ok := f.fonts[r.num]; ok {
			return t
		}
	}
	t := f.readFont(ctx, f.dict(ctx, o))
	f.halt(ctx.Err())
	f.work(ctx, 1000)
	if isRef {
		f.fonts[r.num] = t
	}
	return t
}

func (f *File) readFont(ctx context.Context, d dict) *font {
	t := &font{}
	if len(d) == 0 { // it is not there
		for c := range t.widths {
			t.widths[c] = 0.5
		}
		return t
	}
	if s, ok := f.resolve(ctx, d["ToUnicode"]).(*stream); ok {
		t.toText, t.lost = f.charMap(ctx, s)
	}
	if f.resolve(ctx, d["Subtype"]) == name("Type0") {
		f.composite(ctx, t, d)
	} else {
		f.simple(ctx, t, d)
	}
	return t
}

// charMap reads a map. lost says that something in it cannot be read.
func (f *File) charMap(ctx context.Context, s *stream) (m *charMap, lost bool) {
	data, whole, err := f.decode(ctx, s)
	if err == nil {
		if m, err = readCharMap(ctx, data); err == nil {
			return m, !whole
		}
	}
	if stopped(err) {
		f.halt(err)
	}
	return nil, true
}

func (f *File) number(ctx context.Context, o object) float64 { return toFloat(f.resolve(ctx, o)) }

// simple reads a font with one byte for each letter.
func (f *File) simple(ctx context.Context, t *font, d dict) {
	kind, _ := f.resolve(ctx, d["Subtype"]).(name)
	base, _ := f.resolve(ctx, d["BaseFont"]).(name)
	about := f.dict(ctx, d["FontDescriptor"])
	t.texts = *f.encodingOf(ctx, d, about, kind, string(base))
	for c := range t.texts {
		t.texts[c], t.guess[c] = strings.CutPrefix(t.texts[c], maybe)
		t.known[c] = t.texts[c] != "" // silent becomes nothing later
		t.guess[c] = t.known[c] && (t.guess[c] || t.lost)
		if t.toText != nil {
			if s, ok := t.toText.textOf(uint32(c)); ok {
				t.texts[c], t.known[c], t.guess[c] = s, true, false
			}
		}
	}

	scale := 0.001
	if kind == "Type3" { // its letters are drawn, in units of their own
		scale, t.height = f.drawnScale(ctx, d)
	}
	usual := f.number(ctx, about["MissingWidth"]) * scale
	widths := f.array(ctx, d["Widths"])
	var known *[95]uint16
	if widths == nil {
		usual = 0
		known = standardWidths(string(base))
	}
	first, _ := f.resolve(ctx, d["FirstChar"]).(int64)
	for c := range t.widths {
		t.widths[c] = usual
		if i := int64(c) - first; i >= 0 && i < int64(len(widths)) {
			t.widths[c] = f.number(ctx, widths[i]) * scale
		} else if widths == nil && usual == 0 {
			t.widths[c] = plainWidth(t.texts[c], known)
		}
	}
}

// drawnScale gives the scale of a Type 3 font, and the height of its letters.
func (f *File) drawnScale(ctx context.Context, d dict) (scale, height float64) {
	m := f.array(ctx, d["FontMatrix"])
	if len(m) != 6 {
		return 0.001, 1
	}
	scale = math.Abs(f.number(ctx, m[0]))
	if box, ok := f.box(ctx, d["FontBBox"]); ok {
		height = (box.y1 - box.y0) * math.Abs(f.number(ctx, m[3]))
	}
	if height <= 0 {
		// Letters are about half as wide as the font is high.
		sum, n := 0.0, 0
		for _, w := range f.array(ctx, d["Widths"]) {
			if v := f.number(ctx, w); v > 0 {
				sum, n = sum+v, n+1
			}
		}
		if n > 0 {
			height = 2 * scale * sum / float64(n)
		}
	}
	if !(height > 0) || math.IsInf(height, 0) {
		height = 1
	}
	return scale, height
}

// standardWidth has the widths of the letters from space to ~ in the fonts that
// every viewer has, in thousandths of the size. Files may leave them out.
// The numbers are those of the metrics that Adobe publishes for these fonts.
var standardWidth = map[string]*[95]uint16{
	"helvetica": {
		278, 278, 355, 556, 556, 889, 667, 222, 333, 333, 389, 584, 278, 333, 278, 278,
		556, 556, 556, 556, 556, 556, 556, 556, 556, 556, 278, 278, 584, 584, 584, 556,
		1015, 667, 667, 722, 722, 667, 611, 778, 722, 278, 500, 667, 556, 833, 722, 778,
		667, 778, 722, 667, 611, 722, 667, 944, 667, 667, 611, 278, 278, 278, 469, 556,
		222, 556, 556, 500, 556, 556, 278, 556, 556, 222, 222, 500, 222, 833, 556, 556,
		556, 556, 333, 500, 278, 556, 500, 722, 500, 500, 500, 334, 260, 334, 584,
	},
	"helveticaBold": {
		278, 333, 474, 556, 556, 889, 722, 278, 333, 333, 389, 584, 278, 333, 278, 278,
		556, 556, 556, 556, 556, 556, 556, 556, 556, 556, 333, 333, 584, 584, 584, 611,
		975, 722, 722, 722, 722, 667, 611, 778, 722, 278, 556, 722, 611, 833, 722, 778,
		667, 778, 722, 667, 611, 722, 667, 944, 667, 667, 611, 333, 278, 333, 584, 556,
		278, 556, 611, 556, 611, 556, 333, 611, 611, 278, 278, 556, 278, 889, 611, 611,
		611, 611, 389, 556, 333, 611, 556, 778, 556, 556, 500, 389, 280, 389, 584,
	},
	"times": {
		250, 333, 408, 500, 500, 833, 778, 333, 333, 333, 500, 564, 250, 333, 250, 278,
		500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 278, 278, 564, 564, 564, 444,
		921, 722, 667, 667, 722, 611, 556, 722, 722, 333, 389, 722, 611, 889, 722, 722,
		556, 722, 667, 556, 611, 722, 722, 944, 722, 722, 611, 333, 278, 333, 469, 500,
		333, 444, 500, 444, 500, 444, 333, 500, 500, 278, 278, 500, 278, 778, 500, 500,
		500, 500, 333, 389, 278, 500, 500, 722, 500, 500, 444, 480, 200, 480, 541,
	},
	"timesBold": {
		250, 333, 555, 500, 500, 1000, 833, 333, 333, 333, 500, 570, 250, 333, 250, 278,
		500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 333, 333, 570, 570, 570, 500,
		930, 722, 667, 722, 722, 667, 611, 778, 778, 389, 500, 778, 667, 944, 722, 778,
		611, 778, 722, 556, 667, 722, 722, 1000, 722, 722, 667, 333, 278, 333, 581, 500,
		333, 500, 556, 444, 556, 444, 333, 500, 556, 278, 333, 556, 278, 833, 556, 500,
		556, 556, 444, 389, 333, 556, 500, 722, 500, 500, 444, 394, 220, 394, 520,
	},
	"timesItalic": {
		250, 333, 420, 500, 500, 833, 778, 333, 333, 333, 500, 675, 250, 333, 250, 278,
		500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 333, 333, 675, 675, 675, 500,
		920, 611, 611, 667, 722, 611, 611, 722, 722, 333, 444, 667, 556, 833, 667, 722,
		611, 722, 611, 500, 556, 722, 611, 833, 611, 556, 556, 389, 278, 389, 422, 500,
		333, 500, 500, 444, 500, 444, 278, 500, 500, 278, 278, 444, 278, 722, 500, 500,
		500, 500, 389, 389, 278, 500, 444, 667, 444, 444, 389, 400, 275, 400, 541,
	},
	"timesBoldItalic": {
		250, 389, 555, 500, 500, 833, 778, 333, 333, 333, 500, 570, 250, 333, 250, 278,
		500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 333, 333, 570, 570, 570, 500,
		832, 667, 667, 667, 722, 667, 667, 722, 778, 389, 500, 667, 611, 889, 722, 722,
		611, 722, 667, 556, 611, 722, 667, 889, 667, 611, 611, 333, 278, 333, 570, 500,
		333, 500, 500, 444, 500, 444, 333, 500, 556, 278, 278, 500, 278, 778, 556, 500,
		500, 500, 389, 389, 278, 556, 444, 667, 500, 444, 389, 348, 220, 348, 570,
	},
}

// standardWidths are the widths of the font that a viewer takes for one that is
// not in the file.
func standardWidths(base string) *[95]uint16 {
	base = strings.ToLower(base)
	bold := strings.Contains(base, "bold")
	italic := strings.Contains(base, "italic") || strings.Contains(base, "oblique")
	switch {
	case strings.Contains(base, "courier"):
		return nil
	case strings.Contains(base, "times") && bold && italic:
		return standardWidth["timesBoldItalic"]
	case strings.Contains(base, "times") && bold:
		return standardWidth["timesBold"]
	case strings.Contains(base, "times") && italic:
		return standardWidth["timesItalic"]
	case strings.Contains(base, "times"):
		return standardWidth["times"]
	case bold:
		return standardWidth["helveticaBold"]
	}
	return standardWidth["helvetica"]
}

// plainWidth is the width of a letter in such a font. Without widths, all
// letters are as wide as in Courier.
func plainWidth(s string, widths *[95]uint16) float64 {
	if widths == nil {
		return 0.6
	}
	r, _ := utf8.DecodeRuneInString(s)
	if r >= 0x80 {
		r = plainLetter(r)
	}
	if s == "" || r < 0x20 || r > 0x7e {
		return 0.5
	}
	return float64(widths[r-0x20]) * 0.001
}

// encodingOf is what the codes stand for, as far as the file does not say it
// with a Unicode map.
func (f *File) encodingOf(ctx context.Context, d, about dict, kind name, base string) *encoding {
	var e encoding
	named := func(o object) bool {
		switch f.resolve(ctx, o) {
		case name("WinAnsiEncoding"):
			e = *winEncoding()
		case name("MacRomanEncoding"):
			e = *macEncoding()
		case name("StandardEncoding"):
			e = *standardEncoding()
		default:
			return false
		}
		return true
	}
	if strings.Contains(base, "Wingdings") || strings.Contains(base, "Webdings") {
		return &e // pictures, whatever it says
	}
	if named(d["Encoding"]) {
		return &e
	}
	how := f.dict(ctx, d["Encoding"])
	if !named(how["BaseEncoding"]) {
		e = *f.builtIn(ctx, about, kind, base)
	}
	code, names := 0, namesOf(base)
	for _, o := range f.array(ctx, how["Differences"]) {
		switch v := f.resolve(ctx, o).(type) {
		case int64:
			code = int(max(0, min(v, 256)))
		case name:
			if code < 256 {
				e[code] = names(string(v))
				if e[code] == "" && kind == "Type3" {
					s, _ := numberedName(string(v))
					e[code] = asGuess(s)
				}
				code++
			}
		}
	}
	return &e
}

// builtIn is the encoding of the font itself.
func (f *File) builtIn(ctx context.Context, about dict, kind name, base string) *encoding {
	for _, key := range []name{"FontFile", "FontFile3", "FontFile2"} {
		s, ok := f.resolve(ctx, about[key]).(*stream)
		if !ok {
			continue
		}
		data, _, err := f.decode(ctx, s)
		if stopped(err) {
			f.halt(err)
		}
		var e *encoding
		if err == nil {
			e = programEncoding(ctx, data, namesOf(base))
		}
		switch {
		case e != nil:
			return e
		case kind == "TrueType": // it may have no encoding of its own
			return guessed(winEncoding())
		}
		return &encoding{} // it has one, but nobody can read it
	}
	flags, _ := f.resolve(ctx, about["Flags"]).(int64)
	switch symbol := strings.TrimSuffix(base[strings.Index(base, "+")+1:], "MT"); {
	case strings.Contains(base, "ZapfDingbats"):
		return dingbatEncoding()
	case symbol == "Symbol" || strings.HasPrefix(symbol, "Symbol,"):
		return symbolEncoding()
	case kind == "Type3":
		return &encoding{}
	case flags&4 != 0: // a font of symbols, which is not in the file
		return guessed(standardEncoding())
	case kind == "TrueType":
		return winEncoding()
	}
	return standardEncoding()
}

// guessed is an encoding of which nobody knows whether it is the right one.
func guessed(e *encoding) *encoding {
	var out encoding
	for c, s := range e {
		out[c] = asGuess(s)
	}
	return &out
}

// programEncoding is the encoding in a font program of any kind, or nil.
func programEncoding(ctx context.Context, data []byte, names func(string) string) *encoding {
	switch {
	case len(data) < 8:
		return nil
	case bytes.HasPrefix(data, []byte("%!")), data[0] == 0x80:
		return type1Encoding(ctx, data, names)
	case data[0] == 1 && data[1] == 0 && data[2] != 0:
		if c := readCompactFont(data, names); c != nil {
			return c.encoding
		}
		return nil
	}
	t := readTrueTypeFont(ctx, data)
	if t.compact != nil {
		if c := readCompactFont(t.compact, names); c != nil {
			return c.encoding
		}
		return nil
	}
	if len(t.codes) == 0 {
		if len(t.unicode) > 0 {
			// The codes are those of the file, if the font has the letters.
			e := *winEncoding()
			for c, s := range e {
				if r, _ := utf8.DecodeRuneInString(s); int(r) >= len(t.has) || !t.has[r] {
					e[c] = asGuess(s)
				}
			}
			return &e
		}
		return nil
	}
	var e encoding
	for c := range e {
		g, ok := t.codes[c]
		if !ok {
			continue
		}
		if e[c] = t.names[g]; e[c] == "" {
			if r, ok := t.unicode[g]; ok {
				e[c] = string(r)
			} else {
				e[c] = asGuess(winEncoding()[c])
			}
		}
	}
	return &e
}

// composite reads a font with more bytes for each letter.
func (f *File) composite(ctx context.Context, t *font, d dict) {
	t.composite, t.usual = true, 1
	switch v := f.resolve(ctx, d["Encoding"]).(type) {
	case name:
		s := string(v)
		t.vertical = strings.HasSuffix(s, "-V")
		t.unicode = strings.Contains(s, "UCS2") || strings.Contains(s, "UTF16")
		t.foreign = !t.unicode && !strings.HasPrefix(s, "Identity")
	case *stream:
		if t.codes, _ = f.charMap(ctx, v); t.codes == nil {
			t.foreign = true
		} else {
			t.vertical = t.codes.vertical
		}
	}
	list := f.array(ctx, d["DescendantFonts"])
	if len(list) == 0 {
		return
	}
	part := f.dict(ctx, list[0])
	base, _ := f.resolve(ctx, part["BaseFont"]).(name)
	if v := part["DW"]; v != nil {
		t.usual = f.number(ctx, v) * 0.001
	}
	t.wide = f.wideWidths(ctx, f.array(ctx, part["W"]))
	if s, ok := f.resolve(ctx, part["CIDToGIDMap"]).(*stream); ok {
		data, whole, err := f.decode(ctx, s)
		if stopped(err) {
			f.halt(err)
		}
		if err != nil || !whole {
			return // without it, nobody knows which glyph is meant
		}
		t.toGlyph = data
	}
	if (t.toText == nil || t.lost) && !t.unicode && !t.foreign {
		t.program = f.programTexts(ctx, f.dict(ctx, part["FontDescriptor"]), namesOf(string(base)))
	}
}

// wideWidths reads "1 [500 600] 7 9 450": from number 1 on, and all of 7 to 9.
func (f *File) wideWidths(ctx context.Context, w array) map[int]float64 {
	out := map[int]float64{}
	left := 1 << 20
	for i := 0; i+1 < len(w) && left > 0; left-- {
		first, _ := f.resolve(ctx, w[i]).(int64)
		if list, ok := f.resolve(ctx, w[i+1]).(array); ok {
			list = list[:min(len(list), 1<<16)]
			left -= len(list)
			for k, v := range list {
				out[int(first)+k] = f.number(ctx, v) * 0.001
			}
			i += 2
			continue
		}
		if i+2 >= len(w) {
			break
		}
		last, _ := f.resolve(ctx, w[i+1]).(int64)
		width := f.number(ctx, w[i+2]) * 0.001
		for c := max(first, 0); c <= min(last, 0xffff) && left > 0; c++ {
			out[int(c)] = width
			left--
		}
		i += 3
	}
	return out
}

// programTexts tells what a glyph of an embedded font stands for.
func (f *File) programTexts(ctx context.Context, about dict, names func(string) string) func(int) (string, bool) {
	for _, key := range []name{"FontFile2", "FontFile3"} {
		s, ok := f.resolve(ctx, about[key]).(*stream)
		if !ok {
			continue
		}
		data, _, err := f.decode(ctx, s)
		if stopped(err) {
			f.halt(err)
		}
		if err != nil || len(data) < 8 {
			return nil
		}
		if data[0] == 1 && data[1] == 0 && data[2] != 0 {
			return compactTexts(data, names)
		}
		t := readTrueTypeFont(ctx, data)
		if len(t.unicode) == 0 && t.compact != nil {
			return compactTexts(t.compact, names)
		}
		return func(g int) (string, bool) {
			if r, ok := t.unicode[g]; ok {
				return string(r), true
			}
			s := t.names[g]
			return s, s != ""
		}
	}
	return nil
}

func compactTexts(data []byte, names func(string) string) func(int) (string, bool) {
	c := readCompactFont(data, names)
	if c == nil || c.byNumber { // numbers of a collection, whose tables kx does not have
		return nil
	}
	return func(g int) (string, bool) {
		if g < 0 || g >= len(c.glyphs) {
			return "", false
		}
		return c.glyphs[g], c.glyphs[g] != ""
	}
}
