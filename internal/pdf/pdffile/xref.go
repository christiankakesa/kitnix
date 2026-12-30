// SPDX-License-Identifier: Apache-2.0

package pdffile

import (
	"bytes"
	"context"
	"fmt"
	"slices"
)

// table reads the cross-reference tables, the newest first. It is false if
// they do not lead to a catalog.
func (f *File) table(ctx context.Context) bool {
	i := bytes.LastIndex(f.data, []byte("startxref"))
	if i < 0 {
		return false
	}
	at, ok := (&lexer{ctx: ctx, b: f.data, pos: i + len("startxref")}).plainInt()
	if !ok {
		return false
	}
	take := func(t dict) {
		for k, v := range t {
			if _, ok := f.trailer[k]; !ok {
				f.trailer[k] = v
			}
		}
	}
	for seen := map[int]bool{}; !seen[at]; {
		seen[at] = true
		t := f.section(ctx, at)
		if t == nil {
			return false
		}
		take(t)
		// A file for old and new readers has a second table. The first one
		// calls free what only the second one has.
		if v := t["XRefStm"]; v != nil {
			second := f.section(ctx, offset(v))
			if second == nil {
				return false
			}
			take(second)
		}
		for _, num := range f.freed {
			f.put(num, place{})
		}
		f.freed = f.freed[:0]
		if v := t["Prev"]; v != nil && v != int64(0) { // some writers put 0 for none
			at = offset(v)
		}
	}
	if f.stop != nil {
		return false
	}
	f.unlock(ctx)
	return f.catalog(ctx) != nil
}

// offset is a place in the file, or -1.
func offset(o object) int {
	if v := toFloat(o); v > 0 && v < maxNumber {
		return int(v)
	}
	return -1
}

func (f *File) catalog(ctx context.Context) dict { return f.dict(ctx, f.trailer["Root"]) }

// section reads one table and returns its trailer, or nil.
func (f *File) section(ctx context.Context, at int) dict {
	if at < 0 || at >= len(f.data) || f.halt(ctx.Err()) {
		return nil
	}
	l := f.lexer(ctx, f.data, at)
	l.space()
	if !bytes.HasPrefix(l.b[l.pos:], []byte("xref")) {
		return f.packedSection(ctx, at)
	}
	l.pos += len("xref")
	for {
		t, err := l.token()
		if err != nil {
			f.halt(err)
			return nil
		}
		if t == word("trailer") {
			break
		}
		start, ok := t.(int64)
		count, ok2 := l.plainInt()
		if !ok || !ok2 || start < 0 || start > maxNumber {
			return nil
		}
		for i := range count {
			offset, ok1 := l.plainInt()
			_, ok2 := l.plainInt()
			l.space()
			if !ok1 || !ok2 || l.pos >= len(l.b) {
				return nil
			}
			if l.n++; l.n%checkAt == 0 && f.halt(ctx.Err()) {
				return nil
			}
			kind := free
			if l.b[l.pos] == 'n' {
				kind = direct
			}
			l.pos++
			if !f.note(int(start)+i, place{kind: kind, at: offset}) {
				return nil
			}
		}
	}
	o, err := l.next()
	if err != nil {
		f.halt(err)
	}
	d, _ := o.(dict)
	return d
}

// put notes the place of an object, unless a newer table had one. It is false
// at the limit.
func (f *File) put(num int, p place) bool {
	if _, ok := f.places[num]; ok {
		return true
	}
	if len(f.places) >= maxPlaces || len(f.freed) >= maxPlaces {
		return !f.halt(fmt.Errorf("%w: over %d million objects", ErrLimit, maxPlaces/1_000_000))
	}
	f.places[num] = p
	return true
}

// note is put for an entry of a table being read: a free one waits, see table.
func (f *File) note(num int, p place) bool {
	if p.kind != free {
		return f.put(num, p)
	}
	f.freed = append(f.freed, num)
	return len(f.freed) < maxPlaces || f.put(num, p)
}

// packedSection reads a table that is a stream, of numbers with fixed widths.
func (f *File) packedSection(ctx context.Context, at int) dict {
	num, ok := f.lexer(ctx, f.data, at).plainInt()
	if !ok {
		return nil
	}
	o, _ := f.readAt(ctx, num, at)
	s, ok := o.(*stream)
	if !ok || f.stop != nil {
		return nil
	}
	data, whole, err := f.decode(ctx, s)
	if err != nil || !whole {
		f.halt(err)
		return nil
	}
	widths := f.array(ctx, s.dict["W"])
	if len(widths) < 3 {
		return nil
	}
	var w [3]int
	for i := range w {
		v, ok := widths[i].(int64)
		if !ok || v < 0 || v > 8 {
			return nil
		}
		w[i] = int(v)
	}
	size := w[0] + w[1] + w[2]
	if size == 0 {
		return nil
	}
	index := f.array(ctx, s.dict["Index"])
	if index == nil {
		index = array{int64(0), int64(len(data) / size)}
	}
	for ; len(index) > 1; index = index[2:] {
		start, ok1 := index[0].(int64)
		count, ok2 := index[1].(int64)
		if !ok1 || !ok2 || start < 0 || start > maxNumber {
			return nil
		}
		for i := int64(0); i < count && len(data) >= size; i++ {
			if i%checkAt == 0 && f.halt(ctx.Err()) {
				return nil
			}
			field := func(n int, otherwise uint64) (v uint64) {
				if n == 0 {
					return otherwise
				}
				for _, c := range data[:n] {
					v = v<<8 | uint64(c)
				}
				data = data[n:]
				return min(v, maxNumber)
			}
			kind, a, b := field(w[0], 1), int(field(w[1], 0)), int(field(w[2], 0))
			p := place{at: a}
			switch kind {
			case 1:
				p.kind = direct
			case 2:
				p.kind, p.index = packed, b
			}
			if !f.note(int(start+i), p) {
				return nil
			}
		}
	}
	return s.dict
}

