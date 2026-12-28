// SPDX-License-Identifier: Apache-2.0

// Package psdfile reads PSD files (Adobe Photoshop documents): the layers, a
// picture merged from any of them, and the finished picture that the painting
// tool stored. It also writes files of plain layers. It imports the standard
// library only.
//
// It is written from Adobe's Photoshop File Formats Specification, and from
// TIFF 6.0, section 9, for the compression (PackBits). It reads version 1
// files with 8 bits per channel, RGB or greyscale, and channels that are raw
// or run-length encoded.
//
// A file is never trusted: every length is checked against the bytes that are
// there, and nothing is allocated from a number in the file alone.
package psdfile

import (
	"errors"
	"fmt"
	"image"
)

// The kinds of errors, for errors.Is.
var (
	// ErrNotPSD is a file of another format.
	ErrNotPSD = errors.New("not a PSD file")
	// ErrUnsupported is a PSD with something this package does not read.
	ErrUnsupported = errors.New("not supported")
	// ErrDamaged is a file that is cut short or contradicts itself.
	ErrDamaged = errors.New("damaged PSD")
	// ErrLimit is a picture that is too large, or too much work to merge.
	ErrLimit = errors.New("too large")
)

// Mode is the colour mode of a file.
type Mode uint16

// The colour modes that are read.
const (
	Grey Mode = 1
	RGB  Mode = 3
)

// modeNames has all modes of the specification, for messages.
var modeNames = map[Mode]string{0: "bitmap", Grey: "greyscale", 2: "indexed colour", RGB: "RGB", 4: "CMYK", 7: "multichannel", 8: "duotone", 9: "Lab"}

// String is the name of the mode.
func (m Mode) String() string {
	if s := modeNames[m]; s != "" {
		return s
	}
	return fmt.Sprintf("colour mode %d", uint16(m))
}

// colours is the number of colour channels of a mode that is read.
func (m Mode) colours() int {
	if m == Grey {
		return 1
	}
	return 3
}

// File is a PSD file, its pixels still compressed.
type File struct {
	Width, Height int
	Mode          Mode
	// Layers are the layers and groups of the top level, from back to front.
	Layers []*Layer

	stored      []byte // the image data section: the finished picture
	channels    int    // of the finished picture
	storedAlpha bool   // its first channel after the colours is transparency
}

// Kind says what a layer is.
type Kind int

// The kinds of layers.
const (
	Pixels     Kind = iota // a painted picture; text and smart objects have one, too
	Group                  // holds other layers
	Adjustment             // changes or fills what is below it, by a rule
)

// Layer is a layer or a group.
type Layer struct {
	// Number is the place of the layer among the layer records of the file,
	// from 1 for the one at the back. A group has two records, below and above
	// its layers: Number is the lower one, Last the upper one.
	Number, Last int
	Name         string
	Kind         Kind
	Rect         image.Rectangle // on the canvas; may reach over its edges
	Hidden       bool            // switched off itself; its group may be, too
	Opacity      uint8
	Fill         uint8 // opacity of the pixels without the effects; both count
	Blend        Blend
	Layers       []*Layer // of a group, from back to front

	// What changes how the layer looks and is not drawn by Merge.
	Clipped    bool // shows only where the layer below it is painted
	Mask       bool // a mask of pixels
	VectorMask bool
	Effects    bool   // shadow, glow, outline and the like
	Artboard   bool   // a group with a background and edges of its own
	Ranges     bool   // blended by brightness ("blend if")
	Advanced   bool   // knocks out what is below, or scales a colour dodge
	Rule       string // of an adjustment: what it does

	channels []channel
}

// channel is one plane of a layer, compressed.
type channel struct {
	id   int16
	data []byte
}

// Walk calls fn for every layer and group from back to front, a group before
// its layers. depth is 0 at the top level.
func (f *File) Walk(fn func(l *Layer, depth int)) { walk(f.Layers, 0, fn) }

func walk(ls []*Layer, depth int, fn func(*Layer, int)) {
	for _, l := range ls {
		fn(l, depth)
		walk(l.Layers, depth+1, fn)
	}
}

// NotDrawn names what the layer has that Merge leaves out.
func (l *Layer) NotDrawn() []string {
	if l.Kind == Adjustment {
		return []string{"adjustment"}
	}
	var s []string
	for _, m := range []struct {
		has  bool
		name string
	}{
		{l.Effects, "effects"}, {l.Mask, "mask"}, {l.VectorMask, "vector mask"}, {l.Clipped, "clipping"},
		{l.Artboard, "artboard"}, {l.Ranges, "blend ranges"}, {l.Advanced, "advanced blending"},
		{!l.Blend.Drawn(), l.Blend.String()},
	} {
		if m.has {
			s = append(s, m.name)
		}
	}
	return s
}

// Empty reports a layer without a single pixel.
func (l *Layer) Empty() bool { return l.Rect.Empty() }

// Blend is the key of a blend mode, such as "norm".
type Blend string

// PassThrough is the blend mode of a group whose layers act on what is below
// the group, as if there were no group.
const PassThrough Blend = "pass"

const normal Blend = "norm"

var blendNames = map[Blend]string{
	PassThrough: "pass through", normal: "normal", "diss": "dissolve",
	"dark": "darken", "mul ": "multiply", "idiv": "colour burn", "lbrn": "linear burn", "dkCl": "darker colour",
	"lite": "lighten", "scrn": "screen", "div ": "colour dodge", "lddg": "linear dodge", "lgCl": "lighter colour",
	"over": "overlay", "sLit": "soft light", "hLit": "hard light", "vLit": "vivid light", "lLit": "linear light", "pLit": "pin light", "hMix": "hard mix",
	"diff": "difference", "smud": "exclusion", "fsub": "subtract", "fdiv": "divide",
	"hue ": "hue", "sat ": "saturation", "colr": "colour", "lum ": "luminosity",
}

// String is the name of the blend mode.
func (b Blend) String() string {
	if s := blendNames[b]; s != "" {
		return s
	}
	return fmt.Sprintf("blend mode %q", string(b))
}

// Drawn reports whether Merge draws the blend mode. It draws layers with
// another one as normal ones.
func (b Blend) Drawn() bool {
	return b == normal || b == PassThrough || blendFuncs[b] != nil
}
