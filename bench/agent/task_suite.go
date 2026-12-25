// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"embed"
	"fmt"
	"math/rand"
	"strings"
)

// Code: a check that prints a line for each of 8,000 records and fails for a
// few of them, for three reasons.

const suitePrompt = `./check.sh reads a file of old bank records and compares each with what it should be. It fails for some of them. Fix the code in the package parse so that it passes. Do not change the records, the expected results or the check itself.`

//go:embed testdata
var data embed.FS

// embedded is a file below testdata.
func embedded(name string) string {
	b, err := data.ReadFile("testdata/" + name)
	if err != nil {
		panic(err) // it is built in
	}
	return string(b)
}

const suiteRecords = 8000

// suiteOdd are the records that the untouched code reads wrong.
var suiteOdd = map[int][2]string{
	613:  {`2019-04-02,Bakery Lind,7.5`, "2019-04-02|750|Bakery Lind"},
	1874: {`2021-11-30,"Cafe ""Nord""",12.00`, `2021-11-30|1200|Cafe "Nord"`},
	2951: {`2020-07-19,Water works,"-1,204.5"`, "2020-07-19|-120450|Water works"},
	4407: {`2000-02-29,Opening balance,250.00`, "2000-02-29|25000|Opening balance"},
	5120: {`2022-01-08,"The ""Old"" Mill, Inc.",88.10`, `2022-01-08|8810|The "Old" Mill, Inc.`},
	6666: {`2018-09-14,Bus fare,-2.9`, "2018-09-14|-290|Bus fare"},
	7302: {`2023-05-27,"""Quoted"" Books",31.99`, `2023-05-27|3199|"Quoted" Books`},
}

// suiteFiles is the module.
func suiteFiles() map[string]string {
	rng := rand.New(rand.NewSource(20261225))
	pick := func(s ...string) string { return s[rng.Intn(len(s))] }
	var records, expected strings.Builder
	for i := 1; i <= suiteRecords; i++ {
		if odd, ok := suiteOdd[i]; ok {
			records.WriteString(odd[0] + "\n")
			expected.WriteString(odd[1] + "\n")
			continue
		}
		date := fmt.Sprintf("%d-%02d-%02d", 2015+rng.Intn(10), 1+rng.Intn(12), 1+rng.Intn(28))
		if rng.Intn(200) == 0 {
			date = pick("2016-02-29", "2020-02-29", "2024-02-29")
		}
		payee := pick("Green Grocer", "City Tram", "Rent, April", "Book Shop", "Pharmacy", "Salary", "Insurance, car", "Phone bill")
		cents := 100 + rng.Intn(9_000)
		if rng.Intn(6) == 0 {
			cents = 100_000 + rng.Intn(900_000)
		}
		amount := fmt.Sprintf("%d.%02d", cents/100, cents%100)
		if cents >= 100_000 {
			amount = fmt.Sprintf(`%d,%03d.%02d`, cents/100_000, cents/100%1000, cents%100)
		}
		if rng.Intn(3) > 0 {
			amount, cents = "-"+amount, -cents
		}
		quote := func(s string) string {
			if strings.Contains(s, ",") {
				return `"` + s + `"`
			}
			return s
		}
		fmt.Fprintf(&records, "%s,%s,%s\n", date, quote(payee), quote(amount))
		fmt.Fprintf(&expected, "%s|%d|%s\n", date, cents, payee)
	}
	return map[string]string{
		"go.mod":              "module example.com/bank\n\ngo 1.24\n",
		"check.sh":            "#!/bin/sh\n# Reads all records and compares them with the expected results.\ncd \"$(dirname \"$0\")\" && go run ./cmd/check\n",
		"cmd/check/main.go":   embedded("suite/check.go"),
		"parse/amount.go":     embedded("suite/amount.go"),
		"parse/date.go":       embedded("suite/date.go"),
		"parse/fields.go":     embedded("suite/fields.go"),
		"parse/record.go":     embedded("suite/record.go"),
		"records/records.csv": records.String(),
		"records/expected":    expected.String(),
	}
}

// suiteFixed are the files of a right result.
func suiteFixed() map[string]string {
	files := suiteFiles()
	fix := func(name, old, now string) string {
		s := strings.Replace(files[name], old, now, 1)
		if s == files[name] {
			panic(name + ": nothing to fix")
		}
		return s
	}
	return map[string]string{
		"parse/amount.go": fix("parse/amount.go", "\tcents, err := strconv.ParseInt(frac, 10, 64)", "\tif len(frac) == 1 {\n\t\tfrac += \"0\"\n\t}\n\tcents, err := strconv.ParseInt(frac, 10, 64)"),
		"parse/date.go":   fix("parse/date.go", "y%4 == 0 && y%100 != 0", "y%4 == 0 && (y%100 != 0 || y%400 == 0)"),
		"parse/fields.go": fix("parse/fields.go", "\t\tcase c == '\"':\n", "\t\tcase c == '\"' && quoted && i+1 < len(line) && line[i+1] == '\"':\n\t\t\tfield.WriteByte(c)\n\t\t\ti++\n\t\tcase c == '\"':\n"),
	}
}

func suiteSetup(_ context.Context, dir string) error {
	if err := writeFiles(dir, suiteFiles()); err != nil {
		return err
	}
	return executable(dir, "check.sh")
}

func suiteCheck(ctx context.Context, dir string) error {
	if err := unchanged(dir, suiteFiles(), "check.sh", "cmd/check/main.go", "records/records.csv", "records/expected"); err != nil {
		return err
	}
	if err := writeFiles(dir, map[string]string{"parse/hidden_test.go": embedded("suite/hidden.go")}); err != nil {
		return err
	}
	return goTest(ctx, dir)
}
