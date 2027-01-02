// SPDX-License-Identifier: Apache-2.0

package core

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

// grouped reports whether s is short flags without a value, of which the last one
// can be a flag with its value.
func grouped(cmd *Command, s string) bool {
	for i := range s {
		f := cmd.flagByShort(s[i : i+1])
		if f == nil || f.Kind != Bool {
			return f != nil
		}
	}
	return true
}

// ParseArgs parses argv (everything after the command name) for cmd.
// Flags may appear before, between or after positional arguments.
// "--" ends flag parsing. For Raw commands, the first positional ends it too.
func ParseArgs(cmd *Command, argv []string) (*Input, error) {
	in := newInput(cmd)
	var pos []string
	for i := 0; i < len(argv); i++ {
		a := argv[i]
		if a == "--" {
			pos = append(pos, argv[i+1:]...)
			break
		}
		if len(a) < 2 || a[0] != '-' || isNumber(a) {
			pos = append(pos, a)
			if cmd.Raw {
				pos = append(pos, argv[i+1:]...)
				break
			}
			continue
		}
		var f *Flag
		var name, val string
		hasVal := false
		if strings.HasPrefix(a, "--") {
			name = a[2:]
			if k := strings.IndexByte(name, '='); k >= 0 {
				name, val, hasVal = name[:k], name[k+1:], true
			}
			f = cmd.Flag(name)
		} else {
			name = a[1:2]
			if len(a) > 2 {
				val, hasVal = a[2:], true
				if k := strings.IndexByte(val, '='); k == 0 {
					val = val[1:]
				}
			}
			f = cmd.flagByShort(name)
			if f != nil && f.Kind == Bool && hasVal {
				if grouped(cmd, a[2:]) { // -xy is -x -y
					argv = slices.Concat(argv[:i], []string{"-" + name, "-" + a[2:]}, argv[i+1:])
					i--
					continue
				}
				return nil, UsageErr(helpHint(cmd), "flag -%s takes no value (got %q)", name, a)
			}
		}
		if f == nil {
			return nil, unknownFlag(cmd, a)
		}
		if f.Kind == Bool {
			if !hasVal {
				val = "true"
			}
		} else if !hasVal {
			if i+1 >= len(argv) {
				return nil, UsageErr(helpHint(cmd), "flag --%s needs a value", f.Name)
			}
			i++
			val = argv[i]
		}
		if err := in.set(f, val); err != nil {
			return nil, err
		}
	}
	if err := in.setPositional(pos); err != nil {
		return nil, err
	}
	return in, in.finish()
}

