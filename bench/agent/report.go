// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
)

// readRecords reads a runs.jsonl.
func readRecords(path string) ([]record, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var rs []record
	d := json.NewDecoder(bufio.NewReader(f))
	for d.More() {
		var r record
		if err := d.Decode(&r); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		rs = append(rs, r)
	}
	return rs, nil
}

// tables are the table of the full set and that of the pilot tasks, which kx
// was improved with: they must not be read as one.
func tables(rs []record) string {
	var full, pilot []record
	for _, r := range rs {
		if slices.ContainsFunc(pilotTasks, func(t task) bool { return t.name == r.Task }) {
			pilot = append(pilot, r)
		} else {
			full = append(full, r)
		}
	}
	switch {
	case len(pilot) == 0:
		return table(full)
	case len(full) == 0:
		return "Pilot tasks, which kx was improved with:\n\n" + table(pilot)
	}
	return table(full) + "\nPilot tasks, which kx was improved with:\n\n" + table(pilot)
}

// table is a Markdown table of the median of each task and variant, with the
// smallest and the largest value. Wrong runs count too: they cost as much.
func table(rs []record) string {
	type key struct{ task, variant string }
	var keys []key
	groups := map[key][]record{}
	for _, r := range rs {
		k := key{r.Task, r.Variant}
		if groups[k] == nil {
			keys = append(keys, k)
		}
		groups[k] = append(groups[k], r)
	}
	slices.SortStableFunc(keys, func(a, b key) int { return strings.Compare(a.task, b.task) })
	var b strings.Builder
	b.WriteString("| Task | kx | Right | Turns | Input | Cache write | Cache read | Output | Seconds | USD | kx calls |\n")
	b.WriteString("|---|---|---|---|---|---|---|---|---|---|---|\n")
	for _, k := range keys {
		g := groups[k]
		right := 0
		for _, r := range g {
			if r.OK {
				right++
			}
		}
		col := func(format string, f func(record) float64) string { return spread(g, format, f) }
		fmt.Fprintf(&b, "| %s | %s | %d of %d | %s | %s | %s | %s | %s | %s | %s | %s |\n", k.task, k.variant, right, len(g),
			col("%.0f", func(r record) float64 { return float64(r.Turns) }),
			col("%.0f", func(r record) float64 { return float64(r.Input) }),
			col("%.0f", func(r record) float64 { return float64(r.CacheWrite) }),
			col("%.0f", func(r record) float64 { return float64(r.CacheRead) }),
			col("%.0f", func(r record) float64 { return float64(r.Output) }),
			col("%.0f", func(r record) float64 { return r.Seconds }),
			col("%.3f", func(r record) float64 { return r.USD }),
			col("%.0f", func(r record) float64 { return float64(r.KXUsed) }))
	}
	return b.String()
}

// spread is "median (smallest–largest)", or one value when all are the same.
func spread(rs []record, format string, f func(record) float64) string {
	var v []float64
	for _, r := range rs {
		v = append(v, f(r))
	}
	slices.Sort(v)
	n := len(v)
	mid := (v[(n-1)/2] + v[n/2]) / 2
	s := func(x float64) string { return fmt.Sprintf(format, x) }
	if s(v[0]) == s(v[n-1]) {
		return s(mid)
	}
	return fmt.Sprintf("%s (%s–%s)", s(mid), s(v[0]), s(v[n-1]))
}
