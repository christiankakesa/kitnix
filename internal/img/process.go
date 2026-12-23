// SPDX-License-Identifier: Apache-2.0

package img

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/color/palette"
	"image/draw"
	"image/gif"
	"image/jpeg"
	"image/png"
	"runtime"
	"strings"
	"sync"

	"github.com/HugoSmits86/nativewebp"
	webpenc "github.com/kolesa-team/go-webp/v2/encoder"
	xdraw "golang.org/x/image/draw"

	"github.com/christiankakesa/kitnix/internal/core"
)

// MaxPixels bounds a still image's decode (about 400 MB of RGBA). Animated
// GIFs are streamed one frame at a time and bounded by maxGIFBytes instead.
const MaxPixels = 100_000_000

// TooBig reports whether a w×h image is over MaxPixels. It divides: the
// product of two sizes from a file or a flag may not fit an int64.
func TooBig(w, h int) bool { return w > 0 && h > MaxPixels/w }

// maxInput bounds an image file, which is read as a whole.
const maxInput = 1 << 30

// maxGIFBytes bounds the decoded GIF source (one byte per frame pixel) and
// the encoded output frames held in memory.
const maxGIFBytes = 4 * MaxPixels

// picture is a decoded image: a still, or a GIF whose full canvases are
// produced one at a time by each, so memory does not grow with
// frames × canvas size.
type picture struct {
	still    image.Image
	anim     *gif.GIF
	webpAnim *webpAnim // animated WebP, frames still compressed
	canvasW  int       // source canvas size of an animation
	canvasH  int
	op       func(image.Image) image.Image // resize or crop, applied per frame
	w, h     int                           // output size
	delaysMs []int
	palettes []color.Palette // GIF source palettes, reused when writing GIF
	loop     int             // 0 forever, n > 0 plays n times, -1 once
	notes    []string
	written  int // frames in the output, once encoded (GIF merges unchanged ones)
}

func (p *picture) size() (int, int) { return p.w, p.h }

func (p *picture) count() int {
	switch {
	case p.anim != nil:
		return len(p.anim.Image)
	case p.webpAnim != nil:
		return len(p.webpAnim.frames)
	}
	return 1
}

// setOp makes every frame go through op, which yields w×h images.
func (p *picture) setOp(op func(image.Image) image.Image, w, h int) {
	p.op, p.w, p.h = op, w, h
}

var errStop = errors.New("stop")

// maxComposed bounds the pixels of all frames of an animation at full size,
// however small the part is that each changes: 2,400 frames of 1920x1080.
const maxComposed = 50 * MaxPixels

// each calls fn with every output frame, in order. A frame passed to fn is
// fn's own: it is not reused.
func (p *picture) each(fn func(i int, m image.Image) error) error {
	if n := int64(p.count()) * int64(p.canvasW) * int64(p.canvasH); n > maxComposed {
		return core.Errf(core.ExitLimit, "make it shorter or smaller with another tool first; PNG or JPEG output takes the first frame only",
			"%d frames of %dx%d are %.0f gigapixels to compose; the limit is %d", p.count(), p.canvasW, p.canvasH, float64(n)/1e9, int64(maxComposed)/1e9)
	}
	return p.frames(fn)
}

