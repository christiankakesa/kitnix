// SPDX-License-Identifier: Apache-2.0

package pdffile

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"
	"unicode/utf8"
)

// matrix moves and scales points: x' = a*x + c*y + e, y' = b*x + d*y + f.
type matrix struct{ a, b, c, d, e, f float64 }

var unchanged = matrix{a: 1, d: 1}

// then is m and after it n.
func (m matrix) then(n matrix) matrix {
	return matrix{
		m.a*n.a + m.b*n.c, m.a*n.b + m.b*n.d,
		m.c*n.a + m.d*n.c, m.c*n.b + m.d*n.d,
		m.e*n.a + m.f*n.c + n.e, m.e*n.b + m.f*n.d + n.f,
	}
}

func (m matrix) at(x, y float64) (float64, float64) {
	return m.a*x + m.c*y + m.e, m.b*x + m.d*y + m.f
}

func move(x, y float64) matrix { return matrix{1, 0, 0, 1, x, y} }

// glyph is a letter in its place on the page.
type glyph struct {
	text   string
	known  bool
	x, y   float64 // where it starts, on the line that it stands on
	ex, ey float64 // where it ends
	dx, dy float64 // the direction of the writing, of length 1
	size   float64 // of the font, as shown
	font   *font
	fresh  bool // the first of another part of the page
	guess  bool // the text is no more than likely
	here   bool // it counts wherever it is
	op     int  // the operator that shows it, counted
}

// state is what q saves.
type state struct {
	m              matrix
	font           *font
	size, rise     float64
	letters, words float64 // more space after each letter, and after a space
	stretch, line  float64
}

// writer goes through the content of a page and collects its letters.
type writer struct {
	f       *File
	page    box
	out     []glyph
	fresh   bool
	broken  bool // a part cannot be read
	beyond  int  // letters outside of the page
	hidden  int  // letters in layers that are off
	seen    int  // letters that are not spaces, also those that are left out
	spots   map[spot][]int
	marks   []mark
	deeper  int // marks in them that are not kept
	dark    int // the first of those that is in a layer that is off, or 0
	units   int // bytes of text so far
	ops     int // operators that show text
	picture picture
	notes   int // comments that a viewer shows on demand
}

// picture is the area of what is drawn in a mark that has a text for it.
type picture struct {
	box       box
	any, dark bool // there is one; one is in a layer that is off
}

// mark is a marked part of the content. replaced says that the file has another
// text for it, which counts instead of the letters.
type mark struct {
	replaced bool
	text     text // as it is in the file
	shown    bool // its text is out
	at       int  // as this letter, counted from 1; 0: it is left out
	off      bool // in a layer that is switched off
	by       int  // the outermost mark around it, or itself, that has a text; or -1
}

// enter begins a marked part.
func (w *writer) enter(m mark) {
	n := len(w.marks)
	if n >= maxSaved {
		w.deeper++
		if m.off && w.dark == 0 {
			w.dark = w.deeper
		}
		w.broken = true
		return
	}
	m.by = -1
	if n > 0 {
		m.off, m.by = m.off || w.marks[n-1].off, w.marks[n-1].by
	}
	if m.replaced && m.by < 0 {
		m.by, w.picture = n, picture{}
	}
	w.marks = append(w.marks, m)
}

// nesting is how many marks there are around something.
type nesting struct{ marks, deeper int }

func (w *writer) inside() nesting { return nesting{len(w.marks), w.deeper} }

// back leaves the marks that were entered since then.
func (w *writer) back(to nesting) {
	w.marks, w.deeper = w.marks[:min(len(w.marks), to.marks)], min(w.deeper, to.deeper)
	if w.deeper < w.dark {
		w.dark = 0
	}
}

// leave ends a marked part, if it began since then.
func (w *writer) leave(ctx context.Context, from nesting) {
	n := len(w.marks)
	switch {
	case w.deeper > from.deeper:
		w.back(nesting{n, w.deeper - 1})
		return
	case n <= from.marks:
		return
	}
	// The text of a picture, which has no letters.
	if m := &w.marks[n-1]; m.by == n-1 && !m.shown && len(m.text) > 0 {
		b, _ := w.picture.box.on(w.page)
		switch {
		case w.picture.any:
			w.put(ctx, glyph{text: w.f.string(ctx, m.text), known: true, x: b.x0, y: b.y0, ex: b.x0, ey: b.y0, dx: 1, size: 10})
		case w.picture.dark:
			w.hidden += utf8.RuneCountInString(w.f.string(ctx, m.text))
		}
	}
	w.marks = w.marks[:n-1]
}

