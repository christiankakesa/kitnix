// SPDX-License-Identifier: Apache-2.0

package img

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"strings"

	"golang.org/x/image/webp"

	"github.com/christiankakesa/kitnix/internal/fsx"
)

// Info describes one image file.
type Info struct {
	Path        string `json:"path"`
	Format      string `json:"format"` // PNG, JPEG, GIF, WebP
	Width       int    `json:"width"`  // as stored
	Height      int    `json:"height"`
	Color       string `json:"color,omitempty"`
	Bytes       int64  `json:"bytes"`
	Orientation int    `json:"orientation,omitempty"` // EXIF, JPEG only
	Frames      int    `json:"frames,omitempty"`      // > 1 when animated
	DurationMs  int    `json:"duration_ms,omitempty"`
	Loop        string `json:"loop,omitempty"`
	Lossless    *bool  `json:"lossless,omitempty"` // WebP
	Alpha       bool   `json:"alpha,omitempty"`    // WebP
	Progressive bool   `json:"progressive,omitempty"`
}

// Sniff returns the format of an image by its magic bytes, or "".
func Sniff(data []byte) string {
	switch {
	case bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")):
		return "PNG"
	case bytes.HasPrefix(data, []byte("\xff\xd8\xff")):
		return "JPEG"
	case bytes.HasPrefix(data, []byte("GIF87a")), bytes.HasPrefix(data, []byte("GIF89a")):
		return "GIF"
	case len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP":
		return "WebP"
	}
	return ""
}

// Probe reads an image's header (and GIF block structure) without decoding pixels.
func Probe(data []byte, path string) (*Info, error) {
	in := &Info{Path: path, Format: Sniff(data), Bytes: int64(len(data))}
	var cfg image.Config
	var err error
	r := bytes.NewReader(data)
	switch in.Format {
	case "PNG":
		cfg, err = png.DecodeConfig(r)
	case "JPEG":
		cfg, err = jpeg.DecodeConfig(r)
		in.Orientation = jpegOrientation(data)
		in.Progressive = jpegProgressive(data)
	case "GIF":
		var g *gifInfo
		g, err = gifScan(data)
		if err == nil {
			cfg = image.Config{Width: g.width, Height: g.height, ColorModel: g.colorModel()}
			if g.frames > 1 {
				in.Frames, in.DurationMs = g.frames, g.delayCs*10
				// -1 plays once, 0 loops forever, n > 0 repeats n times (plays n+1).
				lc := g.loop
				if lc > 0 {
					lc++
				}
				in.Loop = loopText(lc)
			}
		}
	case "WebP":
		w := webpChunks(data)
		in.Lossless, in.Alpha = &w.lossless, w.alpha
		if w.animated {
			in.Frames, in.DurationMs, in.Loop = w.frames, w.durationMs, loopText(w.loop)
			cfg.Width, cfg.Height = w.width, w.height
		} else {
			cfg, err = webp.DecodeConfig(r)
		}
	default:
		if bytes.HasPrefix(data, []byte("8BPS")) {
			return nil, fmt.Errorf("a PSD, with layers: see kx psd info")
		}
		return nil, fmt.Errorf("not a PNG, JPEG, GIF or WebP image")
	}
	if err != nil {
		return nil, fmt.Errorf("damaged %s: %w", in.Format, err)
	}
	// Headers can be intact on a cut-off file; the end marker tells.
	switch {
	case in.Format == "PNG" && !bytes.Contains(data[max(0, len(data)-64):], []byte("IEND")):
		return nil, fmt.Errorf("damaged PNG: truncated (no IEND chunk)")
	case in.Format == "JPEG" && !jpegComplete(data):
		return nil, fmt.Errorf("damaged JPEG: truncated (no end marker)")
	}
	in.Width, in.Height = cfg.Width, cfg.Height
	in.Color = colorName(cfg.ColorModel)
	return in, nil
}

func loopText(n int) string {
	switch {
	case n == 0:
		return "forever"
	case n < 0, n == 1:
		return "once"
	}
	return fmt.Sprintf("%d times", n)
}

