// SPDX-License-Identifier: Apache-2.0

package pdffile

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf16"
)

// Page is a page of a file.
type Page struct {
	// Width and Height are those of the page as it is shown, in points of 1/72
	// inch.
	Width, Height float64

	dict      dict
	resources resources
	shown     box
}

// resources are the drawings and fonts that a content may use. id tells them
// from others: the number of their object, or of the page if it is below 0.
type resources struct {
	object
	id int
}

// drawing is a drawing with the resources that it uses.
type drawing struct{ num, resources int }

const (
	maxPages = 1_000_000
	maxTree  = 1000 // levels of the page tree
	maxForms = 30   // drawings in one another
	maxNodes = 4_000_000
)

// inherited is what a page has from the nodes above it.
type inherited struct {
	resources, box, crop, rotate object
}

// readPages goes through the page tree. It is false if there is no page.
func (f *File) readPages(ctx context.Context) bool {
	f.Pages = nil
	n, _ := f.resolve(ctx, f.dict(ctx, f.catalog(ctx)["Pages"])["Count"]).(int64)
	f.Declared = int(min(max(n, 0), maxNumber))
	// A changed file may say a later version than its header does.
	if v, ok := f.resolve(ctx, f.catalog(ctx)["Version"]).(name); ok && len(v) == 3 && string(v) > f.Version {
		f.Version = strings.ToValidUTF8(string(v), "?")
	}
	f.walk(ctx, f.catalog(ctx)["Pages"], inherited{}, map[int]bool{}, 0)
	return len(f.Pages) > 0
}

func (f *File) walk(ctx context.Context, o object, in inherited, seen map[int]bool, depth int) {
	if f.nodes++; f.nodes > maxNodes { // a small file can have a tree without end
		f.halt(fmt.Errorf("%w: a page tree of over %d million nodes", ErrLimit, maxNodes/1_000_000))
	}
	if f.stop != nil || f.halt(ctx.Err()) {
		return
	}
	if r, ok := o.(ref); ok {
		if seen[r.num] {
			return
		}
		seen[r.num] = true
	}
	d := f.dict(ctx, o)
	if d == nil || f.stop != nil {
		return
	}
	if depth > maxTree {
		f.halt(fmt.Errorf("%w: a page tree of over %d levels", ErrLimit, maxTree))
		return
	}
	for _, v := range []struct {
		to  *object
		key name
	}{{&in.resources, "Resources"}, {&in.box, "MediaBox"}, {&in.crop, "CropBox"}, {&in.rotate, "Rotate"}} {
		if d[v.key] != nil {
			*v.to = d[v.key]
		}
	}
	if kids := f.array(ctx, d["Kids"]); kids != nil && d["Type"] != name("Page") {
		for _, k := range kids {
			f.walk(ctx, k, in, seen, depth+1)
		}
		return
	}
	if d["Type"] == name("Pages") { // an empty branch
		return
	}
	if len(f.Pages) == maxPages {
		f.halt(fmt.Errorf("%w: over %d pages", ErrLimit, maxPages))
		return
	}
	if r, ok := o.(ref); ok {
		delete(seen, r.num) // a page may be there twice
	}
	p := &Page{dict: d, resources: resources{in.resources, -1 - len(f.Pages)}}
	if r, ok := in.resources.(ref); ok {
		p.resources.id = r.num
	}
	box, ok := f.box(ctx, in.box)
	if crop, cropped := f.box(ctx, in.crop); cropped { // what is shown of the page
		if ok {
			crop = box.meet(crop)
		}
		if crop.x1 > crop.x0 && crop.y1 > crop.y0 {
			box = crop
		}
	}
	unit := toFloat(f.resolve(ctx, d["UserUnit"]))
	if unit <= 0 {
		unit = 1
	}
	p.Width, p.Height, p.shown = unit*(box.x1-box.x0), unit*(box.y1-box.y0), box
	if turn, _ := f.resolve(ctx, in.rotate).(int64); turn%180 != 0 {
		p.Width, p.Height = p.Height, p.Width
	}
	f.Pages = append(f.Pages, p)
}

// box is a rectangle, with x0 <= x1 and y0 <= y1.
type box struct{ x0, y0, x1, y1 float64 }

func (f *File) box(ctx context.Context, o object) (box, bool) {
	a := f.array(ctx, o)
	if len(a) != 4 {
		return box{}, false
	}
	var v [4]float64
	for i := range v {
		v[i] = toFloat(f.resolve(ctx, a[i]))
	}
	return box{min(v[0], v[2]), min(v[1], v[3]), max(v[0], v[2]), max(v[1], v[3])}, true
}

