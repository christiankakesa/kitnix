// SPDX-License-Identifier: Apache-2.0

package read

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/gate"
)

// The bound of what a script gets whole counts the lines taken, not the file.
func TestReadFileRoom(t *testing.T) {
	in := &core.Input{Dir: t.TempDir(), Gate: gate.Free(false)}
	if err := os.WriteFile(filepath.Join(in.Dir, "a.txt"), []byte(strings.Repeat("0123456789\n", 100)), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(in.Dir, "long.txt"), []byte(strings.Repeat(strings.Repeat("x", 100)+"\n", 3)), 0o644); err != nil {
		t.Fatal(err)
	}
	// A line that takes the place of another in the last lines is whole, or an
	// error: never cut.
	for room := 90; room < 260; room++ {
		for last := 1; last <= 2; last++ {
			left := room
			f, err := readFile(in, "long.txt", Range{Start: 1, Last: last}, 1<<30, &left)
			if fits := room >= last*(100+16); fits != (err == nil) {
				t.Errorf("room %d, last %d: error %v", room, last, err)
			}
			for i := 0; err == nil && i < len(f.Lines); i++ {
				if len(f.Lines[i]) != 100 {
					t.Errorf("room %d, last %d: a line of %d characters", room, last, len(f.Lines[i]))
				}
			}
		}
	}

	const line = 10 + 16
	for _, c := range []struct {
		name string
		rng  Range
		room int
		want int // lines; -1 = over the limit
	}{
		{"all, just enough", Range{Start: 1}, 100 * line, 100},
		{"all, one byte short", Range{Start: 1}, 100*line - 1, -1},
		{"a part of a file that is too large", Range{Start: 91}, 10 * line, 10},
		{"the last lines", Range{Start: 1, Last: 10}, 11 * line, 10},
	} {
		room := c.room
		f, err := readFile(in, "a.txt", c.rng, 1<<30, &room)
		var e *core.Error
		switch {
		case c.want < 0 && (!errors.As(err, &e) || e.Code != core.ExitLimit):
			t.Errorf("%s: error %v", c.name, err)
		case c.want >= 0 && (err != nil || len(f.Lines) != c.want):
			t.Errorf("%s: %v, error %v", c.name, f, err)
		}
	}
}
