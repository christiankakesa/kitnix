// SPDX-License-Identifier: Apache-2.0

// Command host is another program that imports kap: TestHost copies it to a module of
// its own, builds it there and runs it with a folder.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/christiankakesa/kitnix/kap"
	"github.com/christiankakesa/kitnix/kap/files"
	"github.com/christiankakesa/kitnix/kap/symbols"
)

func main() {
	if err := run(context.Background(), os.Args[1]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, dir string) error {
	box, err := kap.New(kap.Options{Dir: dir, Check: insideOnly}, files.All(), symbols.All())
	if err != nil {
		return err
	}
	for _, t := range box.Tools() {
		fmt.Println("tool", t.Name)
	}
	fmt.Print(box.Do(ctx, "search", []byte(`{"pattern": "TODO"}`)).Text)
	fmt.Print(box.Do(ctx, "edit", []byte(`{"file": "a.go", "old": "TODO", "new": "DONE"}`)).Text)
	fmt.Print(box.Do(ctx, "edit", []byte(`{"file": "../b.txt", "create": true, "new": "x"}`)).Text)
	fmt.Print(box.Do(ctx, "symbols", nil).Text)
	left, err := kap.DataAs[struct{ Total int }](ctx, box, "search", []byte(`{"pattern": "TODO"}`))
	fmt.Println(left.Total, "left")
	return err
}

// insideOnly allows all that stays in the folder.
func insideOnly(_ context.Context, c kap.Call) error {
	for _, a := range c.Access {
		if !a.Inside || a.Kind != kap.Read && a.Kind != kap.Write {
			return errors.New("not outside of the folder")
		}
	}
	return nil
}
