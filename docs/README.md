# Kitnix documentation

Kitnix is the project; `kx` is the command it installs. Its commands are the
[Kitnix Aspect Primitives](../README.md#kap-the-kitnix-aspect-primitives) (KAP),
in four aspects: Files, Data, Media and Run.

| I want to… | Page |
|---|---|
| install, update or remove kx | [install.md](install.md) |
| connect kx to my coding agent | [agents](agents/README.md) |
| read, search, edit, compare or outline code | [Files](commands/files.md) |
| query JSON, YAML or CSV, read a PDF, or fetch a URL | [Data](commands/data.md) |
| work with images, PSD, video, audio or SVG | [Media](commands/media.md) |
| run programs, or a small Go script | [Run](commands/run.md) |
| use the tools in my own Go program | [library.md](library.md) |
| know the output rules, `--json` and the exit codes | [output.md](output.md) |
| fix something that does not work | [troubleshooting.md](troubleshooting.md) |
| see how fast kx is | [benchmarks.md](benchmarks.md) |
| build, test or release kx | [development.md](development.md) |
| contribute a change | [CONTRIBUTING.md](../CONTRIBUTING.md) |
| see why each dependency is there | [DEPENDENCIES.md](../DEPENDENCIES.md) |
| see what was decided, and why | [layered images](adrs/0001-psd.md), [PDF text](adrs/0002-pdf.md), [a Go package](adrs/0003-kap-package.md); not built yet: [a check for dangerous calls](adrs/0005-kop.md); postponed: [a cache](adrs/0004-kache.md) |
| know what kx can do to my machine, or report a vulnerability | [SECURITY.md](../SECURITY.md) |

**Are you a coding agent?** Read [agents/AGENTS.md](agents/AGENTS.md): the
rules and every command on one page. For one command, `kx help <command>` is
shorter than any page here.
