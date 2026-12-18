package util

import "strings"

// Reverse reverses s byte by byte.
func Reverse(s string) string {
	b := []byte(s)
	for i, j := 0, len(b)-1; i < j; i, j = i+1, j-1 {
		b[i], b[j] = b[j], b[i]
	}
	return string(b)
}

// Upper is strings.ToUpper.
func Upper(s string) string { return strings.ToUpper(s) }
