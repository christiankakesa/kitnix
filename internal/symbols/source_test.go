// SPDX-License-Identifier: Apache-2.0

package symbols

import (
	"strings"
	"testing"
)

// All the definitions of a file can be on one line, which is then shortened
// once and not for each: 40,000 functions took 6 seconds.
func TestSignatureOnce(t *testing.T) {
	text := newSource([]byte("a() {\r\n" + strings.Repeat("é", 200) + " {\n"))
	for i, want := range []string{"", "a()", strings.Repeat("é", 160) + "…(+40 chars)", "", ""} {
		if got := text.signature(i); got != want {
			t.Errorf("line %d: got %q, want %q", i, got, want)
		}
	}
	if n := testing.AllocsPerRun(10, func() { text.signature(2) }); n != 0 {
		t.Errorf("a line asked for again is shortened again (%v allocations)", n)
	}
}