// ParseParams builds an Input from named JSON parameters (MCP mode).
// Positional arguments are addressed by their Arg.Name.
func ParseParams(cmd *Command, params map[string]any) (*Input, error) { // any-ok: decoded JSON
	in := newInput(cmd)
	in.Mode = ModeMCP
	params = fileAlias(cmd, params)
	var pos []string
	keys := make([]string, 0, len(params))
	for k := range params {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, a := range cmd.Args {
		v, ok := params[a.Name]
		if !ok || v == nil {
			continue
		}
		if a.Variadic || a.Name == "path" || a.Name == "file" {
			v = textList(v)
		}
		vals, err := toStrings(v)
		if err != nil {
			return nil, UsageErr(helpHint(cmd), "parameter %q: %v", a.Name, err)
		}
		if !a.Variadic && len(vals) != 1 {
			return nil, UsageErr(helpHint(cmd), "parameter %q takes one value", a.Name)
		}
		pos = append(pos, vals...)
	}
	for _, k := range keys {
		if isArgName(cmd, k) {
			continue
		}
		f := cmd.Flag(strings.ReplaceAll(k, "_", "-"))
		if f == nil {
			return nil, UsageErr(helpHint(cmd), "unknown parameter %q", k)
		}
		v := params[k]
		if v == nil {
			continue // null: not given
		}
		if f.Kind == Strings && !f.Verbatim {
			v = textList(v)
		}
		vals, err := toStrings(v)
		if err != nil {
			return nil, UsageErr(helpHint(cmd), "parameter %q: %v", k, err)
		}
		for _, s := range vals {
			if err := in.set(f, s); err != nil {
				return nil, err
			}
		}
	}
	if err := in.setPositional(pos); err != nil {
		return nil, err
	}
	return in, in.finish()
}

// fileAlias accepts "path" for "file" and the reverse: some commands use one
// name, some the other, and a caller that just used one guesses wrong.
func fileAlias(cmd *Command, params map[string]any) map[string]any {
	known := func(k string) bool { return isArgName(cmd, k) || cmd.Flag(k) != nil }
	for given, own := range map[string]string{"path": "file", "file": "path"} {
		v, ok := params[given]
		if _, both := params[own]; !ok || both || known(given) || !known(own) {
			continue
		}
		params = maps.Clone(params)
		delete(params, given)
		params[own] = v
		return params
	}
	return params
}

func isArgName(cmd *Command, k string) bool {
	for _, a := range cmd.Args {
		if a.Name == k {
			return true
		}
	}
	return false
}

// textList undoes a habit of small models: a list sent as its JSON text,
// "[\"a\",\"b\"]" instead of ["a","b"]. Any other value is returned as it is,
// so a file named [id].tsx stays one.
func textList(v any) any {
	s, ok := v.(string)
	if !ok || !strings.HasPrefix(strings.TrimSpace(s), "[") {
		return v
	}
	var items []string
	if json.Unmarshal([]byte(s), &items) != nil {
		return v
	}
	list := make([]any, len(items))
	for i, it := range items {
		list[i] = it
	}
	return list
}

func toStrings(v any) ([]string, error) {
	switch t := v.(type) {
	case string:
		return []string{t}, nil
	case bool:
		return []string{strconv.FormatBool(t)}, nil
	case float64:
		return []string{strconv.FormatFloat(t, 'f', -1, 64)}, nil
	case json.Number:
		return []string{t.String()}, nil
	case []any:
		out := make([]string, 0, len(t))
		for _, e := range t {
			s, err := toStrings(e)
			if err != nil || len(s) != 1 {
				return nil, fmt.Errorf("array items must be strings")
			}
			out = append(out, s[0])
		}
		return out, nil
	case map[string]any:
		b, _ := json.Marshal(t)
		return []string{string(b)}, nil
	default:
		return nil, fmt.Errorf("unsupported value type %T", v)
	}
}

func (in *Input) set(f *Flag, raw string) error {
	v, err := parseValue(f, raw)
	if err != nil {
		want := map[Kind]string{Bool: "true or false", Int: "an integer", Duration: "a duration like 30s or 2m"}[f.Kind]
		return UsageErr(helpHint(in.Cmd), "flag --%s: %q is not %s", f.Name, raw, want)
	}
	prev, seen := in.vals[f.Name]
	if seen && f.Kind != Strings {
		// Keeping only the last value would hide the first from the caller,
		// who then acts on output it never asked for (issue #4).
		return UsageErr(fmt.Sprintf("pass --%s once, or run kx %s once per value; %s", f.Name, in.Cmd.Name, helpHint(in.Cmd)),
			"flag --%s given twice (%v, then %s); it takes one value", f.Name, prev, raw)
	}
	if f.Kind == Strings && seen {
		v = append(prev.([]string), raw)
	}
	if !seen {
		in.order = append(in.order, f.Name)
	}
	in.vals[f.Name] = v
	return nil
}

func (in *Input) setPositional(pos []string) error {
	cmd := in.Cmd
	if cmd.FixArgs != nil {
		pos = cmd.FixArgs(pos)
	}
	req, max := 0, 0
	for _, a := range cmd.Args {
		if a.Required {
			req++
		}
		if a.Variadic {
			max = -1
		} else if max >= 0 {
			max++
		}
	}
	if in.Bool("help") {
		in.Args = pos
		return nil
	}
	if len(pos) < req {
		missing := cmd.Args[len(pos)].Name
		for _, a := range cmd.Args[len(pos):] {
			if a.Required {
				missing = a.Name
				break
			}
		}
		return UsageErr(helpHint(cmd), "missing argument <%s>", missing)
	}
	if max >= 0 && len(pos) > max {
		return UsageErr(helpHint(cmd), "too many arguments: %q (kx %s takes %d)", strings.Join(pos[max:], " "), cmd.Name, max)
	}
	in.Args = pos
	for i, a := range cmd.Args {
		if i >= len(pos) {
			break
		}
		if a.Variadic {
			in.named[a.Name] = pos[i:]
			break
		}
		in.named[a.Name] = pos[i]
	}
	return nil
}

func (in *Input) finish() error {
	in.JSON = in.Bool("json")
	if in.IsSet("limit") {
		in.Limit = in.Int("limit")
		if in.Limit <= 0 {
			return UsageErr("use --limit with a value of 1 or more", "--limit must be positive")
		}
	}
	in.Offset = in.Int("offset")
	if in.Offset < 0 {
		return UsageErr("use --offset 0 or more", "--offset must not be negative")
	}
	return nil
}

func isNumber(s string) bool {
	_, err := strconv.ParseFloat(s, 64)
	return err == nil
}

func helpHint(cmd *Command) string { return "kx help " + cmd.Name }

// meanLimit are names that callers give --limit. By its letters, lines is nearer to --times, which
// runs a program again and again.
var meanLimit = []string{"lines", "max-lines"}

// shortFlags matches one short flag or a few together, maybe with a value: -L, -L2, -rn.
var shortFlags = regexp.MustCompile(`^-[A-Za-z]{1,3}([=0-9].*)?$`)

// habits are short flags of other programs, alone or with a number, and the flag of the command
// that does the same.
var habits = map[string]string{"read -m": "limit", "search -m": "max-per-file", "tree -L": "depth"}

var aHabit = regexp.MustCompile(`^-[A-Za-z](=?[0-9]+)?$`)

func unknownFlag(cmd *Command, a string) error {
	name := strings.TrimLeft(a, "-")
	if k := strings.IndexByte(name, '='); k >= 0 {
		name = name[:k]
	}
	if slices.Contains(meanLimit, name) && cmd.Name != "edit" { // which shows all, and may be meant to take a range
		name = "limit"
	}
	best, bestD := "", 3
	short := shortFlags.MatchString(a)
	if short {
		if h := habits[cmd.Name+" "+a[:2]]; h != "" && aHabit.MatchString(a) {
			name = h
		}
		bestD = 1 // so few letters are near to many names
	}
	all := append(append([]Flag{}, cmd.Flags...), globalFlags...)
	for _, f := range all {
		if d := editDistance(name, f.Name); d < bestD {
			best, bestD = f.Name, d
		}
	}
	next := helpHint(cmd)
	switch {
	case best != "":
		next = "did you mean --" + best + "? (" + next + ")"
	case short && len(cmd.Args) > 0 && cmd.Args[0].Name == "pattern": // -O2 can be meant as one
		next += "; a pattern that starts with '-' goes after --"
	case !short && !strings.HasPrefix(a, "--"):
		next = "to pass a value starting with '-', put it after --; see " + next
	}
	return UsageErr(next, "unknown flag %s for kx %s", a, cmd.Name)
}

func editDistance(a, b string) int {
	prev := make([]int, len(b)+1)
	cur := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			c := 1
			if a[i-1] == b[j-1] {
				c = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+c)
		}
		prev, cur = cur, prev
	}
	return prev[len(b)]
}

