// SPDX-License-Identifier: Apache-2.0

package psd

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/christiankakesa/kitnix/internal/psd/psdfile"
)

// Every number up to the highest names a layer or a group, whatever the file
// holds. KX_PSD_CORPUS is a glob of PSD files, as in psdfile.
func TestChooseEveryNumber(t *testing.T) {
	glob := os.Getenv("KX_PSD_CORPUS")
	if glob == "" {
		t.Skip("KX_PSD_CORPUS is not set")
	}
	paths, err := filepath.Glob(glob)
	if err != nil || len(paths) == 0 {
		t.Fatalf("no files: %v", err)
	}
	files, tried := 0, 0
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		f, err := psdfile.Parse(data)
		if err != nil || len(f.Layers) == 0 {
			continue
		}
		most := 0
		f.Walk(func(l *psdfile.Layer, _ int) { most = max(most, l.Last) })
		files++
		for n := 1; n <= most; n++ {
			tried++
			_, _ = choose(f, []string{fmt.Sprint(n)}) //nolint:errcheck // a hidden or empty layer is an error; a panic is the bug
		}
		_, _ = choose(f, []string{fmt.Sprintf("1:%d", most)}) //nolint:errcheck // as above
	}
	t.Logf("%d numbers in %d files", tried, files)
}
