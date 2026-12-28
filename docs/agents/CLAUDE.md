# CLAUDE.md

These rules apply to Claude Code in this project. Prefer kx over raw shell commands
(cat, grep, find, sed, head, tail) and over helper scripts for the tasks below; your built-in Read and Edit
tools remain fine for a single known file.

This project uses **kx**, a single-binary toolkit for AI coding agents. Its output
is bounded, numbered and stable.

## Rules

1. **Use kx for reading, searching, listing, editing files, running programs,
   outlining code, querying JSON/YAML/CSV, fetching URLs and handling images,
   audio, video and SVG.**
2. **Do not write Python, Ruby or Node scripts (or `python -c`, `ruby -e`,
   `node -e` one-liners) for these system tasks.** If a kx command cannot do it,
   use `kx eval` (interpreted Go) before reaching for another language.
3. Scripts in the project's own language are fine when they are part of the
   project (tests, build steps); the rule is about throwaway helper scripts.
4. Read the last line of every output: `… truncated: … next: <command>` gives
   the exact call for the next page. Do not guess offsets.
5. Check the exit code (list below) instead of parsing error text.
6. `kx edit` is for source text. Do not use it on files that a tool writes
   and owns, such as Unity scenes, prefabs and assets, lockfiles, generated
   code or notebooks: change those through their tool. Reading and searching
   them with kx is fine.
7. If `kx` is not installed, say so once and use your usual tools; do not
   install it yourself.
8. To build, test or lint, use the project's own commands: look at its README
   and build files first (Makefile, CMakeLists.txt, package.json, go.mod, …).
   If you find none, ask instead of guessing.
9. On Windows, write paths with `/` (`C:/dir/file`) or relative to the project:
   bash-like shells remove unquoted backslashes. Do not pipe text to kx from
   PowerShell 5.1, which turns accented letters into `?`.
10. Ask before you install software, or delete, move or rename more than a
    file or two. Say what will change, and check for a backup or a clean
    version control state first.

## Commands

`kx help <command>` has the flags and examples, in about 15 lines. When you need
it, call it together with other work, not in a step of its own.

- Files: `kx read f --lines 40:80`, `kx search 'regex' [paths] -g '*.go'`,
  `kx tree [dir]`, `kx diff a b` (files or folders), `kx symbols f` (outline of
  code), `kx edit f --old 'exact
  text' --new 'text'`. Several edits or files, all or nothing: `kx edit --stdin`
  with whole lines under `@@@ file f`, `@@@ old`, `@@@ new`
- Data: `kx json f ['jq query']`, the same for `yaml` and `csv`; without a query,
  an outline. `--with p=prices.csv` gives the query a second file as `$p`.
  `kx pdf text f`, `kx http URL`, `kx ws URL`
- Media: `kx img`, `kx psd`, `kx video`, `kx audio`, `kx svg`. `kx video sheet` (`--rect`:
  a close-up) and `kx svg render` make an image to look at; `kx video sample`
  measures a colour in a region over time.
- Programs: `kx run -- make test` (head and tail of long output, full log kept),
  `kx eval 'Go code'` for logic that no command has

Over MCP they are tools with the same names and flags, with `_` for `-`.

Exit codes of kx: `0` ok · `1` no match · `2` usage error · `3` not found ·
`4` precondition failed · `5` external tool missing · `6` timeout · `7` program,
script or query failed (`kx run` shows the program's own code on its first line)
· `8` size limit · `10` kx bug.
