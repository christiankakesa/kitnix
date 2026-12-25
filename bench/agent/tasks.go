// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"maps"
	"math"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// task is one job for the agent. Its prompt never names kx. setup writes the
// files, the same ones each time, check says what is wrong with the result, and
// right are tool calls of an agent without kx that lead to a right one.
type task struct {
	name   string
	prompt string
	setup  func(ctx context.Context, dir string) error
	check  func(ctx context.Context, dir string) error
	right  func() []call
}

// pilotTasks were used to improve kx, so they say nothing about it any more.
// They are for trying out a change.
var pilotTasks = []task{
	{"bar", barPrompt, barSetup, barCheck, func() []call { return writes(map[string]string{"health.csv": barCSV(barAt)}) }},
	{"orders", ordersPrompt, ordersSetup, ordersCheck, func() []call { return writes(map[string]string{"answer.json": ordersAnswer().json()}) }},
	{"split", splitPrompt, splitSetup, splitCheck, func() []call { return writes(map[string]string{"split.go": splitFixed}) }},
}

// fullTasks are the full set. Do not change kx because of what a run of one of
// them shows without writing another task in its place.
var fullTasks = []task{
	{"calls", callsPrompt, callsSetup, callsCheck, func() []call { return writes(callsFiles(true)) }},
	{"configs", configsPrompt, configsSetup, configsCheck, func() []call { return writes(map[string]string{"problems.csv": configsAnswer()}) }},
	{"pauses", pausesPrompt, pausesSetup, pausesCheck, func() []call { return writes(map[string]string{"pauses.csv": pausesCSV(pauses())}) }},
	{"photos", photosPrompt, photosSetup, photosCheck, photosRight},
	{"routes", routesPrompt, routesSetup, routesCheck, func() []call {
		return writes(map[string]string{"unchecked.txt": strings.Join(routesAnswer(), "\n") + "\n"})
	}},
	{"schedule", schedulePrompt, scheduleSetup, scheduleCheck, func() []call { return writes(map[string]string{"schedule.go": embedded("schedule/right.go")}) }},
	{"slides", slidesPrompt, slidesSetup, slidesCheck, func() []call { return writes(map[string]string{"slides.csv": slidesCSV(slides)}) }},
	{"suite", suitePrompt, suiteSetup, suiteCheck, func() []call { return writes(suiteFixed()) }},
}

// chosen are the tasks of a comma-separated list, in which "pilot" and "full"
// stand for their sets.
func chosen(list string) ([]task, error) {
	names := func(ts []task) string {
		var s []string
		for _, t := range ts {
			s = append(s, t.name)
		}
		return strings.Join(s, ",")
	}
	if strings.Trim(list, ", ") == "" {
		list = "full"
	}
	var want []string
	for _, s := range strings.Split(list, ",") {
		switch s = strings.TrimSpace(s); s {
		case "": // a comma too many
			continue
		case "pilot":
			s = names(pilotTasks)
		case "full":
			s = names(fullTasks)
		}
		want = append(want, s)
	}
	return pick(slices.Concat(pilotTasks, fullTasks), strings.Join(want, ","), func(t task) string { return t.name })
}

// writes are the calls that write these files. One that exists must be read
// before it is written.
func writes(files map[string]string) []call {
	var cs []call
	for _, name := range slices.Sorted(maps.Keys(files)) {
		in, err := json.Marshal(map[string]string{"file_path": name, "content": files[name]})
		if err != nil {
			panic(err) // strings always have a JSON form
		}
		cs = append(cs, call{"Read", fmt.Sprintf(`{"file_path":%q}`, name)}, call{"Write", string(in)})
	}
	return cs
}

// writeFiles writes files below dir, given with slashes, and their folders.
func writeFiles(dir string, files map[string]string) error {
	for name, text := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			return err
		}
	}
	return nil
}

// unchanged fails when one of the files is not as setup wrote it.
func unchanged(dir string, files map[string]string, names ...string) error {
	for _, name := range names {
		b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
		if err != nil || string(b) != files[name] {
			return fmt.Errorf("%s was changed", name)
		}
	}
	return nil
}