// meet is the part that two rectangles have in common.
func (b box) meet(c box) box {
	return box{max(b.x0, c.x0), max(b.y0, c.y0), min(b.x1, c.x1), min(b.y1, c.y1)}
}

func toFloat(o object) float64 {
	switch v := o.(type) {
	case int64:
		return float64(v)
	case float64:
		return v
	}
	return 0
}

// Text says whether there is text on a page.
type Text int

// What is known about the text of a page.
const (
	NoText Text = iota
	HasText
	UnknownText // the page cannot be read
)

// Text looks for text on a page. Letters that are only drawn, as in a scan, are
// none.
func (f *File) Text(ctx context.Context, p *Page) (Text, error) {
	f.halt(ctx.Err())
	if f.Encrypted || f.stop != nil {
		return UnknownText, f.stop
	}
	data, whole := f.content(ctx, p)
	if f.stop != nil {
		return UnknownText, f.stop
	}
	all := shown{unknown: !whole}
	all.add(f.drawn(ctx, data, p.resources, 0))
	f.notes(ctx, p, &all)
	switch {
	case all.text:
		return HasText, f.stop
	case all.unknown:
		return UnknownText, f.stop
	}
	return NoText, f.stop
}

// content is what draws a page. whole is false if a part cannot be read.
func (f *File) content(ctx context.Context, p *Page) (data []byte, whole bool) {
	whole = true
	var parts []*stream
	switch c := f.resolve(ctx, p.dict["Contents"]).(type) {
	case *stream:
		parts = []*stream{c}
	case array:
		for _, o := range c {
			if s, ok := f.resolve(ctx, o).(*stream); ok {
				parts = append(parts, s)
			} else {
				whole = false
			}
		}
	default:
		whole = p.dict["Contents"] == nil // else it is not there
	}
	// The parts are one content: what an operator shows may be in the part
	// before it.
	for _, s := range parts {
		part, ok, err := f.decode(ctx, s)
		if left := maxDecoded - len(data); len(part) > left {
			part, ok = part[:max(left, 0)], false
		}
		data = append(append(data, part...), '\n')
		whole = whole && ok
		if stopped(err) {
			f.halt(err)
			return nil, false
		}
	}
	return data, whole
}

// shown is what a content shows, as far as one can tell without its fonts.
type shown struct {
	text    bool
	unknown bool // a part cannot be read
	// code is the only control code used. In many files a space is one, such as
	// 3, and a scanned page often has a lone space.
	code byte
}

func (s *shown) add(t shown) {
	s.text = s.text || t.text || s.code != 0 && t.code != 0 && s.code != t.code
	s.unknown = s.unknown || t.unknown
	s.code = max(s.code, t.code)
}

func (s *shown) string(t text) {
	for _, c := range t {
		if s.text {
			return
		}
		switch {
		case c > ' ':
			s.text = true
		case c != 0 && c != ' ':
			s.add(shown{code: c})
		}
	}
}

// notes looks at what lies on a page: the fields of a form, comments and the
// like.
func (f *File) notes(ctx context.Context, p *Page, all *shown) {
	for _, o := range f.array(ctx, p.dict["Annots"]) {
		if all.text || f.halt(ctx.Err()) {
			return
		}
		d := f.dict(ctx, o)
		if look := f.look(ctx, d); look != nil {
			all.add(f.form(ctx, look, p.resources, 0))
		}
		if !all.text {
			s, whole := f.value(ctx, d)
			all.text, all.unknown = s != "", all.unknown || !whole
		}
	}
}

// string decodes a text. It counts the work first, as a file may have one long
// text in many places.
func (f *File) string(ctx context.Context, t text) string {
	if !f.work(ctx, 1+len(t)) {
		return ""
	}
	return textString(t)
}

// inherited looks for a key in a field of a form and in the fields that it is a
// part of.
func (f *File) inherited(ctx context.Context, field dict, key name) object {
	for range 20 {
		if v := f.resolve(ctx, field[key]); v != nil {
			return v
		}
		if field = f.dict(ctx, field["Parent"]); field == nil {
			break
		}
	}
	return nil
}

