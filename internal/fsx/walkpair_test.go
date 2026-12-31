// SPDX-License-Identifier: Apache-2.0

package fsx_test

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"github.com/christiankakesa/kitnix/internal/fsx"
	"github.com/christiankakesa/kitnix/internal/testutil"
)

// Up from a link is another folder than the text says, also for what is below it.
func TestWalkPairUpFromALink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows goes by the text of a path")
	}
	dir := t.TempDir()
	for _, d := range []string{"ws/sub/wrong", "out/inner", "out/sub/right"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("../out/inner", filepath.Join(dir, "ws/link")); err != nil {
		t.Skip("no symbolic links here:", err)
	}
	var got []string
	if err := fsx.WalkPair(t.Context(), [2]string{dir + "/ws/link/..", filepath.Join(dir, "out")}, fsx.PairOptions{}, func(p fsx.Pair) error {
		got = append(got, p.Rel)
		return nil
	}); err != nil || !slices.Equal(got, []string{"inner", "sub", "sub/right"}) {
		t.Errorf("visited %q, %v", got, err)
	}
}

// Of a folder and itself, WalkPair visits what Walk does, in the same order.
func TestWalkPairItself(t *testing.T) {
	for _, root := range []string{testutil.Sample(t), testutil.RepoRoot()} {
		for _, all := range []bool{false, true} {
			var want, got []string
			if err := fsx.Walk(t.Context(), root, fsx.WalkOptions{Hidden: all, NoIgnore: all}, func(e fsx.Entry) error {
				want = append(want, e.Rel)
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			if err := fsx.WalkPair(t.Context(), [2]string{root, root}, fsx.PairOptions{Hidden: all, NoIgnore: all}, func(p fsx.Pair) error {
				if p.D[0] == nil || p.D[1] == nil {
					t.Errorf("%s: only on one side", p.Rel)
				}
				got = append(got, p.Rel)
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			if len(got) == 0 || !slices.Equal(got, want) {
				t.Errorf("%s, all %v: %d paths, want %d", root, all, len(got), len(want))
			}
		}
	}
}
