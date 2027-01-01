// SPDX-License-Identifier: Apache-2.0

// Package core is the contract shared by the three kx modes (CLI, MCP, script).
//
// A command is a plain Go function from *Input to *Result. It knows nothing
// about argv, JSON-RPC or the interpreter: the modes only build an Input and
// render the Result.
package core

import (
	"context"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"time"

	"github.com/christiankakesa/kitnix/internal/fsx"
	"github.com/christiankakesa/kitnix/internal/gate"
)

// Kind is the type of a flag value.
type Kind int

const (
	Bool     Kind = iota
	String        // free text
	Int           // integer
	Duration      // Go duration: 500ms, 30s, 2m
	Strings       // repeatable string flag
)

// Flag describes one option of a command.
type Flag struct {
	Name    string // long name, without dashes
	Short   string // optional one-letter alias
	Kind    Kind
	Default string // textual default, parsed like user input
	Usage   string // one short line
	Hidden  bool   // accepted but not listed in help (aliases agents type from habit)
	NoOp    bool   // accepted and ignored; also left out of MCP schemas
	CLIOnly bool   // of no use over MCP: accepted there, but not published
	// Values, when set, are the only values the flag takes. MCP publishes
	// them as a JSON Schema enum; Usage must still name them for the CLI.
	Values []string
	// Verbatim, on a Strings flag, keeps a value that looks like a JSON list
	// whole in MCP calls: a message such as ["REQ","x"] is one value.
	Verbatim bool
}

// Arg describes one positional argument.
type Arg struct {
	Name     string
	Usage    string
	Required bool
	Variadic bool // last argument only: takes all remaining values
	// Values, when set, are the documented values of the argument (an
	// action, a method). MCP publishes them as a JSON Schema enum; Usage
	// must still name them for the CLI. Hidden aliases are left out.
	Values []string
}

// Command is one kx command.
type Command struct {
	Name     string
	Summary  string // one line, shown by `kx help`
	Args     []Arg
	Flags    []Flag
	Examples []string // shown by `kx help <cmd>`
	Notes    []string // facts to know before the first call: in the help and the MCP description
	// FixArgs, when set, completes the positional arguments before they are
	// checked and named, so every mode and every next: hint sees them whole.
	FixArgs func(pos []string) []string
	// Raw stops flag parsing at the first positional argument; everything
	// after it is passed through verbatim (used by `kx run`).
	Raw bool
	// NoPaging hides the global --offset flag (the command has its own window).
	NoPaging bool
	// Access lists what a call will touch, from its arguments alone: it opens
	// nothing. Run then does all of it through Input.Gate, which can refuse the
	// rest. Of a call that Run refuses for its arguments, it lists what it can.
	Access func(in *Input) []gate.Access
	Run    func(ctx context.Context, in *Input) (*Result, error)
}

// Flag returns the flag named name, or nil.
func (c *Command) Flag(name string) *Flag {
	for i := range c.Flags {
		if c.Flags[i].Name == name {
			return &c.Flags[i]
		}
	}
	for i := range globalFlags {
		if globalFlags[i].Name == name {
			return &globalFlags[i]
		}
	}
	return nil
}

func (c *Command) flagByShort(s string) *Flag {
	for i := range c.Flags {
		if c.Flags[i].Short == s {
			return &c.Flags[i]
		}
	}
	for i := range globalFlags {
		if globalFlags[i].Short == s {
			return &globalFlags[i]
		}
	}
	return nil
}

// Defaults shared by all commands.
const (
	DefaultLimit = 200       // output lines (or items) shown by default
	MaxLineRunes = 300       // longer lines are clipped
	MaxBytes     = 32 * 1024 // hard cap on one rendered output
)

// Global flags accepted by every command.
var globalFlags = []Flag{
	{Name: "json", Kind: Bool, Usage: "JSON output"},
	{Name: "limit", Kind: Int, Usage: "max lines/items (default 200)"},
	{Name: "offset", Kind: Int, Usage: "skip N lines/items"},
	{Name: "help", Short: "h", Kind: Bool, Usage: "show help for this command"},
}

// Mode tells a command (and the renderer) which transport is in use.
type Mode int

const (
	ModeCLI Mode = iota
	ModeMCP
	ModeScript
)

// Input is everything a command receives.
type Input struct {
	Cmd    *Command
	Args   []string // positional arguments, in order
	Stdin  io.Reader
	Dir    string // working directory; "" means the process cwd
	Mode   Mode
	Limit  int // always > 0 after parsing
	Offset int
	JSON   bool
	Whole  bool       // the call is for a program that wants all the data, such as kx.Data in kx eval
	Piped  bool       // set by a command that read Stdin: another call needs it again
	Gate   *gate.Gate // opens the files of the call; set by RunInput

	// Environ is the environment of the call, also for Command.Access: a command takes no
	// variable from os. Gate has the same.
	Environ gate.Environ

	vals  map[string]any // parsed flag values (explicitly set only)
	order []string       // flag names in the order the user set them
	named map[string]any // positional values by argument name (for Next)
}

func newInput(cmd *Command) *Input {
	return &Input{Cmd: cmd, vals: map[string]any{}, named: map[string]any{}, Limit: DefaultLimit}
}

func (in *Input) get(name string) any {
	if v, ok := in.vals[name]; ok {
		return v
	}
	f := in.Cmd.Flag(name)
	if f == nil {
		panic("kx: undeclared flag " + name + " in command " + in.Cmd.Name)
	}
	if f.Default == "" {
		return zeroOf(f.Kind)
	}
	v, err := parseValue(f, f.Default)
	if err != nil {
		panic("kx: bad default for flag " + name + ": " + err.Error())
	}
	return v
}

