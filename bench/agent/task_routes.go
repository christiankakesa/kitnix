// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
)

// Control: read much code to answer one question. An agent's own tools for
// search and reading should do as well as kx here.

const routesPrompt = `This Go module is a web service. api/routes.go lists its routes. A handler or a function it calls, directly or through others, may change data with db.Exec, and may check the permission with auth.Require.

Find the routes that can change data without any check: the handler, or a function that it calls directly or indirectly, calls db.Exec, and neither the handler nor any function that it calls directly or indirectly calls auth.Require.

Write them to unchecked.txt, one per line, as in the list of routes: the method, a space and the path.`

var (
	routesThings = []string{"Basket", "Booking", "Coupon", "Driver", "Invoice", "Member", "Offer", "Payment", "Product", "Refund", "Review", "Ticket"}
	routesSteps  = []string{"Load", "Prepare", "Apply", "Record", "Finish"}
	routesVerbs  = []struct{ method, name, path string }{{"GET", "List", ""}, {"GET", "Show", "/{id}"}, {"POST", "Create", ""}, {"POST", "Close", "/{id}/close"}}
)

// routesFunc is a function of the package service. It calls only later ones,
// so there are no loops.
type routesFunc struct {
	thing, step   string
	calls         []int
	writes, check bool
}

func (f routesFunc) name() string { return f.step + f.thing }

type route struct {
	thing         string
	verb          int
	calls         []int
	writes, check bool
}

func (r route) line() string {
	v := routesVerbs[r.verb]
	return v.method + " /" + strings.ToLower(r.thing) + "s" + v.path
}

// site makes the service, the same each time.
func site() (rs []route, fs []routesFunc) {
	rng := rand.New(rand.NewSource(20261228))
	total := len(routesThings) * len(routesSteps)
	for i := range total {
		f := routesFunc{thing: routesThings[i%len(routesThings)], step: routesSteps[i/len(routesThings)]}
		f.writes, f.check = rng.Intn(5) == 0, rng.Intn(9) == 0
		later := total - i - 1
		for range rng.Intn(3) {
			if later > 0 {
				f.calls = append(f.calls, i+1+rng.Intn(later))
			}
		}
		fs = append(fs, f)
	}
	for i, thing := range routesThings {
		for v := range routesVerbs {
			r := route{thing: thing, verb: v, writes: rng.Intn(8) == 0, check: rng.Intn(4) == 0}
			r.calls = []int{i + len(routesThings)*rng.Intn(3)}
			if rng.Intn(2) == 0 {
				r.calls = append(r.calls, rng.Intn(total))
			}
			rs = append(rs, r)
		}
	}
	return rs, fs
}

func routesAnswer() []string {
	rs, fs := site()
	var lines []string
	for _, r := range rs {
		writes, check := r.writes, r.check
		todo, seen := r.calls, map[int]bool{}
		for len(todo) > 0 {
			i := todo[0]
			todo = todo[1:]
			if seen[i] {
				continue
			}
			seen[i] = true
			writes, check = writes || fs[i].writes, check || fs[i].check
			todo = append(todo[:len(todo):len(todo)], fs[i].calls...)
		}
		if writes && !check {
			lines = append(lines, r.line())
		}
	}
	return lines
}

func routesFiles() map[string]string {
	files := map[string]string{
		"go.mod": "module example.com/site\n\ngo 1.24\n",
		"auth/auth.go": `// Package auth knows who may do what.
package auth

import (
	"context"
	"errors"
)

// ErrDenied is returned when the caller lacks a permission.
var ErrDenied = errors.New("permission denied")

type key struct{}

// With returns a context with permissions.
func With(ctx context.Context, permissions ...string) context.Context {
	return context.WithValue(ctx, key{}, permissions)
}

// Require fails unless the caller has the permission.
func Require(ctx context.Context, permission string) error {
	have, _ := ctx.Value(key{}).([]string)
	for _, p := range have {
		if p == permission {
			return nil
		}
	}
	return ErrDenied
}
`,
		"db/db.go": `// Package db talks to the database.
package db

import "context"

// Query reads rows.
func Query(ctx context.Context, query string, args ...any) ([]string, error) {
	return nil, ctx.Err()
}

// Exec changes data.
func Exec(ctx context.Context, statement string, args ...any) error {
	return ctx.Err()
}
`,
	}
	rs, fs := site()

	var list strings.Builder
	list.WriteString("// Package api answers the requests.\npackage api\n\nimport \"net/http\"\n\n// Routes registers all handlers.\nfunc Routes(mux *http.ServeMux) {\n")
	for _, r := range rs {
		fmt.Fprintf(&list, "\tmux.HandleFunc(%q, %s%s)\n", r.line(), routesVerbs[r.verb].name, r.thing)
	}
	list.WriteString("}\n")
	files["api/routes.go"] = list.String()

	for i, thing := range routesThings {
		low := strings.ToLower(thing)
		var b strings.Builder
		for v := range routesVerbs {
			routesHandler(&b, rs[i*len(routesVerbs)+v], fs)
		}
		files["api/"+low+".go"] = "package api\n\nimport (\n\t\"fmt\"\n\t\"net/http\"\n\n" + routesImports(b.String()) + ")\n" + b.String()

		// The steps of a thing are in two files.
		for part, steps := range [][]int{{0, 1, 2}, {3, 4}} {
			b.Reset()
			for _, s := range steps {
				routesService(&b, fs[s*len(routesThings)+i], fs)
			}
			std := "\t\"context\"\n"
			if strings.Contains(b.String(), "fmt.") {
				std += "\t\"fmt\"\n"
			}
			own := routesImports(b.String())
			if own != "" {
				own = "\n" + own
			}
			files[fmt.Sprintf("service/%s%s.go", low, []string{"", "_after"}[part])] = "package service\n\nimport (\n" + std + own + ")\n" + b.String()
		}
	}
	return files
}

