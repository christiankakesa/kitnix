// SPDX-License-Identifier: Apache-2.0

package svg

import (
	"fmt"
	"strings"
	"testing"
)

func TestReplacedFont(t *testing.T) {
	for _, c := range []struct{ families, want string }{
		{"", ""},
		{"sans-serif", ""},
		{"Arial, Verdana", ""},
		{"'Times New Roman'", ""},
		{"Bahnschrift, Segoe UI, sans-serif", "Bahnschrift"},
		{` "Fira Code" , monospace`, "Fira Code"},
		{"Verdana", "Verdana"},
	} {
		if got := replacedFont(c.families); got != c.want {
			t.Errorf("replacedFont(%q) = %q, want %q", c.families, got, c.want)
		}
	}
}

func TestReplacedFontsAreNamed(t *testing.T) {
	draw := func(body string) *Report {
		t.Helper()
		_, rep, err := Render(t.Context(), []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="90" height="90">`+body+`</svg>`), Options{})
		if err != nil {
			t.Fatal(err)
		}
		return rep
	}
	rep := draw(`<defs><pattern id="p" width="1" height="1"><text font-family="Lobster">x</text></pattern></defs>` +
		`<rect width="9" height="9" fill="url(#p)"/><g font-family="Bahnschrift, sans-serif"><text y="20">a<tspan font-family="inherit">b</tspan></text></g>` +
		`<text y="40" font-family="Hidden" visibility="hidden">a</text><text y="40" font-family="Arial">a</text><text y="40" font-family="lobster">a</text>`)
	if want := map[string]string{"Bahnschrift": "sans", "Lobster": "serif"}; fmt.Sprint(rep.Fonts) != fmt.Sprint(want) {
		t.Errorf("fonts %v, want %v", rep.Fonts, want)
	}
	var many strings.Builder
	for i := range 7 {
		fmt.Fprintf(&many, `<text y="20" font-family="Font %d">a</text>`, i)
	}
	if got := describeNotes(draw(many.String())); !strings.Contains(got, `"Font 4" (as serif), 2 more`) || strings.Contains(got, "Font 5") {
		t.Errorf("note: %s", got)
	}
}