// value is the text of a note that a viewer has to draw itself, as the file has
// no drawing of it: what is filled in, or a comment that is written on the page.
// whole is false if a part of it cannot be read.
func (f *File) value(ctx context.Context, note dict) (s string, whole bool) {
	const password = 1 << 13
	var v object
	var shown map[string]text // of a choice: the text for what is stored
	switch f.resolve(ctx, note["Subtype"]) {
	case name("FreeText"):
		v = f.resolve(ctx, note["Contents"])
	case name("Widget"):
		kind := f.inherited(ctx, note, "FT")
		if kind == name("Tx") || kind == name("Ch") {
			v = f.inherited(ctx, note, "V")
		}
		if flags, _ := f.inherited(ctx, note, "Ff").(int64); kind == name("Tx") && v != nil && flags&password != 0 {
			return "********", true // as a viewer shows it
		}
		if kind == name("Ch") && v != nil {
			shown = f.choices(ctx, note)
		}
	}
	switch v := v.(type) {
	case text:
		if t, ok := shown[string(v)]; ok {
			v = t
		}
		return strings.TrimSpace(f.string(ctx, v)), true
	case *stream: // a long one
		data, whole, err := f.decode(ctx, v)
		if stopped(err) {
			f.halt(err)
		}
		if len(data) > maxPageText {
			f.halt(errTooMuch)
			return "", false
		}
		return strings.TrimSpace(f.string(ctx, text(data))), whole && err == nil
	case array: // several choices
		var all strings.Builder
		for _, o := range v {
			if t, ok := f.resolve(ctx, o).(text); ok {
				if s, ok := shown[string(t)]; ok {
					t = s
				}
				if all.Len()+len(t) > maxPageText {
					f.halt(errTooMuch)
				}
				all.WriteString(f.string(ctx, t) + "\n")
			}
			if !f.work(ctx, 1) {
				return "", false
			}
		}
		return strings.TrimSpace(all.String()), true
	}
	return "", true
}

// choices gives the texts that a field shows for what it stores, where the two
// are not the same.
func (f *File) choices(ctx context.Context, field dict) map[string]text {
	options, _ := f.inherited(ctx, field, "Opt").(array)
	out := map[string]text{}
	for _, o := range options {
		if pair := f.array(ctx, o); len(pair) == 2 {
			stored, ok1 := f.resolve(ctx, pair[0]).(text)
			shown, ok2 := f.resolve(ctx, pair[1]).(text)
			if ok1 && ok2 && f.work(ctx, len(stored)) {
				out[string(stored)] = shown
			}
		}
		if !f.work(ctx, 10) {
			break
		}
	}
	return out
}

// look is the drawing of a note as it is now, or nil.
func (f *File) look(ctx context.Context, note dict) object {
	look := f.dict(ctx, note["AP"])["N"]
	if states, ok := f.resolve(ctx, look).(dict); ok { // such as on and off
		state, ok := f.resolve(ctx, note["AS"]).(name)
		if !ok {
			state, _ = f.inherited(ctx, note, "V").(name)
		}
		return states[state]
	}
	return look
}

// drawn goes through content up to the first text. res has the drawings that it
// uses.
func (f *File) drawn(ctx context.Context, data []byte, res resources, depth int) shown {
	l := &lexer{ctx: ctx, b: data}
	var all shown
	var last object // the operand before an operator
	for {
		o, err := l.next()
		if errors.Is(err, io.EOF) || all.text {
			return all
		}
		if err != nil {
			all.unknown = true
			if errors.Is(err, ErrLimit) || f.halt(err) {
				return all
			}
			last = nil // what makes no sense is passed over
			continue
		}
		op, isWord := o.(word)
		if !isWord {
			last = o
			continue
		}
		switch op {
		case "Tj", "'", "\"":
			if v, ok := last.(text); ok {
				all.string(v)
			}
		case "TJ":
			a, _ := last.(array)
			for _, v := range a {
				if v, ok := v.(text); ok {
					all.string(v)
				}
			}
		case "Do":
			if n, ok := last.(name); ok {
				all.add(f.form(ctx, f.dict(ctx, f.dict(ctx, res.object)["XObject"])[n], res, depth))
			}
		case "ID":
			found, sure := l.skipImage()
			all.unknown = all.unknown || !sure
			if !found {
				return all
			}
		}
		last = nil
	}
}

// form looks into a drawing that a content uses. One that is not there may have
// had text.
func (f *File) form(ctx context.Context, o object, res resources, depth int) shown {
	s, ok := f.resolve(ctx, o).(*stream)
	if !ok {
		return shown{unknown: true}
	}
	if f.resolve(ctx, s.dict["Subtype"]) != name("Form") {
		return shown{}
	}
	return f.within(ctx, o, s, res, depth)
}

// within looks for text in a stream with content: a drawing, or a pattern to
// fill areas with.
func (f *File) within(ctx context.Context, o object, s *stream, res resources, depth int) shown {
	r, _ := o.(ref) // as streams are never within other objects
	if own := s.dict["Resources"]; own != nil {
		res = resources{own, r.num}
	}
	key := drawing{r.num, res.id}
	if t, ok := f.forms[key]; ok {
		return t
	}
	if depth == maxForms {
		return shown{unknown: true}
	}
	f.forms[key] = shown{unknown: true} // while it is read: it may draw itself
	data, whole, err := f.decode(ctx, s)
	if stopped(err) {
		f.halt(err)
	}
	t := f.drawn(ctx, data, res, depth+1)
	t.unknown = t.unknown || !whole
	f.forms[key] = t
	return t
}

