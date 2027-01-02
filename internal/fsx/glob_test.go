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
		// ** does not find its folders above the searched one.
		{"Match_exclude_above_absolute_selects", "/w/build/app", "src/x.go", []string{"!**/build/**"}, true},
		{"Match_exclude_above_relative_selects", "build/app", "src/x.go", []string{"!**/build/**"}, true},
		{"Match_exclude_above_parent_selects", "../build/app", "src/x.go", []string{"!**/build/**"}, true},
		{"Match_exclude_deep_root_itself_selects", "build", "src/x.go", []string{"!**/build/**"}, true},
		{"Match_exclude_above_braces_selects", "/w/build/app", "src/x.go", []string{"!{**/build/**,**/dist/**}"}, true},
		{"Match_exclude_above_after_start_selects", "/w/build/app", "src/x.go", []string{"!/w/**/build/**"}, true},
		{"Match_exclude_above_after_slash_selects", "/w/build/app", "src/x.go", []string{"!/**/build/**"}, true},
		{"Match_exclude_deep_below_excludes", "/w/build/app", "src/build/x.go", []string{"!**/build/**"}, false},
		{"Match_exclude_deep_first_below_excludes", "/w/build/app", "build/x.go", []string{"!**/build/**"}, false},
		{"Match_exclude_deep_after_start_excludes", "/w/build/app", "src/gen/x.go", []string{"!/w/**/gen/**"}, false},
		{"Match_exclude_deep_after_slash_excludes", "/w/build/app", "src/gen/x.go", []string{"!/**/gen/**"}, false},
		{"Match_include_above_absolute_refuses", "/w/build/app", "src/x.go", []string{"**/build/**"}, false},
		{"Match_include_above_relative_refuses", "build/app", "src/x.go", []string{"**/build/**/*.go"}, false},
		{"Match_include_deep_below_selects", "/w/build/app", "build/x.go", []string{"**/build/**"}, true},
		// The start of the printed path can have wildcards, too.
		{"Match_include_start_above_root_selects", "src/app", "x.go", []string{"src/**"}, true},
		{"Match_exclude_star_for_root_excludes", "src/app", "old/x.go", []string{"!src/*/old/**"}, false},
		{"Match_exclude_star_other_folder_selects", "src/app", "x.go", []string{"!src/*/old/**"}, true},
		{"Match_exclude_deep_from_above_excludes", "src/app", "a/gen/x.go", []string{"!src/**/gen/**"}, false},
		{"Match_exclude_braces_for_root_excludes", "cmd", "gen/x.go", []string{"!{cmd,internal}/gen/**"}, false},
		{"Match_include_braces_with_slash_selects", "src/app", "a/x.go", []string{"{src/app,lib}/**"}, true},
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

// Leave may keep a directory in vain, but never leaves one out of which Match takes a file.
func TestGlobsLeave(t *testing.T) {
	plain := []string{"", "*.yml", "**/*.yml", ".ci/**", "p/.ci/**", "p/**", "**/.ci/x/*", "sub/*", "./**", "{.ci,sub}/**", `\.ci/**`, "?ci/*/*", "p/*/a.md"}
	bad := []string{"", "!.ci", "!.ci/", "!.ci/*", "!.ci/*/*", "!.ci/**", "!**/.ci/**", "!**/.ci/*", "!p/.ci/**", "!p/**", "!**/[!a]*", "!**/a*", "!.ci/**/*",
		"!*", "!.*", "!?", "!*-*", "!*.*", "!x", "!sub", "!sub/**", "!{.ci,sub}/**", "!.ci/{x,y}/**", "!**"}
	dirs := []string{".ci", "sub/.ci"}
	below := []string{"a.md", "-", "b-c.yml", "x/a.md", "x/w.yml", "y/b", "x/y/z/w.yml", "x/y/z/a", ".more/a.md"}
	kept, out := 0, 0
	for _, one := range plain {
		for i, two := range bad {
			for _, three := range bad[i:] {
				globs := slices.DeleteFunc([]string{one, two, three}, func(g string) bool { return g == "" })
				g, wrong := fsx.ParseGlobs(globs)
				if wrong != "" {
					t.Fatalf("bad glob %s", wrong)
				}
				for _, dir := range dirs {
					if g.Leave(dir, "p/"+dir, true) {
						kept++
						continue
					}
					out++
					for _, f := range below {
						if f = dir + "/" + f; g.Match(f, "p/"+f) {
							t.Errorf("%q leave out %s, but match %s", globs, dir, f)
						}
					}
				}
			}
		}
	}
	if kept < 1000 || out < 1000 {
		t.Errorf("%d directories kept and %d left out: too few to tell", kept, out)
	}
	for g, dir := range map[string]string{"!.ci": ".ci", "!.ci/**": ".ci", "!**/.ci/**": "sub/.ci", "!p/.ci/**": ".ci", "!.*": ".ci", "!**": ".ci",
		"!sub": "sub/.ci", "!sub/**": "sub/.ci", "sub/**": ".ci", "p/sub/*": ".ci"} { // no doubt
		if globs, _ := fsx.ParseGlobs([]string{g}); globs.Leave(dir, "p/"+dir, true) {
			t.Errorf("%s keeps %s", g, dir)
		}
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
