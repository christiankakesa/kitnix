// SPDX-License-Identifier: Apache-2.0

package core

import (
	"fmt"
	"unicode/utf8"
)

// smallBytes is the size up to which FitWidth shows an output whole.
const smallBytes = 4 << 10

// FitWidth returns the characters to show per line of an output the caller
// asked for precisely, such as a query's results or what a script printed.
// Unless --width is given, a small output is shown whole. If lines are
// clipped, longest is the --width that shows them, or 0 when no reasonable
// width does or the command has no such flag; clipped tells the two apart.
func FitWidth(in *Input, lines []string) (width, longest int, clipped bool) {
	width, hasWidth := MaxLineRunes, in.Cmd.Flag("width") != nil
	if hasWidth {
		width = in.Int("width")
	}
	size, most := 0, 0 // in bytes, as the cap on an output
	for _, l := range lines {
		size += len(l) + 1
		if Clipped(l, width) {
			longest = max(longest, utf8.RuneCountInString(l))
			most = max(most, len(l))
		}
	}
	switch {
	case longest == 0:
		return width, 0, false
	case size <= smallBytes && (!hasWidth || !in.IsSet("width")):
		return longest, 0, false
	case !hasWidth || most > MaxBytes/2:
		return width, 0, true
	}
	return width, longest, true
}

// Width reads the --width flag, which must be positive.
func (in *Input) Width() (int, error) {
	w := in.Int("width")
	if w < 1 {
		return 0, UsageErr("use --width 1 or more", "--width must be positive")
	}
	return w, nil
}

// WidthHint says that lines are clipped and which --width shows them.
func WidthHint(longest int) string {
	return fmt.Sprintf("hint: long lines are clipped; --width %d shows them whole", longest)
}