// stopped is true for an error of the context, not of the file.
func stopped(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

// skipImage goes to the end of the data of an image within content: to an EI
// with something like content after it. It is not sure if it passed an EI that
// may have been the end: what comes after that is then not looked at.
func (l *lexer) skipImage() (found, sure bool) {
	binary := false // the data are bytes of any value, not letters and digits
	sure = true
	for i := l.pos; i+1 < len(l.b); i++ {
		c := l.b[i]
		if c != 'E' || l.b[i+1] != 'I' {
			binary = binary || !readable(c)
			continue
		}
		after := l.b[i+2 : min(len(l.b), i+14)]
		if len(after) > 0 && !isSpace(after[0]) {
			continue
		}
		alone := isSpace(l.b[i-1]) || l.b[i-1] == '>'
		switch {
		case !readable(after...): // a string with other letters, or image data
			sure = sure && !alone
		case binary || alone: // in data of letters, a line may end with EI
			l.pos = i + 2
			return true, sure
		}
	}
	return false, false
}

// readable is true for bytes that a content has outside of its strings.
func readable(b ...byte) bool {
	for _, c := range b {
		if c > '~' || c < ' ' && (c == 0 || !isSpace(c)) {
			return false
		}
	}
	return true
}

// About is what a file says about itself. Any of it may be missing, or wrong.
type About struct{ Title, Author, Subject, Creator, Producer string }

// About reads what the file says about itself. In an encrypted file, it cannot
// be read.
func (f *File) About(ctx context.Context) (About, error) {
	var a About
	if f.Encrypted {
		return a, f.stop
	}
	d := f.dict(ctx, f.trailer["Info"])
	for _, v := range []struct {
		to  *string
		key name
	}{{&a.Title, "Title"}, {&a.Author, "Author"}, {&a.Subject, "Subject"}, {&a.Creator, "Creator"}, {&a.Producer, "Producer"}} {
		if s, ok := f.resolve(ctx, d[v.key]).(text); ok {
			*v.to = strings.TrimSpace(textString(s))
		}
	}
	return a, f.stop
}

// textString decodes a text for people: in UTF-16 or UTF-8 if it says so, else
// in the encoding that PDF has for it.
func textString(s text) string {
	utf16Of := func(b []byte, first, second int) string {
		units := make([]uint16, len(b)/2)
		for i := range units {
			units[i] = uint16(b[2*i+first])<<8 | uint16(b[2*i+second])
		}
		return string(utf16.Decode(units))
	}
	switch {
	case bytes.HasPrefix(s, []byte("\xfe\xff")):
		return strings.TrimRight(utf16Of(s[2:], 0, 1), "\x00")
	case bytes.HasPrefix(s, []byte("\xff\xfe")): // not in the specification, but in files
		return strings.TrimRight(utf16Of(s[2:], 1, 0), "\x00")
	case bytes.HasPrefix(s, []byte("\xef\xbb\xbf")):
		return strings.ToValidUTF8(string(s[3:]), "�")
	}
	var b strings.Builder
	for _, c := range bytes.TrimRight(s, "\x00") {
		if r, ok := docEncoding[c]; ok {
			b.WriteRune(r)
		} else {
			b.WriteRune(rune(c))
		}
	}
	return b.String()
}

// docEncoding is PDFDocEncoding where it differs from Latin-1.
var docEncoding = map[byte]rune{
	0x18: '˘', 0x19: 'ˇ', 0x1a: 'ˆ', 0x1b: '˙', 0x1c: '˝', 0x1d: '˛', 0x1e: '˚', 0x1f: '˜',
	0x80: '•', 0x81: '†', 0x82: '‡', 0x83: '…', 0x84: '—', 0x85: '–', 0x86: 'ƒ', 0x87: '⁄',
	0x88: '‹', 0x89: '›', 0x8a: '−', 0x8b: '‰', 0x8c: '„', 0x8d: '“', 0x8e: '”', 0x8f: '‘',
	0x90: '’', 0x91: '‚', 0x92: '™', 0x93: 'ﬁ', 0x94: 'ﬂ', 0x95: 'Ł', 0x96: 'Œ', 0x97: 'Š',
	0x98: 'Ÿ', 0x99: 'Ž', 0x9a: 'ı', 0x9b: 'ł', 0x9c: 'œ', 0x9d: 'š', 0x9e: 'ž', 0xa0: '€',
}
