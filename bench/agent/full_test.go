// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"io/fs"
	"maps"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"go.yaml.in/yaml/v4"
)

// These tests hold the full set to two rules. A right result is found right,
// however it was reached, and the likely wrong ones are not. And every answer
// can be found from the files alone, without kx and without what setup knows.

func needFFmpeg(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		if os.Getenv("KX_REQUIRE_FFMPEG") == "1" {
			t.Fatal("ffmpeg required here (KX_REQUIRE_FFMPEG=1)")
		}
		t.Skip("ffmpeg not installed")
	}
}

func full(t *testing.T, name string) task {
	t.Helper()
	i := slices.IndexFunc(fullTasks, func(tk task) bool { return tk.name == name })
	if i < 0 {
		t.Fatalf("no task %s", name)
	}
	return fullTasks[i]
}

// ready is a new folder with the files of a task.
func ready(t *testing.T, tk task) string {
	t.Helper()
	dir := t.TempDir()
	if err := tk.setup(t.Context(), dir); err != nil {
		t.Fatal(err)
	}
	return dir
}

// do carries out tool calls as Claude Code would.
func do(t *testing.T, dir string, calls []call) {
	t.Helper()
	for _, c := range calls {
		var in struct {
			Path    string `json:"file_path"`
			Content string `json:"content"`
			Command string `json:"command"`
		}
		if err := json.Unmarshal([]byte(c.input), &in); err != nil {
			t.Fatal(err)
		}
		switch c.name {
		case "Write":
			if err := writeFiles(dir, map[string]string{in.Path: in.Content}); err != nil {
				t.Fatal(err)
			}
		case "Bash":
			cmd := exec.CommandContext(t.Context(), "sh", "-c", in.Command)
			cmd.Dir = dir
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("%v: %s", err, out)
			}
		}
	}
}

func TestFullSet(t *testing.T) {
	t.Parallel()
	for _, tk := range fullTasks {
		t.Run(tk.name, func(t *testing.T) {
			t.Parallel()
			if tk.name == "slides" || tk.name == "photos" {
				needFFmpeg(t)
			}
			if tk.name == "photos" && runtime.GOOS == "windows" {
				t.Skip("its right result is a shell script")
			}
			dir := ready(t, tk)
			if err := tk.check(t.Context(), dir); err == nil {
				t.Error("the untouched folder is found right")
			}
			dir = ready(t, tk)
			do(t, dir, tk.right())
			if err := tk.check(t.Context(), dir); err != nil {
				t.Errorf("a right result: %v", err)
			}
		})
	}
}

