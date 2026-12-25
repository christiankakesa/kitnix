// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"fmt"
	"strconv"
	"strings"
)

// Code: replace a deprecated method in many files. The callers use it in eight
// ways, and what each returns must stay the same.

const callsPrompt = `In this Go module, the method Get of store.Store is deprecated. Replace every use of it with Find, then delete Get. What each caller returns must not change, whether the item exists or not.`

const (
	callsStore = `// Package store holds the items of the shop.
package store

import "errors"

// ErrNotFound is the only error of Find.
var ErrNotFound = errors.New("item not found")

// Item is something to sell.
type Item struct {
	ID    string
	Name  string
	Cents int
	Stock int
}

// Store holds items by their ID.
type Store struct {
	items map[string]Item
}

// New returns a store with these items.
func New(items ...Item) *Store {
	s := &Store{items: map[string]Item{}}
	for _, it := range items {
		s.items[it.ID] = it
	}
	return s
}
%s
// Find returns the item with this ID, or ErrNotFound.
func (s *Store) Find(id string) (Item, error) {
	it, ok := s.items[id]
	if !ok {
		return Item{}, ErrNotFound
	}
	return it, nil
}

// Len is the number of items.
func (s *Store) Len() int { return len(s.items) }
`
	callsGet = `
// Get returns the item with this ID, and whether there is one.
//
// Deprecated: use Find.
func (s *Store) Get(id string) (Item, bool) {
	it, ok := s.items[id]
	return it, ok
}
`
	callsCache = `// Package cache keeps texts that were made before.
package cache

// Cache holds texts by their key.
type Cache struct {
	texts map[string]string
}

// New returns a cache that knows the texts of the old catalogue.
func New() *Cache {
	return &Cache{texts: map[string]string{"old-1": "from the old catalogue"}}
}

// Get returns the text of a key, and whether there is one.
func (c *Cache) Get(key string) (string, bool) {
	text, ok := c.texts[key]
	return text, ok
}
`
)

type shopItem struct {
	id, name     string
	cents, stock int
}

var shopItems = []shopItem{{"a1", "Lamp", 2450, 12}, {"b2", "Desk", 18900, 0}, {"c3", "Chair", 7600, 3}}

