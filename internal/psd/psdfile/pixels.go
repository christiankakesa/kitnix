// SPDX-License-Identifier: Apache-2.0

package psdfile

import (
	"encoding/binary"
	"image"
)

// maxPerByte is the most pixels that a byte of a run-length encoded row gives:
// 128 for a packet of 2 bytes.
const maxPerByte = 64

// plane gives the rows of one channel, each on its own, so that a picture can
// be merged row by row without holding its layers in memory.
type plane struct {
	width   int
	raw     []byte // rows one after the other, or nil
	packed  []byte
	lengths []byte   // of the rows in packed, 2 bytes for each
	starts  []uint32 // in packed, of every rowStep-th row
}

// rowStep keeps the starts small: the lengths come from a file that may have
// millions of rows for nothing.
const rowStep = 16

// openPlane finds the rows of one or more channels of width x height that
// share a compression field, as the finished picture has them.
func openPlane(data []byte, width, height, channels int) (*plane, error) {
	if len(data) < 2 {
		return nil, damaged("no pixels")
	}
	kind, data := binary.BigEndian.Uint16(data), data[2:]
	rows := height * channels
	switch kind {
	case 0:
		if len(data)/width < rows {
			return nil, damaged("%d bytes for %d rows of %d", len(data), rows, width)
		}
		return &plane{width: width, raw: data}, nil
	case 1:
		if len(data)/2 < rows {
			return nil, damaged("%d bytes for the lengths of %d rows", len(data), rows)
		}
		p := &plane{width: width, packed: data[2*rows:], lengths: data[:2*rows], starts: make([]uint32, 0, rows/rowStep+1)}
		at := 0
		for i := range rows {
			if i%rowStep == 0 {
				p.starts = append(p.starts, uint32(at))
			}
			if at += p.length(i); at > len(p.packed) {
				return nil, damaged("cut off in row %d of %d", i, rows)
			}
		}
		return p, nil
	case 2, 3:
		return nil, unsupported("ZIP compression")
	}
	return nil, damaged("compression %d", kind)
}

func (p *plane) length(row int) int { return int(binary.BigEndian.Uint16(p.lengths[2*row:])) }

// row returns row y, decoded into buf, which grows as needed, or as it is.
func (p *plane) row(y int, buf []byte) (row []byte, err error) {
	if p.raw != nil {
		return p.raw[y*p.width : (y+1)*p.width], nil
	}
	at := int(p.starts[y/rowStep])
	for i := y - y%rowStep; i < y; i++ {
		at += p.length(i)
	}
	packed := p.packed[at : at+p.length(y)]
	if p.width > len(packed)*maxPerByte {
		return nil, damaged("%d bytes for a row of %d", len(packed), p.width)
	}
	if cap(buf) < p.width {
		buf = make([]byte, p.width)
	}
	buf = buf[:p.width]
	if !unpackRow(packed, buf) {
		return nil, damaged("row %d does not decode", y)
	}
	return buf, nil
}

// unpackRow decodes PackBits: after a byte n up to 127 come n+1 bytes to copy,
// after one from 129 on a byte to repeat 257-n times, and 128 is nothing. It
// reports whether that fills row.
func unpackRow(packed, row []byte) bool {
	for len(row) > 0 {
		if len(packed) < 2 {
			return false
		}
		n, rest := int(packed[0]), packed[1:]
		switch {
		case n < 128:
			n = min(n+1, len(row))
			if n > len(rest) {
				return false
			}
			copy(row, rest[:n])
			packed = rest[n:]
		case n == 128:
			packed = rest
			continue
		default:
			n = min(257-n, len(row))
			for i := range row[:n] {
				row[i] = rest[0]
			}
			packed = rest[1:]
		}
		row = row[n:]
	}
	return true
}

// Stored returns the finished picture as the painting tool drew it, which a
// file has beside its layers. Some tools store an empty one.
func (f *File) Stored() (*image.NRGBA, error) {
	if err := f.fits(); err != nil {
		return nil, err
	}
	p, err := openPlane(f.stored, f.Width, f.Height, f.channels)
	if err != nil {
		return nil, err
	}
	m := image.NewNRGBA(image.Rect(0, 0, f.Width, f.Height))
	var buf []byte
	read := func(channel, to int) error {
		for y := range f.Height {
			row, err := p.row(channel*f.Height+y, buf)
			if err != nil {
				return err
			}
			if p.raw == nil {
				buf = row
			}
			for x, v := range row {
				m.Pix[y*m.Stride+4*x+to] = v
			}
		}
		return nil
	}
	n := f.Mode.colours()
	for c := range 3 {
		if err := read(min(c, n-1), c); err != nil {
			return nil, err
		}
	}
	if f.storedAlpha {
		if err := read(n, 3); err != nil {
			return nil, err
		}
		takeOffWhite(m)
		return m, nil
	}
	for i := 3; i < len(m.Pix); i += 4 {
		m.Pix[i] = 255
	}
	return m, nil
}

// takeOffWhite gives the colours of a picture that was stored as it looks on
// white, as Photoshop does; Krita stores the colours themselves. Then no colour
// is darker than the white that shines through, transparent pixels included.
func takeOffWhite(m *image.NRGBA) {
	for i := 0; i < len(m.Pix); i += 4 {
		p := m.Pix[i : i+4 : i+4]
		if int(min(p[0], p[1], p[2]))+1 < 255-int(p[3]) {
			return
		}
	}
	for i := 0; i < len(m.Pix); i += 4 {
		p := m.Pix[i : i+4 : i+4]
		a := int(p[3])
		if a == 255 {
			continue
		}
		for c := range 3 {
			if a > 0 {
				p[c] = uint8(min(255, (max(0, int(p[c])-255+a)*255+a/2)/a))
			}
		}
	}
}

// Differ counts the pixels of two pictures of the same size that look
// different on white, or are not equally transparent, by more than 3 of 255,
// and gives the region they are in. Less is rounding.
func Differ(a, b *image.NRGBA) (n int, where image.Rectangle) {
	const most = 3
	for y := range a.Rect.Dy() {
		ra, rb := a.Pix[y*a.Stride:], b.Pix[y*b.Stride:]
		first, last := -1, -1
		for x := range a.Rect.Dx() {
			pa, pb := [4]uint8(ra[4*x:]), [4]uint8(rb[4*x:])
			if pa == pb {
				continue
			}
			aa, ab := int(pa[3]), int(pb[3])
			far := max(aa-ab, ab-aa)
			for c := range 3 {
				d := int(pa[c])*aa/255 - aa - int(pb[c])*ab/255 + ab
				far = max(far, d, -d)
			}
			if far > most {
				n++
				last = x
				if first < 0 {
					first = x
				}
			}
		}
		if first >= 0 {
			where = where.Union(image.Rect(first, y, last+1, y+1))
		}
	}
	return n, where
}

// Blank reports a picture of a single colour, as some tools store it in place
// of the finished one.
func Blank(m *image.NRGBA) bool {
	for i := 4; i < len(m.Pix); i++ {
		if m.Pix[i] != m.Pix[i-4] {
			return false
		}
	}
	return true
}
