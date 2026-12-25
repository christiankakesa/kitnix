// SPDX-License-Identifier: Apache-2.0

// Package tree implements `kx tree`: a directory tree with aggregated sizes.
package tree

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/fsx"
)

// Command returns the `kx tree` command.
func Command() *core.Command {
	return &core.Command{
		Name:    "tree",
		Summary: "directory tree with file counts and sizes; respects .gitignore",
		Args:    []core.Arg{{Name: "path", Usage: "directory (default .)"}},
		Flags: []core.Flag{
			{Name: "depth", Short: "d", Kind: core.Int, Default: "2", Usage: "levels to expand"},
			{Name: "dirs", Kind: core.Bool, Usage: "directories only"},
			{Name: "max-entries", Kind: core.Int, Default: "30", Usage: "entries per directory"},
			{Name: "glob", Short: "g", Kind: core.Strings, Usage: "list matching files, any depth; !glob excludes"},
			{Name: "hidden", Kind: core.Bool, Usage: "include dot files"},
			{Name: "no-ignore", Kind: core.Bool, Usage: "include ignored files"},
		},
		Examples: []string{"kx tree internal --depth 3 --dirs", "kx tree -g '*.test.ts'"},
		Run:      run,
	}
}

// MaxWalk bounds the number of entries visited, so a huge tree cannot stall kx.
const MaxWalk = 500_000

// Node is a file or directory with aggregated totals.
type Node struct {
	Name     string
	Dir      bool
	Link     bool
	Size     int64 // file size, or total size of the files below a directory
	Files    int   // files below a directory
	Dirs     int   // directories below a directory
	Children []*Node
	// Unreadable: a directory whose content could not be listed.
	Unreadable bool
}