func routesImports(body string) string {
	s := ""
	for _, name := range []string{"auth", "db", "service"} {
		if strings.Contains(body, "\t"+name+".") || strings.Contains(body, " "+name+".") {
			s += "\t\"example.com/site/" + name + "\"\n"
		}
	}
	return s
}

func routesHandler(b *strings.Builder, r route, fs []routesFunc) {
	v, low := routesVerbs[r.verb], strings.ToLower(r.thing)
	fmt.Fprintf(b, "\n// %s%s answers %s.\nfunc %[1]s%[2]s(w http.ResponseWriter, r *http.Request) {\n\tctx, id := r.Context(), r.PathValue(\"id\")\n", v.name, r.thing, r.line())
	fail := "\t\thttp.Error(w, err.Error(), http.Status%s)\n\t\treturn\n\t}\n"
	if r.check {
		fmt.Fprintf(b, "\tif err := auth.Require(ctx, %q); err != nil {\n"+fail, low+"."+strings.ToLower(v.name), "Forbidden")
	}
	for _, c := range r.calls {
		fmt.Fprintf(b, "\tif err := service.%s(ctx, id); err != nil {\n"+fail, fs[c].name(), "InternalServerError")
	}
	if r.writes {
		fmt.Fprintf(b, "\tif err := db.Exec(ctx, \"UPDATE %ss SET seen = now() WHERE id = $1\", id); err != nil {\n"+fail, low, "InternalServerError")
	}
	fmt.Fprintf(b, "\tfmt.Fprintf(w, \"%s %%s: done\\n\", id)\n}\n", low)
}

func routesService(b *strings.Builder, f routesFunc, fs []routesFunc) {
	low := strings.ToLower(f.thing)
	fmt.Fprintf(b, "\n// %s is the step %q for the %s with this ID.\nfunc %[1]s(ctx context.Context, id string) error {\n", f.name(), strings.ToLower(f.step), low)
	if f.check {
		fmt.Fprintf(b, "\tif err := auth.Require(ctx, %q); err != nil {\n\t\treturn err\n\t}\n", low+"."+strings.ToLower(f.step))
	}
	fmt.Fprintf(b, "\trows, err := db.Query(ctx, \"SELECT name FROM %ss WHERE id = $1\", id)\n\tif err != nil {\n\t\treturn fmt.Errorf(\"%s %%s: %%w\", id, err)\n\t}\n", low, low)
	b.WriteString("\tif len(rows) > 1 {\n\t\treturn fmt.Errorf(\"%d rows for %s\", len(rows), id)\n\t}\n")
	if f.writes {
		fmt.Fprintf(b, "\tif err := db.Exec(ctx, \"INSERT INTO %s_log (id, step) VALUES ($1, $2)\", id, %q); err != nil {\n\t\treturn err\n\t}\n", low, strings.ToLower(f.step))
	}
	for _, c := range f.calls {
		fmt.Fprintf(b, "\tif err := %s(ctx, id); err != nil {\n\t\treturn err\n\t}\n", fs[c].name())
	}
	b.WriteString("\treturn nil\n}\n")
}

func routesSetup(_ context.Context, dir string) error { return writeFiles(dir, routesFiles()) }

func routesCheck(_ context.Context, dir string) error {
	b, err := os.ReadFile(filepath.Join(dir, "unchecked.txt"))
	if err != nil {
		return err
	}
	var got []string
	for line := range strings.Lines(string(b)) {
		if line = strings.Join(strings.Fields(line), " "); line != "" {
			got = append(got, line)
		}
	}
	return sameSet(got, routesAnswer())
}