// hiddenTest is where the test goes that the agent does not see: a folder of its
// own, so that no name in it can clash with one the agent has chosen.
const hiddenTest = "hiddencheck/hidden_test.go"

// goTest runs all tests of the module in dir. They take milliseconds, unless
// the code of the agent never ends.
func goTest(ctx context.Context, dir string) error {
	cmd := exec.CommandContext(ctx, "go", "test", "-count=1", "-timeout=20s", "./...")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOFLAGS=", "GOWORK=off", "CGO_ENABLED=0")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("the tests fail: %.600s", out)
	}
	return nil
}

// readCSV reads a CSV file and checks its header.
func readCSV(dir, name, header string) ([][]string, error) {
	b, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		return nil, err
	}
	r := csv.NewReader(bytes.NewReader(b))
	r.TrimLeadingSpace = true
	rows, err := r.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	if len(rows) == 0 || strings.Join(rows[0], ",") != header {
		return nil, fmt.Errorf("%s does not start with %s", name, header)
	}
	return rows[1:], nil
}

// filmed encodes frames of 640x360 to an MP4 file.
func filmed(ctx context.Context, path string, fps, frames int, draw func(m *image.RGBA, frame int)) error {
	cmd := exec.CommandContext(ctx, "ffmpeg", "-loglevel", "error", "-f", "rawvideo", "-pix_fmt", "rgba", "-s", "640x360",
		"-r", strconv.Itoa(fps), "-i", "-", "-c:v", "libx264", "-crf", "20", "-pix_fmt", "yuv420p", path)
	var msg bytes.Buffer
	cmd.Stderr = &msg
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	m := image.NewRGBA(image.Rect(0, 0, 640, 360))
	var werr error
	for f := 0; f < frames && werr == nil; f++ {
		draw(m, f)
		_, werr = in.Write(m.Pix)
	}
	if err := errors.Join(werr, in.Close(), cmd.Wait()); err != nil {
		return fmt.Errorf("ffmpeg: %w: %s", err, msg.Bytes())
	}
	return nil
}

// Media: how full a health bar is over time in a screen recording.

const barPrompt = `recording.mp4 is a screen recording of a game. The red health bar near the top left is full at the start.

Write health.csv with the header time,percent and one row for every half second, from 0 to 23.5: how full the bar is at that time, in percent.`

const (
	barFPS     = 20
	barSeconds = 24
	barRows    = barSeconds * 2
	barMisses  = 2 // rows that may be wrong
	barClose   = 3 // points a right row may be off
)

// barLevel is how full the bar is at a frame. It changes halfway between two of
// the times asked for: ffmpeg's fps filter, for one, takes a picture almost a
// quarter of a second late, and that must not make an answer wrong.
func barLevel(frame int) float64 {
	steps := []struct {
		frame int
		level float64
	}{{0, 100}, {45, 82}, {95, 61}, {145, 74}, {205, 35}, {245, 12}, {295, 55}, {345, 90}, {405, 48}, {445, 5}}
	level := steps[0].level
	for _, s := range steps {
		if frame >= s.frame {
			level = s.level
		}
	}
	return level
}

// barAt is the level at a row of the answer.
func barAt(row int) float64 { return barLevel(row * barFPS / 2) }

// barCSV is an answer with these levels.
func barCSV(level func(row int) float64) string {
	var b strings.Builder
	b.WriteString("time,percent\n")
	for i := range barRows {
		fmt.Fprintf(&b, "%.1f,%.1f\n", float64(i)/2, level(i))
	}
	return b.String()
}

func barFrame(m *image.RGBA, frame int) {
	b := m.Bounds()
	for y := range b.Max.Y {
		row := m.Pix[y*m.Stride:][:4*b.Max.X]
		for x := range b.Max.X {
			copy(row[4*x:], []byte{uint8(40 + (x+frame*3)%90), uint8(70 + (y+frame)%80), uint8(90 + (x+y)%60), 255})
		}
	}
	fill := func(x0, y0, x1, y1 int, c color.RGBA) {
		draw.Draw(m, image.Rect(x0, y0, x1, y1), image.NewUniform(c), image.Point{}, draw.Src)
	}
	// Things of the same red elsewhere: an enemy that crosses the picture.
	x := (frame * 7) % (b.Max.X + 60)
	fill(x-60, 220, x, 280, color.RGBA{200, 40, 40, 255})
	fill(36, 26, 344, 54, color.RGBA{15, 15, 20, 255})                                    // frame of the bar
	fill(40, 30, 40+int(math.Round(3*barLevel(frame))), 50, color.RGBA{210, 45, 45, 255}) // 300 pixels when full
}