const (
	maxSaved    = 1000
	maxOperands = 1000
	maxWork     = 500_000_000 // steps for all pages of a file
	maxLetters  = 2_000_000   // on one page
	maxPageText = 16 << 20    // bytes on one page
)

// work counts steps. It is false when there were too many of them.
func (f *File) work(ctx context.Context, n int) bool {
	if f.steps += n; f.steps > maxWork {
		f.halt(fmt.Errorf("%w: over %d million steps to draw the pages", ErrLimit, maxWork/1_000_000))
	}
	if f.steps&0xfff < n { // now and then
		f.halt(ctx.Err())
	}
	return f.stop == nil
}

func (w *writer) run(ctx context.Context, data []byte, res resources, s state, depth int) {
	var saved []state
	unsaved := 0
	tm, line := unchanged, unchanged
	before := w.inside()
	defer func() {
		for len(w.marks) > before.marks || w.deeper > before.deeper { // without an end
			w.leave(ctx, before)
		}
	}()
	l := &lexer{ctx: ctx, b: data}
	var args []object
	num := func(i int) float64 { // counted from the last one
		if i >= len(args) {
			return 0
		}
		return toFloat(args[len(args)-1-i])
	}
	str := func() text {
		if len(args) == 0 {
			return nil
		}
		t, _ := args[len(args)-1].(text)
		return t
	}
	nextLine := func(x, y float64) {
		line = move(x, y).then(line)
		tm = line
	}
	for w.f.stop == nil {
		o, err := l.next()
		if errors.Is(err, io.EOF) {
			return
		}
		if err != nil {
			w.broken = true
			if errors.Is(err, ErrLimit) || w.f.halt(err) {
				return
			}
			args = args[:0]
			continue
		}
		op, isWord := o.(word)
		if !isWord {
			if len(args) == maxOperands {
				args = args[1:]
			}
			args = append(args, o)
			continue
		}
		if !w.f.work(ctx, 1) {
			return
		}
		w.ops++
		switch op {
		case "q":
			if len(saved) < maxSaved {
				saved = append(saved, s)
			} else {
				unsaved++
				w.broken = true
			}
		case "Q":
			if unsaved > 0 {
				unsaved--
			} else if n := len(saved); n > 0 {
				s, saved = saved[n-1], saved[:n-1]
			}
		case "cm":
			s.m = matrix{num(5), num(4), num(3), num(2), num(1), num(0)}.then(s.m)
		case "BT":
			tm, line = unchanged, unchanged
		case "Tf":
			if len(args) >= 2 {
				n, _ := args[len(args)-2].(name)
				s.size = num(0)
				s.font = nil
				if o := w.f.dict(ctx, w.f.dict(ctx, res.object)["Font"])[n]; o != nil {
					s.font = w.f.font(ctx, o)
				}
			}
		case "gs":
			if n, ok := last(args).(name); ok {
				look := w.f.dict(ctx, w.f.dict(ctx, w.f.dict(ctx, res.object)["ExtGState"])[n])
				if a := w.f.array(ctx, look["Font"]); len(a) == 2 {
					s.font, s.size = w.f.font(ctx, a[0]), w.f.number(ctx, a[1])
				}
			}
		case "Tc":
			s.letters = num(0)
		case "Tw":
			s.words = num(0)
		case "Tz":
			s.stretch = num(0) / 100
		case "TL":
			s.line = num(0)
		case "Ts":
			s.rise = num(0)
		case "Td":
			nextLine(num(1), num(0))
		case "TD":
			s.line = -num(0)
			nextLine(num(1), num(0))
		case "Tm":
			line = matrix{num(5), num(4), num(3), num(2), num(1), num(0)}
			tm = line
		case "T*":
			nextLine(0, -s.line)
		case "Tj":
			w.show(ctx, &s, &tm, str())
		case "'":
			nextLine(0, -s.line)
			w.show(ctx, &s, &tm, str())
		case "\"":
			s.words, s.letters = num(2), num(1)
			nextLine(0, -s.line)
			w.show(ctx, &s, &tm, str())
		case "TJ":
			a, _ := last(args).(array)
			for _, o := range a {
				if t, ok := o.(text); ok {
					w.show(ctx, &s, &tm, t)
					continue
				}
				by := -toFloat(o) / 1000 * s.size
				if s.font != nil && s.font.vertical {
					tm = move(0, by).then(tm)
				} else {
					tm = move(by*s.stretch, 0).then(tm)
				}
			}
		case "Do":
			if n, ok := last(args).(name); ok {
				o := w.f.dict(ctx, w.f.dict(ctx, res.object)["XObject"])[n]
				w.form(ctx, o, res, s, depth)
			}
		case "BMC":
			w.enter(mark{})
		case "BDC":
			m := w.marked(ctx, last(args), res)
			if len(args) >= 2 && args[len(args)-2] == object(name("OC")) {
				if n, ok := last(args).(name); ok {
					m.off = w.f.layerOff(ctx, w.f.dict(ctx, w.f.dict(ctx, res.object)["Properties"])[n])
				}
			}
			w.enter(m)
		case "EMC":
			w.leave(ctx, before)
		case "re":
			w.pictureIn(box{num(3), num(2), num(3) + num(1), num(2) + num(0)}, s.m)
		case "m", "l", "c", "v", "y":
			w.pictureIn(box{num(1), num(0), num(1), num(0)}, s.m)
		case "sh": // all of the page, as far as is known here
			w.pictureIn(w.page, unchanged)
		case "scn", "SCN":
			if n, ok := last(args).(name); ok {
				o := w.f.dict(ctx, w.f.dict(ctx, res.object)["Pattern"])[n]
				p, isStream := w.f.resolve(ctx, o).(*stream)
				if isStream {
					fill := w.f.within(ctx, o, p, res, 0)
					w.broken = w.broken || fill.text || fill.unknown // areas are filled with text
				}
			}
		case "ID":
			w.pictureIn(unit, s.m)
			found, sure := l.skipImage()
			w.broken = w.broken || !sure
			if !found {
				return
			}
		}
		args = args[:0]
	}
}

