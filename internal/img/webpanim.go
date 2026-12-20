// SPDX-License-Identifier: Apache-2.0

package img

import (
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/draw"

	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/kolesa-team/go-webp/v2/decoder"
)

// Animated WebP input. No Go library decodes animations (x/image/webp,
// go-webp and nativewebp read stills only), but each ANMF frame carries an
// ordinary still bitstream: kx splits the container itself, wraps every
// frame as a standalone WebP for go-webp's decoder, and composes the canvas as
// the WebP container specification describes.

// webpAnim is an animated WebP with its frames still compressed: frames
// are decoded one at a time while composing, so memory does not grow with
// the frame count.
type webpAnim struct {
	path   string // for errors found while composing
	w, h   int
	loop   int // 0 forever, n > 0 plays n times
	frames []webpFrame
	area   int64 // sum of frame areas, for the decode limit
}

type webpFrame struct {
	x, y, w, h int
	durMs      int
	blend      bool   // alpha-blend over the canvas (else replace)
	dispose    bool   // clear its rectangle to transparent after showing
	file       []byte // the frame as a standalone still WebP
}

// parseWebPAnim splits an animated WebP into frames and checks that the
// first one decodes.
func parseWebPAnim(data []byte) (*webpAnim, error) {
	if len(data) < 12 || string(data[:4]) != "RIFF" || string(data[8:12]) != "WEBP" {
		return nil, errors.New("not a RIFF WebP file")
	}
	a := &webpAnim{}
	sawVP8X := false
	for i := 12; i+8 <= len(data); {
		id := string(data[i : i+4])
		n := int(binary.LittleEndian.Uint32(data[i+4:]))
		if n < 0 || i+8+n > len(data) {
			return nil, fmt.Errorf("chunk %q is cut off", id)
		}
		body := data[i+8 : i+8+n]
		switch id {
		case "VP8X":
			if n < 10 {
				return nil, errors.New("short VP8X chunk")
			}
			sawVP8X = true
			a.w = 1 + int(u24(body[4:]))
			a.h = 1 + int(u24(body[7:]))
		case "ANIM":
			if n < 6 {
				return nil, errors.New("short ANIM chunk")
			}
			// The background color is only a hint; like libwebp and
			// browsers, kx composes on transparent.
			a.loop = int(binary.LittleEndian.Uint16(body[4:]))
		case "ANMF":
			f, err := parseANMF(body)
			if err != nil {
				return nil, fmt.Errorf("frame %d: %w", len(a.frames)+1, err)
			}
			if f.x+f.w > a.w || f.y+f.h > a.h {
				return nil, fmt.Errorf("frame %d (%dx%d at %d,%d) is outside the %dx%d canvas", len(a.frames)+1, f.w, f.h, f.x, f.y, a.w, a.h)
			}
			a.area += int64(f.w) * int64(f.h)
			a.frames = append(a.frames, f)
		}
		i += 8 + n + n%2
	}
	if !sawVP8X || len(a.frames) == 0 {
		return nil, errors.New("no animation frames")
	}
	if _, err := a.frames[0].decode(); err != nil {
		return nil, fmt.Errorf("frame 1: %w", err)
	}
	return a, nil
}

func u24(b []byte) uint32 { return uint32(b[0]) | uint32(b[1])<<8 | uint32(b[2])<<16 }

// parseANMF reads a frame header (offset, size, duration, blend and
// dispose flags) and wraps its bitstream as a still WebP.
func parseANMF(body []byte) (webpFrame, error) {
	if len(body) < 16 {
		return webpFrame{}, errors.New("short ANMF chunk")
	}
	f := webpFrame{
		x:       2 * int(u24(body[0:])),
		y:       2 * int(u24(body[3:])),
		w:       1 + int(u24(body[6:])),
		h:       1 + int(u24(body[9:])),
		durMs:   int(u24(body[12:])),
		blend:   body[15]&0x02 == 0,
		dispose: body[15]&0x01 != 0,
	}
	var alph, bits []byte
	for i := 16; i+8 <= len(body); {
		id := string(body[i : i+4])
		n := int(binary.LittleEndian.Uint32(body[i+4:]))
		if n < 0 || i+8+n > len(body) {
			return webpFrame{}, fmt.Errorf("chunk %q is cut off", id)
		}
		switch id {
		case "ALPH":
			alph = body[i:min(i+8+n+n%2, len(body))]
		case "VP8 ", "VP8L":
			bits = body[i:min(i+8+n+n%2, len(body))]
		}
		i += 8 + n + n%2
	}
	if bits == nil {
		return webpFrame{}, errors.New("no VP8 or VP8L bitstream")
	}
	var payload []byte
	if alph != nil && string(bits[:4]) == "VP8 " {
		// Lossy with a separate alpha plane needs the extended format.
		x := make([]byte, 18)
		copy(x, "VP8X")
		binary.LittleEndian.PutUint32(x[4:], 10)
		x[8] = 0x10 // alpha
		putU24(x[12:], uint32(f.w-1))
		putU24(x[15:], uint32(f.h-1))
		payload = append(append(x, alph...), bits...)
	} else {
		payload = bits
	}
	file := make([]byte, 12, 12+len(payload))
	copy(file, "RIFF")
	binary.LittleEndian.PutUint32(file[4:], uint32(4+len(payload)))
	copy(file[8:], "WEBP")
	file = append(file, payload...)
	f.file = file
	return f, nil
}

