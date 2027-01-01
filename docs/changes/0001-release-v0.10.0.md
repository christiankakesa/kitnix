# 0001: release v0.10.0, the tools of kx for Go programs

**Status:** Approved 2027-01-01 by the maintainer
**Asked by:** the maintainer. **Ticket:** none

## Problem

A Go program that works with a language model has to install and start `kx` to use its tools, and cannot decide
what a call may touch. [ADR 0003](../adrs/0003-kap-package.md) decided to offer them as the package `kap`. Most
of it is on `main`, and v0.9.0 does not have it.

## Outcome

- **O1** `go get github.com/christiankakesa/kitnix@latest` gives a version in which the program of the guide builds and runs.
- **O2** Each way to install `kx` gives one that says `v0.10.0`.
- **O3** `kx` behaves as in v0.9.0, apart from what the release notes below name.
- **O4** `search` and `tree` are at most 5% slower than in v0.9.0, the limit of the ADR.
- **O5** With a check, a call that is refused has touched nothing.

**Out of scope:** hints as calls, scripts in `kap`, files that a cloud service has not downloaded yet.

**Limits:** no cgo and no new dependency. The maintainer merges, and tags the release.

## Open questions

Both answered on 2027-01-01, as assumed.

- **Q1** Is there a release candidate first? Yes, `v0.10.0-rc.1`. A Go version cannot be taken back, and
  neither the installers nor `@latest` choose a candidate.
- **Q2** How long is the release watched, and by whom? 7 days, by the maintainer.

## Plan

1. [x] Steps 0 to 3 of the ADR: #84 to #100, and the fixes #103, #107 and #109.
2. [x] #110: `run --times` and the header `Host`.
3. [x] Steps 4 and 5 of the ADR, one after the other: #101 (environment), #102 (job object), #104 (`run`), #105 (`data`)
       and #106 (`media`). #104 also has a fix: when the time of a host is over, a series of runs says so.
       Two more that the maintainer asked for: #112, a single `run` that Ctrl-C stops says so, and #113, a test.
4. [x] An independent review of the late corrections: the tests in #105 and #106, the fix in #104, and the program in the guide.
5. [x] The proofs below on that state; the two that need the candidate come with steps 7 and 9.
6. [ ] The guide, #108, and this file.
7. [ ] `v0.10.0-rc.1`: install it, and build the program of the guide against it, outside of this repository.
8. [ ] `v0.10.0`, with the notes below as the message of the tag.
9. [ ] Check O1 and O2 on the published release, and close this file.

**Riskiest step:** 8. A tag that is public stays in the Go module proxy, and `kap` is new.

**Way back,** for a release that does harm:

- The installers: `gh release edit v0.9.0 --latest`. Not tried yet.
- Homebrew and Scoop: `gh workflow run packages.yml -f tag=v0.9.0`. Not tried yet. Who has v0.10.0 already keeps it until they install again.
- Go: nothing takes a version back. v0.10.1 follows, with the fix and `retract v0.10.0` in `go.mod`.
- `kx` stores no data that an older version could not read.

## Proof

| Outcome | Check | Result |
|---|---|---|
| O1 | `TestHost`, `TestGuide`, `TestGuideLetsOneThrough`, `TestAPI`, `TestImports` in `kap` | passed 2027-01-02 on #108 at 9839170 |
| O1 | by hand: the maintainer or an agent builds the guide's program against the candidate | not run |
| O2 | jobs `verify` and `packages` of `release.yml` | not run |
| O3 | `TestSameOutputAsCLI`, all golden tests | passed 2027-01-02 on #108 at 9839170 |
| O3 | 2,062 odd calls, v0.9.0 against the final state; each difference is in the notes | passed 2027-01-02, see below |
| O4 | 12,042 files, both versions in turn, median | passed 2027-01-02: `search` +0.4% and -0.3%, `tree` +0.3% |
| O5 | `TestCheckSeesAndRefuses`, `TestCheckOfRun`, `TestCheckOfTheNetwork`, `TestCheckOfMedia` | passed 2027-01-02 on #108 at 9839170 |
| all | `make dev-ci-run` | passed 2027-01-02 on #108 at 9839170 |

**The commit** 9839170 has the same files as 7c9e390, which is #108 after #106 was merged.

**The odd calls** are 1,153 for video, audio and files that are missing, 573 for images, and 336 for the network. 38 of them
differ from v0.9.0, and the notes name the reason for 36; two reasons were added after this check. In the last 2, an error names
another file of the same call, or has the whole path.

**Review:** independent reviews are recorded for #93, #96 to #102, #104 to #107, #109, #110 and #112. For #84 to #92, #94,
#95, #103 and #113 none is recorded. Step 4 was done on 2027-01-01: #104 and the tests could be merged, and the guide
after corrections. What it found in the tests and in the guide is corrected, in #104 and #108.

## Release notes (draft)

> The tools of kx can be used in a Go program, without a second program to start: package kap. The program decides
> before each call what it may touch. Guide: docs/library.md. The API can change until 1.0.
>
> **Changes for scripts**
> - search, symbols, img info, audio info: a link in a folder is not followed out of it. Name its target to read it.
> - run: exit code 6, and not 3, if the time was over before the program started.
> - run --times: a series that ends early reports the runs that were done. New field "stopped" with --json.
> - run: after Ctrl-C, the first line says "stopped before the end", and not "exit -1". The exit code is 7, on Windows
>   also with --ok-codes 1, where it was 0.
> - run, on Windows: a timeout also ends what the program has started.
> - Ctrl-C in search, tree, symbols, img info and audio info: exit code 7, and not 130.
> - ws: after Ctrl-C, --jq shows the results so far, with exit code 6 or 0, and not 7.
> - video cut: .mpd, .m3u8, pictures and unknown extensions are refused, with exit code 2.
> - video, audio: ffmpeg, ffprobe and whisper.cpp start in their own folder. A script of yours in the place of one must
>   not rely on the current folder. On Windows, a batch file is not accepted.
> - http: after a redirect, another server gets neither the address before it nor your header Host.
> - Rare: a link that leads through thousands of others is not followed (#89). A picture in a folder with %d in its name
>   is refused if it is not what its extension says (#98). Both end with exit code 4 where a file is named.
>
> **Fixed**
> - Paths such as link/.. lead where the system goes, in tree, diff and edit. On Windows, edit changes the right file.
> - run: on a Mac, nothing stays behind after a timeout. On Windows, batch files with odd names start.
> - http: a server that answers 101 no longer makes it hang. ws: no connection stays open after a failed one.
> - video, audio: names with a % work, and so do ../film.mp4 in a folder that is a link, and paths such as link/../film.mp4.
> - edit --create: no folders stay behind when it fails. video frames -o a/../b leaves no empty folder a.

## Release

- **Released:** not yet
- **Watch:** the jobs of `release.yml`, then new issues, for 7 days. Go back if an installer gives a `kx` that does not
  start, if a command damages a file, or if a call gets past the check of a host. Anything else is fixed in v0.10.1.
- **Learned:** not yet
