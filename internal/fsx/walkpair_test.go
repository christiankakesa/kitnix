// SPDX-License-Identifier: Apache-2.0

package fsx_test

import (
	"slices"
	"testing"

	"github.com/christiankakesa/kitnix/internal/fsx"
	"github.com/christiankakesa/kitnix/internal/testutil"
)

// Of a folder and itself, WalkPair visits what Walk does, in the same order.
func TestWalkPairItself(t *testing.T) {
	for _, root := range []string{testutil.Sample(t), testutil.RepoRoot()} {
		for _, all := range []bool{false, true} {
			var want, got []string
			if err := fsx.Walk(root, fsx.WalkOptions{Hidden: all, NoIgnore: all}, func(e fsx.Entry) error {
				want = append(want, e.Rel)
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			if err := fsx.WalkPair([2]string{root, root}, fsx.PairOptions{Hidden: all, NoIgnore: all}, func(p fsx.Pair) error {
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