func last(args []object) object {
	if len(args) == 0 {
		return nil
	}
	return args[len(args)-1]
}

// marked reads what is said about a marked part.
func (w *writer) marked(ctx context.Context, about object, res resources) mark {
	if n, ok := about.(name); ok {
		about = w.f.dict(ctx, w.f.dict(ctx, res.object)["Properties"])[n]
	}
	t, ok := w.f.resolve(ctx, w.f.dict(ctx, about)["ActualText"]).(text)
	if !ok {
		return mark{}
	}
	return mark{replaced: true, text: t}
}

var unit = box{0, 0, 1, 1} // where a picture is drawn

// pictureIn remembers where a picture is, in case a mark has a text for it.
func (w *writer) pictureIn(b box, m matrix) {
	n := len(w.marks)
	switch {
	case n == 0 || w.marks[n-1].by < 0:
		return
	case w.dark > 0 || w.marks[n-1].off:
		w.picture.dark = true
		return
	}
	b = m.around(b)
	if old := w.picture.box; w.picture.any {
		b = box{min(b.x0, old.x0), min(b.y0, old.y0), max(b.x1, old.x1), max(b.y1, old.y1)}
	}
	w.picture.box, w.picture.any = b, true
}

// on is the part of a box that is on the page, or the box if all of it is
// outside. A page without a size has everything on it.
func (b box) on(page box) (part box, outside bool) {
	part = b.meet(page)
	switch {
	case page.x1 <= page.x0:
		return b, false
	case part.x1 < part.x0 || part.y1 < part.y0:
		return b, true
	}
	return part, false
}

