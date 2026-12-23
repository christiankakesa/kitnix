// SPDX-License-Identifier: Apache-2.0

package read

import "testing"

func FuzzParseRange(f *testing.F) {
	for _, s := range []string{"1:2", "5:", ":9", "-3:", "7", "13:+4", "99999999999999999999:"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		r, err := ParseRange(s)
		if err == nil && (r.Start < 0 || r.End < 0 || r.Last < 0 || r.End > 0 && r.End < r.Start) {
			t.Errorf("ParseRange(%q) = %+v", s, r)
		}
	})
}
