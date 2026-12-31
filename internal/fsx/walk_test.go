// SPDX-License-Identifier: Apache-2.0

package fsx_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/christiankakesa/kitnix/internal/fsx"
)

// A walk ends with its context, also between two files of one folder.
func TestWalkEndsWithItsContext(t *testing.T) {
	dir := t.TempDir()
	for _, f := range []string{"a/1", "a/2", "b/1", "c"} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, f)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, f), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	all := []string{"a", "a/1", "a/2", "b", "b/1", "c"}
	for name, walk := range map[string]func(context.Context, func(rel string) error) error{
		"Walk": func(ctx context.Context, fn func(string) error) error {
			return fsx.Walk(ctx, dir, fsx.WalkOptions{}, func(e fsx.Entry) error { return fn(e.Rel) })
		},
		"WalkPair": func(ctx context.Context, fn func(string) error) error {
			return fsx.WalkPair(ctx, [2]string{dir, dir}, fsx.PairOptions{}, func(p fsx.Pair) error { return fn(p.Rel) })
		},
	} {
		for n := range all {
			ctx, stop := context.WithCancel(t.Context())
			var seen []string
			err := walk(ctx, func(rel string) error {
				if seen = append(seen, rel); len(seen) == n+1 {
					stop()
				}
				return nil
			})
			// After the last one there is nothing to stop.
			if last := n == len(all)-1; len(seen) != n+1 || errors.Is(err, context.Canceled) == last {
				t.Errorf("%s stopped at %s: went on to %q, %v", name, all[n], seen, err)
			}
			stop()
		}
	}
}