// Build walks root and returns its tree. truncated is true if MaxWalk was hit.
func Build(root string, opt fsx.WalkOptions) (n *Node, truncated bool, err error) {
	top := &Node{Name: ".", Dir: true}
	byRel := map[string]*Node{"": top}
	count := 0
	opt.OnUnreadable = func(rel string, _ error) {
		if n := byRel[rel]; n != nil {
			n.Unreadable = true
		}
	}
	err = fsx.Walk(root, opt, func(e fsx.Entry) error {
		count++
		if count > MaxWalk {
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
				nd.Size = info.Size()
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
	n.Size, n.Files, n.Dirs = 0, 0, 0
	for _, c := range n.Children {
		total(c)
		n.Size += c.Size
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

// Entry is one printed line, also used for JSON.
type Entry struct {
	Path  string `json:"path"`
	Dir   bool   `json:"dir,omitempty"`
	Size  int64  `json:"size"`
	Files int    `json:"files,omitempty"`
	More  int    `json:"more,omitempty"` // entries hidden by --max-entries
	// Unreadable: a directory whose content could not be listed.
	Unreadable bool `json:"unreadable,omitempty"`
	text       string
	all        int // with More: the entries of the directory, shown or not
}

// Lines flattens the tree to printable entries, expanding depth levels.
func Lines(root *Node, depth, maxEntries int, dirsOnly bool) []Entry {
	var out []Entry
	out = append(out, Entry{Path: ".", Dir: true, Size: root.Size, Files: root.Files,
		text: ". " + dirSummary(root)})
	var walk func(n *Node, prefix, indent string, level int)
	walk = func(n *Node, prefix, indent string, level int) {
		shown := 0
		var hidden struct {
			dirs, files int
			size        int64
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
				continue
			}
			shown++
			p := prefix + c.Name
			switch {
			case c.Dir:
				out = append(out, Entry{Path: p + "/", Dir: true, Size: c.Size, Files: c.Files, Unreadable: c.Unreadable,
					text: indent + c.Name + "/ " + dirSummary(c)})
				if level < depth && len(c.Children) > 0 {
					walk(c, p+"/", indent+"  ", level+1)
				}
			case c.Link:
				out = append(out, Entry{Path: p, text: indent + c.Name + "@"})
			default:
				out = append(out, Entry{Path: p, Size: c.Size, text: indent + c.Name + " " + fsx.HumanSize(c.Size)})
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
			out = append(out, Entry{Path: prefix + "…", More: more, Size: hidden.size, all: shown + more,
				text: fmt.Sprintf("%s… %d more: %s, %s (--max-entries %d shows all)", indent, more,
					strings.Join(parts, ", "), fsx.HumanSize(hidden.size), shown+more)})
		}
	}
	walk(root, "", "", 1)
	return out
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

// listFiles is the tree with --glob: the matching files, one path per line.
func listFiles(in *core.Input, p, osPath string) (*core.Result, error) {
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
	opt := fsx.WalkOptions{Hidden: in.Bool("hidden"), NoIgnore: in.Bool("no-ignore"),
		OnUnreadable: func(rel string, _ error) { unreadable = append(unreadable, fsx.Display(p, rel)+"/") }}
	err := fsx.Walk(osPath, opt, func(e fsx.Entry) error {
		if count++; count > MaxWalk {
			truncated = true
			return filepath.SkipAll
		}
		if e.Dir || in.IsSet("depth") && strings.Count(e.Rel, "/") >= in.Int("depth") || !globs.Match(e.Rel, fsx.Display(p, e.Rel)) {
			return nil
		}
		f := Entry{Path: fsx.Display(p, e.Rel)}
		f.text = f.Path + "@"
		if e.D.Type()&os.ModeSymlink == 0 {
			if info, err := e.D.Info(); err == nil {
				f.Size = info.Size()
			}
			f.text = f.Path + " " + fsx.HumanSize(f.Size)
		}
		size += f.Size
		files = append(files, f)
		return nil
	})
	if err != nil {
		return nil, core.PathErr(p, err)
	}
	start, end := in.Window(len(files))
	res := &core.Result{Lines: []string{plural(len(files), "file") + ", " + fsx.HumanSize(size)}}
	data := map[string]any{"root": filepath.ToSlash(p), "entries": files[start:end], "files": len(files), "size": size, "partial": truncated}
	if len(files) == 0 {
		res.Exit, res.Lines = core.ExitNoMatch, []string{"no files"}
		if hint := globs.Hint(); hint != "" {
			res.Lines = []string{hint}
			data["hint"] = hint
		}
	}
	for _, f := range files[start:end] {
		res.Lines = append(res.Lines, f.text)
	}
	if truncated {
		res.Footer = []string{fmt.Sprintf("… stopped after %d entries; the list is partial. next: run kx tree on a subdirectory", MaxWalk)}
	}
	if n := len(unreadable); n > 0 {
		names := strings.Join(unreadable[:min(n, 3)], ", ")
		if n > 3 {
			names += ", …"
		}
		res.Footer = append(res.Footer, fmt.Sprintf("%d not readable: %s", n, names))
		data["unreadable"] = unreadable
	}
	res.Data = data
	res.Page = core.OffsetPage("files", start, end, len(files), 1)
	res.Page.Items = "entries"
	return res, nil
}

func run(_ context.Context, in *core.Input) (*core.Result, error) {
	p := in.Arg(0)
	if p == "" {
		p = "."
	}
	depth, maxEntries := in.Int("depth"), in.Int("max-entries")
	if depth < 1 || maxEntries < 1 {
		return nil, core.UsageErr("use --depth 1 or more and --max-entries 1 or more", "--depth and --max-entries must be positive")
	}
	osPath := in.Path(p)
	st, err := os.Stat(osPath)
	if err != nil {
		return nil, core.PathErr(p, err)
	}
	if !st.IsDir() {
		return nil, core.Errf(core.ExitUsage, "kx read "+core.Quote(p), "%s is a file, not a directory", p)
	}
	if in.IsSet("glob") {
		return listFiles(in, p, osPath)
	}
	vcs := map[string]int{}
	root, truncated, err := Build(osPath, fsx.WalkOptions{Hidden: in.Bool("hidden"), NoIgnore: in.Bool("no-ignore"),
		OnVCS: func(name string) { vcs[name]++ }})
	if err != nil {
		return nil, core.PathErr(p, err)
	}
	if p != "." {
		root.Name = p
	}
	all := Lines(root, depth, maxEntries, in.Bool("dirs"))
	if p != "." {
		for i := 1; i < len(all); i++ {
			suffix := ""
			if all[i].Dir {
				suffix = "/"
			}
			all[i].Path = fsx.Display(p, all[i].Path) + suffix
		}
		all[0].Path = filepath.ToSlash(p)
		all[0].text = filepath.ToSlash(p) + " " + dirSummary(root)
	}
	start, end := in.Window(len(all))
	res := &core.Result{}
	for _, e := range all[start:end] {
		res.Lines = append(res.Lines, e.text)
	}
	if truncated {
		res.Footer = append(res.Footer, fmt.Sprintf("… stopped after %d entries; totals are partial. next: run kx tree on a subdirectory", MaxWalk))
	}
	data := map[string]any{"root": filepath.ToSlash(p), "entries": all[start:end], "files": root.Files,
		"dirs": root.Dirs, "size": root.Size, "partial": truncated}
	if len(vcs) > 0 {
		res.Footer = append([]string{"not shown: " + vcsSummary(vcs)}, res.Footer...)
		data["vcs_skipped"] = vcs
	}
	// Paging ends where --max-entries cuts a directory. The entries before the
	// first cut keep their place when it is raised, so the rest starts there.
	// Only for a caller who set it: the default is there to keep a tree short.
	first := slices.IndexFunc(all, func(e Entry) bool { return e.More > 0 })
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
