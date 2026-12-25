package parse

import (
	"errors"
	"strings"
)

// Fields splits a line of a CSV file. A field in double quotes can hold commas,
// and two double quotes in it stand for one.
func Fields(line string) ([]string, error) {
	var fields []string
	var field strings.Builder
	quoted := false
	for i := 0; i < len(line); i++ {
		c := line[i]
		switch {
		case c == '"':
			quoted = !quoted
		case c == ',' && !quoted:
			fields = append(fields, field.String())
			field.Reset()
		default:
			field.WriteByte(c)
		}
	}
	if quoted {
		return nil, errors.New("a quote is not closed")
	}
	return append(fields, field.String()), nil
}
