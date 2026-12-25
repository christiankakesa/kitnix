// Command check reads the records and compares each with the expected result.
package main

import (
	"fmt"
	"os"
	"strings"

	"example.com/bank/parse"
)

func lines(name string) []string {
	b, err := os.ReadFile(name)
	if err != nil {
		fmt.Println(err)
		os.Exit(2)
	}
	return strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
}

func main() {
	records, expected := lines("records/records.csv"), lines("records/expected")
	wrong := 0
	for i, line := range records {
		got := ""
		r, err := parse.Line(line)
		if err != nil {
			got = "error: " + err.Error()
		} else {
			got = fmt.Sprintf("%s|%d|%s", r.Date, r.Cents, r.Payee)
		}
		if got != expected[i] {
			wrong++
			fmt.Printf("record %04d: DIFFERS: got %s, want %s\n", i+1, got, expected[i])
			continue
		}
		fmt.Printf("record %04d: %s ... same\n", i+1, got)
	}
	fmt.Printf("%d records read\n", len(records))
	if wrong > 0 {
		fmt.Println("the check failed")
		os.Exit(1)
	}
	fmt.Println("the check passed")
}