func barSetup(ctx context.Context, dir string) error {
	return filmed(ctx, filepath.Join(dir, "recording.mp4"), barFPS, barFPS*barSeconds, barFrame)
}

func barCheck(_ context.Context, dir string) error {
	f, err := os.Open(filepath.Join(dir, "health.csv"))
	if err != nil {
		return err
	}
	defer f.Close()
	rows, err := csv.NewReader(f).ReadAll()
	if err != nil {
		return err
	}
	if len(rows) != barRows+1 || strings.Join(rows[0], ",") != "time,percent" {
		return fmt.Errorf("health.csv has %d lines starting with %q, want time,percent and %d rows", len(rows), rows[:min(1, len(rows))], barRows)
	}
	wrong, first := 0, ""
	for i, r := range rows[1:] {
		at, err1 := strconv.ParseFloat(strings.TrimSpace(r[0]), 64)
		got, err2 := strconv.ParseFloat(strings.TrimSuffix(strings.TrimSpace(r[1]), "%"), 64)
		want := barAt(i)
		if err1 != nil || err2 != nil || math.Abs(at-float64(i)/2) > 0.01 || !(math.Abs(got-want) <= barClose) {
			if wrong++; wrong == 1 {
				first = fmt.Sprintf("row %q, want %g,%g", r, float64(i)/2, want)
			}
		}
	}
	if wrong > barMisses {
		return fmt.Errorf("%d of %d rows are wrong, the first: %s", wrong, barRows, first)
	}
	return nil
}

// Data: a question about a nested JSON file and a CSV file.

const ordersPrompt = `orders.json holds the customers and orders of a shop, and products.csv its products.

Look at the paid orders placed in 2026 by customers from Germany (DE) and France (FR). Leave out refunded lines. Which product category has the highest revenue (quantity times unit price)?

Write answer.json with the keys category, revenue_cents (of that category) and orders (how many of these orders have at least one line of that category that is not refunded).`

type (
	customer struct {
		ID      int               `json:"id"`
		Name    string            `json:"name"`
		Address map[string]string `json:"address"`
	}
	orderLine struct {
		SKU       string `json:"sku"`
		Quantity  int    `json:"quantity"`
		UnitCents int    `json:"unit_price_cents"`
		Refunded  bool   `json:"refunded,omitempty"`
	}
	order struct {
		ID         int         `json:"id"`
		CustomerID int         `json:"customer_id"`
		PlacedAt   string      `json:"placed_at"`
		Status     string      `json:"status"`
		Lines      []orderLine `json:"lines"`
	}
	answer struct {
		Category string `json:"category"`
		Revenue  int    `json:"revenue_cents"`
		Orders   int    `json:"orders"`
	}
)

var categories = []string{"books", "garden", "kitchen", "lighting", "office", "toys"}

func (a answer) json() string {
	return fmt.Sprintf(`{"category":%q,"revenue_cents":%d,"orders":%d}`, a.Category, a.Revenue, a.Orders)
}