// frames is each without the limit. GIF canvases are composed in order; the
// per-frame op (resampling, the slow part) runs on all cores.
func (p *picture) frames(fn func(i int, m image.Image) error) error {
	if p.anim == nil && p.webpAnim == nil {
		m := p.still
		if p.op != nil {
			m = p.op(m)
		}
		if err := fn(0, m); err != nil && !errors.Is(err, errStop) {
			return err
		}
		return nil
	}
	op := p.op
	if op == nil {
		op = func(m image.Image) image.Image { return m }
	}
	type result struct {
		m   image.Image
		err error
	}
	type job struct {
		canvas *image.NRGBA
		out    chan result
	}
	// Frames in flight (in jobs, being resampled, waiting in order) each hold
	// a canvas copy: bound them by memory as well as by cores.
	canvasBytes := int64(p.canvasW) * int64(p.canvasH) * 4
	workers := int(max(1, min(int64(runtime.GOMAXPROCS(0)), 8, maxGIFBytes/(3*max(canvasBytes, 1)))))
	jobs := make(chan job)
	order := make(chan chan result, workers)
	done := make(chan struct{})
	defer close(done)
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			for j := range jobs {
				var r result
				r.err = core.Guard("kx img (resampling frames)", func() { r.m = op(j.canvas) })
				j.out <- r
			}
		})
	}
	var composeErr error
	compose := func() {
		// emit hands a canvas snapshot to the workers, in order; false
		// means the consumer stopped.
		emit := func(canvas *image.NRGBA) bool {
			snap := image.NewNRGBA(canvas.Bounds())
			copy(snap.Pix, canvas.Pix)
			j := job{snap, make(chan result, 1)}
			select {
			case order <- j.out:
			case <-done:
				return false
			}
			select {
			case jobs <- j:
			case <-done:
				return false
			}
			return true
		}
		if p.webpAnim != nil {
			composeErr = p.webpAnim.compose(emit)
			return
		}
		g := p.anim
		canvas := image.NewNRGBA(image.Rect(0, 0, g.Config.Width, g.Config.Height))
		for i, fr := range g.Image {
			var saved *image.NRGBA
			disposal := byte(0)
			if i < len(g.Disposal) {
				disposal = g.Disposal[i]
			}
			if disposal == gif.DisposalPrevious {
				saved = image.NewNRGBA(canvas.Bounds())
				copy(saved.Pix, canvas.Pix)
			}
			draw.Draw(canvas, fr.Bounds(), fr, fr.Bounds().Min, draw.Over)
			if !emit(canvas) {
				return
			}
			switch disposal {
			case gif.DisposalBackground:
				draw.Draw(canvas, fr.Bounds(), image.Transparent, image.Point{}, draw.Src)
			case gif.DisposalPrevious:
				canvas = saved
			}
		}
	}
	go func() {
		defer func() {
			close(jobs)
			wg.Wait()
			close(order) // composeErr is set by now
		}()
		if err := core.Guard("kx img (composing frames)", compose); err != nil {
			composeErr = err
		}
	}()
	i := 0
	for out := range order {
		r := <-out
		err := r.err
		if err == nil {
			err = fn(i, r.m)
		}
		if err != nil {
			if errors.Is(err, errStop) {
				return nil
			}
			return err
		}
		i++
	}
	// order is closed after the composer returned: composeErr is set.
	return composeErr
}

// first returns the first output frame.
func (p *picture) first() (image.Image, error) {
	var m image.Image
	err := p.frames(func(_ int, f image.Image) error { m = f; return errStop })
	if err == nil && m == nil {
		err = errors.New("no frame")
	}
	return m, err
}

// load decodes an image as a viewer would show it (EXIF orientation applied).
func load(data []byte, info *Info) (*picture, error) {
	// For a GIF this is the canvas, allocated once per frame in flight.
	if TooBig(info.Width, info.Height) {
		return nil, core.Errf(core.ExitLimit, "kx img handles up to 100 megapixels",
			"%s is %dx%d: too large to decode", info.Path, info.Width, info.Height)
	}
	r := bytes.NewReader(data)
	p := &picture{}
	switch info.Format {
	case "PNG":
		m, err := png.Decode(r)
		if err != nil {
			return nil, damaged(info, err)
		}
		p.still = m
	case "JPEG":
		m, err := jpeg.Decode(r)
		if err != nil {
			return nil, damaged(info, err)
		}
		if info.Orientation > 1 {
			m = applyOrientation(m, info.Orientation)
			p.notes = append(p.notes, fmt.Sprintf("auto-rotated (EXIF orientation %d)", info.Orientation))
		}
		p.still = m
	case "WebP":
		if info.Frames > 0 {
			a, err := parseWebPAnim(data)
			if err != nil {
				return nil, damaged(info, err)
			}
			if a.area > maxGIFBytes {
				return nil, core.Errf(core.ExitLimit, "kx img decodes animations up to 400 megapixels of frame data",
					"%s has %d frames of %dx%d: too large to decode", info.Path, len(a.frames), a.w, a.h)
			}
			a.path = info.Path
			p.webpAnim = a
			for _, f := range a.frames {
				p.delaysMs = append(p.delaysMs, f.durMs)
			}
			p.loop = a.loop
			p.w, p.h, p.canvasW, p.canvasH = a.w, a.h, a.w, a.h
			break
		}
		m, err := DecodeWebP(data, info.Width, info.Height)
		if err != nil {
			return nil, damaged(info, err)
		}
		p.still = m
	case "GIF":
		s, err := gifScan(data)
		if err != nil {
			return nil, damaged(info, err)
		}
		if s.area > maxGIFBytes {
			return nil, core.Errf(core.ExitLimit, "kx img decodes GIFs up to 400 megapixels of frame data",
				"%s has %d frames of %dx%d: too large to decode", info.Path, s.frames, s.width, s.height)
		}
		g, err := gif.DecodeAll(r)
		if err != nil && !s.clean {
			// Junk after the last frame, or no trailer: viewers show such
			// files, so decode up to the last complete block.
			fixed := append(append([]byte{}, data[:s.end]...), 0x3B)
			g, err = gif.DecodeAll(bytes.NewReader(fixed))
		}
		if err != nil {
			return nil, damaged(info, err)
		}
		p.anim = g
		for i, fr := range g.Image {
			p.palettes = append(p.palettes, fr.Palette)
			delay := 0
			if i < len(g.Delay) {
				delay = g.Delay[i] * 10
			}
			p.delaysMs = append(p.delaysMs, delay)
		}
		p.loop = g.LoopCount
		if g.LoopCount > 0 {
			p.loop = g.LoopCount + 1
		}
		p.w, p.h = g.Config.Width, g.Config.Height
		p.canvasW, p.canvasH = p.w, p.h
	}
	if p.still != nil {
		b := p.still.Bounds()
		p.w, p.h = b.Dx(), b.Dy()
	}
	return p, nil
}

