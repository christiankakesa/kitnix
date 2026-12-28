// SPDX-License-Identifier: Apache-2.0

// Package psdtest builds small PSD files for tests.
package psdtest

import (
	"encoding/binary"
	"image"
	"image/color"
	"unicode/utf16"
)

// Layer is a layer to write, or a group if Group is not nil.
type Layer struct {
	Name    string
	Image   *image.NRGBA // its bounds are its place on the canvas; nil: none
	Group   []Layer      // from back to front
	Hidden  bool
	Opacity uint8  // 0: 255
	Blend   string // "": norm
	Raw     bool   // not compressed
	Clipped bool
	Blocks  []Block // additional information, such as effects
}

// Block is a block of additional information.
type Block struct {
	Key  string
	Data []byte
}

// Fill is a picture of one colour.
func Fill(r image.Rectangle, c color.NRGBA) *image.NRGBA {
	m := image.NewNRGBA(r)
	for i := 0; i < len(m.Pix); i += 4 {
		m.Pix[i], m.Pix[i+1], m.Pix[i+2], m.Pix[i+3] = c.R, c.G, c.B, c.A
	}
	return m
}

type buffer []byte

func (b *buffer) text(s string) { *b = append(*b, s...) }
func (b *buffer) u8(v uint8)    { *b = append(*b, v) }
func (b *buffer) u16(v int)     { *b = binary.BigEndian.AppendUint16(*b, uint16(v)) }
func (b *buffer) u32(v int)     { *b = binary.BigEndian.AppendUint32(*b, uint32(v)) }

// sized writes the length of p and p.
func (b *buffer) sized(p []byte) {
	b.u32(len(p))
	*b = append(*b, p...)
}

// Header is the first section of a file.
func Header(version, channels, width, height, depth, mode int) []byte {
	var b buffer
	b.text("8BPS")
	b.u16(version)
	b.text("\x00\x00\x00\x00\x00\x00")
	b.u16(channels)
	b.u32(height)
	b.u32(width)
	b.u16(depth)
	b.u16(mode)
	return b
}

// File is an RGB file with 8 bits per channel. The finished picture has a
// transparency channel; nil leaves it out.
func File(width, height int, layers []Layer, finished *image.NRGBA) []byte {
	b := buffer(Header(1, 4, width, height, 8, 3))
	b.sized(nil) // colour table
	b.sized(nil) // image resources
	var records, pixels buffer
	n := 0
	var write func(ls []Layer)
	write = func(ls []Layer) {
		for _, l := range ls {
			if l.Group != nil {
				record(&records, &pixels, Layer{Name: "</Layer group>"}, 3)
				write(l.Group)
				record(&records, &pixels, l, 1)
				n += 2
				continue
			}
			record(&records, &pixels, l, 0)
			n++
		}
	}
	write(layers)
	if n == 0 {
		b.sized(nil)
	} else {
		var info buffer
		info.u16(-n)
		info = append(append(info, records...), pixels...)
		if len(info)%2 == 1 {
			info.u8(0)
		}
		var section buffer
		section.sized(info)
		section.sized(nil) // global mask
		b.sized(section)
	}
	if finished == nil {
		return b
	}
	b.u16(0)
	for c := range 4 {
		b = append(b, channel(finished, c)...)
	}
	return b
}

// record writes a layer record and the pixels of the layer. divider is 0 for
// a layer, 1 for a group and 3 for the marker below its layers.
func record(b, pixels *buffer, l Layer, divider int) {
	r := image.Rectangle{}
	if l.Image != nil {
		r = l.Image.Rect
	}
	for _, v := range []int{r.Min.Y, r.Min.X, r.Max.Y, r.Max.X} {
		b.u32(v)
	}
	b.u16(4)
	for i, id := range []int{-1, 0, 1, 2} {
		data := buffer{0, 0}
		if l.Image != nil {
			plane := channel(l.Image, (i+3)%4)
			if l.Raw {
				data = append(data, plane...)
			} else {
				data = pack(plane, r.Dx())
			}
		}
		b.u16(id)
		b.u32(len(data))
		*pixels = append(*pixels, data...)
	}
	blend := l.Blend
	if blend == "" {
		blend = "norm"
	}
	recordBlend := blend
	if blend == "pass" {
		recordBlend = "norm" // only the divider has it
	}
	b.text("8BIM" + recordBlend)
	if l.Opacity == 0 {
		l.Opacity = 255
	}
	b.u8(l.Opacity)
	b.u8(map[bool]uint8{true: 1}[l.Clipped])
	b.u8(map[bool]uint8{true: 2}[l.Hidden])
	b.u8(0)

	var extra buffer
	extra.sized(nil) // mask
	extra.sized(nil) // blending ranges
	short := l.Name
	if len(short) > 31 {
		short = short[:31]
	}
	extra.u8(uint8(len(short)))
	extra.text(short)
	for len(extra)%4 != 0 {
		extra.u8(0)
	}
	units := utf16.Encode([]rune(l.Name))
	var name buffer
	name.u32(len(units))
	for _, u := range units {
		name.u16(int(u))
	}
	if len(units)%2 == 1 {
		name.u16(0)
	}
	blocks := []Block{{"luni", name}}
	if divider != 0 {
		var d buffer
		d.u32(divider)
		d.text("8BIM" + blend)
		blocks = append(blocks, Block{"lsct", d})
	}
	for _, k := range append(blocks, l.Blocks...) {
		extra.text("8BIM" + k.Key)
		extra.sized(k.Data)
	}
	b.sized(extra)
}

func channel(m *image.NRGBA, c int) []byte {
	out := make([]byte, 0, len(m.Pix)/4)
	for i := c; i < len(m.Pix); i += 4 {
		out = append(out, m.Pix[i])
	}
	return out
}

// pack compresses a plane as PackBits: the lengths of all rows, then the rows.
func pack(plane []byte, width int) buffer {
	var b, rows buffer
	b.u16(1)
	for ; len(plane) > 0; plane = plane[width:] {
		before := len(rows)
		for row := plane[:width]; len(row) > 0; {
			run := 1
			for run < len(row) && run < 128 && row[run] == row[0] {
				run++
			}
			if run > 1 {
				rows = append(rows, uint8(257-run), row[0])
				row = row[run:]
				continue
			}
			n := 1
			for n < len(row) && n < 128 && (n+1 >= len(row) || row[n] != row[n+1]) {
				n++
			}
			rows = append(append(rows, uint8(n-1)), row[:n]...)
			row = row[n:]
		}
		b.u16(len(rows) - before)
	}
	return append(b, rows...)
}
