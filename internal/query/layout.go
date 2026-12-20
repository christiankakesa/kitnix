// SPDX-License-Identifier: Apache-2.0

package query

import (
	"fmt"
	"sort"
	"strings"

	"github.com/itchyny/gojq"

	"github.com/christiankakesa/kitnix/internal/core"
)

// layout formats one result as JSON: on one line when it fits in width, else
// with one line per member, each member again on one line when it fits. The
// lines together are still valid JSON.
func layout(v any, width int) []string {
	return layoutAt(v, "", "", width)
}

// layoutAt lays out v behind indent and prefix (an object key, or nothing).
// Members are laid out first and joined only if short, so the work stays
// proportional to the size of v.
func layoutAt(v any, indent, prefix string, width int) []string {
	var open, end string
	var members [][]string
	inner := indent + "  "
	switch x := v.(type) {
	case map[string]any:
		open, end = "{", "}"
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys) // as gojq.Marshal does
		for _, k := range keys {
			members = append(members, layoutAt(x[k], inner, compact(k)+":", width))
		}
	case []any:
		open, end = "[", "]"
		for _, it := range x {
			members = append(members, layoutAt(it, inner, "", width))
		}
	default:
		return []string{indent + prefix + compact(v)}
	}
	if len(members) == 0 {
		return []string{indent + prefix + open + end}
	}
	if line, ok := join(members, len(inner), indent+prefix+open, end, width); ok {
		return []string{line}
	}
	out := []string{indent + prefix + open}
	for i, m := range members {
		if i < len(members)-1 {
			m[len(m)-1] += ","
		}
		out = append(out, m...)
	}
	return append(out, indent+end)
}

// join puts the members (each starting with skip bytes of indent) on one
// line, if every one is a single line and the result is not too long.
func join(members [][]string, skip int, open, end string, width int) (string, bool) {
	var b strings.Builder
	b.WriteString(open)
	for i, m := range members {
		if len(m) > 1 {
			return "", false
		}
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(m[0][skip:])
		if core.Clipped(b.String(), width) {
			return "", false
		}
	}
	b.WriteString(end)
	return b.String(), !core.Clipped(b.String(), width)
}

func compact(v any) string {
	b, err := gojq.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(b)
}
