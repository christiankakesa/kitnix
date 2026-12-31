// SPDX-License-Identifier: Apache-2.0

// Package tree implements `kx tree`: a directory tree with aggregated sizes.
package tree

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/fsx"
	"github.com/christiankakesa/kitnix/internal/gate"
)

// Command returns the `kx tree` command.
func Command() *core.Command {
	return &core.Command{
		Name:    "tree",
		Summary: "directory tree: file counts, sizes; respects .gitignore",
		Args:    []core.Arg{{Name: "path", Usage: "directories (default .)", Variadic: true}},
		Flags: []core.Flag{
			{Name: "depth", Short: "d", Kind: core.Int, Default: "2", Usage: "levels"},
			{Name: "dirs", Kind: core.Bool, Usage: "directories only"},
			{Name: "max-entries", Kind: core.Int, Default: "30", Usage: "per directory"},
			{Name: "glob", Short: "g", Kind: core.Strings, Usage: "list matching files, any depth; !glob excludes"},
			{Name: "hidden", Kind: core.Bool, Usage: "include dot files"},
			{Name: "no-ignore", Kind: core.Bool, Usage: "include ignored files"},
			{Name: "times", Kind: core.Bool, Usage: "show last change; with --glob, newest first"},
		},
		Examples: []string{"kx tree cmd internal -g '*.test.ts'"},
		Access:   func(in *core.Input) []gate.Access { return in.Access(gate.Read, true, given(in)...) },
		Run: func(ctx context.Context, in *core.Input) (*core.Result, error) {
			return list(ctx, in, MaxWalk)
		},
	}
}

// MaxWalk bounds the number of entries visited, so a huge tree cannot stall kx.
const MaxWalk = 500_000

// Node is a file or directory with aggregated totals.
type Node struct {
	Name string
	Dir  bool
	Link bool
	Size int64 // file size, or total size of the files below a directory
	// Time is the last change of a file, or of the newest file below a directory.
	// It is zero for a link and for a directory without files.
	Time     time.Time
	Files    int // files below a directory
	Dirs     int // directories below a directory
	Children []*Node
	// Unreadable: a directory whose content could not be listed.
	Unreadable bool
}

// Build walks root and returns its tree. truncated is true if there were more
// than most entries.
func Build(ctx context.Context, g *gate.Gate, root string, opt fsx.WalkOptions, most int) (n *Node, truncated bool, err error) {
	top := &Node{Name: ".", Dir: true}
	byRel := map[string]*Node{"": top}
	count := 0
	opt.OnUnreadable = func(rel string, _ error) {
		if n := byRel[rel]; n != nil {
			n.Unreadable = true
		}
	}
	err = g.Walk(ctx, root, opt, func(e fsx.Entry) error {
		count++
		if count > most {
			truncated = true
			return filepath.SkipAll
		}
		parent := byRel[parentRel(e.Rel)]
		if parent == nil {
			return nil
		}
		nd := &Node{Name: e.D.Name(), Dir: e.Dir, Link: e.D.Type()&os.ModeSymlink != 0}
		if !e.Dir && !nd.Link {
			if info, err := e.D.Info(); err == nil {
				nd.Size, nd.Time = info.Size(), info.ModTime()
			}
		}
		parent.Children = append(parent.Children, nd)
		if e.Dir {
			byRel[e.Rel] = nd
		}
		return nil
	})
	if err != nil {
		return nil, false, err
	}
	total(top)
	return top, truncated, nil
}

func parentRel(rel string) string {
	if i := strings.LastIndexByte(rel, '/'); i >= 0 {
		return rel[:i]
	}
	return ""
}

func total(n *Node) {
	if !n.Dir {
		return
	}
	n.Size, n.Files, n.Dirs, n.Time = 0, 0, 0, time.Time{}
	for _, c := range n.Children {
		total(c)
		n.Size += c.Size
		n.Time = later(n.Time, c.Time)
		if c.Dir {
			n.Dirs += 1 + c.Dirs
			n.Files += c.Files
		} else {
			n.Files++
		}
	}
	sort.SliceStable(n.Children, func(i, j int) bool {
		a, b := n.Children[i], n.Children[j]
		if a.Dir != b.Dir {
			return a.Dir
		}
		return a.Name < b.Name
	})
}

