// SPDX-License-Identifier: Apache-2.0

// Command host is another program that imports kap: TestHost copies it to a module of
// its own, builds it there and runs it with a folder.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"github.com/christiankakesa/kitnix/kap"
	"github.com/christiankakesa/kitnix/kap/data"
	"github.com/christiankakesa/kitnix/kap/files"
	"github.com/christiankakesa/kitnix/kap/media"
	tool "github.com/christiankakesa/kitnix/kap/run"
	"github.com/christiankakesa/kitnix/kap/symbols"
)

func main() {
	if os.Args[1] == "key" { // as a program of its own tool run
		fmt.Printf("the key is %q\n", os.Getenv("HOST_KEY"))
		return
	}
	if err := run(context.Background(), os.Args[1]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, dir string) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	box, err := kap.New(kap.Options{Dir: dir, Check: insideOnly}, files.All(), symbols.All(), tool.All(), data.All(), media.All())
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
	fmt.Print(box.Do(ctx, "edit", []byte(`{"file": "a.json", "create": true, "new": "{\"a\": 42}"}`)).Text)
	fmt.Print(box.Do(ctx, "json", []byte(`{"file": "a.json", "query": ".a"}`)).Text)
	fmt.Print(box.Do(ctx, "http", []byte(`{"method": "get", "url": "http://127.0.0.1:1/"}`)).Text)
	fmt.Print(box.Do(ctx, "edit", []byte(`{"file": "a.svg", "create": true, "new": "<svg xmlns=\"http://www.w3.org/2000/svg\" width=\"8\" height=\"4\"/>"}`)).Text)
	fmt.Print(box.Do(ctx, "svg", []byte(`{"action": "render", "path": "a.svg", "out": "a.png"}`)).Text)
	fmt.Print(box.Do(ctx, "img", []byte(`{"action": "info", "path": ["a.png"]}`)).Text)
	for _, p := range media.Programs(ctx, []string{}) {
		fmt.Println(p.Name, p.Err)
	}
	left, err := kap.DataAs[struct{ Total int }](ctx, box, "search", []byte(`{"pattern": "TODO"}`))
	fmt.Println(left.Total, "left")
	if err != nil {
		return err
	}

	call, err := json.Marshal(map[string]any{"cmd": []string{self, "key"}})
	if err != nil {
		return err
	}
	fmt.Print(box.Do(ctx, "run", call).Text)
	all, err := kap.New(kap.Options{Dir: dir, Check: func(context.Context, kap.Call) error { return nil }}, tool.All())
	if err != nil {
		return err
	}
	out, err := kap.DataAs[struct{ Head []string }](ctx, all, "run", call)
	fmt.Println(out.Head)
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