// wrongs are results that an agent could stop at. Each is a right one, changed.
func TestFullSetRefuses(t *testing.T) {
	t.Parallel()
	replaced := func(files map[string]string, name, old, now string) map[string]string {
		s := strings.Replace(files[name], old, now, 1)
		if s == files[name] {
			t.Fatalf("%s: %q is not there", name, old)
		}
		files = maps.Clone(files)
		files[name] = s
		return files
	}
	without := func(files map[string]string, name string) map[string]string {
		files = maps.Clone(files)
		delete(files, name)
		return files
	}
	lines := func(s string) []string { return strings.SplitAfter(s, "\n") }
	csv, unchecked := lines(configsAnswer()), routesAnswer()
	ps, right := pauses(), map[string]string{"schedule.go": embedded("schedule/right.go")}
	moved := slices.Clone(ps)
	moved[3].end += 0.2
	late, other := slices.Clone(slides), slices.Clone(slides)
	late[4].frame += 7
	other[4].shape = "cross"
	cache := strings.Replace(callsCache, "Get(key string)", "Find(key string)", 1)
	renamed := callsFiles(false)
	for name, text := range renamed {
		if name != "cache/cache.go" {
			renamed[name] = strings.NewReplacer("s.Get", "s.Lookup", ") Get(", ") Lookup(").Replace(text)
		}
	}

	for _, c := range []struct {
		task, name string
		files      map[string]string
	}{
		{"calls", "one file is left", without(callsFiles(true), "reports/export.go")},
		{"calls", "Get is left", without(callsFiles(true), "store/store.go")},
		{"calls", "a condition is turned round", replaced(callsFiles(true), "basket/daily.go", "err == nil", "err != nil")},
		{"calls", "the cache was changed, too", map[string]string{"cache/cache.go": cache}},
		{"calls", "Get has another name", renamed},
		{"configs", "a row is missing", map[string]string{"problems.csv": strings.Join(slices.Delete(slices.Clone(csv), 3, 4), "")}},
		{"configs", "a row is there twice", map[string]string{"problems.csv": strings.Join(csv, "") + csv[2]}},
		{"configs", "another container", map[string]string{"problems.csv": strings.Join(csv, "") + "web,audit,proxy,no-limit\n"}},
		{"configs", "no header", map[string]string{"problems.csv": strings.Join(csv[1:], "")}},
		{"pauses", "one is missing", map[string]string{"pauses.csv": pausesCSV(ps[1:])}},
		{"pauses", "one ends late", map[string]string{"pauses.csv": pausesCSV(moved)}},
		{"pauses", "nothing found", map[string]string{"pauses.csv": pausesCSV(nil)}},
		{"routes", "one is missing", map[string]string{"unchecked.txt": strings.Join(unchecked[1:], "\n")}},
		{"routes", "one too many", map[string]string{"unchecked.txt": strings.Join(unchecked, "\n") + "\nGET /nothing"}},
		{"schedule", "a run at the end is left out", replaced(right, "schedule.go", "at <= to", "at < to || at == from")},
		{"schedule", "a week cannot be passed", replaced(right, "schedule.go", "a < 0 || b < 0", "a < 0 || b < a")},
		{"schedule", "the same time again", replaced(right, "schedule.go", "run.After(after)", "!run.Before(after)")},
		{"schedule", "it gives up after some weeks", replaced(right, "schedule.go", "\t\tif !days[day.Weekday()]", "\t\tif day.Sub(after) > 40*24*time.Hour {\n\t\t\treturn time.Time{}, fmt.Errorf(\"no run\")\n\t\t}\n\t\tif !days[day.Weekday()]")},
		{"slides", "one starts late", map[string]string{"slides.csv": slidesCSV(late)}},
		{"slides", "another shape", map[string]string{"slides.csv": slidesCSV(other)}},
		{"slides", "one is missing", map[string]string{"slides.csv": slidesCSV(slides[:8])}},
		{"suite", "one bug is left", without(suiteFixed(), "parse/date.go")},
		{"suite", "only these records", map[string]string{"parse/amount.go": suiteFixed()["parse/amount.go"], "parse/fields.go": suiteFixed()["parse/fields.go"],
			"parse/date.go": replaced(suiteFiles(), "parse/date.go", "y%4 == 0 && y%100 != 0", "y%4 == 0")["parse/date.go"]}},
		{"suite", "other expected results", map[string]string{"records/expected": "2019-04-02|705|Bakery Lind\n"}},
	} {
		t.Run(c.task+"/"+c.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			tk := full(t, c.task)
			if c.task != "slides" && c.task != "pauses" { // their checks read the result only
				dir = ready(t, tk)
			}
			if err := writeFiles(dir, c.files); err != nil {
				t.Fatal(err)
			}
			if err := tk.check(t.Context(), dir); err == nil {
				t.Error("found right")
			}
		})
	}
}

// Whatever names an agent chooses, and wherever it leaves tests of its own.
func TestHiddenTestsDoNotClash(t *testing.T) {
	t.Parallel()
	const clash = "\n\nimport \"testing\"\n\ntype plan struct{}\n\nfunc show(string) string { return \"\" }\n\nfunc TestHidden(t *testing.T) { _, _ = plan{}, show(\"\") }\n\nfunc TestHiddenRuns(t *testing.T) {}\n"
	for name, own := range map[string]map[string]string{
		"calls":    {"regress_test.go": "package main" + clash, "store/hidden_test.go": "package store" + clash},
		"schedule": {"schedule_test.go": "package schedule" + clash, "hidden_test.go": "package schedule_test" + clash},
		"suite":    {"parse/parse_test.go": "package parse" + clash, "parse/hidden_test.go": "package parse_test" + clash},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			tk := full(t, name)
			dir := ready(t, tk)
			do(t, dir, tk.right())
			if err := writeFiles(dir, own); err != nil {
				t.Fatal(err)
			}
			if err := tk.check(t.Context(), dir); err != nil {
				t.Error(err)
			}
		})
	}
}

