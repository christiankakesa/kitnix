// SPDX-License-Identifier: Apache-2.0

package svg

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/png"
	"slices"
	"strings"
	"testing"
)

func crc(b []byte) []byte { return binary.BigEndian.AppendUint32(nil, crc32.ChecksumIEEE(b)) }

func draw(t *testing.T, body string) (func(x, y int) [4]uint8, map[string]int) {
	t.Helper()
	m, rep, err := Render(context.Background(), []byte(`<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" width="200" height="100">`+body+`</svg>`), Options{})
	if err != nil {
		t.Fatal(err)
	}
	return func(x, y int) [4]uint8 { return [4]uint8(m.Pix[m.PixOffset(x, y):]) }, rep.Notes
}

// The box of a nested <svg> or a <symbol> is where it is placed.
func TestPlacedBox(t *testing.T) {
	const defs = `<defs><clipPath id="c" clipPathUnits="objectBoundingBox"><rect width="1" height="1"/></clipPath>
<symbol id="s" viewBox="0 0 10 10"><rect width="10" height="10" fill="red"/></symbol>
<svg id="n" viewBox="0 0 10 10" width="5" height="5"><rect width="10" height="10" fill="red"/></svg></defs>`
	for name, body := range map[string]string{
		"nested svg":     `<svg x="120" y="20" width="60" height="60" viewBox="0 0 6 6"><rect width="6" height="6" fill="red"/></svg>`,
		"use of symbol":  `<use href="#s" x="120" y="20" width="60" height="60"/>`,
		"use of svg":     `<use href="#n" x="120" y="20" width="60" height="60"/>`,
		"size in %":      `<svg x="120" y="20" width="60" height="60"><rect width="100%" height="100%" fill="red"/></svg>`,
		"without a size": `<svg x="60%" y="20%"><rect width="60" height="60" fill="red"/></svg>`,
	} {
		at, _ := draw(t, defs+`<g clip-path="url(#c)">`+body+`</g>`)
		for _, p := range [][2]int{{121, 21}, {178, 78}} {
			if got := at(p[0], p[1]); got != [4]uint8{255, 0, 0, 255} {
				t.Errorf("%s: %v at %v", name, got, p)
			}
		}
		if got := at(110, 50); got[3] != 0 {
			t.Errorf("%s: %v beside it", name, got)
		}
	}
}

func TestHugeShapes(t *testing.T) {
	at, _ := draw(t, `<path d="M-1e19-1e19H1e19V50H-1e19z" fill="red"/><rect x="-1e18" y="60" width="1e20" height="20" fill="blue"/>`)
	if a, b, c := at(100, 25), at(100, 55), at(100, 70); a != [4]uint8{255, 0, 0, 255} || b[3] != 0 || c != [4]uint8{0, 0, 255, 255} {
		t.Errorf("%v %v %v", a, b, c)
	}
}

// What is not drawn is named.
func TestNotes(t *testing.T) {
	const line = `<path d="M9 9H90" stroke="red" marker-end="url(#m)"/>`
	for body, want := range map[string]string{
		`<g style="mix-blend-mode:multiply"/>`:                                               "mix-blend-mode",
		`<g style="mix-blend-mode:normal"/>`:                                                 "",
		`<text writing-mode="tb">a</text>`:                                                   "vertical text",
		`<text writing-mode="lr-tb">a</text>`:                                                "",
		`<text><tspan rotate="0 45">ab</tspan></text>`:                                       "rotated glyphs",
		`<text rotate="0">ab</text>`:                                                         "",
		`<rect fill="url(a.svg#g)" width="9" height="9"/>`:                                   "external reference",
		`<g clip-path="url(o.svg#c)"><rect width="9" height="9"/></g>`:                       "external reference",
		`<g mask="url(o.svg#c)"><rect width="9" height="9"/></g>`:                            "external reference",
		`<linearGradient id="l" href="o.svg#g"/><rect fill="url(#l)" width="9" height="9"/>`: "external reference",
		`<g style="filter:blur(2px)"><rect width="9" height="9"/></g>`:                       "CSS filter function",
		`<g style="filter:initial;mask:border-box"><rect width="9" height="9"/></g>`:         "",
		`<use href="o.svg#a"/>`:                                                              "external reference",
		`<rect fill="url(#gone)" width="9" height="9"/>`:                                     "",
		`<style>@import url(a.css);</style>`:                                                 "external stylesheet",
		`<style>/* @import url(a.css); */</style>`:                                           "",
		`<video/>`: "video, audio or other HTML",
		`<marker id="m" viewBox="0 0 9 9"><path d="M0 0L9 9"/></marker>` + line:                     "",
		`<marker id="m" viewBox="0 0 9 9"><path d="M0 0L20 9"/></marker>` + line:                    "marker clipping",
		`<marker id="m" overflow="visible" viewBox="0 0 9 9"><path d="M0 0L20 9"/></marker>` + line: "",
	} {
		_, notes := draw(t, body)
		var got []string
		for k := range notes {
			got = append(got, k)
		}
		slices.Sort(got)
		if strings.Join(got, "; ") != want {
			t.Errorf("%s: notes %q, want %q", body, got, want)
		}
	}
}

// An image takes 8 bytes per pixel with 16 bits per channel.
func TestLargeImage(t *testing.T) {
	var b strings.Builder
	enc := base64.NewEncoder(base64.StdEncoding, &b)
	if err := (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(enc, image.NewNRGBA64(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	if err := enc.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := base64.StdEncoding.DecodeString(b.String())
	if err != nil {
		t.Fatal(err)
	}
	copy(data[16:], []byte{0, 0, 0x23, 0x28, 0, 0, 0x23, 0x28}) // 9000x9000
	copy(data[29:], crc(data[12:29]))
	_, notes := draw(t, `<image width="9" height="9" href="data:image/png;base64,`+base64.StdEncoding.EncodeToString(data)+`"/>`)
	if notes["image too large"] != 1 {
		t.Errorf("notes: %v", notes)
	}
}
