// SPDX-License-Identifier: Apache-2.0

package query

import (
	"bytes"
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

// bound splits name=file, as --with and --rawfile have it.
func bound(arg string) (name, file string) {
	name, file, _ = strings.Cut(arg, "=")
	return strings.TrimPrefix(name, "$"), file
}

// Files are the files of --with or --rawfile, for Command.Access: name=file each. A value
// without a file is left out, as the call is refused for it.
func Files(values []string) (files []string) {
	for _, v := range values {
		if _, file := bound(v); file != "" {
			files = append(files, file)
		}
	}
	return files
}

// withFiles is what the files of --with, name=file each, give a query.
type withFiles struct {
	vars    []Binding
	columns []string // of the CSV files
	shapes  []string // commands that show what is in the files
}

// loadWith reads the files of --with. The main file, of used bytes, counts
// towards their limit.
func loadWith(in *core.Input, used int64) (*withFiles, error) {
	taken := map[string]bool{}
	for _, a := range in.Strings("arg") {
		if name, _, ok := strings.Cut(a, "="); ok { // compile reports the others
			taken[strings.TrimPrefix(name, "$")] = true
		}
	}
	w := &withFiles{}
	for _, arg := range in.Strings("with") {
		name, file := bound(arg)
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
		if used += int64(len(data)); used > maxInput {
			return nil, core.Errf(core.ExitLimit, "extract the part you need first, e.g. with kx csv or kx json and a query",
				"with %s, the files of the query are larger than %s together", file, fsx.HumanSize(maxInput))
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
	if !known && err == nil && looseValues(d.values, data) {
		err = core.Errf(core.ExitPrecondition, "", "%s does not have one JSON value per line", file)
	}
	if err != nil {
		var e *core.Error
		if !known && errors.As(err, &e) {
			e.Msg += "; the end of its name does not tell another format"
			e.Next = "copy it to a name that does: .yaml, or for a table or a list of texts .csv or .tsv, with a header line; .jsonl only if every line is JSON"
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

// looseValues reports whether data looks like a table of numbers: it has plain
// values, and not one value per line as a list or JSON lines have.
func looseValues(values []any, data []byte) bool {
	lines := 0
	for line := range bytes.Lines(data) {
		if len(bytes.TrimSpace(line)) > 0 {
			lines++
		}
	}
	if len(values) < 2 || len(values) == lines {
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
