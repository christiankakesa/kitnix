// SPDX-License-Identifier: Apache-2.0

package svg

import (
	"bytes"
	"context"
	"testing"
)

// An effect on <use> gives the same picture as on the shape itself. Its
// region is relative to the bounding box, which was once empty for <use>.
func TestEffectsOnUse(t *testing.T) {
	const head = `<svg xmlns="http://www.w3.org/2000/svg" width="60" height="60"><defs>
<filter id="f"><feOffset dx="4" dy="2"/></filter>
<mask id="m"><rect width="40" height="60" fill="white"/></mask>
<clipPath id="c" clipPathUnits="objectBoundingBox"><rect width="0.5" height="1"/></clipPath>
<linearGradient id="g"><stop stop-color="red"/><stop offset="1" stop-color="blue"/></linearGradient>
<rect id="r" x="10" y="10" width="40" height="30" fill="url(#g)"/><g id="n"><use href="#r"/></g></defs>`
	render := func(body string) []byte {
		t.Helper()
		m, _, err := Render(context.Background(), []byte(head+body+"</svg>"), Options{})
		if err != nil {
			t.Fatalf("%s: %v", body, err)
		}
		return m.Pix
	}
	blank := render("")
	for _, effect := range []string{`filter="url(#f)"`, `mask="url(#m)"`, `clip-path="url(#c)"`} {
		want := render(`<g ` + effect + `><rect x="10" y="10" width="40" height="30" fill="url(#g)"/></g>`)
		if bytes.Equal(want, blank) {
			t.Fatalf("%s on the shape itself draws nothing", effect)
		}
		for _, href := range []string{"#r", "#n"} {
			if got := render(`<use href="` + href + `" ` + effect + `/>`); !bytes.Equal(got, want) {
				t.Errorf(`<use href=%q %s> differs from the shape with the effect (blank: %v)`, href, effect, bytes.Equal(got, blank))
			}
		}
	}
	// A cycle still ends.
	render(`<g id="x" filter="url(#f)"><use href="#x" filter="url(#f)"/><use href="#r"/></g>`)
}
