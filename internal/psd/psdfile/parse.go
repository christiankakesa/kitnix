// SPDX-License-Identifier: Apache-2.0

package psdfile

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"slices"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

const (
	maxSide     = 30_000 // of the canvas, by the specification
	maxChannels = 56     // by the specification
	maxDepth    = 100    // groups in groups; painting tools stop at 10 or so
	maxLayer    = 1 << 24
	maxName     = 1000 // characters that are kept; Photoshop allows 255
)

// IsPSD reports whether data starts like a PSD or PSB file.
func IsPSD(data []byte) bool { return bytes.HasPrefix(data, []byte("8BPS")) }

// reader reads big-endian numbers. After the first read past its end it is
// failed, and gives zeros.
type reader struct {
	b      []byte
	failed bool
}

func (r *reader) take(n int) []byte {
	if n < 0 || n > len(r.b) {
		r.failed, r.b = true, nil
		return nil
	}
	b := r.b[:n:n]
	r.b = r.b[n:]
	return b
}

func (r *reader) u8() uint8 {
	if b := r.take(1); b != nil {
		return b[0]
	}
	return 0
}

func (r *reader) u16() uint16 {
	if b := r.take(2); b != nil {
		return binary.BigEndian.Uint16(b)
	}
	return 0
}

func (r *reader) u32() uint32 {
	if b := r.take(4); b != nil {
		return binary.BigEndian.Uint32(b)
	}
	return 0
}

// sized reads a length of 4 bytes, and what it counts.
func (r *reader) sized() *reader {
	b := r.take(int(int64(r.u32())))
	return &reader{b: b, failed: r.failed}
}

func damaged(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrDamaged, fmt.Sprintf(format, args...))
}

func unsupported(format string, args ...any) error {
	return fmt.Errorf("%s: %w", fmt.Sprintf(format, args...), ErrUnsupported)
}

// Parse reads the structure of a PSD file. It decodes no pixels. The file
// keeps data, which must not change.
func Parse(data []byte) (*File, error) {
	if !IsPSD(data) {
		return nil, ErrNotPSD
	}
	r := &reader{b: data[4:]}
	version := r.u16()
	r.take(6)
	f := &File{channels: int(r.u16())}
	h, w := r.u32(), r.u32()
	depth := r.u16()
	f.Mode = Mode(r.u16())
	switch {
	case r.failed:
		return nil, damaged("cut off in its header")
	case version == 2:
		return nil, unsupported("PSB (large document)")
	case version != 1:
		return nil, damaged("version %d", version)
	case w < 1 || h < 1 || w > maxSide || h > maxSide:
		return nil, damaged("a canvas of %dx%d", w, h)
	case f.Mode != RGB && f.Mode != Grey:
		return nil, unsupported("%s", f.Mode)
	case depth != 8:
		return nil, unsupported("%d bits per channel", depth)
	case f.channels < f.Mode.colours() || f.channels > maxChannels:
		return nil, damaged("%d channels in %s", f.channels, f.Mode)
	}
	f.Width, f.Height = int(w), int(h)
	r.sized() // colour table
	r.sized() // image resources
	layers := r.sized()
	if r.failed {
		return nil, damaged("cut off before its layers end")
	}
	f.stored = r.b
	if len(layers.b) == 0 {
		return f, nil
	}
	info := layers.sized()
	if layers.failed {
		return nil, damaged("cut off before its layers end")
	}
	if len(info.b) == 0 {
		return f, nil
	}
	return f, f.layers(info)
}

// record is a layer record, and what it is to a group.
type record struct {
	Layer
	role    role
	lengths []int
}

type role int

const (
	single role = iota
	groupTop
	groupBottom
)

// layers reads the layer info: all records, then the pixels of each.
func (f *File) layers(r *reader) error {
	n := int(int16(r.u16()))
	if n < 0 { // so the finished picture has transparency
		n = -n
		f.storedAlpha = f.channels > f.Mode.colours()
	}
	var recs []*record
	for i := range n {
		rec, err := readRecord(r, i+1)
		if err != nil {
			return err
		}
		recs = append(recs, rec)
	}
	for _, rec := range recs {
		for i := range rec.channels {
			rec.channels[i].data = r.take(rec.lengths[i])
			if r.failed {
				return damaged("cut off in the pixels of layer %d", rec.Number)
			}
		}
	}
	return f.nest(recs)
}

// nest puts the layers into their groups. In the file, a group is a marker
// below its layers and a record with its name above them.
func (f *File) nest(recs []*record) error {
	type open struct {
		number int
		layers []*Layer
	}
	stack := []open{{}}
	for _, rec := range recs {
		top := &stack[len(stack)-1]
		switch rec.role {
		case groupBottom:
			if len(stack) > maxDepth {
				return fmt.Errorf("%w: groups nested more than %d deep", ErrLimit, maxDepth)
			}
			stack = append(stack, open{number: rec.Number})
		case groupTop:
			if len(stack) == 1 {
				return damaged("layer %d ends a group that did not begin", rec.Number)
			}
			g := &rec.Layer
			g.Kind, g.Number, g.Last, g.Layers = Group, top.number, rec.Number, top.layers
			stack = stack[:len(stack)-1]
			parent := &stack[len(stack)-1]
			parent.layers = append(parent.layers, g)
		case single:
			top.layers = append(top.layers, &rec.Layer)
		}
	}
	if len(stack) > 1 {
		return damaged("the group that begins at layer %d does not end", stack[len(stack)-1].number)
	}
	f.Layers = stack[0].layers
	return nil
}

