package parse

import (
	"fmt"
	"strconv"
	"strings"
)

// Date checks a date of the form 2024-12-31 (Gregorian calendar) and returns it.
func Date(s string) (string, error) {
	parts := strings.Split(s, "-")
	if len(s) != 10 || len(parts) != 3 {
		return "", fmt.Errorf("bad date %q", s)
	}
	var n [3]int
	for i, p := range parts {
		v, err := strconv.Atoi(p)
		if err != nil {
			return "", fmt.Errorf("bad date %q", s)
		}
		n[i] = v
	}
	if n[1] < 1 || n[1] > 12 || n[2] < 1 || n[2] > days(n[0], n[1]) {
		return "", fmt.Errorf("no such day: %q", s)
	}
	return s, nil
}

// days is the number of days of a month.
func days(y, month int) int {
	switch month {
	case 4, 6, 9, 11:
		return 30
	case 2:
		if y%4 == 0 && y%100 != 0 {
			return 29
		}
		return 28
	}
	return 31
}
