// SPDX-License-Identifier: Apache-2.0

package query

import (
	"testing"

	"github.com/christiankakesa/kitnix/internal/core"
)

func FuzzDecode(f *testing.F) {
	for _, s := range []string{`{"a":[1,2.5,null]} {"b":1e400}`, "a: &x [1, .inf]\nb: *x\n---\n2: c\n", "a,a,a_2\n1,\"x\ny\",3,4\n\n", "x;y\n1;2\n", "c2\n,"} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		in := &core.Input{Cmd: CSVCommand()}
		_, _ = decodeJSON(in, data, "f")
		_, _ = decodeYAML(in, data, "f")
		d, err := decodeCSV(in, data, "f")
		if err != nil {
			return
		}
		rows, ok := d.values[0].([]any)
		if !ok {
			t.Fatalf("the table is a %T", d.values[0])
		}
		for _, c := range d.csv.cols {
			if n := len(c.Samples); c.Type == "string" && n != c.Distinct && (n != 3 || c.Distinct < 3) {
				t.Fatalf("column %q shows %q, neither all of %d values nor three", c.Name, c.Samples, c.Distinct)
			}
		}
		for i, r := range rows {
			if m, ok := r.(map[string]any); !ok || len(m) != len(d.columns) {
				t.Fatalf("row %d has %d values for the columns %q", i, len(m), d.columns)
			}
		}
	})
}