// InvocationFor is Invocation with other values for the first argument, which
// takes several.
func (in *Input) InvocationFor(args []string, overrides map[string]string) string {
	other := *in
	other.Args, other.named = args, maps.Clone(in.named)
	if other.named == nil {
		other.named = map[string]any{}
	}
	other.named[in.Cmd.Args[0].Name] = args
	return other.Invocation(overrides)
}

// Call is a call of a command as MCP has it: the arguments by name, with _ for -.
type Call struct {
	Name string
	Args json.RawMessage // an object
}

// String is the call as text: the name, then the arguments.
func (c Call) String() string { return c.Name + " " + string(c.Args) }

// call is this command again with some flags changed, as in Invocation.
func (in *Input) call(overrides map[string]string) Call {
	args := map[string]any{}
	maps.Copy(args, in.named)
	for _, f := range in.flagsWith(overrides) {
		args[strings.ReplaceAll(f.k, "-", "_")] = jsonValue(in.Cmd.Flag(f.k), f.v)
	}
	// No HTML escaping: a jq query like .a > 1 must read as typed.
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(args)
	return Call{Name: in.Cmd.Name, Args: bytes.TrimSuffix(b.Bytes(), []byte("\n"))}
}

type flagValue struct {
	k string
	v any
}

// flagsWith are the flags of this call with some changed: first those that it
// has, in their order. A value of "" removes a flag.
func (in *Input) flagsWith(overrides map[string]string) []flagValue {
	var flags []flagValue
	seen := map[string]bool{}
	for _, name := range in.order {
		if name == "help" {
			continue
		}
		v := in.vals[name]
		if o, ok := overrides[name]; ok {
			seen[name] = true
			if o == "" {
				continue
			}
			v = o
		}
		flags = append(flags, flagValue{name, v})
	}
	extra := make([]string, 0, len(overrides))
	for name := range overrides {
		if !seen[name] && overrides[name] != "" {
			extra = append(extra, name)
		}
	}
	sort.Strings(extra)
	for _, name := range extra {
		flags = append(flags, flagValue{name, overrides[name]})
	}
	return flags
}