func damaged(info *Info, err error) error {
	return core.Errf(core.ExitPrecondition, "", "%s: damaged %s: %v", info.Path, info.Format, err)
}

func resizeTo(w, h int) func(image.Image) image.Image {
	return func(src image.Image) image.Image {
		dst := image.NewNRGBA(image.Rect(0, 0, w, h))
		xdraw.CatmullRom.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Src, nil)
		return dst
	}
}

func cropTo(r image.Rectangle) func(image.Image) image.Image {
	return func(src image.Image) image.Image {
		b := src.Bounds()
		dst := image.NewNRGBA(image.Rect(0, 0, r.Dx(), r.Dy()))
		draw.Draw(dst, dst.Bounds(), src, b.Min.Add(r.Min), draw.Src)
		return dst
	}
}

func opaque(m image.Image) bool {
	if o, ok := m.(interface{ Opaque() bool }); ok {
		return o.Opaque()
	}
	return false
}

// Output formats by file extension.
var outFormats = map[string]string{".png": "PNG", ".jpg": "JPEG", ".jpeg": "JPEG", ".gif": "GIF", ".webp": "WebP"}

type encodeOptions struct {
	quality  int  // JPEG and lossy WebP, 1-100
	lossless bool // WebP
}

// encode writes the picture in format and returns the bytes plus notes.
func encode(ctx context.Context, p *picture, format string, o encodeOptions) ([]byte, string, []string, error) {
	var buf bytes.Buffer
	var notes []string
	n := p.count()
	animated := n > 1
	if animated && (format == "PNG" || format == "JPEG") {
		notes = append(notes, fmt.Sprintf("first frame only (source has %d frames)", n))
	}
	if animated && format == "WebP" {
		// Output frames are held until the encoder writes them, 4 bytes a
		// pixel. (GIF frames are checked as they are made: they shrink to
		// what changed.)
		if int64(p.w)*int64(p.h)*int64(n)*4 > maxGIFBytes {
			return nil, "", nil, core.Errf(core.ExitLimit, "resize smaller (e.g. --max 480), or write GIF",
				"%d frames of %dx%d are too large to encode as %s", n, p.w, p.h, format)
		}
	}
	switch format {
	case "PNG":
		first, err := p.first()
		if err != nil {
			return nil, "", nil, err
		}
		if err := png.Encode(&buf, first); err != nil {
			return nil, "", nil, err
		}
		return buf.Bytes(), "", notes, nil
	case "JPEG":
		first, err := p.first()
		if err != nil {
			return nil, "", nil, err
		}
		if !opaque(first) {
			first = flatten(first)
			notes = append(notes, "transparency flattened on white")
		}
		if err := jpeg.Encode(&buf, first, &jpeg.Options{Quality: o.quality}); err != nil {
			return nil, "", nil, err
		}
		return buf.Bytes(), fmt.Sprintf("quality %d", o.quality), notes, nil
	case "GIF":
		b, written, fixed, err := encodeGIF(ctx, p)
		if err != nil {
			return nil, "", nil, err
		}
		p.written = written
		if merged := n - written; merged > 0 {
			notes = append(notes, fmt.Sprintf("%d unchanged frames merged into the previous one", merged))
		}
		if fixed {
			notes = append(notes, "fixed 256-color palette with dithering")
		}
		return b, "", notes, nil
	case "WebP":
		if !animated {
			first, err := p.first()
			if err != nil {
				return nil, "", nil, err
			}
			b, err := encodeStillWebP(ctx, first, o.lossless, o.quality)
			if err != nil {
				return nil, "", nil, err
			}
			detail := fmt.Sprintf("lossy quality %d", o.quality)
			if o.lossless {
				detail = "lossless"
			}
			return b, detail, notes, nil
		}
		ani := &nativewebp.Animation{LoopCount: webpLoop(p.loop)}
		err := p.each(func(i int, f image.Image) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			ani.Images = append(ani.Images, f)
			d := 100
			if i < len(p.delaysMs) && p.delaysMs[i] > 0 {
				d = p.delaysMs[i]
			}
			ani.Durations = append(ani.Durations, uint(d))
			// Dispose to background: frames are full canvases, alpha-blended.
			ani.Disposals = append(ani.Disposals, 1)
			return nil
		})
		if err != nil {
			return nil, "", nil, err
		}
		if !o.lossless {
			notes = append(notes, "animated WebP is written lossless")
		}
		if err := nativewebp.EncodeAll(&buf, ani, nil); err != nil {
			return nil, "", nil, err
		}
		return buf.Bytes(), "lossless", notes, nil
	}
	return nil, "", nil, fmt.Errorf("unknown format %s", format)
}

