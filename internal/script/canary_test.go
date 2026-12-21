// SPDX-License-Identifier: Apache-2.0

package script

import (
	"context"
	"strings"
	"testing"

	"github.com/christiankakesa/kitnix/internal/core"
)

// TestYaegiBugsStillPresent runs the patterns probe refuses straight through
// the interpreter. When a yaegi upgrade fixes one, this fails: drop that
// check from probe and the README.
func TestYaegiBugsStillPresent(t *testing.T) {
	cases := map[string]string{
		"stale comma-ok in loop":    "package main\nimport \"fmt\"\nfunc main() {\n\tn := 0\n\tfor _, v := range []interface{}{\"x\", nil} {\n\t\te, _ := v.(string)\n\t\tif e == \"x\" {\n\t\t\tn++\n\t\t}\n\t}\n\tfmt.Println(n)\n}\n",
		"stale map lookup in loop":  "package main\nimport \"fmt\"\nfunc main() {\n\tm := map[string]string{\"a\": \"A\"}\n\tn := 0\n\tfor _, k := range []string{\"a\", \"b\"} {\n\t\te, _ := m[k]\n\t\tif e == \"A\" {\n\t\t\tn++\n\t\t}\n\t}\n\tfmt.Println(n)\n}\n",
		"assertion keeps old value": "package main\nimport \"fmt\"\nfunc main() {\n\tvar w interface{} = 4\n\tt := \"old\"\n\tt, _ = w.(string)\n\tfmt.Println(t == \"\")\n}\n",
		"multi-expression case":     "package main\nimport \"fmt\"\nfunc main() {\n\tn := 0\n\tfor _, s := range []string{\"a\", \"b\", \"c\"} {\n\t\tswitch {\n\t\tcase s == \"a\", s == \"b\":\n\t\tdefault:\n\t\t\tn++\n\t\t}\n\t}\n\tfmt.Println(n)\n}\n",
	}
	correct := map[string]string{"stale comma-ok in loop": "1", "stale map lookup in loop": "1", "assertion keeps old value": "true", "multi-expression case": "1"}
	for name, src := range cases {
		if probe(src) == nil {
			t.Errorf("%s: probe does not catch it", name)
		}
		_, out, _, err := evalOnce(context.Background(), core.NewRegistry(), t.TempDir(), src)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got := strings.TrimSpace(out.String()); got == correct[name] {
			t.Errorf("%s: yaegi now gives the right answer (%s): remove the probe check", name, got)
		}
	}
}