func putU24(b []byte, v uint32) { b[0], b[1], b[2] = byte(v), byte(v>>8), byte(v>>16) }

// DecodeWebP decodes a still WebP with go-webp's port of libwebp:
// golang.org/x/image/webp converts lossy (VP8) pictures from YCbCr as if
// they were full range, which is up to 21 levels off per channel; go-webp
// matches libwebp exactly (TestAgainstLibwebp).
//
// The size in the bitstream must be w x h (what the container said and
// the pixel limits were checked against) before anything is allocated.
func DecodeWebP(data []byte, w, h int) (image.Image, error) {
	d, err := decoder.NewDecoderBytes(data, &decoder.Options{})
	if err != nil {
		return nil, err
	}
	if ft := d.GetFeatures(); ft.Width != w || ft.Height != h {
		return nil, fmt.Errorf("bitstream is %dx%d, header says %dx%d", ft.Width, ft.Height, w, h)
	}
	return d.Decode()
}

func (f *webpFrame) decode() (image.Image, error) {
	return DecodeWebP(f.file, f.w, f.h)
}

// compose builds each canvas in order and passes it to emit, which copies
// it; it stops when emit returns false. It follows libwebp's animation
// decoder (src/demux/anim_decode.c): a keyframe starts from a cleared
// canvas without blending, and a blended frame takes its own pixels as-is
// where the previous frame was just disposed, since blending over
// transparent would round them down by one level.
func (a *webpAnim) compose(emit func(*image.NRGBA) bool) error {
	canvas := image.NewNRGBA(image.Rect(0, 0, a.w, a.h))
	full := canvas.Bounds()
	var prev image.Rectangle // last frame's rectangle
	prevDisposed, prevKey := false, false
	for i := range a.frames {
		f := &a.frames[i]
		m, err := f.decode()
		if err != nil {
			return core.Errf(core.ExitPrecondition, "", "%s: damaged WebP: frame %d: %v", a.path, i+1, err)
		}
		r := image.Rect(f.x, f.y, f.x+f.w, f.y+f.h)
		key := i == 0 || (r == full && !f.blend) || (prevDisposed && (prev == full || prevKey))
		switch {
		case key:
			clear(canvas.Pix)
			draw.Draw(canvas, r, m, m.Bounds().Min, draw.Src)
		case f.blend:
			skip := image.Rectangle{}
			if prevDisposed {
				skip = prev
			}
			blendNonPremult(canvas, r, toNRGBA(m), skip)
		default:
			draw.Draw(canvas, r, m, m.Bounds().Min, draw.Src)
		}
		if !emit(canvas) {
			return nil
		}
		if f.dispose {
			draw.Draw(canvas, r, image.Transparent, image.Point{}, draw.Src)
		}
		prev, prevDisposed, prevKey = r, f.dispose, key
	}
	return nil
}

// blendNonPremult draws src over the canvas rectangle r with libwebp's
// integer arithmetic (BlendPixelNonPremult in src/demux/anim_decode.c,
// libwebp, BSD-3-Clause, see THIRD_PARTY_NOTICES), so partially
// transparent frames come out exactly as libwebp shows them; image/draw
// rounds differently by one level.
// Pixels inside skip take src unchanged.
func blendNonPremult(canvas *image.NRGBA, r image.Rectangle, src *image.NRGBA, skip image.Rectangle) {
	sb := src.Bounds()
	for y := 0; y < r.Dy(); y++ {
		so := src.PixOffset(sb.Min.X, sb.Min.Y+y)
		do := canvas.PixOffset(r.Min.X, r.Min.Y+y)
		for x := 0; x < r.Dx(); x, so, do = x+1, so+4, do+4 {
			s := src.Pix[so : so+4 : so+4]
			d := canvas.Pix[do : do+4 : do+4]
			sa := uint32(s[3])
			if sa == 0xff || (image.Point{r.Min.X + x, r.Min.Y + y}).In(skip) {
				copy(d, s)
				continue
			}
			if sa == 0 {
				continue // the canvas shows through
			}
			// dst_factor_a approximates dst_a*(255-src_a)/255.
			da := (uint32(d[3]) * (256 - sa)) >> 8
			ba := sa + da
			scale := (uint32(1) << 24) / ba
			for k := range 3 {
				d[k] = byte(((uint32(s[k])*sa + uint32(d[k])*da) * scale) >> 24)
			}
			d[3] = byte(ba)
		}
	}
}