func colorName(m color.Model) string {
	switch m {
	case nil:
		return ""
	case color.RGBAModel:
		return "RGBA 8-bit"
	case color.NRGBAModel:
		return "RGBA 8-bit"
	case color.RGBA64Model, color.NRGBA64Model:
		return "RGBA 16-bit"
	case color.GrayModel:
		return "gray 8-bit"
	case color.Gray16Model:
		return "gray 16-bit"
	case color.YCbCrModel:
		return "YCbCr"
	case color.CMYKModel:
		return "CMYK"
	}
	if p, ok := m.(color.Palette); ok {
		return fmt.Sprintf("palette %d colors", len(p))
	}
	return ""
}

// jpegProgressive reports a progressive (SOF2) JPEG.
func jpegProgressive(data []byte) bool {
	for i := 2; i+4 <= len(data); {
		if data[i] != 0xFF {
			return false
		}
		m := data[i+1]
		if m == 0xC2 {
			return true
		}
		if m == 0xC0 || m == 0xC1 || m == 0xDA {
			return false
		}
		if m == 0xD8 || m == 0x01 || (m >= 0xD0 && m <= 0xD7) {
			i += 2
			continue
		}
		i += 2 + int(binary.BigEndian.Uint16(data[i+2:]))
	}
	return false
}

type webpInfo struct {
	lossless, alpha, animated bool
	frames, durationMs, loop  int
	width, height             int
}

// webpChunks walks the RIFF chunks of a WebP file.
func webpChunks(data []byte) webpInfo {
	var w webpInfo
	for i := 12; i+8 <= len(data); {
		id := string(data[i : i+4])
		n := int(binary.LittleEndian.Uint32(data[i+4:]))
		body := data[i+8 : min(i+8+n, len(data))]
		switch id {
		case "VP8L":
			w.lossless = true
			if len(body) >= 5 {
				w.alpha = w.alpha || body[4]&0x10 != 0
			}
		case "VP8X":
			if len(body) >= 10 {
				w.alpha = body[0]&0x10 != 0
				w.animated = body[0]&0x02 != 0
				w.width = 1 + (int(body[4]) | int(body[5])<<8 | int(body[6])<<16)
				w.height = 1 + (int(body[7]) | int(body[8])<<8 | int(body[9])<<16)
			}
		case "ALPH":
			w.alpha = true
		case "ANIM":
			if len(body) >= 6 {
				w.loop = int(binary.LittleEndian.Uint16(body[4:]))
			}
		case "ANMF":
			w.frames++
			if len(body) >= 16 {
				w.durationMs += int(body[12]) | int(body[13])<<8 | int(body[14])<<16
				// The first frame's bitstream says whether frames are lossless.
				if w.frames == 1 && len(body) >= 20 {
					w.lossless = string(body[16:20]) == "VP8L"
				}
			}
		}
		i += 8 + n + n%2
	}
	return w
}

// Line renders an Info as one dense line.
func (in *Info) Line() string {
	parts := []string{fmt.Sprintf("%s %dx%d", in.Format, in.Width, in.Height)}
	if in.Format == "WebP" && in.Lossless != nil {
		if *in.Lossless {
			parts = append(parts, "lossless")
		} else {
			parts = append(parts, "lossy")
		}
		if in.Alpha {
			parts = append(parts, "alpha")
		}
	} else if in.Color != "" {
		parts = append(parts, in.Color)
	}
	if in.Progressive {
		parts = append(parts, "progressive")
	}
	if in.Orientation > 1 {
		w, h := in.Width, in.Height
		if swapsAxes(in.Orientation) {
			w, h = h, w
		}
		parts = append(parts, fmt.Sprintf("EXIF orientation %d (shown %s: %dx%d)", in.Orientation, orientationText[in.Orientation], w, h))
	}
	if in.Frames > 1 {
		parts = append(parts, fmt.Sprintf("animated %d frames, %.2f s, loops %s", in.Frames, float64(in.DurationMs)/1000, in.Loop))
	}
	parts = append(parts, fsx.HumanSize(in.Bytes))
	return strings.Join(parts, ", ")
}
