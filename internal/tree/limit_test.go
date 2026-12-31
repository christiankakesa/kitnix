// SPDX-License-Identifier: Apache-2.0

package tree

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/gate"
)

// The limit of the walk is for all folders together, and a folder that was not
// read is never shown as empty.
func TestWalkLimit(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for d, n := range map[string]int{"a": 3, "b": 3, "c": 1, "none": 0} {
		if err := os.Mkdir(filepath.Join(dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
		for i := range n {
			if err := os.WriteFile(filepath.Join(dir, d, fmt.Sprintf("f%d", i)), nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	tests := []struct {
		name    string
		args    []string
		limit   int
		partial bool
		skipped string
	}{
		{"list_all_within_limit_is_whole", []string{"a", "b", "c"}, 7, false, ""},
		{"list_limit_inside_second_skips_third", []string{"a", "b", "c"}, 4, true, "c: not reached"},
		{"list_limit_at_end_of_first_skips_rest", []string{"a", "b", "c"}, 3, true, "b: not reached, c: not reached"},
		{"list_empty_folder_at_limit_is_listed", []string{"a", "none"}, 3, false, ""},
		{"list_one_folder_is_cut", []string{"a"}, 2, true, ""},
		{"list_same_folder_again_counts_as_walked", []string{"a", "a", "a"}, 6, true, "a: not reached"},
	}
	for _, tt := range tests {
		for _, glob := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s_glob_%v", tt.name, glob), func(t *testing.T) {
				t.Parallel()
				args := tt.args
				if glob {
					args = append([]string{"-g", "f*"}, args...)
				}
				in, err := core.ParseArgs(Command(), args)
				if err != nil {
					t.Fatal(err)
				}
				in.Dir, in.Gate = dir, gate.Free(false)
				res, err := list(t.Context(), in, tt.limit)
				if err != nil {
					t.Fatal(err)
				}
				if res.Truncated != tt.partial {
					t.Errorf("truncated %v, want %v", res.Truncated, tt.partial)
				}
				data, ok := res.Data.(map[string]any)
				if !ok {
					t.Fatalf("data is %T", res.Data)
				}
				skipped, _ := data["skipped"].([]string)
				if got := strings.Join(skipped, ", "); got != tt.skipped || data["partial"] != tt.partial {
					t.Errorf("skipped %q, partial %v; want %q, %v", got, data["partial"], tt.skipped, tt.partial)
				}
				if text := strings.Join(res.Lines, "\n"); strings.Contains(text, "b empty") || strings.Contains(text, "c empty") {
					t.Errorf("a folder that was not read is called empty:\n%s", text)
				}
			})
		}
	}
}
