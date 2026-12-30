// SPDX-License-Identifier: Apache-2.0

package core

import (
	"cmp"
	"fmt"
	"runtime/debug"
	"strings"
)

// Version is set at build time with -ldflags "-X github.com/christiankakesa/kitnix/internal/core.Version=…"
// (make build, make dist). Without it, as after
// `go install github.com/christiankakesa/kitnix/cmd/kx@v0.1.0` or in another
// program, it is the module version Go recorded in the binary.
var Version = "dev"

const modulePath = "github.com/christiankakesa/kitnix"

func init() {
	if Version != "dev" {
		return
	}
	if bi, ok := debug.ReadBuildInfo(); ok {
		Version = cmp.Or(moduleVersion(bi), Version)
	}
}

// moduleVersion is the version of the module of kx in a program, which can be
// another one than kx. It is empty if it is not known, as for a local copy.
func moduleVersion(bi *debug.BuildInfo) string {
	for _, m := range append([]*debug.Module{&bi.Main}, bi.Deps...) {
		if m.Path != modulePath {
			continue
		}
		if m.Replace != nil {
			m = m.Replace
		}
		if m.Version != "(devel)" {
			return m.Version
		}
	}
	return ""
}

// GeneralHelp is `kx help`. It must stay within 30 lines (tested).
func GeneralHelp(reg *Registry) string {
	var b strings.Builder
	b.WriteString("kx " + Version + ": local tools for AI coding agents. Bounded output, stable exit codes.\n")
	b.WriteString("usage: kx <command> [args] [flags]    details: kx help <command>\n\n")
	width := 0
	for _, c := range reg.Commands() {
		width = max(width, len(c.Name))
	}
	for _, c := range reg.Commands() {
		fmt.Fprintf(&b, "  %-*s  %s\n", width, c.Name, c.Summary)
	}
	b.WriteString("\nglobal flags: --json  --limit N (default 200)  --offset N  -h  --version\n")
	b.WriteString("exit codes: 0 ok, 1 no match, 2 usage, 3 not found, 4 precondition failed,\n")
	b.WriteString("  5 tool missing, 6 timeout, 7 failed, 8 limit, 10 internal (kx help exit-codes)\n")
	return b.String()
}

// CommandHelp is `kx help <cmd>`. It must stay within 15 lines (tested).
func CommandHelp(c *Command) string {
	var b strings.Builder
	b.WriteString("usage: kx " + c.Name)
	for _, a := range c.Args {
		s := "<" + a.Name + ">"
		if a.Variadic {
			s = "<" + a.Name + ">..."
		}
		if !a.Required {
			s = "[" + s + "]"
		}
		b.WriteString(" " + s)
	}
	if len(c.Flags) > 0 {
		b.WriteString(" [flags]")
	}
	b.WriteString("\n" + c.Summary + "\n")
	width := 0
	labels := make([]string, len(c.Flags))
	for i, f := range c.Flags {
		if f.Hidden {
			continue
		}
		l := "--" + f.Name
		if f.Short != "" {
			l = "-" + f.Short + ", " + l
		}
		switch f.Kind {
		case Int:
			l += " N"
		case Duration:
			l += " D"
		case String, Strings:
			l += " S"
		case Bool: // takes no value
		}
		labels[i] = l
		width = max(width, len(l))
	}
	for i, f := range c.Flags {
		if f.Hidden {
			continue
		}
		u := f.Usage
		if f.Default != "" && f.Kind != Bool {
			u += " (default " + f.Default + ")"
		}
		fmt.Fprintf(&b, "  %-*s  %s\n", width, labels[i], u)
	}
	for _, n := range c.Notes {
		b.WriteString("  " + n + "\n")
	}
	for _, e := range c.Examples {
		b.WriteString("  e.g. " + e + "\n")
	}
	b.WriteString("global: --json --limit N")
	if !c.NoPaging {
		b.WriteString(" --offset N")
	}
	b.WriteString("\n")
	return b.String()
}

func helpOutcome(reg *Registry, args []string) Outcome {
	if len(args) == 0 {
		return Outcome{Stdout: GeneralHelp(reg)}
	}
	if args[0] == "exit-codes" {
		return Outcome{Stdout: strings.Join(ExitCodeTable, "\n") + "\n"}
	}
	c := reg.Get(args[0])
	if c == nil {
		return errOutcome(false, unknownCommand(reg, args[0]))
	}
	return Outcome{Stdout: CommandHelp(c)}
}
