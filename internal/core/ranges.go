// SPDX-License-Identifier: Apache-2.0

package core

import (
	"fmt"
	"strconv"
	"strings"
)

// ShownRanges is how many numbers or ranges a line for people has at most.
const ShownRanges = 20

// Ranges writes sorted numbers the way flags take them, "2,5:9". If there are
// more than most numbers and ranges, it says how many are left out; 0 is all.
func Ranges(ns []int, most int) string {
	var parts []string
	for i := 0; i < len(ns); {
		j := i
		for j+1 < len(ns) && ns[j+1] == ns[j]+1 {
			j++
		}
		if most > 0 && len(parts) == most {
			return strings.Join(parts, ",") + fmt.Sprintf(" and %d more", len(ns)-i)
		}
		s := strconv.Itoa(ns[i])
		if j > i {
			s += ":" + strconv.Itoa(ns[j])
		}
		parts = append(parts, s)
		i = j + 1
	}
	return strings.Join(parts, ",")
}
