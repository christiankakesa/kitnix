// SPDX-License-Identifier: Apache-2.0

package query

import (
	"slices"
	"unicode/utf8"
)

// Limits of a list of all values: past one of them, examples are shown.
const (
	maxFew     = 8   // values
	maxFewLen  = 30  // characters of one value
	maxFewText = 120 // characters of all of them
)

// few collects the different texts of a field while there are only a few, so
// that an outline can show all of them, e.g. the states an order can have.
type few struct {
	vals []string // in the order they were seen
	text int      // characters in vals
	n    int      // texts seen, equal ones too
	many bool     // past a limit: vals is empty
}

func (f *few) add(s string) {
	f.n++
	if f.many || slices.Contains(f.vals, s) {
		return
	}
	size := utf8.RuneCountInString(s)
	if len(f.vals) == maxFew || size > maxFewLen || f.text+size > maxFewText {
		f.many, f.vals = true, nil
		return
	}
	f.vals = append(f.vals, s)
	f.text += size
}

// all returns every value, or nil when they are too many or none was seen
// twice: names and ids in a short list are not a set to choose from.
func (f *few) all() []string {
	if len(f.vals) == f.n {
		return nil
	}
	return f.vals
}
