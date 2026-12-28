// SPDX-License-Identifier: Apache-2.0

package psdfile

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"slices"
	"unicode/utf16"
)

const (
	maxLayers  = 8000 // as in Photoshop
	maxWritten = 1 << 30
	maxShort   = 31 // characters of a name in the older form
)

// Writer makes a PSD file of plain layers: 8 bits per channel, RGB and
// transparency, blended normally. A layer is compressed when it is added, so
// its picture need not be kept.
type Writer struct {
	width, height int
	records       buffer   // of all layers
	pixels        [][]byte // of each layer
	size          int      // of the pixels
	work          int64    // pixels to merge at the end
	most          int      // size of the file
}

// NewWriter starts a file with a canvas of this size.
func NewWriter(width, height int) (*Writer, error) {
	if width < 1 || height < 1 || width > maxSide || height > maxSide {
		return nil, fmt.Errorf("%w: a canvas of %dx%d, and a PSD has 1 to %d pixels a side", ErrLimit, width, height, maxSide)
	}
	return &Writer{width: width, height: height, most: maxWritten}, (&File{Width: width, Height: height}).fits()
}

// Add puts a layer in front of those that are there. The bounds of m are its
// place on the canvas. Only the painted part is kept, which may be nothing.
func (w *Writer) Add(ctx context.Context, name string, m *image.NRGBA) error {
	if len(w.pixels) == maxLayers {
		return fmt.Errorf("%w: over %d layers", ErrLimit, maxLayers)
	}
	r := Painted(m)
	if w.work += int64(r.Dx()+1) * int64(r.Dy()); w.work > maxWork {
		return tooMuch(w.work)
	}
	for _, v := range []int{r.Min.Y, r.Min.X, r.Max.Y, r.Max.X} {
		w.records.u32(v)
	}
	w.records.u16(4)
	var pixels buffer
	for _, c := range []struct{ id, at int }{{-1, 3}, {0, 0}, {1, 1}, {2, 2}} {
		before := len(pixels)
		if err := pixels.planes(ctx, m, r, c.at); err != nil {
			return err
		}
		w.records.u16(c.id)
		w.records.u32(len(pixels) - before)
		if err := w.fits(len(w.records) + w.size + len(pixels)); err != nil {
			return err
		}
	}
	w.pixels = append(w.pixels, pixels)
	w.size += len(pixels)
	w.records.text("8BIM" + string(normal))
	w.records = append(w.records, 255, 0, 8, 0) // opaque, not clipped, visible as Photoshop writes it, filler

	var extra buffer
	extra.sized(nil) // mask
	extra.sized(nil) // blending ranges
	short := shortName(name)
	extra = append(append(extra, uint8(len(short))), short...)
	extra.pad(4)
	units := utf16.Encode([]rune(name))
	var long buffer
	long.u32(len(units))
	for _, u := range units {
		long.u16(int(u))
	}
	long.pad(4)
	extra.text("8BIMluni")
	extra.sized(long)
	w.records.sized(extra)
	return nil
}

// Finish returns the file, with the finished picture that programs without
// layers show. The Writer cannot be used after it.
func (w *Writer) Finish(ctx context.Context) ([]byte, error) {
	if len(w.pixels) == 0 { // such a file cannot say that its picture has transparency
		return nil, errors.New("a PSD without layers")
	}
	info := 2 + len(w.records) + w.size
	fill := (4 - info%4) % 4
	// Room for the finished picture as well, so that nothing is copied twice.
	b := make(buffer, 0, info+4*w.width*w.height+100)
	b.text("8BPS")
	b.u16(1)
	b.text("\x00\x00\x00\x00\x00\x00")
	b.u16(4)
	b.u32(w.height)
	b.u32(w.width)
	b.u16(8)
	b.u16(int(RGB))
	b.u32(0) // colour table
	b.u32(0) // image resources
	b.u32(4 + info + fill + 4)
	b.u32(info + fill)
	b.u16(-len(w.pixels)) // negative: the finished picture has transparency
	b = append(b, w.records...)
	for i, p := range w.pixels {
		b = append(b, p...)
		w.pixels[i] = nil
	}
	b = append(b, make([]byte, fill)...)
	b.u32(0) // global mask
	w.records, w.pixels = nil, nil

	f, err := Parse(b)
	if err != nil {
		return nil, fmt.Errorf("reading the written layers: %w", err)
	}
	draw := make(map[*Layer]bool, len(f.Layers))
	for _, l := range f.Layers {
		draw[l] = true
	}
	m, err := f.Merge(ctx, draw)
	if err != nil {
		return nil, err
	}
	putOnWhite(m)
	if err := b.planes(ctx, m, m.Rect, 0, 1, 2, 3); err != nil {
		return nil, err
	}
	return b, w.fits(len(b))
}