// encodeGIF writes the frames as GIF. After the first, each frame stores
// only the rectangle that changed, unchanged pixels inside it transparent,
// as GIF encoders do: besides being small, this is the only way to keep
// more than 256 colors across frames. A pixel that turns transparent cannot
// be drawn; the previous frame is then disposed to background, its
// rectangle widened (and re-encoded) to cover such pixels when needed.
func encodeGIF(ctx context.Context, p *picture) ([]byte, int, bool, error) {
	g := &gif.GIF{LoopCount: gifLoop(p.loop)}
	fixed := false
	var shown *image.NRGBA // what a decoder shows after the last frame
	var last struct {
		rect       image.Rectangle
		base, comp *image.NRGBA
		pal        color.Palette
	}
	var held int64
	add := func(pm *image.Paletted) error {
		if held += int64(len(pm.Pix)); held > maxGIFBytes {
			return core.Errf(core.ExitLimit, "resize smaller (e.g. --max 480)",
				"%d frames of %dx%d are too large to encode as GIF", p.count(), p.w, p.h)
		}
		return nil
	}
	err := p.each(func(i int, f image.Image) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		d := 0
		if i < len(p.delaysMs) {
			d = p.delaysMs[i] / 10
		}
		var srcPal color.Palette
		if i < len(p.palettes) {
			srcPal = p.palettes[i]
		}
		cur := toNRGBA(f)
		base, r := shown, cur.Bounds()
		if shown != nil {
			if need := turnsClear(shown, cur); !need.Empty() {
				n := len(g.Image) - 1
				if !need.In(last.rect) {
					u := last.rect.Union(need)
					pm, fx := quantizeFrame(last.comp, last.base, u, last.pal)
					if err := add(pm); err != nil {
						return err
					}
					g.Image[n], last.rect, fixed = pm, u, fixed || fx
				}
				g.Disposal[n] = gif.DisposalBackground
				base = image.NewNRGBA(shown.Rect)
				copy(base.Pix, shown.Pix)
				draw.Draw(base, last.rect, image.Transparent, image.Point{}, draw.Src)
			}
			r = changed(base, cur)
			if r.Empty() {
				g.Delay[len(g.Delay)-1] += d // nothing changed: show the previous frame longer
				return nil
			}
		}
		pm, fx := quantizeFrame(cur, base, r, srcPal)
		if err := add(pm); err != nil {
			return err
		}
		fixed = fixed || fx
		g.Image = append(g.Image, pm)
		g.Delay = append(g.Delay, d)
		g.Disposal = append(g.Disposal, gif.DisposalNone)
		last.rect, last.base, last.comp, last.pal = r, base, cur, srcPal
		shown = cur
		return nil
	})
	if err != nil {
		return nil, 0, false, err
	}
	var buf bytes.Buffer
	if err := gif.EncodeAll(&buf, g); err != nil {
		return nil, 0, false, err
	}
	return buf.Bytes(), len(g.Image), fixed, nil
}

