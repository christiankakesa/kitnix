// Package parse reads the records of a bank: a date, a payee and an amount.
package parse

import "fmt"

// Record is one line of the file.
type Record struct {
	Date  string
	Payee string
	Cents int64
}

// Line reads a record.
func Line(line string) (Record, error) {
	fields, err := Fields(line)
	if err != nil {
		return Record{}, err
	}
	if len(fields) != 3 {
		return Record{}, fmt.Errorf("%d fields, want 3", len(fields))
	}
	date, err := Date(fields[0])
	if err != nil {
		return Record{}, err
	}
	cents, err := Amount(fields[2])
	if err != nil {
		return Record{}, err
	}
	return Record{Date: date, Payee: fields[1], Cents: cents}, nil
}
