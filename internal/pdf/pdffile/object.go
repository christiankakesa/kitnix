// SPDX-License-Identifier: Apache-2.0

package pdffile

import (
	"bytes"
	"context"
	"fmt"
	"slices"
)

// place is where an object is: at an offset, or in an object stream.
type place struct {
	kind  placeKind
	at    int // the offset, or the number of the stream
	index int // in the stream
}

type placeKind uint8

const (
	free placeKind = iota
	direct
	packed
)

// pack is an object stream, decoded.
type pack struct {
	data []byte
	nums []int
	ats  []int
}

// resolve follows a reference to its object. What is missing is nil, as the
// specification has it.
func (f *File) resolve(ctx context.Context, o object) object {
	for range 32 {
		r, ok := o.(ref)
		if !ok {
			return o
		}
		o = f.load(ctx, r.num)
	}
	return nil
}

func (f *File) dict(ctx context.Context, o object) dict {
	switch o := f.resolve(ctx, o).(type) {
	case dict:
		return o
	case *stream:
		return o.dict
	}
	return nil
}

func (f *File) array(ctx context.Context, o object) array {
	a, _ := f.resolve(ctx, o).(array)
	return a
}

// load reads an object by its number, once.
func (f *File) load(ctx context.Context, num int) object {
	if o, ok := f.objects[num]; ok || f.stop != nil || f.halt(ctx.Err()) || f.loading[num] {
		return o
	}
	if len(f.loading) == maxDepth { // the length of a stream may be in another stream, and so on
		f.halt(fmt.Errorf("%w: objects that need each other, over %d deep", ErrLimit, maxDepth))
		return nil
	}
	f.loading[num] = true
	defer delete(f.loading, num)
	o, ok := object(nil), true
	switch p := f.places[num]; p.kind {
	case direct:
		o, ok = f.readAt(ctx, num, p.at)
	case packed:
		o, ok = f.unpack(ctx, num, p)
	case free:
	}
	if !ok && f.stop == nil {
		at, there := f.find(ctx)[num]
		if there {
			o, there = f.readAt(ctx, num, at)
			f.Rebuilt = true
		}
		f.Damaged = f.Damaged || !there
	}
	f.objects[num] = o
	return o
}

// find looks through the file for objects, once.
func (f *File) find(ctx context.Context) map[int]int {
	if f.found == nil {
		f.found = map[int]int{}
		for _, o := range f.scan(ctx) {
			f.found[o.num] = o.at
		}
	}
	return f.found
}

func (f *File) lexer(ctx context.Context, b []byte, pos int) *lexer {
	return &lexer{ctx: ctx, b: b, pos: pos, refs: true, left: &f.left}
}

// readAt reads "12 0 obj" and the object after it.
func (f *File) readAt(ctx context.Context, num, at int) (object, bool) {
	if at < 0 || at >= len(f.data) {
		return nil, false
	}
	l := f.lexer(ctx, f.data, at)
	if n, ok := l.plainInt(); !ok || n != num {
		return nil, false
	}
	gen, ok := l.plainInt()
	if !ok {
		return nil, false
	}
	l.space()
	if !bytes.HasPrefix(l.b[l.pos:], []byte("obj")) {
		return nil, false
	}
	l.pos += len("obj")
	o, err := l.next()
	if err != nil {
		f.halt(err)
		return nil, false
	}
	if _, ok := o.(word); ok { // "endobj": nothing in it
		return nil, true
	}
	id := ref{num, gen}
	if f.keys != nil {
		if o = f.decryptTexts(ctx, o, id); f.stop != nil {
			return nil, false
		}
	}
	d, ok := o.(dict)
	if !ok {
		return o, true
	}
	l.space()
	if !bytes.HasPrefix(l.b[l.pos:], []byte("stream")) {
		return d, true
	}
	return &stream{d, f.streamData(ctx, d, l.pos+len("stream")), id, f.keys != nil && d["Type"] != name("XRef")}, true
}

// streamData finds the data of a stream. Its length may be missing or wrong,
// so the end must be where it says.
func (f *File) streamData(ctx context.Context, d dict, at int) []byte {
	rest := f.data[at:]
	switch {
	case bytes.HasPrefix(rest, []byte("\r\n")):
		rest = rest[2:]
	case bytes.HasPrefix(rest, []byte("\n")), bytes.HasPrefix(rest, []byte("\r")):
		rest = rest[1:]
	}
	end := []byte("endstream")
	if n, ok := f.resolve(ctx, d["Length"]).(int64); ok && n >= 0 && n <= int64(len(rest)) {
		after := rest[n:]
		if bytes.HasPrefix(bytes.TrimLeft(after[:min(len(after), 64)], " \r\n\t\x00"), end) {
			return rest[:n:n]
		}
	}
	n := bytes.Index(rest, end)
	if n < 0 {
		return rest
	}
	return bytes.TrimSuffix(bytes.TrimSuffix(rest[:n:n], []byte("\n")), []byte("\r"))
}

// unpack reads an object of an object stream.
func (f *File) unpack(ctx context.Context, num int, p place) (object, bool) {
	if f.locked() {
		f.hidden = true
		return nil, true
	}
	k := f.packs[p.at]
	if k == nil {
		k = f.openPack(ctx, p.at)
		f.packs[p.at] = k
	}
	i := p.index
	if i >= len(k.nums) || k.nums[i] != num {
		if i = slices.Index(k.nums, num); i < 0 {
			return nil, false
		}
	}
	if i >= len(k.nums) || k.ats[i] >= len(k.data) {
		return nil, false
	}
	o, err := f.lexer(ctx, k.data, k.ats[i]).next()
	if _, ok := o.(word); err != nil || ok {
		f.halt(err)
		return nil, false
	}
	return o, true
}

// openPack decodes an object stream. One that cannot be read is empty.
func (f *File) openPack(ctx context.Context, num int) *pack {
	k := &pack{}
	if f.places[num].kind != direct { // it cannot be in another one
		return k
	}
	s, ok := f.load(ctx, num).(*stream)
	if !ok {
		return k
	}
	data, whole, err := f.decode(ctx, s)
	f.Damaged = f.Damaged || !whole
	if err != nil {
		f.halt(err)
		return k
	}
	if f.held += len(data); f.held > maxHeld {
		f.halt(tooLong(maxHeld))
		return k
	}
	first, _ := f.resolve(ctx, s.dict["First"]).(int64)
	if first < 0 || first > int64(len(data)) {
		return k
	}
	k.data = data
	l := f.lexer(ctx, data[:first], 0)
	for {
		n, ok1 := l.plainInt()
		at, ok2 := l.plainInt()
		if !ok1 || !ok2 {
			return k
		}
		if l.n++; l.n%checkAt == 0 && f.halt(ctx.Err()) {
			return k
		}
		k.nums, k.ats = append(k.nums, n), append(k.ats, int(first)+min(at, len(data)))
	}
}