func later(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

// Entry is one printed line, also used for JSON.
type Entry struct {
	Path  string `json:"path"`
	Dir   bool   `json:"dir,omitempty"`
	Size  int64  `json:"size"`
	Files int    `json:"files,omitempty"`
	More  int    `json:"more,omitempty"` // entries hidden by --max-entries
	// Unreadable: a directory whose content could not be listed.
	Unreadable bool   `json:"unreadable,omitempty"`
	Modified   string `json:"modified,omitempty"` // with --times: Node.Time, RFC 3339 with fractions of a second
	time       time.Time
	text       string
	all        int // with More: the entries of the directory, shown or not
}

// addTimes shows the last change of each entry that has one.
func addTimes(entries []Entry) {
	for i := range entries {
		if e := &entries[i]; !e.time.IsZero() {
			e.text += "  " + e.time.Local().Format(time.DateTime)
			e.Modified = e.time.Local().Format(time.RFC3339Nano)
		}
	}
}

// clock is the time now, to compare the others with, in text and for JSON.
func clock() (text, data string) {
	now := time.Now()
	return now.Format(time.DateTime + " -0700"), now.Format(time.RFC3339Nano)
}

// Lines flattens the tree to printable entries, expanding depth levels.
func Lines(root *Node, depth, maxEntries int, dirsOnly bool) []Entry {
	var out []Entry
	out = append(out, Entry{Path: ".", Dir: true, Size: root.Size, Files: root.Files, time: root.Time,
		text: ". " + dirSummary(root)})
	var walk func(n *Node, prefix, indent string, level int)
	walk = func(n *Node, prefix, indent string, level int) {
		shown := 0
		var hidden struct {
			dirs, files int
			size        int64
			time        time.Time
		}
		for _, c := range n.Children {
			if dirsOnly && !c.Dir {
				continue
			}
			if shown >= maxEntries {
				if c.Dir {
					hidden.dirs++
				} else {
					hidden.files++
				}
				hidden.size += c.Size
				hidden.time = later(hidden.time, c.Time)
				continue
			}
			shown++
			p := prefix + c.Name
			switch {
			case c.Dir:
				out = append(out, Entry{Path: p + "/", Dir: true, Size: c.Size, Files: c.Files, Unreadable: c.Unreadable, time: c.Time,
					text: indent + c.Name + "/ " + dirSummary(c)})
				if level < depth && len(c.Children) > 0 {
					walk(c, p+"/", indent+"  ", level+1)
				}
			case c.Link:
				out = append(out, Entry{Path: p, text: indent + c.Name + "@"})
			default:
				out = append(out, Entry{Path: p, Size: c.Size, time: c.Time, text: indent + c.Name + " " + fsx.HumanSize(c.Size)})
			}
		}
		if hidden.dirs+hidden.files > 0 {
			var parts []string
			if hidden.dirs > 0 {
				parts = append(parts, plural(hidden.dirs, "dir"))
			}
			if hidden.files > 0 {
				parts = append(parts, plural(hidden.files, "file"))
			}
			more := hidden.dirs + hidden.files
			out = append(out, Entry{Path: prefix + "…", More: more, Size: hidden.size, all: shown + more, time: hidden.time,
				text: fmt.Sprintf("%s… %d more: %s, %s (--max-entries %d shows all)", indent, more,
					strings.Join(parts, ", "), fsx.HumanSize(hidden.size), shown+more)})
		}
	}
	walk(root, "", "", 1)
	return out
}

// rootLines are the Lines of a folder, with paths that start with the one given.
func rootLines(root *Node, given string, depth, maxEntries int, dirsOnly bool) []Entry {
	all := Lines(root, depth, maxEntries, dirsOnly)
	if given == "." {
		return all
	}
	for i := 1; i < len(all); i++ {
		suffix := ""
		if all[i].Dir {
			suffix = "/"
		}
		all[i].Path = fsx.Display(given, all[i].Path) + suffix
	}
	all[0].Path = filepath.ToSlash(given)
	all[0].text = filepath.ToSlash(given) + " " + dirSummary(root)
	return all
}

func dirSummary(n *Node) string {
	if n.Unreadable {
		return "not readable"
	}
	if n.Files == 0 && n.Dirs == 0 {
		return "empty"
	}
	return plural(n.Files, "file") + ", " + fsx.HumanSize(n.Size)
}

func plural(n int, w string) string {
	if n == 1 {
		return "1 " + w
	}
	return strconv.Itoa(n) + " " + w + "s"
}

// vcsSummary names the version control directories the walk left out, so that
// nobody concludes from the tree that they do not exist.
func vcsSummary(vcs map[string]int) string {
	names := make([]string, 0, len(vcs))
	for name := range vcs {
		names = append(names, name)
	}
	sort.Strings(names)
	for i, name := range names {
		if n := vcs[name]; n > 1 {
			names[i] = fmt.Sprintf("%s (in %d directories)", name, n)
		}
	}
	return strings.Join(names, ", ")
}

// folder is a directory to list: its path as given, and the one to open.
type folder struct{ given, osPath string }

// given are the paths of a call.
func given(in *core.Input) []string {
	if len(in.Args) == 0 {
		return []string{"."}
	}
	paths := slices.Clone(in.Args)
	for i, p := range paths {
		paths[i] = cmp.Or(p, ".")
	}
	return paths
}

// real is the folder's path without links, the same however it was given.
func (f folder) real(g *gate.Gate) string {
	if p, err := g.RealPath(f.osPath); err == nil {
		return p
	}
	return f.osPath
}

// addNew adds what is below n, the folder path, to sum. What is in seen was
// below a folder before, and is left out. A folder inside another one can have
// more than that one shows of it, when it is ignored there.
func addNew(sum, n *Node, path string, seen map[string]bool) {
	for _, c := range n.Children {
		p := filepath.Join(path, c.Name)
		if !seen[p] {
			seen[p] = true
			if c.Dir {
				sum.Dirs++
			} else {
				sum.Files++
				sum.Size += c.Size
			}
		}
		addNew(sum, c, p, seen)
	}
}

// folders checks the paths of a call. One bad path among several should not
// hide the others: it is only an error when all are bad.
func folders(in *core.Input) (good []folder, skipped []string, err error) {
	for _, p := range given(in) {
		f := folder{p, in.Path(p)}
		st, statErr := in.Gate.Stat(f.osPath)
		switch {
		case statErr != nil:
			err = core.PathErr(p, statErr)
		case !st.IsDir():
			err = core.Errf(core.ExitUsage, "kx read "+core.Quote(p), "%s is a file, not a directory", p)
		default:
			good = append(good, f)
			continue
		}
		skipped = append(skipped, core.AsError(err).Msg)
	}
	if len(good) > 0 {
		err = nil
	}
	return good, skipped, err
}

// addRoots says in the data of a result which folders were listed, and which
// not. One folder is "root", as it was before there could be several.
func addRoots(data map[string]any, in *core.Input, listed []folder, skipped []string) {
	if len(in.Args) < 2 {
		data["root"] = filepath.ToSlash(listed[0].given)
		return
	}
	roots := make([]string, len(listed))
	for i, f := range listed {
		roots[i] = filepath.ToSlash(f.given)
	}
	data["roots"] = roots
	if len(skipped) > 0 {
		data["skipped"] = skipped
	}
}

func skippedLines(skipped []string) []string {
	lines := make([]string, len(skipped))
	for i, s := range skipped {
		lines[i] = "skipped: " + s
	}
	return lines
}

// listFiles is the tree with --glob: the matching files, one path per line.
func listFiles(ctx context.Context, in *core.Input, dirs []folder, skipped []string, maxWalk int) (*core.Result, error) {
	for _, f := range []string{"dirs", "max-entries"} {
		if in.IsSet(f) {
			call := map[string]string{"dirs": "", "max-entries": ""}
			if in.IsSet("max-entries") && !in.IsSet("limit") {
				call["limit"] = strconv.Itoa(max(in.Int("max-entries"), 1))
			}
			return nil, core.UsageErr("--glob lists files, paged with --limit and --offset: "+in.Invocation(call), "--glob and --%s cannot be combined", f)
		}
	}
	globs, bad := fsx.ParseGlobs(in.Strings("glob"))
	if globs == nil {
		return nil, core.UsageErr(fsx.GlobHelp, "bad --glob %q", bad)
	}
	files, size, count, truncated := []Entry{}, int64(0), 0, false
	var unreadable []string
	var listed []folder
	var failed error
	seen := map[string]bool{} // a file below two of the folders is listed once
	for _, d := range dirs {
		if truncated {
			skipped = append(skipped, d.given+": not reached")
			continue
		}
		before, top := count, d.real(in.Gate)
		opt := fsx.WalkOptions{Hidden: in.Bool("hidden"), NoIgnore: in.Bool("no-ignore"),
			OnUnreadable: func(rel string, _ error) { unreadable = append(unreadable, fsx.Display(d.given, rel)+"/") }}
		err := in.Gate.Walk(ctx, d.osPath, opt, func(e fsx.Entry) error {
			if count++; count > maxWalk {
				truncated = true
				return filepath.SkipAll
			}
			f := Entry{Path: fsx.Display(d.given, e.Rel)}
			if e.Dir || in.IsSet("depth") && strings.Count(e.Rel, "/") >= in.Int("depth") || !globs.Match(e.Rel, f.Path) {
				return nil
			}
			// Not before the globs: one may fit the file only from a later folder.
			if len(dirs) > 1 {
				key := filepath.Join(top, e.Rel)
				if seen[key] {
					return nil
				}
				seen[key] = true
			}
			f.text = f.Path + "@"
			if e.D.Type()&os.ModeSymlink == 0 {
				if info, err := e.D.Info(); err == nil {
					f.Size, f.time = info.Size(), info.ModTime()
				}
				f.text = f.Path + " " + fsx.HumanSize(f.Size)
			}
			size += f.Size
			files = append(files, f)
			return nil
		})
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err != nil {
			failed = core.PathErr(d.given, err)
			skipped = append(skipped, core.AsError(failed).Msg)
			continue
		}
		if truncated && before == maxWalk { // nothing of it was read
			skipped = append(skipped, d.given+": not reached")
			continue
		}
		listed = append(listed, d)
	}
	if len(listed) == 0 {
		return nil, failed
	}
	first := plural(len(files), "file") + ", " + fsx.HumanSize(size)
	data := map[string]any{"files": len(files), "size": size, "partial": truncated}
	if in.Bool("times") {
		slices.SortFunc(files, func(a, b Entry) int {
			return cmp.Or(b.time.Compare(a.time), strings.Compare(a.Path, b.Path))
		})
		addTimes(files)
		now, rfc := clock()
		first += "; newest first, now " + now
		data["now"] = rfc
	}
	start, end := in.Window(len(files))
	res := &core.Result{Lines: []string{first}, Truncated: truncated}
	data["entries"] = files[start:end]
	addRoots(data, in, listed, skipped)
	if len(files) == 0 {
		res.Exit, res.Lines = core.ExitNoMatch, []string{"no files"}
		if hint := globs.Hint(); hint != "" {
			res.Lines = strings.Split(hint, "\n")
			data["hint"] = hint
		}
	}
	for _, f := range files[start:end] {
		res.Lines = append(res.Lines, f.text)
	}
	if truncated {
		res.Footer = []string{fmt.Sprintf("… stopped after %d entries; the list is partial. next: run kx tree on a subdirectory", maxWalk)}
	}
	if n := len(unreadable); n > 0 {
		names := strings.Join(unreadable[:min(n, 3)], ", ")
		if n > 3 {
			names += ", …"
		}
		res.Footer = append(res.Footer, fmt.Sprintf("%d not readable: %s", n, names))
		data["unreadable"] = unreadable
	}
	res.Footer = append(res.Footer, skippedLines(skipped)...)
	res.Data = data
	res.Page = core.OffsetPage("files", start, end, len(files), 1)
	res.Page.Items = "entries"
	return res, nil
}

// list runs the command. maxWalk is the most entries to visit, in all folders.
func list(ctx context.Context, in *core.Input, maxWalk int) (*core.Result, error) {
	depth, maxEntries := in.Int("depth"), in.Int("max-entries")
	if depth < 1 || maxEntries < 1 {
		return nil, core.UsageErr("use --depth 1 or more and --max-entries 1 or more", "--depth and --max-entries must be positive")
	}
	dirs, skipped, err := folders(in)
	if err != nil {
		return nil, err
	}
	if in.IsSet("glob") {
		return listFiles(ctx, in, dirs, skipped, maxWalk)
	}
	vcs := map[string]int{}
	opt := fsx.WalkOptions{Hidden: in.Bool("hidden"), NoIgnore: in.Bool("no-ignore"), OnVCS: func(name string) { vcs[name]++ }}
	var all []Entry
	var listed []folder
	var failed error
	sum, walked, truncated := &Node{}, 0, false // of all folders
	seen := map[string]bool{}                   // what is below two of them counts once
	for _, d := range dirs {
		if truncated {
			skipped = append(skipped, d.given+": not reached")
			continue
		}
		left := maxWalk - walked
		root, cut, err := Build(ctx, in.Gate, d.osPath, opt, left)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err != nil {
			failed = core.PathErr(d.given, err)
			skipped = append(skipped, core.AsError(failed).Msg)
			continue
		}
		truncated = cut
		if cut && left == 0 { // nothing of it was read
			skipped = append(skipped, d.given+": not reached")
			continue
		}
		listed = append(listed, d)
		walked += root.Files + root.Dirs
		if len(dirs) > 1 {
			addNew(sum, root, d.real(in.Gate), seen)
		} else {
			sum = root
		}
		lines := rootLines(root, d.given, depth, maxEntries, in.Bool("dirs"))
		if len(in.Args) > 1 { // or the next folder looks like one in this
			for i := range lines[1:] {
				lines[i+1].text = "  " + lines[i+1].text
			}
		}
		all = append(all, lines...)
	}
	if len(listed) == 0 {
		return nil, failed
	}
	if in.Bool("times") {
		addTimes(all)
	}
	start, end := in.Window(len(all))
	res := &core.Result{}
	for _, e := range all[start:end] {
		res.Lines = append(res.Lines, e.text)
	}
	if truncated {
		res.Footer = append(res.Footer, fmt.Sprintf("… stopped after %d entries; totals are partial. next: run kx tree on a subdirectory", maxWalk))
	}
	res.Footer = append(res.Footer, skippedLines(skipped)...)
	data := map[string]any{"entries": all[start:end], "files": sum.Files, "dirs": sum.Dirs, "size": sum.Size, "partial": truncated}
	if in.Bool("times") {
		now, rfc := clock()
		res.Footer = append(res.Footer, "last change of each file, and of the newest one in a folder; now "+now)
		data["now"] = rfc
	}
	addRoots(data, in, listed, skipped)
	if len(vcs) > 0 {
		res.Footer = append([]string{"not shown: " + vcsSummary(vcs)}, res.Footer...)
		data["vcs_skipped"] = vcs
	}
	// Paging ends where --max-entries cuts a directory. The entries before the
	// first cut keep their place when it is raised, so the rest starts there.
	// Only for a caller who set it: the default is there to keep a tree short.
	first := slices.IndexFunc(all, func(e Entry) bool { return e.More > 0 })
	res.Truncated = truncated || first >= 0
	if in.IsSet("max-entries") && start > 0 && end == len(all) && first >= 0 {
		most := 0
		for _, e := range all {
			most = max(most, e.all)
		}
		res.Notes = append(res.Notes, "next: "+in.Invocation(map[string]string{"max-entries": strconv.Itoa(most), "offset": strconv.Itoa(first)}))
	}
	res.Data = data
	res.Page = core.OffsetPage("entries", start, end, len(all), 0)
	res.Page.Items = "entries"
	return res, nil
}
