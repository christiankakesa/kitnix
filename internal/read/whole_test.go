// SPDX-License-Identifier: Apache-2.0

package read

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/christiankakesa/kitnix/internal/core"
)

// The bound of what a script gets whole counts the lines taken, not the file.
func TestReadFileRoom(t *testing.T) {
	p := filepath.Join(t.TempDir(), "a.txt")
	if err := os.WriteFile(p, []byte(strings.Repeat("0123456789\n", 100)), 0o644); err != nil {
		t.Fatal(err)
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
		f, err := readFile(p, "a.txt", c.rng, 1<<30, &room)
		var e *core.Error
		switch {
		case c.want < 0 && (!errors.As(err, &e) || e.Code != core.ExitLimit):
			t.Errorf("%s: error %v", c.name, err)
		case c.want >= 0 && (err != nil || len(f.Lines) != c.want):
			t.Errorf("%s: %v, error %v", c.name, f, err)
		}
	}
}