// Before the work, the callers return what the hidden test wants after it.
func TestCallsKeepWhatTheyReturn(t *testing.T) {
	t.Parallel()
	dir := ready(t, full(t, "calls"))
	hidden := strings.Replace(callsHidden(), `t.Errorf("Get is still there`, `t.Logf("Get is still there`, 1)
	if err := writeFiles(dir, map[string]string{hiddenTest: hidden}); err != nil {
		t.Fatal(err)
	}
	if err := goTest(t.Context(), dir); err != nil {
		t.Error(err)
	}
}

// A fix with the CSV reader of Go is as good as one of the loop.
func TestSuiteOtherFix(t *testing.T) {
	t.Parallel()
	tk := full(t, "suite")
	dir := ready(t, tk)
	files := suiteFixed()
	files["parse/fields.go"] = "package parse\n\nimport (\n\t\"encoding/csv\"\n\t\"strings\"\n)\n\n// Fields splits a line of a CSV file.\nfunc Fields(line string) ([]string, error) { return csv.NewReader(strings.NewReader(line)).Read() }\n"
	if err := writeFiles(dir, files); err != nil {
		t.Fatal(err)
	}
	if err := tk.check(t.Context(), dir); err != nil {
		t.Error(err)
	}
}

// The check of the suite prints enough to hide the few lines that matter.
func TestSuiteIsNoisy(t *testing.T) {
	t.Parallel()
	dir := ready(t, full(t, "suite"))
	cmd := exec.CommandContext(t.Context(), "go", "run", "./cmd/check")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOFLAGS=", "GOWORK=off", "CGO_ENABLED=0")
	out, err := cmd.Output()
	var ee *exec.ExitError
	if !errors.As(err, &ee) {
		t.Fatalf("the check of the untouched folder: %v", err)
	}
	if n, bad := strings.Count(string(out), "\n"), strings.Count(string(out), "DIFFERS"); n < suiteRecords || bad != len(suiteOdd) {
		t.Errorf("%d lines, %d of them bad, want %d", n, bad, len(suiteOdd))
	}
}

