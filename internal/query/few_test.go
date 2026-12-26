// SPDX-License-Identifier: Apache-2.0

package query

import (
	"slices"
	"strings"
	"testing"
)

func TestFew(t *testing.T) {
	seq := func(n int) []string {
		var s []string
		for i := range n {
			s = append(s, string(rune('a'+i)))
		}
		return s
	}
	twice := func(s ...string) []string { return append(slices.Clone(s), s...) }
	at30 := strings.Repeat("é", maxFewLen)
	end := func(s string) string { return strings.Repeat("é", maxFewLen-1) + s }
	for _, tt := range []struct {
		name     string
		in, want []string
	}{
		{"few_nothing_seen_returns_nil", nil, nil},
		{"few_no_repeat_returns_nil", seq(3), nil},
		{"few_one_repeat_returns_all_in_order", []string{"b", "a", "b"}, []string{"b", "a"}},
		{"few_empty_text_is_a_value", []string{"", "a", ""}, []string{"", "a"}},
		{"few_at_the_most_values_returns_all", twice(seq(maxFew)...), seq(maxFew)},
		{"few_one_value_more_returns_nil", twice(seq(maxFew + 1)...), nil},
		{"few_longest_value_counts_characters", twice(at30), []string{at30}},
		{"few_longer_value_returns_nil", twice("a", at30+"é"), nil},
		{"few_most_text_returns_all", twice(end("1"), end("2"), end("3"), end("4")), []string{end("1"), end("2"), end("3"), end("4")}},
		{"few_too_much_text_returns_nil", twice(end("1"), end("2"), end("3"), end("4"), "5"), nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var f few
			for _, s := range tt.in {
				f.add(s)
			}
			if got := f.all(); !slices.Equal(got, tt.want) {
				t.Errorf("all() = %q, want %q", got, tt.want)
			}
		})
	}
}
