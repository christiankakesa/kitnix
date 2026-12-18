// SPDX-License-Identifier: Apache-2.0

// Command bench measures kx startup time and compares kx with the Python
// script an agent would typically write, on five common tasks. For each task
// it reports the median wall time and the output size (bytes ≈ 4 × tokens).
//
//	go run ./bench -kx ./kx
//
// Python is needed only here, never by kx itself.
package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type task struct {
	name   string
	kx     []string
	python []string
	reset  func() // restores state before each run (edit)
}

func main() {
	kx := flag.String("kx", "./kx", "kx binary")
	py := flag.String("python", "python3", "python interpreter")
	runs := flag.Int("n", 20, "runs per measurement")
	flag.Parse()
	kxPath, err := filepath.Abs(*kx)
	check(err)
	root, err := os.Getwd()
	check(err)
	pyDir := filepath.Join(root, "bench", "python")

	fmt.Printf("startup (median of %d)\n", *runs*5)
	base := median(*runs*5, func() { run(kxPath, "help") })
	pyBase := median(*runs*5, func() { run(*py, "-I", "-c", "pass") })
	fmt.Printf("  kx help        %7.2f ms\n  python3 -c pass %6.2f ms\n\n", ms(base), ms(pyBase))

	tmp, err := os.MkdirTemp("", "kx-bench-")
	check(err)
	defer func() { _ = os.RemoveAll(tmp) }()
	target := filepath.Join(tmp, "edit.go")
	src, err := os.ReadFile(filepath.Join(root, "internal", "edit", "edit.go"))
	check(err)
	reset := func() { check(os.WriteFile(target, src, 0o644)) }
	gen := "for i in range(5000): print('line', i)"

	tasks := []task{
		{"read lines 40-80", []string{"read", "internal/search/search.go", "--lines", "40:80"},
			[]string{filepath.Join(pyDir, "read_range.py"), "internal/search/search.go", "40", "80"}, nil},
		{"regex search *.go", []string{"search", `func \w+\(`, "-g", "*.go"},
			[]string{filepath.Join(pyDir, "search.py"), `func \w+\(`, ".", "*.go"}, nil},
		{"tree depth 2", []string{"tree", "--depth", "2"},
			[]string{filepath.Join(pyDir, "tree.py"), ".", "2"}, nil},
		{"unique edit", []string{"edit", target, "--old", "func fmtLines(", "--new", "func formatLines("},
			[]string{filepath.Join(pyDir, "edit.py"), target, "func fmtLines(", "func formatLines("}, reset},
		{"run, 5000 lines", append([]string{"run", "--"}, *py, "-c", gen),
			[]string{filepath.Join(pyDir, "run_trunc.py"), *py, "-c", gen}, nil},
	}
	fmt.Printf("%-18s %9s %9s %8s %9s %9s\n", "task", "kx ms", "py ms", "speedup", "kx bytes", "py bytes")
	for _, t := range tasks {
		var kxOut, pyOut []byte
		kd := median(*runs, func() {
			if t.reset != nil {
				t.reset()
			}
			kxOut = run(kxPath, t.kx...)
		})
		pd := median(*runs, func() {
			if t.reset != nil {
				t.reset()
			}
			pyOut = run(*py, append([]string{"-I"}, t.python...)...)
		})
		fmt.Printf("%-18s %9.2f %9.2f %7.1fx %9d %9d\n", t.name, ms(kd), ms(pd), float64(pd)/float64(kd), len(kxOut), len(pyOut))
	}
	fmt.Println("\nnotes: kx search and tree also apply .gitignore rules; the Python scripts only skip dot and VCS dirs.")
	fmt.Println("       output bytes include kx's summary and truncation lines; the Python search prints every match.")
}

func run(name string, args ...string) []byte {
	cmd := exec.Command(name, args...)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			check(fmt.Errorf("%s %s: %w", name, strings.Join(args, " "), err))
		}
	}
	return out.Bytes()
}

func median(n int, f func()) time.Duration {
	d := make([]time.Duration, n)
	for i := range d {
		start := time.Now()
		f()
		d[i] = time.Since(start)
	}
	sort.Slice(d, func(i, j int) bool { return d[i] < d[j] })
	return d[n/2]
}

func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }

func check(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "bench:", err)
		os.Exit(1)
	}
}
