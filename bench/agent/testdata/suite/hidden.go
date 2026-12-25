package hiddencheck

import (
	"bufio"
	"fmt"
	"os"
	"testing"

	"example.com/bank/parse"
)

func TestHidden(t *testing.T) {
	for line, want := range map[string]string{
		`2024-02-29,a,0.5`:               "2024-02-29|50|a",
		`2024-01-01,a,-0.5`:              "2024-01-01|-50|a",
		`2024-01-01,a,3.05`:              "2024-01-01|305|a",
		`2024-01-01,a,40`:                "2024-01-01|4000|a",
		`2024-01-01,"a","12,345,678.9"`:  "2024-01-01|1234567890|a",
		`1600-02-29,a,1.00`:              "1600-02-29|100|a",
		`1900-02-29,a,1.00`:              "error",
		`2023-02-29,a,1.00`:              "error",
		`2100-02-29,a,1.00`:              "error",
		`2024-04-31,a,1.00`:              "error",
		`2024-01-01,a,1.234`:             "error",
		`2024-01-01,"say ""a, b""",1.00`: `2024-01-01|100|say "a, b"`,
		`2024-01-01,"""a""",1.00`:        `2024-01-01|100|"a"`,
		`2024-01-01,"""",1.00`:           `2024-01-01|100|"`,
		`2024-01-01,"",1.00`:             `2024-01-01|100|`,
		`2024-01-01,"a""""b, ""c",1.00`:  `2024-01-01|100|a""b, "c`,
		`2024-01-01,"not closed,1.00`:    "error",
		`2024-01-01,a,1.00,one too many`: "error",
	} {
		if got := show(line); got != want {
			t.Errorf("%s: got %s, want %s", line, got, want)
		}
	}
	records, err := os.Open("../records/records.csv")
	if err != nil {
		t.Fatal(err)
	}
	defer records.Close()
	expected, err := os.Open("../records/expected")
	if err != nil {
		t.Fatal(err)
	}
	defer expected.Close()
	a, b := bufio.NewScanner(records), bufio.NewScanner(expected)
	n := 0
	for a.Scan() && b.Scan() {
		n++
		if got := show(a.Text()); got != b.Text() {
			t.Errorf("record %d: got %s, want %s", n, got, b.Text())
		}
	}
	if n != 8000 {
		t.Errorf("%d records", n)
	}
}

func show(line string) string {
	r, err := parse.Line(line)
	if err != nil {
		return "error"
	}
	return fmt.Sprintf("%s|%d|%s", r.Date, r.Cents, r.Payee)
}
