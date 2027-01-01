// SPDX-License-Identifier: Apache-2.0

package kap

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"strings"

	"github.com/christiankakesa/kitnix/internal/gate"
)

// Kind is what a call does with something. A Check has to refuse a Kind that it does not
// know: a later version can have more of them.
type Kind string

const (
	// Read is for a file that is read, or a folder whose names are listed.
	Read Kind = "read"
	// Write is for a file that is made, changed or replaced. It can be read, too. The
	// folders missing on the way to it, and temporary files beside it, belong to it.
	Write Kind = "write"
)

// Access is one thing that a call will touch.
type Access struct {
	Kind Kind
	// Target is the absolute path without links: what is opened. For what does not exist
	// yet it is the nearest folder that does, and the rest as given. On Windows, a path on
	// another computer, such as \\server\share\a.txt, is told as it is given, since Windows
	// logs in to the server to look at it. This is done when Check has returned. If the path
	// then leads somewhere else, it is not opened.
	Target string
	// Given is the same as the call has it, for example ../notes.txt.
	Given string
	// Tree says that Target is a folder, and that all that is in it can be touched. Links
	// that lead out of it are not followed.
	Tree bool
	// Inside says that Target is in Options.Dir, and that this is certain. Do not compare
	// the paths instead: links, .. and file systems that ignore case are easy to get wrong.
	Inside bool
}

// Call is a call that has not touched anything yet.
type Call struct {
	Name string // of the tool
	// Args are the arguments as they came, to show or to log. To decide by them is not
	// safe: a tool can read them in another way. Decide by Access.
	Args json.RawMessage
	// Access is the most that the call touches, but for what the documentation of the package
	// says under "The check". It can be empty.
	Access []Access
}

// inside is the Check of a Box without one.
func inside(_ context.Context, c Call) error {
	for _, a := range c.Access {
		switch {
		case a.Kind != Read:
			return fmt.Errorf("this program does not allow %s to change files: %s", c.Name, a.Given)
		case !a.Inside:
			return fmt.Errorf("this program allows %s to read only in its own folder, and %s is not in it", c.Name, a.Given)
		}
	}
	return nil
}

// ask gives the call to the Check of the host.
func (b *Box) ask(ctx context.Context, name string, args []byte, g *gate.Gate) error {
	switch at := g.Dir(); {
	case at == "":
		return errors.New("the folder that this program works in cannot be looked at")
	case at != b.dir && (runtime.GOOS != "windows" || !strings.EqualFold(at, b.dir)):
		return errors.New("a link has taken the place of the folder that this program works in")
	}
	c := Call{Name: name, Args: slices.Clone(args)}
	for _, a := range g.Accesses() {
		kind, ok := kinds[a.Kind]
		if !ok {
			return fmt.Errorf("%s touches something that kap has no name for: %s", name, a.Given)
		}
		c.Access = append(c.Access, Access{Kind: kind, Target: a.Target, Given: a.Given, Tree: a.Tree, Inside: a.Inside})
	}
	return b.answer(ctx, c)
}

// answer is that of the Check. One that panics has not allowed the call, also if it does so
// with nil, which recover does not show in every program.
func (b *Box) answer(ctx context.Context, c Call) (err error) {
	returned := false
	defer func() {
		if r := recover(); !returned {
			err = fmt.Errorf("this program could not check the call: %v", r)
		}
	}()
	err = b.check(ctx, c)
	returned = true
	return err
}

var kinds = map[gate.Kind]Kind{gate.Read: Read, gate.Write: Write}