func (w *Writer) fits(size int) error {
	if size > w.most {
		return fmt.Errorf("%w: a file of over %d MB", ErrLimit, w.most>>20)
	}
	return nil
}

// putOnWhite mixes the colours with white, as Photoshop stores a finished
// picture that has transparency. takeOffWhite is the way back.
func putOnWhite(m *image.NRGBA) {
	for i := 0; i < len(m.Pix); i += 4 {
		p := m.Pix[i : i+4 : i+4]
		if a := int(p[3]); a < 255 {
			for c := range 3 {
				p[c] = uint8((int(p[c])*a + 255*(255-a) + 127) / 255)
			}
		}
	}
}

// Painted is the smallest region with everything that is not transparent.
func Painted(m *image.NRGBA) image.Rectangle {
	var r image.Rectangle
	for y := m.Rect.Min.Y; y < m.Rect.Max.Y; y++ {
		row := m.Pix[m.PixOffset(m.Rect.Min.X, y):][:4*m.Rect.Dx()]
		first, last := -1, -1
		for x := 3; x < len(row); x += 4 {
			if row[x] != 0 {
				if first < 0 {
					first = x / 4
				}
				last = x / 4
			}
		}
		if first >= 0 {
			r = r.Union(image.Rect(m.Rect.Min.X+first, y, m.Rect.Min.X+last+1, y+1))
		}
	}
	return r
}

// shortName is a name in the older form: what is not ASCII becomes a question
// mark, as the form does not say its encoding.
func shortName(name string) []byte {
	var b []byte
	for _, c := range name {
		if len(b) == maxShort {
			break
		}
		if c < ' ' || c > '~' {
			c = '?'
		}
		b = append(b, uint8(c))
	}
	return b
}

// buffer writes big-endian numbers.
type buffer []byte

func (b *buffer) text(s string) { *b = append(*b, s...) }
func (b *buffer) u16(v int)     { *b = binary.BigEndian.AppendUint16(*b, uint16(v)) }
func (b *buffer) u32(v int)     { *b = binary.BigEndian.AppendUint32(*b, uint32(v)) }

// sized writes the length of p and p.
func (b *buffer) sized(p []byte) {
	b.u32(len(p))
	*b = append(*b, p...)
}

// pad fills up to a multiple of n.
func (b *buffer) pad(n int) {
	for len(*b)%n != 0 {
		*b = append(*b, 0)
	}
}

// planes writes channels of the region r of m, one after the other: run-length
// encoded with the lengths of all rows first, or raw where that is smaller.
func (b *buffer) planes(ctx context.Context, m *image.NRGBA, r image.Rectangle, channels ...int) error {
	start, rows := len(*b), r.Dy()*len(channels)
	b.u16(1)
	*b = append(*b, make([]byte, 2*rows)...)
	at := start + 2
	row := make([]byte, r.Dx())
	err := eachChannelRow(ctx, m, r, channels, row, func() {
		before := len(*b)
		*b = packRow(*b, row)
		binary.BigEndian.PutUint16((*b)[at:], uint16(len(*b)-before))
		at += 2
	})
	if raw := 2 + rows*r.Dx(); err != nil || len(*b)-start <= raw {
		return err
	}
	*b = (*b)[:start]
	b.u16(0)
	return eachChannelRow(ctx, m, r, channels, row, func() { *b = append(*b, row...) })
}

// eachChannelRow puts one row after the other into row, and calls fn for it.
func eachChannelRow(ctx context.Context, m *image.NRGBA, r image.Rectangle, channels []int, row []byte, fn func()) error {
	for _, c := range channels {
		for y := r.Min.Y; y < r.Max.Y; y++ {
			if err := ctx.Err(); err != nil {
				return err
			}
			from := m.Pix[m.PixOffset(r.Min.X, y)+c:]
			for x := range row {
				row[x] = from[4*x]
			}
			fn()
		}
	}
	return nil
}

// packRow appends row as PackBits; see unpackRow.
func packRow(b, row []byte) []byte {
	b = slices.Grow(b, len(row)+len(row)/128+1) // the most it can take
	for len(row) > 0 {
		n := 1
		for n < len(row) && n < 128 && row[n] == row[0] {
			n++
		}
		if n > 1 {
			b = append(b, uint8(257-n), row[0])
			row = row[n:]
			continue
		}
		// Up to the next three of the same: two are not worth a new packet.
		for n < len(row) && n < 128 && (n+2 >= len(row) || row[n] != row[n+1] || row[n] != row[n+2]) {
			n++
		}
		b = append(append(b, uint8(n-1)), row[:n]...)
		row = row[n:]
	}
	return b
}