// around is the smallest box around another one that is moved.
func (m matrix) around(b box) box {
	out := box{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
	for _, c := range [][2]float64{{b.x0, b.y0}, {b.x1, b.y0}, {b.x0, b.y1}, {b.x1, b.y1}} {
		x, y := m.at(c[0], c[1])
		out = box{min(out.x0, x), min(out.y0, y), max(out.x1, x), max(out.y1, y)}
	}
	return out
}

// form draws a drawing.
func (w *writer) form(ctx context.Context, o object, res resources, by state, depth int) {
	s, ok := w.f.resolve(ctx, o).(*stream)
	if !ok {
		w.broken = true
		return
	}
	if w.f.resolve(ctx, s.dict["Subtype"]) != name("Form") {
		w.pictureIn(unit, by.m)
		return
	}
	if depth >= maxForms {
		w.broken = true
		return
	}
	r, isRef := o.(ref)
	if !isRef {
		r.num = -1
	}
	if own := s.dict["Resources"]; own != nil {
		res = resources{own, r.num}
	}
	data := w.f.formData(ctx, r.num, s, &w.broken)
	by.m = w.f.matrix(ctx, s.dict["Matrix"]).then(by.m)
	if w.f.work(ctx, 100) {
		before := w.inside()
		w.enter(mark{off: w.f.layerOff(ctx, s.dict["OC"])})
		w.run(ctx, data, res, by, depth+1)
		w.back(before)
	}
}

// layerOff is true for something in a layer that is not shown when the file is
// opened.
func (f *File) layerOff(ctx context.Context, o object) bool {
	if o == nil {
		return false
	}
	if f.layers == nil {
		f.layers = map[int]bool{}
		set := f.dict(ctx, f.dict(ctx, f.catalog(ctx)["OCProperties"])["D"])
		list := func(key name, off bool) {
			for _, o := range f.array(ctx, set[key]) {
				if r, ok := o.(ref); ok {
					f.layers[r.num] = off
				}
			}
		}
		if f.resolve(ctx, set["BaseState"]) == object(name("OFF")) {
			for _, o := range f.array(ctx, f.dict(ctx, f.catalog(ctx)["OCProperties"])["OCGs"]) {
				if r, ok := o.(ref); ok {
					f.layers[r.num] = true
				}
			}
			list("ON", false)
		}
		list("OFF", true)
	}
	if r, ok := o.(ref); ok && f.layers[r.num] {
		return true
	}
	// A set of layers: shown if one of them is, or as P says.
	d := f.dict(ctx, o)
	if d["OCGs"] == nil {
		return false
	}
	of, ok := f.resolve(ctx, d["OCGs"]).(array)
	if !ok {
		of = array{d["OCGs"]}
	}
	f.work(ctx, len(of))
	on, off := 0, 0
	for _, o := range of {
		if r, ok := o.(ref); !ok {
			continue
		} else if f.layers[r.num] {
			off++
		} else {
			on++
		}
	}
	if on+off == 0 {
		return false
	}
	switch policy, _ := f.resolve(ctx, d["P"]).(name); policy {
	case "AllOn":
		return off > 0
	case "AnyOff":
		return off == 0
	case "AllOff":
		return on > 0
	default:
		return on == 0
	}
}

// matrix reads a matrix, or gives the one that changes nothing.
func (f *File) matrix(ctx context.Context, o object) matrix {
	a := f.array(ctx, o)
	if len(a) != 6 {
		return unchanged
	}
	var v [6]float64
	for i := range v {
		v[i] = f.number(ctx, a[i])
	}
	return matrix{v[0], v[1], v[2], v[3], v[4], v[5]}
}

// formData decodes a drawing. It keeps what is small, as a drawing may be used
// on every page.
func (f *File) formData(ctx context.Context, num int, s *stream, broken *bool) []byte {
	if data, ok := f.formDatas[num]; ok {
		return data
	}
	data, whole, err := f.decode(ctx, s)
	if stopped(err) {
		f.halt(err)
	}
	if !whole {
		*broken = true
	} else if num >= 0 && f.held+len(data) <= maxHeld/2 {
		f.held += len(data)
		f.formDatas[num] = data
	}
	f.work(ctx, len(data)/64)
	return data
}

// show puts the letters of a string in their places.
func (w *writer) show(ctx context.Context, s *state, tm *matrix, t text) {
	f := s.font
	if f == nil {
		if len(t) > 0 {
			w.broken = true
		}
		return
	}
	height := 1.0
	if f.height > 0 {
		height = f.height
	}
	for len(t) > 0 {
		l, n := f.next(t)
		t = t[n:]
		if !w.f.work(ctx, 1+len(l.text)/16) {
			return
		}
		all := tm.then(s.m)
		var g glyph
		g.x, g.y = all.at(0, s.rise)
		by := s.letters
		if l.space {
			by += s.words
		}
		var x, y float64 // to the next letter
		if f.vertical {
			g.dx, g.dy = -all.c, -all.d
			g.ex, g.ey = all.at(0, s.rise-s.size)
			y = by - s.size
		} else {
			g.dx, g.dy = all.a, all.b
			g.ex, g.ey = all.at(l.width*s.size*s.stretch, s.rise)
			x = (l.width*s.size + by) * s.stretch
		}
		if s.size < 0 {
			g.dx, g.dy = -g.dx, -g.dy
		}
		if length := math.Hypot(g.dx, g.dy); length > 0 {
			g.dx, g.dy = g.dx/length, g.dy/length
		}
		g.size = math.Abs(s.size) * height * math.Hypot(all.c, all.d)
		g.text, g.known, g.guess, g.font, g.op = l.text, l.known, l.guess, f, w.ops
		*tm = move(x, y).then(*tm)
		w.put(ctx, g)
	}
}

// put adds a letter to the page, if it is on it.
func (w *writer) put(ctx context.Context, g glyph) {
	var by *mark
	if n := len(w.marks); n > 0 && w.marks[n-1].by >= 0 {
		by = &w.marks[w.marks[n-1].by]
		if by.shown { // the one text goes as far as the letters that it stands for
			if by.at > 0 {
				w.out[by.at-1].ex, w.out[by.at-1].ey = g.ex, g.ey
			}
			return
		}
	} else {
		g.text, g.known = letterText(g.text, g.known)
	}
	if by != nil || !g.blank() {
		w.seen++
	}
	if n := len(w.marks); w.dark > 0 || n > 0 && w.marks[n-1].off {
		if !g.blank() {
			w.hidden += max(1, utf8.RuneCountInString(g.text))
		}
		return
	}
	const far = 1e9 // beyond any page
	edge := g.size
	p := w.page
	if !(math.Abs(g.x) < far && math.Abs(g.y) < far && math.Abs(g.ex) < far && math.Abs(g.ey) < far) ||
		!g.here && p.x1 > p.x0 && (g.x < p.x0-edge || g.x > p.x1+edge || g.y < p.y0-edge || g.y > p.y1+edge) {
		if !g.blank() {
			w.beyond += max(1, utf8.RuneCountInString(g.text))
		}
		return
	}
	if by != nil {
		by.shown = true
		if len(by.text) > maxPageText-w.units {
			w.f.halt(errTooMuch)
			return
		}
		g.text, g.known = letterText(w.f.string(ctx, by.text), true)
		g.guess = false
	}
	if w.again(&g) {
		return
	}
	if w.units += len(g.text) + 1; w.units > maxPageText || len(w.out) >= maxLetters {
		w.f.halt(errTooMuch)
		return
	}
	g.fresh, w.fresh = w.fresh, false
	w.out = append(w.out, g)
	if by != nil {
		by.at = len(w.out)
	}
}

var errTooMuch = fmt.Errorf("%w: over %d letters or %d MB of text", ErrLimit, maxLetters, maxPageText>>20)

// letterText is readableText for a letter. A letter that stands for control
// characters alone, or for U+FFFD, is not known.
func letterText(s string, known bool) (string, bool) {
	out := readableText(s)
	switch {
	case out == "\ufffd":
		return "", false
	case out == "" && s != "" && s != silent && !strings.ContainsAny(s, "\u200b\ufeff\u200c\u200d"):
		return "", false
	}
	return out, known
}

// readableText is a text as a keyboard has it: ligatures in letters, and no
// control characters.
func readableText(s string) string {
	if len(s) == 1 && s[0] >= ' ' && s[0] < 127 {
		return s
	}
	plain := true
	for _, c := range s {
		if c < ' ' || c >= 127 {
			plain = false
		}
	}
	if plain {
		return s
	}
	var b strings.Builder
	for _, c := range s {
		switch {
		case c == '\t' || c == '\n' || c == '\r' || c == '\u00a0' || c >= '\u2000' && c <= '\u200a' || c == '\u202f' || c == '\u3000':
			b.WriteByte(' ')
		case c < ' ' || c >= 127 && c < 0xa0 || c == '\u200b' || c == '\ufeff' || c == '\u200c' || c == '\u200d':
		case c == '\u00ad':
			b.WriteByte('-')
		case c >= '\ufb00' && c <= '\ufb06':
			b.WriteString([]string{"ff", "fi", "fl", "ffi", "ffl", "st", "st"}[c-'\ufb00'])
		case c == '\uf0b7' || c == '\uf0a7':
			b.WriteRune('•')
		case c >= '\ue000' && c <= '\uf8ff' || c >= 0xf0000: // for private use: nobody knows
			b.WriteRune('\ufffd')
		default:
			b.WriteRune(c)
		}
	}
	return b.String()
}