// shop makes the data, the same each time.
func shop() (cs []customer, os []order, category map[string]string) {
	rng := rand.New(rand.NewSource(20261224))
	pick := func(s ...string) string { return s[rng.Intn(len(s))] }
	category = map[string]string{}
	var skus []string
	for i := range 90 {
		sku := fmt.Sprintf("SKU-%04d", 1000+i*7)
		skus = append(skus, sku)
		category[sku] = categories[rng.Intn(len(categories))]
	}
	for i := range 150 {
		cs = append(cs, customer{ID: 500 + i, Name: fmt.Sprintf("Customer %d", 500+i),
			Address: map[string]string{"city": pick("Lyon", "Bonn", "Gent", "Graz", "Porto"), "country": pick("DE", "FR", "BE", "AT", "PT")}})
	}
	for i := range 900 {
		o := order{ID: 9000 + i, CustomerID: cs[rng.Intn(len(cs))].ID, Status: pick("paid", "paid", "paid", "pending", "cancelled"),
			PlacedAt: fmt.Sprintf("%d-%02d-%02dT%02d:15:00Z", 2025+rng.Intn(2), 1+rng.Intn(12), 1+rng.Intn(28), rng.Intn(24))}
		for range 1 + rng.Intn(4) {
			o.Lines = append(o.Lines, orderLine{SKU: skus[rng.Intn(len(skus))], Quantity: 1 + rng.Intn(5), UnitCents: 199 + rng.Intn(9000), Refunded: rng.Intn(8) == 0})
		}
		os = append(os, o)
	}
	return cs, os, category
}

func ordersAnswer() answer {
	cs, os, category := shop()
	country := map[int]string{}
	for _, c := range cs {
		country[c.ID] = c.Address["country"]
	}
	sums := map[string]*answer{}
	for _, o := range os {
		if c := country[o.CustomerID]; o.Status != "paid" || !strings.HasPrefix(o.PlacedAt, "2026") || c != "DE" && c != "FR" {
			continue
		}
		seen := map[string]bool{}
		for _, l := range o.Lines {
			if l.Refunded {
				continue
			}
			cat := category[l.SKU]
			if sums[cat] == nil {
				sums[cat] = &answer{Category: cat}
			}
			sums[cat].Revenue += l.Quantity * l.UnitCents
			if !seen[cat] {
				seen[cat] = true
				sums[cat].Orders++
			}
		}
	}
	var best answer
	for _, a := range sums {
		if a.Revenue > best.Revenue {
			best = *a
		}
	}
	return best
}

func ordersSetup(_ context.Context, dir string) error {
	cs, orders, category := shop()
	b, err := json.MarshalIndent(map[string]any{"shop": "example", "currency": "EUR", "customers": cs, "orders": orders}, "", "  ")
	if err != nil {
		return err
	}
	var p bytes.Buffer
	p.WriteString("sku,category,weight_g\n")
	for i := range len(category) {
		sku := fmt.Sprintf("SKU-%04d", 1000+i*7)
		fmt.Fprintf(&p, "%s,%s,%d\n", sku, category[sku], 100+i*13)
	}
	return errors.Join(os.WriteFile(filepath.Join(dir, "orders.json"), b, 0o644),
		os.WriteFile(filepath.Join(dir, "products.csv"), p.Bytes(), 0o644))
}

func ordersCheck(_ context.Context, dir string) error {
	b, err := os.ReadFile(filepath.Join(dir, "answer.json"))
	if err != nil {
		return err
	}
	var got answer
	if err := json.Unmarshal(b, &got); err != nil {
		return err
	}
	if want := ordersAnswer(); got != want {
		return fmt.Errorf("answer.json says %+v, want %+v", got, want)
	}
	return nil
}

// Code: a small bug behind a failing test. The agent's own tools should do as
// well as kx here.

const splitPrompt = `The tests of this Go module fail. Find the bug in the code and fix it. Do not change the tests.`

