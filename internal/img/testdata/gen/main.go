// Command gen writes the image fixtures in testdata/img. Run it from the
// repository root: go run ./internal/img/testdata/gen
// It is deterministic.
package main

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/color/palette"
	"image/gif"
	"image/jpeg"
	"image/png"
	"log"
	"os"
	"path/filepath"

	"github.com/HugoSmits86/nativewebp"
	webpenc "github.com/kolesa-team/go-webp/v2/encoder"
)

const dir = "testdata/img"

func gradient(w, h int) *image.NRGBA {
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			m.Set(x, y, color.NRGBA{uint8(x * 255 / w), uint8(y * 255 / h), 128, 255})
		}
	}
	return m
}

// exifOrientation builds an APP1 segment holding only an Orientation tag.
func exifOrientation(o uint16) []byte {
	var t bytes.Buffer
	t.WriteString("II*\x00")
	_ = binary.Write(&t, binary.LittleEndian, uint32(8))
	_ = binary.Write(&t, binary.LittleEndian, uint16(1))      // one entry
	_ = binary.Write(&t, binary.LittleEndian, uint16(0x0112)) // Orientation
	_ = binary.Write(&t, binary.LittleEndian, uint16(3))      // SHORT
	_ = binary.Write(&t, binary.LittleEndian, uint32(1))
	_ = binary.Write(&t, binary.LittleEndian, o)
	_ = binary.Write(&t, binary.LittleEndian, uint16(0))
	_ = binary.Write(&t, binary.LittleEndian, uint32(0)) // no next IFD
	body := append([]byte("Exif\x00\x00"), t.Bytes()...)
	seg := []byte{0xFF, 0xE1, 0, 0}
	binary.BigEndian.PutUint16(seg[2:], uint16(len(body)+2))
	return append(seg, body...)
}

func write(name string, b []byte) {
	if err := os.WriteFile(filepath.Join(dir, name), b, 0o644); err != nil {
		log.Fatal(err)
	}
}

func main() {
	var buf bytes.Buffer

	// photo.jpg: stored 60x40, EXIF orientation 6 (displayed 40x60).
	if err := jpeg.Encode(&buf, gradient(60, 40), &jpeg.Options{Quality: 90}); err != nil {
		log.Fatal(err)
	}
	j := buf.Bytes()
	write("photo.jpg", append(append(append([]byte{}, j[:2]...), exifOrientation(6)...), j[2:]...))

	// alpha.png: left half opaque red, right half transparent.
	a := image.NewNRGBA(image.Rect(0, 0, 50, 50))
	for y := range 50 {
		for x := range 25 {
			a.Set(x, y, color.NRGBA{255, 0, 0, 255})
		}
	}
	buf.Reset()
	_ = png.Encode(&buf, a)
	write("alpha.png", buf.Bytes())

	g := image.NewGray(image.Rect(0, 0, 32, 32))
	for i := range g.Pix {
		g.Pix[i] = uint8(i % 256)
	}
	buf.Reset()
	_ = png.Encode(&buf, g)
	write("gray.png", buf.Bytes())

	// anim.gif: 3 frames, 40x30, a moving square.
	an := &gif.GIF{LoopCount: 0}
	for i := range 3 {
		f := image.NewPaletted(image.Rect(0, 0, 40, 30), palette.WebSafe)
		for y := range 30 {
			for x := range 40 {
				c := uint8(0)
				if x >= i*10 && x < i*10+10 && y >= 10 && y < 20 {
					c = 215
				}
				f.SetColorIndex(x, y, c)
			}
		}
		an.Image = append(an.Image, f)
		an.Delay = append(an.Delay, 10*(i+1))
	}
	buf.Reset()
	_ = gif.EncodeAll(&buf, an)
	write("anim.gif", buf.Bytes())

	// ghost.gif: 2 frames, 20x10, transparent background, plays once. A red
	// square moves from left to right; frame 1 is disposed to background,
	// so the left square must not show in frame 2.
	pal := color.Palette{color.Transparent, color.RGBA{255, 0, 0, 255}}
	gh := &gif.GIF{LoopCount: -1, Disposal: []byte{gif.DisposalBackground, gif.DisposalBackground}}
	for i := range 2 {
		f := image.NewPaletted(image.Rect(0, 0, 20, 10), pal)
		for y := 2; y < 7; y++ {
			for x := 2 + 10*i; x < 7+10*i; x++ {
				f.SetColorIndex(x, y, 1)
			}
		}
		gh.Image = append(gh.Image, f)
		gh.Delay = append(gh.Delay, 20)
	}
	buf.Reset()
	_ = gif.EncodeAll(&buf, gh)
	write("ghost.gif", buf.Bytes())

	// huge.gif: a 65535x65535 canvas with one 1x1 frame, 35 bytes. It must be
	// refused before the canvas is allocated.
	huge := []byte("GIF89a\xff\xff\xff\xff\x80\x00\x00\x00\x00\x00\xff\xff\xff" +
		"\x2c\x00\x00\x00\x00\x01\x00\x01\x00\x00\x02\x02\x44\x01\x00\x3b")
	write("huge.gif", huge)

	buf.Reset()
	_ = nativewebp.Encode(&buf, gradient(48, 32), nil)
	write("lossless.webp", buf.Bytes())

	ani := &nativewebp.Animation{LoopCount: 2}
	for i := range 2 {
		ani.Images = append(ani.Images, gradient(20+0*i, 20))
		ani.Durations = append(ani.Durations, 150)
		ani.Disposals = append(ani.Disposals, 0)
	}
	buf.Reset()
	_ = nativewebp.EncodeAll(&buf, ani, nil)
	write("anim.webp", buf.Bytes())

	buf.Reset()
	_ = png.Encode(&buf, gradient(64, 48))
	write("plain.png", buf.Bytes())
	write("damaged.png", buf.Bytes()[:60])
	write("notes.txt", []byte("not an image\n"))

	opts, err := webpenc.NewLossyEncoderOptions(webpenc.PresetDefault, 75)
	if err != nil {
		log.Fatal(err)
	}
	e, err := webpenc.NewEncoder(gradient(64, 48), opts)
	if err != nil {
		log.Fatal(err)
	}
	buf.Reset()
	if err := e.Encode(&buf); err != nil {
		log.Fatal(err)
	}
	e.Release()
	write("lossy.webp", buf.Bytes())
}