// Invocation renders how to call this command again with some flags changed,
// in the syntax of the current mode. It is used for "next:" hints.
// A value of "" in overrides removes that flag.
func (in *Input) Invocation(overrides map[string]string) string {
	if in.Mode == ModeMCP {
		return in.call(overrides).String()
	}
	parts := []string{"kx", in.Cmd.Name}
	// Arguments that look like flags go last, after "--".
	last := in.Cmd.Raw || slices.ContainsFunc(in.Args, func(a string) bool { return len(a) > 1 && a[0] == '-' && !isNumber(a) })
	for _, a := range in.Args {
		if last {
			break
		}
		parts = append(parts, Quote(a))
	}
	for _, f := range in.flagsWith(overrides) {
		fl := in.Cmd.Flag(f.k)
		switch v := f.v.(type) {
		case bool:
			if v {
				parts = append(parts, "--"+f.k)
			}
		case []string:
			for _, s := range v {
				parts = append(parts, "--"+f.k, Quote(s))
			}
		case time.Duration:
			parts = append(parts, "--"+f.k, v.String())
		default:
			s := fmt.Sprint(v)
			if fl != nil && fl.Kind == Bool {
				if s == "true" {
					parts = append(parts, "--"+f.k)
				}
				continue
			}
			parts = append(parts, "--"+f.k, Quote(s))
		}
	}
	if last && len(in.Args) > 0 {
		parts = append(parts, "--")
		for _, a := range in.Args {
			parts = append(parts, Quote(a))
		}
	}
	return strings.Join(parts, " ")
}

func jsonValue(f *Flag, v any) any {
	if s, ok := v.(string); ok && f != nil {
		if pv, err := parseValue(f, s); err == nil {
			v = pv
		}
	}
	if d, ok := v.(time.Duration); ok {
		return d.String()
	}
	return v
}

func unsafeRune(r rune) bool {
	switch {
	case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		return false
	default:
		return !strings.ContainsRune("-_./:,=+@%", r)
	}
}

// Quote quotes s for a POSIX shell when needed.
func Quote(s string) string {
	if s == "" {
		return "''"
	}
	if strings.IndexFunc(s, unsafeRune) < 0 {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