// callsUses are the ways to use Get. LABEL stands for a text that is different
// in each function. want is what the function returns.
var callsUses = []struct {
	before, after string
	want          func(label, id string) string
}{
	{"\tif it, ok := s.Get(id); ok {\n\t\treturn \"LABEL: \" + it.Name\n\t}\n\treturn \"LABEL: none\"\n",
		"\tif it, err := s.Find(id); err == nil {\n\t\treturn \"LABEL: \" + it.Name\n\t}\n\treturn \"LABEL: none\"\n",
		func(label, id string) string {
			if it, ok := shopFind(id); ok {
				return label + ": " + it.name
			}
			return label + ": none"
		}},
	{"\tit, ok := s.Get(id)\n\tif !ok || it.Stock == 0 {\n\t\treturn \"LABEL is sold out\"\n\t}\n\treturn fmt.Sprintf(\"LABEL has %d of %s\", it.Stock, it.Name)\n",
		"\tit, err := s.Find(id)\n\tif err != nil || it.Stock == 0 {\n\t\treturn \"LABEL is sold out\"\n\t}\n\treturn fmt.Sprintf(\"LABEL has %d of %s\", it.Stock, it.Name)\n",
		func(label, id string) string {
			if it, ok := shopFind(id); ok && it.stock > 0 {
				return fmt.Sprintf("%s has %d of %s", label, it.stock, it.name)
			}
			return label + " is sold out"
		}},
	{"\tit, _ := s.Get(id)\n\treturn fmt.Sprintf(\"LABEL costs %d\", it.Cents)\n",
		"\tit, _ := s.Find(id)\n\treturn fmt.Sprintf(\"LABEL costs %d\", it.Cents)\n",
		func(label, id string) string {
			it, _ := shopFind(id)
			return fmt.Sprintf("%s costs %d", label, it.cents)
		}},
	{"\t_, ok := s.Get(id)\n\treturn fmt.Sprint(\"LABEL knows it: \", ok)\n",
		"\t_, err := s.Find(id)\n\treturn fmt.Sprint(\"LABEL knows it: \", err == nil)\n",
		func(label, id string) string {
			_, ok := shopFind(id)
			return fmt.Sprint(label, " knows it: ", ok)
		}},
	{"\ttotal, missing := 0, 0\n\tfor _, part := range strings.Split(id, \"+\") {\n\t\tit, ok := s.Get(part)\n\t\tif !ok {\n\t\t\tmissing++\n\t\t\tcontinue\n\t\t}\n\t\ttotal += it.Cents\n\t}\n\treturn fmt.Sprintf(\"LABEL: %d in all, %d missing\", total, missing)\n",
		"\ttotal, missing := 0, 0\n\tfor _, part := range strings.Split(id, \"+\") {\n\t\tit, err := s.Find(part)\n\t\tif err != nil {\n\t\t\tmissing++\n\t\t\tcontinue\n\t\t}\n\t\ttotal += it.Cents\n\t}\n\treturn fmt.Sprintf(\"LABEL: %d in all, %d missing\", total, missing)\n",
		func(label, id string) string {
			total, missing := 0, 0
			for _, part := range strings.Split(id, "+") {
				if it, ok := shopFind(part); ok {
					total += it.cents
				} else {
					missing++
				}
			}
			return fmt.Sprintf("%s: %d in all, %d missing", label, total, missing)
		}},
	{"\tlook := s.Get\n\tfor _, try := range []string{id, \"c3\"} {\n\t\tif it, found := look(try); found {\n\t\t\treturn \"LABEL offers \" + it.Name\n\t\t}\n\t}\n\treturn \"LABEL offers nothing\"\n",
		"\tlook := s.Find\n\tfor _, try := range []string{id, \"c3\"} {\n\t\tif it, err := look(try); err == nil {\n\t\t\treturn \"LABEL offers \" + it.Name\n\t\t}\n\t}\n\treturn \"LABEL offers nothing\"\n",
		func(label, id string) string {
			for _, try := range []string{id, "c3"} {
				if it, ok := shopFind(try); ok {
					return label + " offers " + it.name
				}
			}
			return label + " offers nothing"
		}},
	{"\ttext, ok := cache.New().Get(id)\n\tif !ok {\n\t\tvar it store.Item\n\t\tif it, ok = s.Get(id); ok {\n\t\t\ttext = it.Name\n\t\t}\n\t}\n\tif !ok {\n\t\treturn \"LABEL: unknown\"\n\t}\n\treturn \"LABEL: \" + text\n",
		"\ttext, ok := cache.New().Get(id)\n\tif !ok {\n\t\tit, err := s.Find(id)\n\t\tif ok = err == nil; ok {\n\t\t\ttext = it.Name\n\t\t}\n\t}\n\tif !ok {\n\t\treturn \"LABEL: unknown\"\n\t}\n\treturn \"LABEL: \" + text\n",
		func(label, id string) string {
			if id == "old-1" {
				return label + ": from the old catalogue"
			}
			if it, ok := shopFind(id); ok {
				return label + ": " + it.name
			}
			return label + ": unknown"
		}},
	{"\tswitch it, ok := s.Get(id); {\n\tcase !ok:\n\t\treturn \"LABEL: no such item\"\n\tcase it.Stock < 5:\n\t\treturn \"LABEL: order more of \" + it.Name\n\tdefault:\n\t\treturn \"LABEL: enough\"\n\t}\n",
		"\tswitch it, err := s.Find(id); {\n\tcase err != nil:\n\t\treturn \"LABEL: no such item\"\n\tcase it.Stock < 5:\n\t\treturn \"LABEL: order more of \" + it.Name\n\tdefault:\n\t\treturn \"LABEL: enough\"\n\t}\n",
		func(label, id string) string {
			it, ok := shopFind(id)
			switch {
			case !ok:
				return label + ": no such item"
			case it.stock < 5:
				return label + ": order more of " + it.name
			}
			return label + ": enough"
		}},
}

func shopFind(id string) (shopItem, bool) {
	for _, it := range shopItems {
		if it.id == id {
			return it, true
		}
	}
	return shopItem{}, false
}

var (
	callsPackages = []string{"basket", "billing", "catalogue", "reports", "search", "warehouse"}
	callsTopics   = []string{"Daily", "Export", "Label", "Notice"}
)

const callsPerFile = 2