// turnsClear returns the bounding box of the pixels visible in a and
// transparent in b.
func turnsClear(a, b *image.NRGBA) image.Rectangle {
	r := image.Rectangle{}
	for y := b.Rect.Min.Y; y < b.Rect.Max.Y; y++ {
		for x := b.Rect.Min.X; x < b.Rect.Max.X; x++ {
			if a.Pix[a.PixOffset(x, y)+3] != 0 && b.Pix[b.PixOffset(x, y)+3] == 0 {
				r = r.Union(image.Rect(x, y, x+1, y+1))
			}
		}
	}
	return r
}

// changed returns the bounding box of the pixels that differ.
func changed(a, b *image.NRGBA) image.Rectangle {
	r := image.Rectangle{}
	bb := b.Bounds()
	for y := bb.Min.Y; y < bb.Max.Y; y++ {
		ra := a.Pix[a.PixOffset(bb.Min.X, y) : a.PixOffset(bb.Max.X-1, y)+4]
		rb := b.Pix[b.PixOffset(bb.Min.X, y) : b.PixOffset(bb.Max.X-1, y)+4]
		if bytes.Equal(ra, rb) {
			continue
		}
		x0, x1 := 0, len(ra)/4
		for x0 < x1 && bytes.Equal(ra[x0*4:x0*4+4], rb[x0*4:x0*4+4]) {
			x0++
		}
		for x1 > x0 && bytes.Equal(ra[x1*4-4:x1*4], rb[x1*4-4:x1*4]) {
			x1--
		}
		r = r.Union(image.Rect(bb.Min.X+x0, y, bb.Min.X+x1, y+1))
	}
	return r
}

// quantizeFrame turns the r part of cur into a paletted GIF frame. Pixels
// equal to base (the previous frame, if given) become transparent: the
// decoder keeps what is there. When the other pixels have at most 255
// colors the palette is exactly those colors, so nothing is lost; else they
// map to the source palette by nearest color, or, for a true-color source,
// to a fixed palette with dithering (reported as fixed).
func quantizeFrame(cur, base *image.NRGBA, r image.Rectangle, srcPal color.Palette) (*image.Paletted, bool) {
	key := func(o int) uint32 {
		px := cur.Pix[o : o+4 : o+4]
		if px[3] == 0 {
			return 0
		}
		return uint32(px[0])<<24 | uint32(px[1])<<16 | uint32(px[2])<<8 | uint32(px[3])
	}
	same := func(o int) bool {
		return base != nil && bytes.Equal(cur.Pix[o:o+4], base.Pix[o:o+4])
	}
	// The transparent entry, when needed, is index 0.
	idx := map[uint32]uint8{}
	pal := color.Palette{}
	needClear := base != nil
	for y := r.Min.Y; y < r.Max.Y && len(pal) <= 256; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			o := cur.PixOffset(x, y)
			if same(o) {
				continue
			}
			k := key(o)
			if k == 0 {
				needClear = true
				continue
			}
			if _, ok := idx[k]; !ok {
				idx[k] = 0
				pal = append(pal, color.NRGBA{uint8(k >> 24), uint8(k >> 16), uint8(k >> 8), uint8(k)})
				if len(pal) > 256 {
					break
				}
			}
		}
	}
	exact := len(pal) <= 255 || (len(pal) == 256 && !needClear)
	pm := image.NewPaletted(r, nil)
	if exact {
		if needClear {
			pal = append(color.Palette{color.NRGBA{}}, pal...)
		}
		for i, c := range pal {
			n := c.(color.NRGBA)
			idx[uint32(n.R)<<24|uint32(n.G)<<16|uint32(n.B)<<8|uint32(n.A)] = uint8(i)
		}
		pm.Palette = pal
		for y := r.Min.Y; y < r.Max.Y; y++ {
			for x := r.Min.X; x < r.Max.X; x++ {
				o := cur.PixOffset(x, y)
				if !same(o) {
					pm.Pix[pm.PixOffset(x, y)] = idx[key(o)] // transparent keys map to 0
				}
			}
		}
		return pm, false
	}
	if srcPal == nil {
		// True-color source with many colors: fixed palette with dithering.
		pm.Palette = palette.Plan9
		if needClear {
			pm.Palette = withTransparent(palette.Plan9)
		}
		draw.FloydSteinberg.Draw(pm, r, cur, r.Min)
		if base != nil {
			t := uint8(len(pm.Palette) - 1)
			for y := r.Min.Y; y < r.Max.Y; y++ {
				for x := r.Min.X; x < r.Max.X; x++ {
					if same(cur.PixOffset(x, y)) {
						pm.Pix[pm.PixOffset(x, y)] = t
					}
				}
			}
		}
		return pm, true
	}
	pm.Palette = srcPal
	if needClear {
		pm.Palette = withTransparent(srcPal)
	}
	clearIdx := uint8(0)
	for i, c := range pm.Palette {
		if _, _, _, a := c.RGBA(); a == 0 {
			clearIdx = uint8(i)
			break
		}
	}
	cache := make(map[uint32]uint8, 512)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			o := cur.PixOffset(x, y)
			k := key(o)
			if k == 0 || same(o) {
				pm.Pix[pm.PixOffset(x, y)] = clearIdx
				continue
			}
			v, hit := cache[k]
			if !hit {
				v = uint8(pm.Palette.Index(color.NRGBA{uint8(k >> 24), uint8(k >> 16), uint8(k >> 8), uint8(k)}))
				cache[k] = v
			}
			pm.Pix[pm.PixOffset(x, y)] = v
		}
	}
	return pm, false
}

