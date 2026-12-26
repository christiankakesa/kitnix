// SPDX-License-Identifier: Apache-2.0

package query

import (
	"errors"
	"path/filepath"
	"strings"

	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/fsx"
)

// Binding gives a query a value under a name.
type Binding struct {
	Name  string // without the $
	Value any    // any-ok: decoded JSON
}

// withFiles is what the files of --with, name=file each, give a query.
type withFiles struct {
	vars    []Binding
	columns []string // of the CSV files
	shapes  []string // commands that show what is in the files
}

// loadWith reads the files of --with, up to left bytes together.
func loadWith(in *core.Input, left int64) (*withFiles, error) {
	taken := map[string]bool{}
	for _, a := range in.Strings("arg") {
		if name, _, ok := strings.Cut(a, "="); ok { // compile reports the others
			taken[strings.TrimPrefix(name, "$")] = true
		}
	}
	w := &withFiles{}
	for _, arg := range in.Strings("with") {
		name, file, _ := strings.Cut(arg, "=")
		name = strings.TrimPrefix(name, "$")
		switch {
		case file == "":
			return nil, core.UsageErr("use --with name=file, then $name in the query", "bad --with %q: no file", arg)
		case !identKey.MatchString(name):
			return nil, core.UsageErr("use a name of letters, digits and _ that does not start with a digit", "bad --with %q: $%s cannot be a name in a query", arg, name)
		case file == "-":
			return nil, core.UsageErr("save it to a file first, with .json, .yaml or .csv at the end of its name", "--with does not read stdin")
		case taken[name]:
			return nil, core.UsageErr("give each value a name of its own", "$%s is bound twice", name)
		}
		taken[name] = true
		data, err := readInput(in, file)
		if err != nil {
			return nil, err
		}
		if left -= int64(len(data)); left < 0 {
			return nil, core.Errf(core.ExitLimit, "extract the part you need first, e.g. with kx csv or kx json and a query",
				"the files of the query are larger than %s together", fsx.HumanSize(MaxInput))
		}
		if err := w.add(in, name, file, data); err != nil {
			return nil, err
		}
	}
	return w, nil
}

// add decodes a file as the end of its name says, or else as JSON: the rows of
// a CSV file, the value of a JSON or YAML file, or an array when it has several.
func (w *withFiles) add(in *core.Input, name, file string, data []byte) error {
	cmd, lines, known := "json", false, true
	dec := decodeJSON
	switch strings.ToLower(filepath.Ext(file)) {
	case ".csv", ".tsv", ".tab":
		cmd = "csv"
		// Not decodeCSV: the flags in the input are for the main file.
		dec = func(_ *core.Input, data []byte, name string) (*doc, error) { return readCSV(data, name, 0, false) }
	case ".yaml", ".yml":
		cmd, dec = "yaml", decodeYAML
	case ".jsonl", ".ndjson":
		lines = true // an array, also when there is one line
	case ".json":
	default:
		known = false
	}
	d, err := dec(in, data, file)
	if !known && err == nil && looseValues(d.values) {
		err = core.Errf(core.ExitPrecondition, "", "%s has several values that are not JSON lines", file)
	}
	if err != nil {
		var e *core.Error
		if !known && errors.As(err, &e) {
			e.Msg += "; the end of its name does not tell another format"
			e.Next = "if it is not JSON, copy it to a name that ends in .csv, .tsv or .yaml"
		}
		return err
	}
	var v any = d.values
	if len(d.values) == 1 && !lines {
		v = d.values[0]
	}
	w.vars = append(w.vars, Binding{Name: name, Value: v})
	w.columns = append(w.columns, d.columns...)
	w.shapes = append(w.shapes, "kx "+cmd+" "+core.Quote(file))
	return nil
}

// looseValues reports whether there are several values that are not all objects
// or arrays. JSON lines rarely look like that; a table of numbers does.
func looseValues(values []any) bool {
	if len(values) < 2 {
		return false
	}
	for _, v := range values {
		switch v.(type) {
		case map[string]any, []any:
		default:
			return true
		}
	}
	return false
}
