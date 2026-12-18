// SPDX-License-Identifier: Apache-2.0

package img

import (
	"encoding/binary"
	"errors"
	"image/color"
)

// gifInfo is what a GIF's block structure says, read without decoding pixels.
type gifInfo struct {
	width, height int
	colors        int // largest color table, global or per frame
	frames        int
	delayCs       int   // sum of frame delays, in 1/100 s
	loop          int   // Go semantics: -1 once (no NETSCAPE block), 0 forever, n repeats
	area          int64 // sum of frame areas: the bytes a full decode allocates
	clean         bool  // ends with a trailer right after the last block
	end           int   // index after the last complete block
}

var errTruncated = errors.New("truncated")

// gifScan walks the GIF blocks: header, color tables, extensions and image
// descriptors, skipping LZW data. Its cost is linear in the file size and
// independent of the frame count × canvas area that decoding would cost.
func gifScan(d []byte) (*gifInfo, error) {
	if len(d) < 13 {
		return nil, errTruncated
	}
	g := &gifInfo{width: int(binary.LittleEndian.Uint16(d[6:])), height: int(binary.LittleEndian.Uint16(d[8:])), loop: -1}
	i := 13
	if d[10]&0x80 != 0 {
		g.colors = 1 << (d[10]&7 + 1)
		i += 3 * g.colors
	}
	// skipSubBlocks returns the index after a run of data sub-blocks.
	skipSubBlocks := func(i int) (int, bool) {
		for i < len(d) {
			n := int(d[i])
			if n == 0 {
				return i + 1, true
			}
			i += 1 + n
		}
		return i, false
	}
	var ok bool
	for i < len(d) {
		switch d[i] {
		case 0x3B: // trailer
			g.end, g.clean = i, true
			return g, nil
		case 0x21: // extension
			if i+2 > len(d) {
				return nil, errTruncated
			}
			label, body := d[i+1], i+2
			switch {
			case label == 0xF9 && body+5 <= len(d) && d[body] == 4: // graphic control
				g.delayCs += int(binary.LittleEndian.Uint16(d[body+2:]))
			case label == 0xFF && body+12 <= len(d) && d[body] == 11 && string(d[body+1:body+12]) == "NETSCAPE2.0":
				if s := body + 12; s+4 <= len(d) && d[s] == 3 && d[s+1] == 1 {
					g.loop = int(binary.LittleEndian.Uint16(d[s+2:]))
				}
			}
			if i, ok = skipSubBlocks(body); !ok {
				return nil, errTruncated
			}
		case 0x2C: // image descriptor
			if i+10 > len(d) {
				return nil, errTruncated
			}
			x, y := binary.LittleEndian.Uint16(d[i+1:]), binary.LittleEndian.Uint16(d[i+3:])
			w, h := binary.LittleEndian.Uint16(d[i+5:]), binary.LittleEndian.Uint16(d[i+7:])
			if int(x)+int(w) > g.width || int(y)+int(h) > g.height {
				return nil, errors.New("frame bounds larger than image bounds")
			}
			g.area += int64(w) * int64(h)
			packed := d[i+9]
			i += 10
			if packed&0x80 != 0 {
				n := 1 << (packed&7 + 1)
				g.colors = max(g.colors, n)
				i += 3 * n
			}
			i++ // LZW minimum code size
			if i, ok = skipSubBlocks(i); !ok {
				return nil, errTruncated
			}
			g.frames++
		default:
			if g.frames > 0 {
				g.end = i
				return g, nil // junk after the last frame: viewers stop here too
			}
			return nil, errors.New("bad block")
		}
	}
	if g.frames == 0 {
		return nil, errTruncated
	}
	g.end = i
	return g, nil // no trailer after complete frames: tolerated, as viewers do
}

// gifColorModel is a palette of the right size for colorName.
func (g *gifInfo) colorModel() color.Model {
	return make(color.Palette, g.colors)
}

// jpegComplete reports whether an end-of-image marker follows the start of
// the scan data. Searching from the first SOS skips EXIF thumbnails (which
// end with their own marker) and allows trailing data after the image, as
// some cameras write.
func jpegComplete(d []byte) bool {
	for i := 2; i+4 <= len(d); {
		if d[i] != 0xFF {
			return false
		}
		m := d[i+1]
		if m == 0xFF { // fill byte
			i++
			continue
		}
		if m == 0xD8 || m == 0x01 || (m >= 0xD0 && m <= 0xD7) {
			i += 2
			continue
		}
		if m == 0xDA {
			for j := i + 2; j+1 < len(d); j++ {
				if d[j] == 0xFF && d[j+1] == 0xD9 {
					return true
				}
			}
			return false
		}
		i += 2 + int(binary.BigEndian.Uint16(d[i+2:]))
	}
	return false
}