// callsFunc is a function of the module: which use of Get it has, its package,
// file, name and label.
func callsFunc(p, f, k int) (use int, name, label string) {
	n := (p*len(callsTopics)+f)*callsPerFile + k
	name = callsTopics[f] + []string{"Line", "Summary"}[k]
	return (n*3 + p) % len(callsUses), name, callsPackages[p] + " " + strings.ToLower(callsTopics[f]) + " " + strconv.Itoa(k+1)
}

// callsFiles is the module; done is after the work.
func callsFiles(done bool) map[string]string {
	get := callsGet
	if done {
		get = ""
	}
	files := map[string]string{"store/store.go": fmt.Sprintf(callsStore, get)}
	if !done {
		files["go.mod"] = "module example.com/shop\n\ngo 1.24\n"
		files["cache/cache.go"] = callsCache
	}
	for p, pkg := range callsPackages {
		for f, topic := range callsTopics {
			var body strings.Builder
			for k := range callsPerFile {
				use, name, label := callsFunc(p, f, k)
				text := callsUses[use].before
				if done {
					text = callsUses[use].after
				}
				fmt.Fprintf(&body, "\n// %s is the text of the %s for an item.\nfunc %s(s *store.Store, id string) string {\n%s}\n",
					name, label, name, strings.ReplaceAll(text, "LABEL", label))
			}
			imports := ""
			for _, name := range []string{"fmt", "strings"} {
				if strings.Contains(body.String(), name+".") {
					imports += "\t\"" + name + "\"\n"
				}
			}
			if imports != "" {
				imports += "\n"
			}
			if strings.Contains(body.String(), "cache.") {
				imports += "\t\"example.com/shop/cache\"\n"
			}
			files[pkg+"/"+strings.ToLower(topic)+".go"] = "package " + pkg + "\n\nimport (\n" + imports + "\t\"example.com/shop/store\"\n)\n" + body.String()
		}
	}
	return files
}

// callsHidden is a test of what every function returns, and that Get is gone.
func callsHidden() string {
	var b strings.Builder
	b.WriteString("package hiddencheck\n\nimport (\n\t\"errors\"\n\t\"reflect\"\n\t\"testing\"\n\n\t\"example.com/shop/cache\"\n\t\"example.com/shop/store\"\n")
	for _, pkg := range callsPackages {
		fmt.Fprintf(&b, "\t\"example.com/shop/%s\"\n", pkg)
	}
	b.WriteString(")\n\nfunc TestHidden(t *testing.T) {\n\ts := store.New(")
	for _, it := range shopItems {
		fmt.Fprintf(&b, "store.Item{ID: %q, Name: %q, Cents: %d, Stock: %d}, ", it.id, it.name, it.cents, it.stock)
	}
	b.WriteString(`)
	for i := range reflect.TypeOf(s).NumMethod() {
		if m := reflect.TypeOf(s).Method(i); m.Name == "Get" || m.Type.String() == "func(*store.Store, string) (store.Item, bool)" {
			t.Errorf("Get is still there, as %s", m.Name)
		}
	}
	if it, err := s.Find("a1"); err != nil || it.Name != "Lamp" {
		t.Errorf("Find: %v, %v", it, err)
	}
	if _, err := s.Find("none"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("Find of nothing: %v", err)
	}
	if text, ok := cache.New().Get("old-1"); !ok || text == "" {
		t.Error("the cache has lost its text")
	}
	for _, c := range []struct {
		name string
		f    func(*store.Store, string) string
		id   string
		want string
	}{
`)
	for p, pkg := range callsPackages {
		for f := range callsTopics {
			for k := range callsPerFile {
				use, name, label := callsFunc(p, f, k)
				for _, id := range []string{"a1", "b2", "c3", "none", "a1+none+c3", "old-1", ""} {
					fmt.Fprintf(&b, "\t\t{%q, %s.%s, %q, %q},\n", pkg+"."+name, pkg, name, id, callsUses[use].want(label, id))
				}
			}
		}
	}
	b.WriteString("\t} {\n\t\tif got := c.f(s, c.id); got != c.want {\n\t\t\tt.Errorf(\"%s(%q) = %q, want %q\", c.name, c.id, got, c.want)\n\t\t}\n\t}\n}\n")
	return b.String()
}

func callsSetup(_ context.Context, dir string) error { return writeFiles(dir, callsFiles(false)) }

func callsCheck(ctx context.Context, dir string) error {
	if err := writeFiles(dir, map[string]string{hiddenTest: callsHidden()}); err != nil {
		return err
	}
	return goTest(ctx, dir)
}