type numbered struct{ num, at int }

// scan looks for the objects themselves: "12 0 obj". The last one with a
// number counts, as a changed file has the new objects at its end.
func (f *File) scan(ctx context.Context) []numbered {
	var all []numbered
	for i, turn := 0, 0; ; turn++ {
		n := bytes.Index(f.data[i:], []byte("obj"))
		if n < 0 || turn%checkAt == 0 && f.halt(ctx.Err()) {
			return all
		}
		i += n + len("obj")
		if num, at, ok := numberBefore(f.data, i-len("obj")); ok {
			if len(all) == maxPlaces {
				f.halt(fmt.Errorf("%w: over %d million objects", ErrLimit, maxPlaces/1_000_000))
				return nil
			}
			all = append(all, numbered{num, at})
		}
	}
}

// rebuild makes the table anew, from the objects themselves.
func (f *File) rebuild(ctx context.Context) {
	f.forget()
	f.Rebuilt = true
	all := f.scan(ctx)
	for _, o := range all {
		f.places[o.num] = place{kind: direct, at: o.at}
	}
	// What the objects are, each looked at up to the next one, so that a file
	// is read once.
	var packs []int
	var root, encrypt object
	for i, o := range all {
		end := len(f.data)
		if i+1 < len(all) {
			end = all[i+1].at
		}
		window := f.data[o.at:end]
		start := window[:min(len(window), 1<<16)]
		if f.places[o.num].at != o.at || !bytes.Contains(start, []byte("/Type")) && !bytes.Contains(start, []byte("/Standard")) {
			continue
		}
		l := f.lexer(ctx, window, bytes.Index(window, []byte("obj"))+len("obj"))
		v, err := l.next()
		if f.halt(err) {
			return
		}
		d, _ := v.(dict)
		if d["Filter"] == name("Standard") && d["O"] != nil && d["U"] != nil {
			encrypt = ref{num: o.num}
		}
		switch d["Type"] {
		case name("ObjStm"):
			packs = append(packs, o.num)
		case name("Catalog"):
			root = ref{num: o.num}
		case name("XRef"):
			f.addTrailer(d)
		}
	}
	for i := 0; ; {
		n := bytes.Index(f.data[i:], []byte("trailer"))
		if n < 0 || f.halt(ctx.Err()) {
			break
		}
		i += n + len("trailer")
		end := min(len(f.data), i+1<<16)
		v, err := f.lexer(ctx, f.data[:end], i).next()
		if f.halt(err) {
			return
		}
		if d, ok := v.(dict); ok {
			f.addTrailer(d)
		}
	}
	if len(f.trailer) == 0 && encrypt != nil { // the end is cut off, and what is there would be taken for text
		f.trailer["Encrypt"] = encrypt
	}
	f.unlock(ctx)
	if f.locked() && len(packs) > 0 {
		f.hidden = true
		packs = nil
	}
	slices.Reverse(packs) // the newest first
	for _, num := range packs {
		k := f.openPack(ctx, num)
		f.packs[num] = k
		for i, n := range k.nums {
			if !f.put(n, place{kind: packed, at: num, index: i}) {
				return
			}
		}
	}
	if f.catalog(ctx)["Pages"] != nil {
		return
	}
	for _, num := range packs { // the catalog may be in there
		for _, n := range f.packs[num].nums {
			if root != nil || f.stop != nil {
				break
			}
			if d, ok := f.load(ctx, n).(dict); ok && d["Type"] == name("Catalog") {
				root = ref{num: n}
			}
		}
	}
	if root != nil {
		f.trailer["Root"] = root
	}
}

// addTrailer takes what a later trailer says over what an earlier one did.
func (f *File) addTrailer(d dict) {
	for _, k := range []name{"Root", "Info", "Encrypt", "ID"} {
		if v := d[k]; v != nil {
			f.trailer[k] = v
		}
	}
}

// numberBefore reads the "12 0 " that ends at end, backwards.
func numberBefore(b []byte, end int) (num, at int, ok bool) {
	back := func(is func(byte) bool, most int) int {
		from := end
		for end > 0 && from-end < most && is(b[end-1]) {
			end--
		}
		return from - end
	}
	digits := func(c byte) bool { return c >= '0' && c <= '9' }
	if back(isSpace, 16) == 0 || back(digits, 6) == 0 || back(isSpace, 16) == 0 {
		return 0, 0, false
	}
	last := end
	if back(digits, 10) == 0 {
		return 0, 0, false
	}
	for _, c := range b[end:last] {
		num = num*10 + int(c-'0')
	}
	return num, end, num <= maxNumber
}