// IsSet reports whether the user gave the flag explicitly.
func (in *Input) IsSet(name string) bool { _, ok := in.vals[name]; return ok }

func (in *Input) Bool(name string) bool              { return in.get(name).(bool) }
func (in *Input) String(name string) string          { return in.get(name).(string) }
func (in *Input) Int(name string) int                { return in.get(name).(int) }
func (in *Input) Duration(name string) time.Duration { return in.get(name).(time.Duration) }
func (in *Input) Strings(name string) []string       { return in.get(name).([]string) }

// Arg returns positional argument i, or "".
func (in *Input) Arg(i int) string {
	if i < len(in.Args) {
		return in.Args[i]
	}
	return ""
}

// Path resolves p against the input's working directory.
func (in *Input) Path(p string) string {
	if p == "" {
		p = "."
	}
	if filepath.IsAbs(p) || in.Dir == "" || p == os.DevNull { // on Windows it has no folder
		return p
	}
	return filepath.Join(in.Dir, p)
}

// Folder is Path for a folder that files are written to under names of the command's own.
// These are put together by the text, for which a/.. is nothing, also if a is a link. So the
// folder that is told, looked at and written to must be the one of the text, too.
func (in *Input) Folder(p string) string { return in.Path(filepath.Clean(p)) }

// Access is the access to the files that a call names, for Command.Access; tree
// says that a folder is listed, with all that is in it.
func (in *Input) Access(k gate.Kind, tree bool, names ...string) []gate.Access {
	list := make([]gate.Access, len(names))
	for i, name := range names {
		list[i] = gate.Access{Kind: k, Given: name, Path: in.Path(name), Tree: tree}
	}
	return list
}

// LinksOut judges the links below the folders among paths, which are all that
// the call names.
func (in *Input) LinksOut(paths []string) *fsx.LinksOut {
	opened := make([]string, len(paths))
	for i, p := range paths {
		opened[i] = in.Path(p)
	}
	return fsx.NewLinksOut(in.Dir, opened)
}

// Window returns the [start,end) slice of total items selected by --offset and
// --limit: all of them for WholeData.
func (in *Input) Window(total int) (start, end int) {
	if in.WholeData() {
		return 0, total
	}
	start = min(max(in.Offset, 0), total)
	end = min(start+in.Limit, total)
	return start, end
}

// WholeData reports whether all the data is wanted: kx.Data in kx eval gets it
// unless it asks for a page. The default limit is there for what an agent
// reads; a script that counts or sums would be wrong without a sign of it.
// What is left out all the same goes in Result.Partial.
func (in *Input) WholeData() bool {
	return in.Whole && !in.IsSet("limit") && !in.IsSet("offset")
}

// Unbounded reports whether --json data keeps its size: what bounds it protects what a
// model reads, and a program gets it here.
func (in *Input) Unbounded() bool { return in.Whole || in.Mode == ModeScript }

// WholeLists is WholeData for --json data with lists inside of lists, which
// kx.Do with --json gets whole too.
func (in *Input) WholeLists() bool {
	return in.Unbounded() && !in.IsSet("limit") && !in.IsSet("offset")
}

// MaxItems is --limit for commands that do not page through Window.
func (in *Input) MaxItems() int {
	if in.WholeData() {
		return math.MaxInt
	}
	return in.Limit
}

func zeroOf(k Kind) any {
	switch k {
	case Bool:
		return false
	case Int:
		return 0
	case Duration:
		return time.Duration(0)
	case Strings:
		return []string(nil)
	case String:
		return ""
	default:
		return ""
	}
}

func parseValue(f *Flag, s string) (any, error) {
	switch f.Kind {
	case Bool:
		return strconv.ParseBool(s)
	case Int:
		return ParseInt(s)
	case Duration:
		if n, err := ParseInt(s); err == nil { // bare number = seconds
			const most = math.MaxInt64 / int64(time.Second)
			return time.Duration(max(-most, min(int64(n), most))) * time.Second, nil
		}
		return time.ParseDuration(s)
	case Strings:
		return []string{s}, nil
	case String:
		return s, nil
	default:
		return s, nil
	}
}

// ParseInt reads an integer. One that is out of reach means "all there is":
// it becomes the largest that can still be added to without an overflow.
func ParseInt(s string) (int, error) {
	const most = math.MaxInt / 4
	n, err := strconv.Atoi(s)
	if err != nil && !errors.Is(err, strconv.ErrRange) {
		return 0, err
	}
	return max(-most, min(n, most)), nil
}

// Registry holds the commands of the program, in help order.
type Registry struct {
	list  []*Command
	byKey map[string]*Command
}

// NewRegistry builds a registry from commands, keeping their order.
func NewRegistry(cmds ...*Command) *Registry {
	r := &Registry{byKey: map[string]*Command{}}
	for _, c := range cmds {
		r.Add(c)
	}
	return r
}

// Add registers c. It panics on duplicates: that is a programming error.
func (r *Registry) Add(c *Command) {
	if _, dup := r.byKey[c.Name]; dup {
		panic("kx: duplicate command " + c.Name)
	}
	r.list = append(r.list, c)
	r.byKey[c.Name] = c
}

// Get returns the command named name, or nil.
func (r *Registry) Get(name string) *Command { return r.byKey[name] }

// Commands returns all commands in registration order.
func (r *Registry) Commands() []*Command { return r.list }

// Names returns the sorted command names.
func (r *Registry) Names() []string {
	out := make([]string, 0, len(r.list))
	for _, c := range r.list {
		out = append(out, c.Name)
	}
	sort.Strings(out)
	return out
}
