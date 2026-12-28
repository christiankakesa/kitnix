// SPDX-License-Identifier: Apache-2.0

package psdfile

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"testing"

	"github.com/christiankakesa/kitnix/internal/psd/psdtest"
)

func TestUnpackRow(t *testing.T) {
	for _, tt := range []struct {
		name   string
		packed []byte
		want   []byte // nil: does not decode
	}{
		{"copy", []byte{2, 7, 8, 9}, []byte{7, 8, 9}},
		{"repeat", []byte{254, 5}, []byte{5, 5, 5}},
		{"longest run", []byte{129, 1}, bytes.Repeat([]byte{1}, 128)},
		{"128 is nothing", []byte{0, 4, 128, 255, 6}, []byte{4, 6, 6}},
		{"what is over is left", []byte{254, 5, 0, 1}, []byte{5, 5}},
		{"too short", []byte{254, 5}, nil},
		{"copy cut off", []byte{2, 7, 8}, nil},
		{"repeat cut off", []byte{254}, nil},
		{"nothing", nil, nil},
	} {
		row := make([]byte, max(4, len(tt.want)))
		if tt.want != nil {
			row = row[:len(tt.want)]
		}
		if ok := unpackRow(tt.packed, row); ok != (tt.want != nil) || ok && !bytes.Equal(row, tt.want) {
			t.Errorf("%s: %v %v, want %v", tt.name, ok, row, tt.want)
		}
	}
}

func FuzzUnpackRow(f *testing.F) {
	f.Add([]byte{2, 7, 8, 9, 254, 5}, 6)
	f.Fuzz(func(_ *testing.T, packed []byte, width int) {
		unpackRow(packed, make([]byte, max(0, width%4096)))
	})
}

// FuzzParse: whatever the bytes, there is an error or a picture.
func FuzzParse(f *testing.F) {
	dot := psdtest.Fill(image.Rect(1, 1, 5, 6), color.NRGBA{9, 99, 200, 128})
	for _, raw := range []bool{false, true} {
		f.Add(psdtest.File(8, 8, []psdtest.Layer{
			{Name: "a", Image: dot, Raw: raw},
			{Name: "g", Blend: "pass", Opacity: 99, Group: []psdtest.Layer{{Name: "b", Image: dot, Blend: "div "}, {Name: "c", Blocks: []psdtest.Block{{Key: "levl"}}}}},
			{Name: "s", Image: dot, Blend: "over", Blocks: []psdtest.Block{{Key: "SoCo"}, {Key: "lfx2", Data: []byte{1}}}},
		}, psdtest.Fill(image.Rect(0, 0, 8, 8), color.NRGBA{250, 250, 250, 20})))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		file, err := Parse(data)
		if err != nil || file.Width*file.Height > 1<<16 {
			return
		}
		draw := map[*Layer]bool{}
		file.Walk(func(l *Layer, _ int) { draw[l] = l.Rect.Dx() < 1<<16 })
		if _, err := file.Merge(t.Context(), draw); errors.Is(err, errPanic) {
			t.Fatal(err) // a panic that was caught
		}
		if _, err := file.Stored(); err != nil {
			return
		}
	})
}
