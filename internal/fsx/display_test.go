// SPDX-License-Identifier: Apache-2.0

package fsx

import "testing"

func TestDisplay(t *testing.T) {
	for _, c := range []struct{ root, rel, want string }{
		{"src", "a/b.go", "src/a/b.go"},
		{"./src/", "b.go", "src/b.go"},
		{"/", "b.go", "/b.go"},
		{"/src", "b.go", "/src/b.go"},
		{"C:/src", "b.go", "C:/src/b.go"},
		{"//server/share/dir/", "a/b.go", "//server/share/dir/a/b.go"},
		{"..", "a/b.go", "../a/b.go"},
		{"./../../src/", "b.go", "../../src/b.go"},
		{"link/..", "b.go", "link/../b.go"},
		{"../link/../dir/", "a/b.go", "../link/../dir/a/b.go"},
		{"a..b/..c", "b.go", "a..b/..c/b.go"},
	} {
		if got := Display(c.root, c.rel); got != c.want {
			t.Errorf("Display(%q, %q) = %q, want %q", c.root, c.rel, got, c.want)
		}
	}
}
