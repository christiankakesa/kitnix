// SPDX-License-Identifier: Apache-2.0

package pdffile

import (
	"context"
	"math"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// PageText is the text of a page.
type PageText struct {
	// Lines are in the order in which the file draws them. An empty one stands
	// for a larger gap.
	Lines []string
	// Letters is the number of letters shown, and Unknown of those of which
	// nobody can say what they stand for. A row of them is one U+FFFD.
	Letters, Unknown int
	// Guessed is the number of letters shown that are no more than likely.
	Guessed int
	// Beyond is the number of letters outside of the page, and Hidden of those
	// that are switched off, in layers and notes. Both are left out.
	Beyond, Hidden int
	// Comments is the number of comments that a viewer shows on demand.
	Comments int
	// Broken says that a part of the page cannot be read.
	Broken bool
}

// PageText reads the text of a page.
func (f *File) PageText(ctx context.Context, p *Page) (PageText, error) {
	if f.halt(ctx.Err()); f.stop != nil {
		return PageText{}, f.stop
	}
	if f.Encrypted {
		return PageText{Broken: true}, nil
	}
	data, whole := f.content(ctx, p)
	w := &writer{f: f, page: p.shown, broken: !whole, spots: map[spot][]int{}}
	w.run(ctx, data, p.resources, newState(unchanged), 0)
	w.annotations(ctx, p)
	if f.halt(ctx.Err()); f.stop != nil {
		return PageText{}, f.stop
	}
	w.resize()
	t := PageText{Lines: layout(w.out), Beyond: w.beyond, Hidden: w.hidden, Broken: w.broken, Comments: w.notes}
	for i := range w.out {
		g := &w.out[i]
		if g.blank() {
			continue
		}
		t.Letters++
		if !g.known || strings.ContainsRune(g.text, '\ufffd') {
			t.Unknown++
		} else if g.guess {
			t.Guessed++
		}
	}
	f.halt(ctx.Err())
	return t, f.stop
}

func newState(m matrix) state { return state{m: m, stretch: 1} }

// resize corrects the size of letters that are far larger or smaller than the
// size that their font is set in. Small letters are about half as wide as that.
func (w *writer) resize() {
	const usual = 0.5
	sum, count := map[*font]float64{}, map[*font]float64{}
	for i := range w.out {
		if g := &w.out[i]; len(g.text) == 1 && g.text[0] >= 'a' && g.text[0] <= 'z' && g.size > 0 {
			sum[g.font] += math.Hypot(g.ex-g.x, g.ey-g.y) / g.size
			count[g.font]++
		}
	}
	for i := range w.out {
		g := &w.out[i]
		if n := count[g.font]; n >= 10 {
			if mean := sum[g.font] / n; mean > 0.9 || mean > 0 && mean < 0.25 {
				g.size *= mean / usual
			}
		}
	}
}

// annotations draws what lies on a page: the fields of a form and the like.
func (w *writer) annotations(ctx context.Context, p *Page) {
	const hidden, noView = 2, 32
	// The viewer is to draw the fields anew, as their drawings may be old.
	anew := w.f.resolve(ctx, w.f.dict(ctx, w.f.catalog(ctx)["AcroForm"])["NeedAppearances"]) == object(true)
	for _, o := range w.f.array(ctx, p.dict["Annots"]) {
		if !w.f.work(ctx, 10) {
			return
		}
		d := w.f.dict(ctx, o)
		flags, _ := w.f.resolve(ctx, d["F"]).(int64)
		w.back(nesting{})
		w.enter(mark{off: flags&(hidden|noView) != 0 || w.f.layerOff(ctx, d["OC"])})
		w.fresh = true
		look := w.f.look(ctx, d)
		value, whole := "", true
		if look == nil || anew && w.f.inherited(ctx, d, "FT") == object(name("Tx")) {
			value, whole = w.f.value(ctx, d)
		}
		if look != nil && value == "" {
			before := w.seen
			w.form(ctx, look, p.resources, newState(w.f.placed(ctx, d, look)), 0)
			if w.seen == before { // nothing is written there, though it may have a value
				value, whole = w.f.value(ctx, d)
			}
		}
		w.broken = w.broken || !whole
		if value != "" {
			w.write(ctx, value, d)
		}
		if t, _ := w.f.resolve(ctx, d["Contents"]).(text); len(t) > 0 {
			switch w.f.resolve(ctx, d["Subtype"]) {
			case name("Text"), name("Highlight"), name("Underline"), name("Squiggly"), name("StrikeOut"), name("Caret"), name("Ink"),
				name("Square"), name("Circle"), name("Line"), name("Polygon"), name("PolyLine"), name("Stamp"), name("FileAttachment"):
				w.notes++
			}
		}
	}
	w.marks = w.marks[:0]
}

// write puts the lines of a text in the place of a note. A viewer may break them
// elsewhere, or scroll: all of them count if the place is on the page.
func (w *writer) write(ctx context.Context, s string, note dict) {
	const size = 10
	at, ok := w.f.box(ctx, note["Rect"])
	if !ok {
		at = w.page // nobody knows where it is
	}
	seen, outside := at.on(w.page)
	if outside {
		w.beyond += utf8.RuneCountInString(s)
		return
	}
	at = seen
	y := at.y1
	for l := range strings.Lines(strings.ReplaceAll(s, "\r", "\n")) {
		if l = strings.TrimSpace(l); l == "" {
			continue
		}
		if !w.f.work(ctx, 1) {
			return
		}
		w.ops++
		w.put(ctx, glyph{text: l, known: true, x: at.x0, y: y, ex: at.x0 + 1, ey: y, dx: 1, size: size, here: true})
		y -= size
	}
}

// placed puts the drawing of a note in the place of the note: its box, moved by
// its own matrix, becomes the rectangle.
func (f *File) placed(ctx context.Context, note dict, look object) matrix {
	s, ok := f.resolve(ctx, look).(*stream)
	if !ok {
		return unchanged
	}
	to, ok := f.box(ctx, note["Rect"])
	b, ok2 := f.box(ctx, s.dict["BBox"])
	if !ok || !ok2 {
		return unchanged
	}
	own := f.matrix(ctx, s.dict["Matrix"])
	from := own.around(b)
	m := matrix{a: 1, d: 1}
	if w := from.x1 - from.x0; w > 0 {
		m.a = (to.x1 - to.x0) / w
	}
	if h := from.y1 - from.y0; h > 0 {
		m.d = (to.y1 - to.y0) / h
	}
	m.e, m.f = to.x0-from.x0*m.a, to.y0-from.y0*m.d
	return m
}

// These were tuned on a set of files, against the words of another program.
const (
	wordGap     = 0.1  // of the font size: a larger gap is a space
	noSpace     = 0.05 // a space of the file that takes less is none
	columnGap   = 2.0  // a larger gap is between two columns: two spaces
	sameLine    = 0.5  // so far up or down is still the same line
	paragraph   = 1.35 // of the usual step: a larger one leaves an empty line
	tracking    = 0.25 // letters set wider than usual have gaps up to this
	maxTracking = 0.7  // or up to this, if all have
)

func (g *glyph) blank() bool { return g.known && strings.TrimSpace(g.text) == "" }

// layout puts letters together to words and lines, by their places alone, as
// many files have no spaces.
func layout(all []glyph) []string {
	type line struct {
		from, to int
		size     float64 // of the letters
		step     float64 // from the line before, in units of the size; 0: elsewhere
		fresh    bool
	}
	var found []line
	now := line{fresh: true}
	end := -1 // the last letter that is not a space
	for i := range all {
		g := &all[i]
		if g.blank() {
			continue
		}
		if end < 0 {
			now.size = g.size
		} else {
			before := &all[end]
			along, across := gap(before, g)
			size := max(before.size, g.size)
			turned := g.dx*before.dx+g.dy*before.dy < 0.95
			if g.fresh || turned || math.Abs(across) > sameLine*size || along < -1.2*size {
				now.to = end + 1
				found = append(found, now)
				now = line{from: end + 1, size: g.size, fresh: g.fresh || turned}
				if size > 0 {
					now.step = math.Abs(across) / size
				}
			}
		}
		end = i
	}
	if end >= 0 {
		now.to = end + 1
		found = append(found, now)
	}
	// The usual step is that of the lines of the same size: a listing in small
	// letters says nothing about the text around it.
	steps := map[int][]float64{}
	kind := func(l line) int { return int(math.Round(l.size * 2)) }
	for _, l := range found {
		if l.step > 0.8 && l.step < 3 {
			steps[kind(l)] = append(steps[kind(l)], l.step)
		}
	}
	usual := map[int]float64{}
	for k, s := range steps {
		slices.Sort(s)
		usual[k] = max(1, s[len(s)/2])
	}
	var lines []string
	for _, l := range found {
		s := lineText(all[l.from:l.to])
		if s == "" {
			continue
		}
		normal := usual[kind(l)]
		if normal == 0 {
			normal = 1.2
		}
		if len(lines) > 0 && (l.fresh || l.step > paragraph*normal) {
			lines = append(lines, "")
		}
		lines = append(lines, s)
	}
	return lines
}

// gap is the way from the end of one letter to the start of the next: along the
// writing, and across it. In a script that is written to the left, the letters
// may follow one another that way.
func gap(a, b *glyph) (along, across float64) {
	x, y := b.x-a.ex, b.y-a.ey
	along, across = x*a.dx+y*a.dy, y*a.dx-x*a.dy
	if along < 0 && leftward(a.text) && leftward(b.text) {
		if back := (a.x-b.ex)*a.dx + (a.y-b.ey)*a.dy; back > -0.3*a.size {
			return back, across
		}
	}
	return along, across
}

// leftward is true for letters of Hebrew, Arabic and scripts like them.
func leftward(s string) bool {
	r, _ := utf8.DecodeRuneInString(s)
	if unicode.IsDigit(r) { // numbers are written to the right there too
		return false
	}
	return r >= 0x590 && r <= 0x8ff || r >= 0xfb1d && r <= 0xfdff || r >= 0xfe70 && r <= 0xfeff
}

// spot is a letter in a place, roughly.
type spot struct {
	text string
	x, y int64
}

// again is true for a letter that is already there: some files draw a text
// twice to make it bold, or a picture once for each step of a talk.
func (w *writer) again(g *glyph) bool {
	const grid = 1.0 // of the units of the page
	near := 0.1 * g.size
	if width := math.Hypot(g.ex-g.x, g.ey-g.y); width > 0 {
		near = min(near, width/2) // two narrow letters side by side
	} else {
		near /= 10
	}
	if g.blank() || !(near > 0) {
		return false
	}
	near = min(near, grid)
	at := func(v float64) int64 { return int64(math.Floor(v / grid)) }
	for x := at(g.x - near); x <= at(g.x+near); x++ {
		for y := at(g.y - near); y <= at(g.y+near); y++ {
			for _, i := range w.spots[spot{g.text, x, y}] {
				if o := &w.out[i]; o.op != g.op && math.Hypot(o.x-g.x, o.y-g.y) < near && math.Abs(o.size-g.size) < 0.1*g.size {
					return true
				}
			}
		}
	}
	key := spot{g.text, at(g.x), at(g.y)}
	if have := w.spots[key]; len(have) < 8 {
		w.spots[key] = append(have, len(w.out))
	}
	return false
}

// lineText makes the text of one line.
func lineText(all []glyph) string {
	letters := make([]*glyph, 0, len(all))
	spaced := make([]bool, 0, len(all)) // a space of the file is before it
	space := false
	for i := range all {
		g := &all[i]
		if g.blank() {
			space = space || g.text != ""
			continue
		}
		if n := len(letters); n > 0 && !space {
			last := letters[n-1]
			if along, _ := gap(last, g); along < -0.12*g.size {
				if s, ok := accented(last.text, g.text); ok {
					whole := *g // it starts where the letter starts
					if _, first := marks[last.text]; !first {
						whole = *last
					}
					if along+(g.ex-g.x)*g.dx+(g.ey-g.y)*g.dy > 0 { // and ends with the later one
						whole.ex, whole.ey = g.ex, g.ey
					} else {
						whole.ex, whole.ey = last.ex, last.ey
					}
					whole.text = s
					letters[n-1] = &whole
					continue
				}
			}
		}
		letters, spaced, space = append(letters, g), append(spaced, space), false
	}
	wide := spacing(letters, spaced)
	pieces := make([]string, 0, len(letters)+len(letters)/4)
	toLeft, toRight := 0, 0
	for i, g := range letters {
		if i > 0 {
			before := letters[i-1]
			along, across := gap(before, g)
			size := max(before.size, g.size, 1e-9)
			switch {
			case along > columnGap*size:
				pieces = append(pieces, " ", " ")
			// Going back over the space alone is kerning; going back further
			// means that the widths are not those of the font.
			case spaced[i] && (along > (noSpace+wide)*size || along < -0.2*size), along > (wordGap+wide)*size, footnote(before, g, across):
				pieces = append(pieces, " ")
			}
			if leftward(before.text) && leftward(g.text) {
				if (g.x-before.x)*g.dx+(g.y-before.y)*g.dy > 0 {
					toRight++
				} else {
					toLeft++
				}
			}
		}
		if !g.known {
			if n := len(pieces); n == 0 || pieces[n-1] != "\ufffd" {
				pieces = append(pieces, "\ufffd")
			}
			continue
		}
		pieces = append(pieces, g.text)
	}
	if toRight > toLeft {
		pieces = reorder(pieces)
	}
	return strings.TrimSpace(strings.Join(pieces, ""))
}

// spacing is how much wider than usual the letters of a line are set. A word
// then ends where the gap is larger still.
func spacing(letters []*glyph, spaced []bool) float64 {
	if len(letters) < 4 {
		return 0
	}
	gaps := make([]float64, 0, len(letters))
	for i, g := range letters[1:] {
		if !spaced[i+1] {
			along, _ := gap(letters[i], g)
			gaps = append(gaps, along/max(letters[i].size, g.size, 1e-9))
		}
	}
	if len(gaps) < 3 || len(gaps) < len(letters)/2 {
		return 0
	}
	slices.Sort(gaps)
	m := gaps[len(gaps)/2]
	if m <= 0.04 || m > maxTracking {
		return 0
	}
	if m > tracking { // so wide: only if it is the same everywhere
		same := 0
		for _, g := range gaps {
			if math.Abs(g-m) < 0.05 {
				same++
			}
		}
		words := 0
		for _, g := range letters {
			if r, _ := utf8.DecodeRuneInString(g.text); unicode.IsLetter(r) {
				words++
			}
		}
		if gaps[0] < m/2 || same < len(gaps)*6/10 || words < len(letters)*8/10 {
			return 0
		}
	}
	return m
}

// footnote is true between the small raised number of a note and its text.
func footnote(a, b *glyph, across float64) bool {
	r, _ := utf8.DecodeRuneInString(b.text)
	return len(a.text) == 1 && a.text[0] >= '0' && a.text[0] <= '9' && a.size < 0.85*b.size && math.Abs(across) > 0.1*b.size && unicode.IsLetter(r)
}

// marks are the accents that stand alone, each with the combining one, and the
// letters that have one.
var marks = map[string]struct {
	combining string
	letters   string
}{
	"´": {"\u0301", "AÁCĆEÉIÍLĹNŃOÓRŔSŚUÚYÝZŹaácćeéiíıílĺnńoórŕsśuúyýzź"},
	"`": {"\u0300", "AÀEÈIÌOÒUÙaàeèiìıìoòuù"},
	"ˆ": {"\u0302", "AÂCĈEÊGĜHĤIÎJĴOÔSŜUÛWŴYŶaâcĉeêgĝhĥiîıîjĵȷĵoôsŝuûwŵyŷ"},
	"¨": {"\u0308", "AÄEËIÏOÖUÜYŸaäeëiïıïoöuüyÿ"},
	"˜": {"\u0303", "AÃIĨNÑOÕUŨaãiĩıĩnñoõuũ"},
	"¯": {"\u0304", "AĀEĒIĪOŌUŪaāeēiīıīoōuū"},
	"ˇ": {"\u030c", "CČDĎEĚNŇRŘSŠTŤZŽcčdďeěnňrřsštťzž"},
	"˘": {"\u0306", "AĂEĔGĞIĬOŎUŬaăeĕgğiĭıĭoŏuŭ"},
	"˙": {"\u0307", "CĊEĖGĠIİZŻcċeėgġzż"},
	"¸": {"\u0327", "CÇGĢKĶLĻNŅRŖSŞTŢcçkķlļnņrŗsştţ"},
	"˛": {"\u0328", "AĄEĘIĮUŲaąeęiįuų"},
	"˝": {"\u030b", "OŐUŰoőuű"},
	"˚": {"\u030a", "AÅUŮaåuů"},
}

// accented puts an accent on a letter, as TeX draws them apart. Either may come
// first.
func accented(a, b string) (string, bool) {
	m, ok := marks[a]
	if !ok {
		a, b = b, a
		if m, ok = marks[a]; !ok {
			return "", false
		}
	}
	r, size := utf8.DecodeRuneInString(b)
	if size != len(b) || !unicode.IsLetter(r) {
		return "", false
	}
	pairs := []rune(m.letters)
	for i := 0; i+1 < len(pairs); i += 2 {
		if pairs[i] == r {
			return string(pairs[i+1]), true
		}
	}
	return b + m.combining, true
}

// plainLetter is a letter without its accent.
func plainLetter(r rune) rune {
	for _, m := range marks {
		pairs := []rune(m.letters)
		for i := 1; i < len(pairs); i += 2 {
			if pairs[i] == r {
				return pairs[i-1]
			}
		}
	}
	return r
}

// reorder turns a line with text that is written to the left from the order in
// which it looks to the one in which it is read.
func reorder(pieces []string) []string {
	const left, right, neither = 1, 2, 0
	side := func(s string) int {
		if leftward(s) {
			return left
		}
		if r, _ := utf8.DecodeRuneInString(s); unicode.IsLetter(r) || unicode.IsDigit(r) {
			return right
		}
		return neither
	}
	count := [3]int{}
	for _, p := range pieces {
		count[side(p)]++
	}
	inner := left // the parts to turn on their own
	if count[left] >= count[right] {
		turn(pieces)
		inner = right
	}
	for i := 0; i < len(pieces); i++ {
		if side(pieces[i]) != inner {
			continue
		}
		end := i
		for k := i; k < len(pieces) && (side(pieces[k]) == inner || side(pieces[k]) == neither); k++ {
			if side(pieces[k]) == inner {
				end = k
			}
		}
		turn(pieces[i : end+1])
		i = end
	}
	return pieces
}

// mirrored has the brackets: one that is drawn as ")" begins something in text
// that is written to the left.
var mirrored = map[string]string{"(": ")", ")": "(", "[": "]", "]": "[", "{": "}", "}": "{", "<": ">", ">": "<", "«": "»", "»": "«"}

func turn(pieces []string) {
	slices.Reverse(pieces)
	for i, p := range pieces {
		if other := mirrored[p]; other != "" {
			pieces[i] = other
		}
	}
}
