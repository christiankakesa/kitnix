// SPDX-License-Identifier: Apache-2.0

package tree_test

import (
	"testing"

	"github.com/christiankakesa/kx/internal/app"
	"github.com/christiankakesa/kx/internal/testutil"
)

func TestGolden(t *testing.T) {
	dir := testutil.Sample(t)
	testutil.RunGolden(t, app.Registry(), dir, []testutil.Case{
		{Name: "default", Args: []string{"tree"}},
		{Name: "depth1", Args: []string{"tree", "--depth", "1"}},
		{Name: "deep", Args: []string{"tree", "-d", "5"}},
		{Name: "dirs", Args: []string{"tree", "--dirs", "-d", "5"}},
		{Name: "subdir", Args: []string{"tree", "util"}},
		{Name: "max_entries", Args: []string{"tree", "--max-entries", "3", "-d", "1"}},
		{Name: "hidden_noignore", Args: []string{"tree", "--hidden", "--no-ignore", "-d", "1"}},
		{Name: "paged", Args: []string{"tree", "--limit", "4"}},
		{Name: "file", Args: []string{"tree", "main.go"}},
		{Name: "missing", Args: []string{"tree", "nope"}},
		{Name: "json", Args: []string{"tree", "util", "--json", "-d", "1"}},
	}, nil)
}