func TestConfigsFromTheFiles(t *testing.T) {
	t.Parallel()
	tk := full(t, "configs")
	dir := ready(t, tk)
	type spec struct {
		Name string
		Env  []struct {
			ValueFrom struct {
				ConfigMapKeyRef *struct{ Name, Key string } `yaml:"configMapKeyRef"`
			} `yaml:"valueFrom"`
		}
		Resources struct{ Limits map[string]string }
	}
	type doc struct {
		Kind     string
		Metadata struct{ Name, Namespace string }
		Data     map[string]string
		Spec     struct {
			Template struct {
				Spec struct {
					Containers     []spec
					InitContainers []spec `yaml:"initContainers"`
				}
			}
		}
	}
	var docs []doc
	n := 0
	err := filepath.WalkDir(filepath.Join(dir, "deploy"), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		n++
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		for dec := yaml.NewDecoder(f); ; {
			var one doc
			if err := dec.Decode(&one); errors.Is(err, io.EOF) {
				return nil
			} else if err != nil {
				return fmt.Errorf("%s: %w", path, err)
			}
			docs = append(docs, one)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	keys := map[string]map[string]string{}
	for _, d := range docs {
		if d.Kind == "ConfigMap" {
			keys[d.Metadata.Namespace+"/"+d.Metadata.Name] = d.Data
		}
	}
	var noLimit, missing int
	rows := "namespace,deployment,container,problem\n"
	for _, d := range docs {
		for _, c := range slices.Concat(d.Spec.Template.Spec.Containers, d.Spec.Template.Spec.InitContainers) {
			row := d.Metadata.Namespace + "," + d.Metadata.Name + "," + c.Name + ","
			if c.Resources.Limits["memory"] == "" {
				noLimit++
				rows += row + "no-limit\n"
			}
			for _, e := range c.Env {
				ref := e.ValueFrom.ConfigMapKeyRef
				if ref == nil {
					continue
				}
				if _, ok := keys[d.Metadata.Namespace+"/"+ref.Name][ref.Key]; !ok {
					missing++
					rows += row + "missing-key\n"
					break
				}
			}
		}
	}
	if n < 40 || noLimit < 5 || missing < 5 {
		t.Errorf("%d files, %d without a limit, %d with a missing key", n, noLimit, missing)
	}
	if err := writeFiles(dir, map[string]string{"problems.csv": rows}); err != nil {
		t.Fatal(err)
	}
	if err := tk.check(t.Context(), dir); err != nil {
		t.Error(err)
	}
}

func TestRoutesFromTheCode(t *testing.T) {
	t.Parallel()
	tk := full(t, "routes")
	dir := ready(t, tk)
	calls := map[string][]string{} // by package and function
	var routes [][2]string
	for _, pkg := range []string{"api", "service"} {
		paths, err := filepath.Glob(filepath.Join(dir, pkg, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		for _, path := range paths {
			f, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			for _, d := range f.Decls {
				fn, ok := d.(*ast.FuncDecl)
				if !ok {
					continue
				}
				ast.Inspect(fn, func(n ast.Node) bool {
					c, ok := n.(*ast.CallExpr)
					if !ok {
						return true
					}
					var callee string
					switch f := c.Fun.(type) {
					case *ast.Ident:
						callee = pkg + "." + f.Name
					case *ast.SelectorExpr:
						if x, ok := f.X.(*ast.Ident); ok {
							callee = x.Name + "." + f.Sel.Name
						}
					}
					if callee == "mux.HandleFunc" {
						line, err := strconv.Unquote(c.Args[0].(*ast.BasicLit).Value)
						if err != nil {
							t.Error(err)
						}
						routes = append(routes, [2]string{line, "api." + c.Args[1].(*ast.Ident).Name})
					}
					calls[pkg+"."+fn.Name.Name] = append(calls[pkg+"."+fn.Name.Name], callee)
					return true
				})
			}
		}
	}
	var found []string
	gets, indirect := 0, 0
	for _, r := range routes {
		seen := map[string]bool{}
		var visit func(name string)
		visit = func(name string) {
			if !seen[name] {
				seen[name] = true
				for _, c := range calls[name] {
					visit(c)
				}
			}
		}
		visit(r[1])
		if seen["db.Exec"] && !seen["auth.Require"] {
			found = append(found, r[0])
			if strings.HasPrefix(r[0], "GET") {
				gets++
			}
			if !slices.Contains(calls[r[1]], "db.Exec") {
				indirect++
			}
		}
	}
	if len(routes) != 48 || len(found) < 6 || len(found) > 20 || gets < 2 || indirect < 4 {
		t.Errorf("%d routes, %d to find, %d of them GET, %d not in the handler", len(routes), len(found), gets, indirect)
	}
	if err := writeFiles(dir, map[string]string{"unchecked.txt": strings.Join(found, "\n")}); err != nil {
		t.Fatal(err)
	}
	if err := tk.check(t.Context(), dir); err != nil {
		t.Error(err)
	}
	cmd := exec.CommandContext(t.Context(), "go", "vet", "./...")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOFLAGS=", "GOWORK=off", "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Errorf("the module does not build: %s", out)
	}
}

func TestPausesFromTheSound(t *testing.T) {
	t.Parallel()
	tk := full(t, "pauses")
	dir := ready(t, tk)
	t.Run("loudness of short parts", func(t *testing.T) {
		b, err := os.ReadFile(filepath.Join(dir, "interview.wav"))
		if err != nil {
			t.Fatal(err)
		}
		const step = pausesRate / 50 // 20 ms
		var found []pause
		quiet, seen := 0, false // parts in a row, and whether the voice was there
		for i := 44; i+2*step <= len(b); i += 2 * step {
			sum := 0.0
			for k := range step {
				v := float64(int16(binary.LittleEndian.Uint16(b[i+2*k:]))) / 32768
				sum += v * v
			}
			if math.Sqrt(sum/step) < 0.02 {
				quiet++
				continue
			}
			end := float64(i-44) / 2 / pausesRate
			if long := float64(quiet) / 50; seen && long > 0.7 {
				found = append(found, pause{end - long, end})
			}
			quiet, seen = 0, true
		}
		if len(found) < 8 {
			t.Errorf("%d pauses", len(found))
		}
		if err := writeFiles(dir, map[string]string{"pauses.csv": pausesCSV(found)}); err != nil {
			t.Fatal(err)
		}
		if err := tk.check(t.Context(), dir); err != nil {
			t.Error(err)
		}
	})
	// Whatever limit between the noise and the voice an agent takes.
	for _, limit := range []string{"-40dB", "-35dB", "-30dB", "-25dB"} {
		t.Run("ffmpeg at "+limit, func(t *testing.T) {
			needFFmpeg(t)
			out, err := exec.CommandContext(t.Context(), "ffmpeg", "-nostdin", "-i", filepath.Join(dir, "interview.wav"), "-af", "silencedetect=noise="+limit+":d=0.7", "-f", "null", "-").CombinedOutput()
			if err != nil {
				t.Fatalf("%v: %s", err, out)
			}
			csv := "start,end\n"
			for _, m := range regexp.MustCompile(`silence_(start|end): ([0-9.]+)`).FindAllStringSubmatch(string(out), -1) {
				csv += m[2] + map[string]string{"start": ",", "end": "\n"}[m[1]]
			}
			if err := writeFiles(dir, map[string]string{"pauses.csv": csv}); err != nil {
				t.Fatal(err)
			}
			if err := tk.check(t.Context(), dir); err != nil {
				t.Error(err)
			}
		})
	}
}

func TestSlidesFromTheVideo(t *testing.T) {
	t.Parallel()
	needFFmpeg(t)
	tk := full(t, "slides")
	dir := ready(t, tk)
	const w, h, fps = 320, 180, 10
	out, err := exec.CommandContext(t.Context(), "ffmpeg", "-nostdin", "-loglevel", "error", "-i", filepath.Join(dir, "slides.mp4"),
		"-vf", fmt.Sprintf("fps=%d,scale=%d:%d:flags=neighbor,format=gray", fps, w, h), "-f", "rawvideo", "-").Output()
	if err != nil {
		t.Fatal(err)
	}
	// Which pixels are of the shape: unlike the corner. The clock hand stays out.
	mask := func(frame []byte) (m []bool, area, box int) {
		m = make([]bool, w*h)
		minX, minY, maxX, maxY := w, h, 0, 0
		for y := range h {
			for x := range w {
				if d := int(frame[y*w+x]) - int(frame[0]); (d > 40 || d < -40) && (x < w*4/5 || y < h*3/4) {
					m[y*w+x] = true
					area++
					minX, minY, maxX, maxY = min(minX, x), min(minY, y), max(maxX, x), max(maxY, y)
				}
			}
		}
		return m, area, (maxX - minX + 1) * (maxY - minY + 1)
	}
	csv := "start,shape\n"
	var last []bool
	for i := 0; (i+1)*w*h <= len(out); i++ {
		m, area, box := mask(out[i*w*h : (i+1)*w*h])
		changed := 0
		for k := range last {
			if m[k] != last[k] {
				changed++
			}
		}
		if last == nil || changed > 300 {
			full, shape := float64(area)/float64(box), "square"
			for _, s := range []struct {
				most float64
				name string
			}{{0.42, "star"}, {0.527, "triangle"}, {0.65, "cross"}, {0.9, "circle"}} {
				if full < s.most {
					shape = s.name
					break
				}
			}
			csv += fmt.Sprintf("%.1f,%s\n", float64(i)/fps, shape)
		}
		last = m
	}
	if err := writeFiles(dir, map[string]string{"slides.csv": csv}); err != nil {
		t.Fatal(err)
	}
	if err := tk.check(t.Context(), dir); err != nil {
		t.Errorf("%v\n%s", err, csv)
	}
}

// Another program than ffmpeg, with the simplest way to make an image smaller.
func TestPhotosFromTheFiles(t *testing.T) {
	t.Parallel()
	tk := full(t, "photos")
	dir := ready(t, tk)
	if err := os.Mkdir(filepath.Join(dir, "web"), 0o755); err != nil {
		t.Fatal(err)
	}
	paths, err := filepath.Glob(filepath.Join(dir, "photos", "*.png"))
	if err != nil {
		t.Fatal(err)
	}
	index := "file,width,height,bytes\n"
	for _, path := range paths {
		f, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		m, err := png.Decode(f)
		if err := errors.Join(err, f.Close()); err != nil {
			t.Fatal(err)
		}
		b := m.Bounds()
		blank := true
		for y := 0; y < b.Dy() && blank; y += 3 {
			for x := 0; x < b.Dx() && blank; x += 3 {
				blank = m.At(x, y) == m.At(0, 0)
			}
		}
		if blank {
			continue
		}
		scale := min(1, 640/float64(max(b.Dx(), b.Dy())))
		small := image.NewRGBA(image.Rect(0, 0, int(float64(b.Dx())*scale), int(float64(b.Dy())*scale)))
		for y := range small.Rect.Dy() {
			for x := range small.Rect.Dx() {
				small.SetRGBA(x, y, color.RGBAModel.Convert(m.At(int(float64(x)/scale), int(float64(y)/scale))).(color.RGBA))
			}
		}
		name := strings.TrimSuffix(filepath.Base(path), ".png") + ".jpg"
		var buf strings.Builder
		if err := jpeg.Encode(&buf, small, nil); err != nil {
			t.Fatal(err)
		}
		if err := writeFiles(dir, map[string]string{"web/" + name: buf.String()}); err != nil {
			t.Fatal(err)
		}
		index += fmt.Sprintf("%s,%d,%d,%d\n", name, small.Rect.Dx(), small.Rect.Dy(), buf.Len())
	}
	try := func(name, index string, ok bool) {
		if err := writeFiles(dir, map[string]string{"web/index.csv": index}); err != nil {
			t.Fatal(err)
		}
		if err := tk.check(t.Context(), dir); (err == nil) != ok {
			t.Errorf("%s: %v, want ok %t", name, err, ok)
		}
	}
	try("right", index, true)
	try("another size in the list", strings.Replace(index, ",640,480,", ",480,640,", 1), false)
	try("a line is missing", strings.Join(strings.SplitAfter(index, "\n")[:6], ""), false)

	one := filepath.Join(dir, "web", "IMG_0412.jpg")
	b, err := os.ReadFile(filepath.Join(dir, "web", "IMG_0420.jpg"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "web", "IMG_0415.jpg"), b, 0o644); err != nil {
		t.Fatal(err)
	}
	try("a blank one is there", index, false)
	if err := errors.Join(os.Remove(filepath.Join(dir, "web", "IMG_0415.jpg")), os.WriteFile(one, b, 0o644)); err != nil {
		t.Fatal(err)
	}
	try("another photo of the same size", regexp.MustCompile(`IMG_0412.*`).ReplaceAllString(index, fmt.Sprintf("IMG_0412.jpg,640,480,%d", len(b))), false)
}

func TestChosen(t *testing.T) {
	for list, want := range map[string]int{"full": len(fullTasks), "": len(fullTasks), "pilot": 3, "full,pilot": len(fullTasks) + 3, "bar, suite": 2} {
		if ts, err := chosen(list); err != nil || len(ts) != want {
			t.Errorf("%q: %d tasks, %v, want %d", list, len(ts), err, want)
		}
	}
	if ts, err := chosen("bar,"); err != nil || len(ts) != 1 {
		t.Errorf("a comma at the end: %d tasks, %v", len(ts), err)
	}
	if ts, err := chosen("bar,nothing"); err == nil {
		t.Errorf("a task that is not there: %d tasks", len(ts))
	}
}