func gifLoop(n int) int {
	if n > 1 {
		return n - 1
	}
	if n == 1 {
		return -1
	}
	return n
}

func webpLoop(n int) uint16 {
	if n < 0 {
		return 1 // plays once
	}
	if n == 0 {
		return 0 // forever
	}
	return uint16(min(n, 65535))
}

// withTransparent returns pal with a fully transparent entry, adding one
// (or replacing the last of 256) when it has none.
func withTransparent(pal color.Palette) color.Palette {
	for _, c := range pal {
		if _, _, _, a := c.RGBA(); a == 0 {
			return pal
		}
	}
	out := append(color.Palette{}, pal...)
	if len(out) >= 256 {
		out = out[:255]
	}
	return append(out, color.Transparent)
}

func flatten(src image.Image) image.Image {
	b := src.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(dst, dst.Bounds(), image.White, image.Point{}, draw.Src)
	draw.Draw(dst, dst.Bounds(), src, b.Min, draw.Over)
	return dst
}

// encodeStillWebP encodes one image with go-webp: lossy at quality, or
// lossless (libwebp's default level, as cwebp -lossless).
func encodeStillWebP(ctx context.Context, m image.Image, lossless bool, quality int) ([]byte, error) {
	var opts *webpenc.Options
	var err error
	if lossless {
		opts, err = webpenc.NewLosslessEncoderOptions(webpenc.PresetDefault, 6)
	} else {
		opts, err = webpenc.NewLossyEncoderOptions(webpenc.PresetDefault, float32(quality))
	}
	if err != nil {
		return nil, err
	}
	e, err := webpenc.NewEncoder(m, opts)
	if err != nil {
		return nil, err
	}
	defer e.Release()
	var buf bytes.Buffer
	if err := e.EncodeContext(ctx, &buf); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// EncodeStill encodes one image in the format its extension names (.png,
// .jpg, .jpeg, .gif, .webp). quality 0 picks the default (JPEG 85, WebP 80).
func EncodeStill(ctx context.Context, m image.Image, ext string, quality int) ([]byte, error) {
	format, ok := outFormats[strings.ToLower(ext)]
	if !ok {
		return nil, fmt.Errorf("unknown image extension %q", ext)
	}
	if quality == 0 {
		quality = 85
		if format == "WebP" {
			quality = 80
		}
	}
	b := m.Bounds()
	p := &picture{still: m, w: b.Dx(), h: b.Dy()}
	out, _, _, err := encode(ctx, p, format, encodeOptions{quality: quality})
	return out, err
}

// IsOutExt reports an extension EncodeStill can write.
func IsOutExt(ext string) bool { _, ok := outFormats[strings.ToLower(ext)]; return ok }
