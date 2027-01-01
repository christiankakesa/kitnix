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
	// Run is for a program that is started. What it does then is not among the accesses: see
	// the documentation of the package. If the call names a folder to start it in, that is one more
	// Access, to Read. Else it starts in Options.Dir.
	Run Kind = "run"
	// Network is for a server that a request is sent to. What it can know of the call is in the URL,
	// in the headers and, for ws, in the messages.
	Network Kind = "network"
)

// Access is one thing that a call will touch.
type Access struct {
	Kind Kind
	// Target is the absolute path without links: what is opened. For what does not exist
	// yet it is the nearest folder that does, and the rest as given. On Windows, a path on
	// another computer, such as \\server\share\a.txt, is told as it is given, since Windows
	// logs in to the server to look at it. This is done when Check has returned. If the path
	// then leads somewhere else, it is not opened.
	//
	// For Run it is the program by its own name, in its folder without links: many programs go
	// by their name, so the file itself can be a link. It is empty if the PATH has no such
	// program, and nothing is started then.
	//
	// For Network it is the URL as it is requested, with a name in other letters than those of
	// ASCII in the form that is looked up. Decide by its parts, as net/url gives them, and not by
	// the beginning of the text. It has the password, if there is one in it: do not
	// show or log that. A call can go to other pages of the same server, and from http to https there.
	// If it has a header Host that names another site, that is one more Access.
	//
	// It can have letters that turn the text around it, or that nobody sees: show it with %q.
	Target string
	// Given is the same as the call has it, for example ../notes.txt. With Call.Later it is the
	// same as Target.
	Given string
	// Tree says that Target is a folder, and that all that is in it can be touched. Links
	// that lead out of it are not followed.
	Tree bool
	// Inside says that Target is in Options.Dir, and that this is certain. Do not compare
	// the paths instead: links, .. and file systems that ignore case are easy to get wrong.
	// The log of a program that this Box has started is Inside, too, to be read.
	// For Run it is about the file of the program, where its links lead, and not about what the
	// program does.
	Inside bool
	// Args are what the program gets, for Run.
	Args []string
	// Tool says that the program is ffmpeg, ffprobe or whisper.cpp, which kap itself starts for
	// video and audio. Given is that name. Args is empty then, but the program does get arguments:
	// kap writes them, and the files in them are those of the other Access.
	Tool bool
}

// Call is a call that has not touched anything yet or, with Later, nothing of what it asks about.
type Call struct {
	Name string // of the tool
	// Args are the arguments as they came, to show or to log. To decide by them is not
	// safe: a tool can read them in another way. Decide by Access.
	Args json.RawMessage
	// Access is the most that the call touches, but for what the documentation of the package
	// says under "The check". It can be empty.
	Access []Access
	// Later says that the call is under way, and that a server sends it on to another one, which
	// is all that Access has. The URL comes from that server. This is no reason to trust it more: some
	// servers send a client on to any address that the first URL has in it, and that one can be of the
	// model. If the Check refuses it, the call ends. Meanwhile, the time limit of the call stands still.
	Later bool
}

// inside is the Check of a Box without one.
func inside(_ context.Context, c Call) error {
	for _, a := range c.Access {
		switch {
		case a.Kind == Run:
			return fmt.Errorf("this program does not allow %s to start programs: %s", c.Name, a.Given)
		case a.Kind == Network:
			return fmt.Errorf("this program does not allow %s to connect to servers", c.Name)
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
	return b.tell(ctx, Call{Name: name, Args: slices.Clone(args)}, g.Accesses())
}

// tell gives a call to the Check, with what it touches.
func (b *Box) tell(ctx context.Context, c Call, list []gate.Access) error {
	for _, a := range list {
		kind, ok := kinds[a.Kind]
		if !ok {
			return fmt.Errorf("%s touches something that kap has no name for: %s", c.Name, a.Given)
		}
		c.Access = append(c.Access, Access{Kind: kind, Target: a.Target, Given: a.Given, Tree: a.Tree, Inside: a.Inside, Args: a.Args, Tool: a.Tool})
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

var kinds = map[gate.Kind]Kind{gate.Read: Read, gate.Write: Write, gate.Run: Run, gate.Network: Network}