var splitFiles = map[string]string{
	"go.mod": "module example.com/ledger\n\ngo 1.24\n",
	"money.go": `package ledger

import "fmt"

// Cents is an amount of money.
type Cents int64

// String formats an amount, such as -12.05.
func (c Cents) String() string {
	sign := ""
	if c < 0 {
		sign, c = "-", -c
	}
	return fmt.Sprintf("%s%d.%02d", sign, c/100, c%100)
}
`,
	"split.go": `package ledger

// Split divides an amount into n parts that differ by at most one cent and add
// up to the amount. The larger parts come first.
func Split(total Cents, n int) []Cents {
	parts := make([]Cents, n)
	each := total / Cents(n)
	rest := total % Cents(n)
	for i := range parts {
		parts[i] = each
		if Cents(i) < rest {
			parts[i]++
		}
	}
	return parts
}
`,
	"account.go": `package ledger

import "errors"

// ErrFunds is returned when an account does not hold enough.
var ErrFunds = errors.New("not enough funds")

// Account holds money.
type Account struct {
	Name    string
	Balance Cents
}

// Transfer moves an amount from one account to several, in equal parts.
func Transfer(from *Account, to []*Account, amount Cents) error {
	if from.Balance < amount {
		return ErrFunds
	}
	from.Balance -= amount
	for i, p := range Split(amount, len(to)) {
		to[i].Balance += p
	}
	return nil
}

// Reverse takes back a transfer.
func Reverse(from *Account, to []*Account, amount Cents) {
	for i, p := range Split(-amount, len(to)) {
		to[i].Balance += p
	}
	from.Balance += amount
}
`,
	"account_test.go": `package ledger

import "testing"

func TestTransfer(t *testing.T) {
	a, b, c := &Account{Balance: 1000}, &Account{}, &Account{}
	if err := Transfer(a, []*Account{b, c}, 501); err != nil {
		t.Fatal(err)
	}
	if a.Balance != 499 || b.Balance != 251 || c.Balance != 250 {
		t.Errorf("balances %v %v %v", a.Balance, b.Balance, c.Balance)
	}
}

func TestReverse(t *testing.T) {
	a, b, c, d := &Account{Balance: 1000}, &Account{}, &Account{}, &Account{}
	to := []*Account{b, c, d}
	if err := Transfer(a, to, 500); err != nil {
		t.Fatal(err)
	}
	Reverse(a, to, 500)
	if a.Balance != 1000 || b.Balance != 0 || c.Balance != 0 || d.Balance != 0 {
		t.Errorf("after the reversal: %v %v %v %v", a.Balance, b.Balance, c.Balance, d.Balance)
	}
}
`,
}

const splitFixed = `package ledger

// Split divides an amount into n parts that differ by at most one cent and add
// up to the amount. The larger parts come first.
func Split(total Cents, n int) []Cents {
	parts := make([]Cents, n)
	each, rest, step := total/Cents(n), total%Cents(n), Cents(1)
	if rest < 0 {
		rest, step = -rest, -1
	}
	for i := range parts {
		parts[i] = each
		if Cents(i) < rest {
			parts[i] += step
		}
	}
	return parts
}
`

// splitHidden checks more than the agent sees, but only what any right fix
// does: Split may be changed, or Reverse.
const splitHidden = `package hiddencheck

import (
	"testing"

	. "example.com/ledger"
)

func TestHidden(t *testing.T) {
	for amount := Cents(0); amount <= 40; amount++ {
		for n := 1; n <= 7; n++ {
			from, to := &Account{Balance: 100}, make([]*Account, n)
			for i := range to {
				to[i] = &Account{Balance: 10}
			}
			if err := Transfer(from, to, amount); err != nil {
				t.Fatal(err)
			}
			sum := Cents(0)
			for i, a := range to {
				got := a.Balance - 10
				sum += got
				if got != to[0].Balance-10 && got != to[0].Balance-11 || i > 0 && a.Balance > to[i-1].Balance {
					t.Errorf("%d in %d parts: part %d is %d", amount, n, i, got)
				}
			}
			if sum != amount || from.Balance != 100-amount {
				t.Errorf("%d in %d parts: %d arrived, %d left", amount, n, sum, from.Balance)
			}
			Reverse(from, to, amount)
			for i, a := range to {
				if a.Balance != 10 || from.Balance != 100 {
					t.Errorf("%d in %d parts, reversed: account %d has %d, the first %d", amount, n, i, a.Balance, from.Balance)
				}
			}
		}
	}
}
`

func splitSetup(_ context.Context, dir string) error {
	return writeFiles(dir, splitFiles)
}

func splitCheck(ctx context.Context, dir string) error {
	if err := unchanged(dir, splitFiles, "account_test.go"); err != nil {
		return err
	}
	if err := writeFiles(dir, map[string]string{hiddenTest: splitHidden}); err != nil {
		return err
	}
	return goTest(ctx, dir)
}

// executable makes a file of dir a program.
func executable(dir, name string) error {
	return os.Chmod(filepath.Join(dir, name), 0o755)
}
