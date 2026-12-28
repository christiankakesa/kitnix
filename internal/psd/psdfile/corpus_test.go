// SPDX-License-Identifier: Apache-2.0

package psdfile

import (
	"os"
	"path/filepath"
	"testing"
)

// TestCorpus merges all visible layers of real files and compares them with
// the finished picture that each file stores. They may differ only in files
// with something that NotDrawn names. KX_PSD_CORPUS is a glob.
func TestCorpus(t *testing.T) {
	glob := os.Getenv("KX_PSD_CORPUS")
	if glob == "" {
		t.Skip("KX_PSD_CORPUS is not set")
	}
	files, err := filepath.Glob(glob)
	if err != nil || len(files) == 0 {
		t.Fatalf("no files for %s: %v", glob, err)
	}
	read, same := 0, 0
	for _, name := range files {
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		short := filepath.Base(name)
		f, err := Parse(data)
		if err != nil {
			t.Logf("%s: %v", short, err)
			continue
		}
		if len(f.Layers) == 0 {
			continue
		}
		read++
		draw := map[*Layer]bool{}
		known := map[string]int{}
		var pick func(ls []*Layer)
		pick = func(ls []*Layer) {
			for _, l := range ls {
				if !l.Hidden {
					draw[l] = true
					for _, k := range l.NotDrawn() {
						known[k]++
					}
					pick(l.Layers)
				}
			}
		}
		pick(f.Layers)
		m, err := f.Merge(t.Context(), draw)
		if err != nil {
			t.Errorf("%s: %v", short, err)
			continue
		}
		s, err := f.Stored()
		if err != nil {
			t.Logf("%s: the finished picture: %v", short, err)
			continue
		}
		n, where := Differ(m, s)
		share := 100 * float64(n) / float64(f.Width*f.Height)
		switch {
		case share <= 0.01:
			same++
		case Blank(s):
			t.Logf("%s: no finished picture, only one colour", short)
		case len(known) > 0:
			t.Logf("%s: %.3f%% differ, in %v; not drawn: %v", short, share, where, known)
		default:
			t.Errorf("%s: %.3f%% differ, in %v, and nothing says why", short, share, where)
		}
	}
	t.Logf("%d of %d files are the same as the painting tool drew them", same, read)
}
