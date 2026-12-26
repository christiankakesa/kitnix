// SPDX-License-Identifier: Apache-2.0

package query

import (
	"errors"
	"path/filepath"
	"strings"

	"github.com/christiankakesa/kitnix/internal/core"
)

// Binding gives a query a value under a name.
type Binding struct {
	Name  string // without the $
	Value any    // any-ok: decoded JSON
}

// loadWith reads the files of --with, name=file each. The second result is the
// commands that show what is in them.
func loadWith(in *core.Input) ([]Binding, []string, error) {
	const next = "use --with name=file, then $name in the query"
	taken := map[string]bool{}
	for _, a := range in.Strings("arg") {
		name, _, _ := strings.Cut(a, "=")
		taken[strings.TrimPrefix(name, "$")] = true
	}
	var vars []Binding
	var shapes []string
	for _, w := range in.Strings("with") {
		name, file, _ := strings.Cut(w, "=")
		name = strings.TrimPrefix(name, "$")
		switch {
		case !identKey.MatchString(name) || file == "":
			return nil, nil, core.UsageErr(next, "bad --with %q", w)
		case file == "-":
			return nil, nil, core.UsageErr("save it to a file first, with .json, .yaml or .csv at the end of its name", "--with does not read stdin")
		case taken[name]:
			return nil, nil, core.UsageErr("give each value a name of its own", "$%s is bound twice", name)
		}
		taken[name] = true
		v, cmd, err := loadValue(in, file)
		if err != nil {
			return nil, nil, err
		}
		vars = append(vars, Binding{Name: name, Value: v})
		shapes = append(shapes, "kx "+cmd+" "+core.Quote(file))
	}
	return vars, shapes, nil
}

// loadValue reads a file as the end of its name says, or else as JSON: the rows
// of a CSV file, the value of a JSON or YAML file, or an array when it has
// several. The second result is the kx command for the format.
func loadValue(in *core.Input, file string) (any, string, error) {
	data, err := readInput(in, file)
	if err != nil {
		return nil, "", err
	}
	cmd, lines, known := "json", false, true
	var d *doc
	switch strings.ToLower(filepath.Ext(file)) {
	case ".csv", ".tsv":
		cmd = "csv"
		d, err = readCSV(data, file, 0, false)
	case ".yaml", ".yml":
		cmd = "yaml"
		d, err = decodeYAML(in, data, file)
	case ".jsonl", ".ndjson":
		lines = true // an array, also when there is one line
		d, err = decodeJSON(in, data, file)
	default:
		known = strings.EqualFold(filepath.Ext(file), ".json")
		d, err = decodeJSON(in, data, file)
	}
	if err != nil {
		var e *core.Error
		if !known && errors.As(err, &e) {
			e.Msg += "; --with reads a file as CSV or YAML when its name ends in .csv, .tsv, .yaml or .yml"
		}
		return nil, "", err
	}
	if len(d.values) == 1 && !lines {
		return d.values[0], cmd, nil
	}
	return d.values, cmd, nil
}
