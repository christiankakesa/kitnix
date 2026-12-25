// SPDX-License-Identifier: Apache-2.0

package fsx_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/christiankakesa/kitnix/internal/fsx"
)

// A glob with a "/" may be written from the searched folder or as the paths
// are printed.
func TestGlobsMatch(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, root, rel string
		globs           []string
		want            bool
	}{
		{"Match_exclude_from_folder_excludes", "tools", "a/b/x.go", []string{"!a/b/**"}, false},
		{"Match_exclude_as_printed_excludes", "tools", "a/b/x.go", []string{"!tools/a/b/**"}, false},
		{"Match_exclude_dot_root_excludes", "./tools", "a/b/x.go", []string{"!tools/a/b/**"}, false},
		{"Match_exclude_dot_glob_excludes", "tools/", "a/b/x.go", []string{"!./tools/a/b/**"}, false},
		{"Match_exclude_current_folder_excludes", ".", "tools/a/x.go", []string{"!tools/a/**"}, false},
		{"Match_exclude_parent_folder_excludes", "../tools", "a/x.go", []string{"!../tools/a/**"}, false},
		{"Match_exclude_absolute_excludes", "/w/tools", "a/x.go", []string{"!/w/tools/a/**"}, false},
		{"Match_exclude_other_folder_selects", "tools", "a/x.go", []string{"!tools/b/**"}, true},
		{"Match_exclude_name_of_root_selects", "vendor", "a/x.go", []string{"!vendor"}, true},
		{"Match_exclude_name_below_excludes", "src", "vendor/a/x.go", []string{"!vendor"}, false},
		{"Match_include_as_printed_selects", "tools", "a/x.go", []string{"tools/a/*.go"}, true},
		{"Match_include_from_folder_selects", "tools", "a/x.go", []string{"a/*.go"}, true},
		{"Match_include_other_folder_refuses", "tools", "a/x.go", []string{"tools/b/*.go"}, false},
		// With src/src, a glob for the inner folder fits the outer one, too.
		{"Match_include_root_name_selects_all", "src", "x.go", []string{"src/**"}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			g, bad := fsx.ParseGlobs(tt.globs)
			if g == nil {
				t.Fatalf("bad glob %q", bad)
			}
			if got := g.Match(tt.rel, fsx.Display(tt.root, tt.rel)); got != tt.want {
				t.Errorf("%q in %s with %q = %v, want %v", tt.rel, tt.root, tt.globs, got, tt.want)
			}
		})
	}
}

func TestGlobsHint(t *testing.T) {
	t.Parallel()
	files := []string{"lib_fmt.go", "lib_log.go", "lib_log_slog.go", "main.go", "README.md", "web/app_test.ts"}
	for i := range 20 {
		files = append(files, fmt.Sprintf("gen/table%02d.go", i))
	}
	tests := []struct {
		name  string
		globs []string
		want  string // after "similar: "; "" = no similar names
	}{
		{"Hint_missing_word_names_file", []string{"lib_slog*"}, "x/lib_log_slog.go, x/lib_log.go"},
		{"Hint_swapped_letters_names_file", []string{"lib_solg.go"}, "x/lib_log_slog.go"},
		{"Hint_other_case_names_file", []string{"Readme.txt"}, "x/README.md"},
		{"Hint_wrong_folder_names_file", []string{"cmd/main.go"}, "x/main.go"},
		{"Hint_wrong_extension_names_file", []string{"*_test.js"}, "x/web/app_test.ts"},
		{"Hint_many_names_three", []string{"tables*"}, "x/gen/table00.go, x/gen/table01.go, x/gen/table02.go"},
		{"Hint_extension_only_names_none", []string{"*.js"}, ""},
		{"Hint_nothing_similar_names_none", []string{"zebra*"}, ""},
		{"Hint_excluded_file_not_named", []string{"main*", "!main*"}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			g, bad := fsx.ParseGlobs(tt.globs)
			if g == nil {
				t.Fatalf("bad glob %q", bad)
			}
			// Twice, as when a folder is given twice: a name is there once.
			for _, f := range append(slices.Clone(files), files...) {
				if g.Match(f, fsx.Display("x", f)) {
					t.Fatalf("%q selects %s", tt.globs, f)
				}
			}
			if _, got, _ := strings.Cut(g.Hint(), "\nsimilar: "); got != tt.want {
				t.Errorf("%q: similar %q, want %q, in: %s", tt.globs, got, tt.want, g.Hint())
			}
		})
	}
}
