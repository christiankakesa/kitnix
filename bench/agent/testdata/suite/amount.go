package parse

import (
	"fmt"
	"strconv"
	"strings"
)

// Amount reads an amount such as 12.00, -7.5 or 1,204.50 and returns cents. The
// decimal point and what follows it can be missing; there are at most two
// decimal places.
func Amount(s string) (int64, error) {
	text, negative := strings.CutPrefix(s, "-")
	whole, frac, _ := strings.Cut(strings.ReplaceAll(text, ",", ""), ".")
	units, err := strconv.ParseInt(whole, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("bad amount %q", s)
	}
	if frac == "" {
		frac = "00"
	}
	if len(frac) > 2 {
		return 0, fmt.Errorf("bad amount %q: more than two decimal places", s)
	}
	cents, err := strconv.ParseInt(frac, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("bad amount %q", s)
	}
	total := units*100 + cents
	if negative {
		total = -total
	}
	return total, nil
}