func readRecord(r *reader, number int) (*record, error) {
	rec := &record{Layer: Layer{Number: number, Last: number, Fill: 255}}
	top, left := int(int32(r.u32())), int(int32(r.u32()))
	bottom, right := int(int32(r.u32())), int(int32(r.u32()))
	n := int(r.u16())
	if r.failed || n > maxChannels {
		return nil, damaged("no record for layer %d", number)
	}
	if int64(bottom)-int64(top) > maxLayer || int64(right)-int64(left) > maxLayer {
		return nil, damaged("layer %d reaches from %d,%d to %d,%d", number, left, top, right, bottom)
	}
	if bottom > top && right > left {
		rec.Rect = image.Rect(left, top, right, bottom)
	}
	for range n {
		id, length := int16(r.u16()), r.u32()
		rec.channels = append(rec.channels, channel{id: id})
		rec.lengths = append(rec.lengths, int(int64(length)))
	}
	if sig := r.take(4); string(sig) != "8BIM" {
		return nil, damaged("no record for layer %d", number)
	}
	rec.Blend = Blend(r.take(4))
	rec.Opacity = r.u8()
	rec.Clipped = r.u8() != 0
	rec.Hidden = r.u8()&2 != 0
	r.u8() // filler
	extra := r.sized()
	if r.failed {
		return nil, damaged("cut off in the record of layer %d", number)
	}
	mask := extra.sized().b
	rec.Mask = len(mask) >= 18 && mask[17]&2 == 0
	rec.Ranges = !fullRanges(extra.sized().b)
	size := int(extra.u8())
	rec.Name = plainName(extra.take(size))
	extra.take((4 - (1+size)%4) % 4)
	rec.blocks(extra)
	// A shape is a fill layer that comes with its pixels.
	if fills[rec.Rule] && !rec.Empty() && slices.ContainsFunc(rec.channels, func(c channel) bool { return c.id == 0 }) {
		rec.Kind, rec.Rule = Pixels, ""
		rec.VectorMask = false // it is the shape, and the pixels have it
	}
	if rec.Fill != 255 && rec.Blend == "div " {
		rec.Advanced = true // it scales the colours, not the opacity
	}
	return rec, nil
}

// fills are the rules that paint instead of changing what is below.
var fills = map[string]bool{"solid colour": true, "gradient": true, "pattern": true}

// fullRanges reports blending ranges that leave nothing out: black from 0 to
// 0 and white from 255 to 255, for each channel.
func fullRanges(b []byte) bool {
	for ; len(b) >= 4; b = b[4:] {
		if [4]byte(b) != [4]byte{0, 0, 255, 255} {
			return false
		}
	}
	return true
}

// rules names the adjustment and fill layers by their keys.
var rules = map[string]string{
	"SoCo": "solid colour", "GdFl": "gradient", "PtFl": "pattern", "brit": "brightness", "levl": "levels", "curv": "curves",
	"hue ": "hue and saturation", //nolint:gocritic // the key has a space
	"expA": "exposure", "vibA": "vibrance", "hue2": "hue and saturation", "blnc": "colour balance",
	"blwh": "black and white", "phfl": "photo filter", "mixr": "channel mixer", "clrL": "colour lookup", "nvrt": "invert",
	"post": "posterize", "thrs": "threshold", "grdm": "gradient map", "selc": "selective colour",
}

// blocks reads the additional information of a record: a key and a length for
// each. A block that makes no sense ends it, as none is needed to go on.
func (rec *record) blocks(r *reader) {
	for len(r.b) >= 12 {
		if sig := string(r.b[:4]); sig != "8BIM" && sig != "8B64" {
			// Some writers fill up to an even length and do not count it.
			if r.b[0] != 0 {
				return
			}
			r.take(1)
			continue
		}
		r.take(4)
		key := string(r.take(4))
		b := r.sized()
		if b.failed {
			return
		}
		switch key {
		case "luni":
			if s, ok := unicodeName(b); ok {
				rec.Name = s
			}
		case "lsct", "lsdk":
			switch b.u32() {
			case 1, 2:
				rec.role = groupTop
			case 3:
				rec.role = groupBottom
			}
			// A group that is passed through says so only here.
			if string(b.take(4)) == "8BIM" && len(b.b) >= 4 {
				rec.Blend = Blend(b.take(4))
			}
		case "iOpa":
			if len(b.b) > 0 {
				rec.Fill = b.b[0]
			}
		case "lfx2", "lrFX", "lmfx":
			rec.Effects = true
		case "artb", "artd", "abdd":
			rec.Artboard = true
		case "knko":
			rec.Advanced = rec.Advanced || len(b.b) > 0 && b.b[0] != 0
		case "vmsk", "vsms":
			rec.VectorMask = true
		default:
			if name := rules[key]; name != "" && rec.Kind == Pixels {
				rec.Kind, rec.Rule = Adjustment, name
			}
		}
	}
}

// plainName is a name in the older form, of unknown encoding.
func plainName(b []byte) string {
	b = bytes.TrimRight(b, "\x00")
	if utf8.Valid(b) {
		return string(b)
	}
	return strings.Map(func(c rune) rune {
		if c > 126 {
			return '?'
		}
		return c
	}, string(b))
}

func unicodeName(r *reader) (string, bool) {
	n := int64(r.u32())
	if r.failed || n > int64(len(r.b)/2) {
		return "", false
	}
	units := make([]uint16, min(n, maxName))
	for i := range units {
		units[i] = r.u16()
	}
	name := strings.TrimRight(string(utf16.Decode(units)), "\x00")
	if n > maxName {
		name += "…"
	}
	return name, true
}
