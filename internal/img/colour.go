// SPDX-License-Identifier: Apache-2.0

package img

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/christiankakesa/kitnix/internal/core"
)

// greyBelow is the saturation under which a colour has no useful hue; such a
// colour is matched by its RGB values instead.
const greyBelow = 0.25

// Colour is a colour to look for, and how far a pixel may be from it.
type Colour struct {
	rgb        [3]uint8
	th, ts, tv float64 // hue (degrees), saturation, value
	tol        float64 // hue degrees, or RGB units for a grey
}

// ParseColour reads #RRGGBB, optionally followed by ~N. spec is the whole
// --rect it is part of, for the errors.
func ParseColour(text, spec string) (Colour, error) {
	hex, tol, hasTol := strings.Cut(strings.TrimSpace(text), "~")
	rgb, ok := parseHex(hex)
	if !ok {
		return Colour{}, core.UsageErr("a colour as #RRGGBB, e.g. =#1699B6", "bad colour in --rect %q", spec)
	}
	c := Colour{rgb: rgb, tol: 15}
	c.th, c.ts, c.tv = hsv(rgb[0], rgb[1], rgb[2])
	if c.grey() {
		c.tol = 32
	}
	if hasTol {
		t, err := strconv.ParseFloat(tol, 64)
		if err != nil || !(t >= 0 && t <= 180) {
			return c, core.UsageErr("~N: hue degrees (default 15), or RGB units for a grey colour (default 32)", "bad tolerance in --rect %q", spec)
		}
		c.tol = t
	}
	return c, nil
}

// parseHex reads RRGGBB, with or without a # before it.
func parseHex(s string) ([3]uint8, bool) {
	s = strings.TrimPrefix(strings.TrimSpace(s), "#")
	v, err := strconv.ParseUint(s, 16, 32)
	return [3]uint8{uint8(v >> 16), uint8(v >> 8), uint8(v)}, len(s) == 6 && err == nil
}

func (c *Colour) grey() bool { return c.ts < greyBelow }

// Like reports whether a pixel counts as the colour: the same hue within the
// tolerance and at least 60% of its saturation and brightness, or, for a grey,
// every channel within the tolerance.
func (c *Colour) Like(r, g, b uint8) bool {
	if c.grey() {
		return math.Abs(float64(r)-float64(c.rgb[0])) <= c.tol &&
			math.Abs(float64(g)-float64(c.rgb[1])) <= c.tol &&
			math.Abs(float64(b)-float64(c.rgb[2])) <= c.tol
	}
	h, s, v := hsv(r, g, b)
	if s < 0.6*c.ts || v < 0.6*c.tv {
		return false
	}
	d := math.Abs(h - c.th)
	return math.Min(d, 360-d) <= c.tol
}

// Hex is the colour as #RRGGBB.
func (c *Colour) Hex() string { return hexColour(c.rgb) }

// Tolerance says how far a pixel may be from the colour.
func (c *Colour) Tolerance() string {
	if c.grey() {
		return fmt.Sprintf("RGB ±%g", c.tol)
	}
	return fmt.Sprintf("hue ±%g°", c.tol)
}

func hexColour(c [3]uint8) string { return fmt.Sprintf("#%02X%02X%02X", c[0], c[1], c[2]) }

// hsv returns hue in degrees, saturation and value in 0..1.
func hsv(r, g, b uint8) (h, s, v float64) {
	rf, gf, bf := float64(r)/255, float64(g)/255, float64(b)/255
	mx, mn := math.Max(rf, math.Max(gf, bf)), math.Min(rf, math.Min(gf, bf))
	v, d := mx, mx-mn
	if mx > 0 {
		s = d / mx
	}
	switch {
	case d == 0:
		h = 0
	case mx == rf:
		h = 60 * math.Mod((gf-bf)/d, 6)
	case mx == gf:
		h = 60 * ((bf-rf)/d + 2)
	default:
		h = 60 * ((rf-gf)/d + 4)
	}
	if h < 0 {
		h += 360
	}
	return h, s, v
}

// RGB is the colour itself.
func (c *Colour) RGB() [3]uint8 { return c.rgb }
