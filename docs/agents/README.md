# Use kx with your coding agent

kx gives an agent bounded, numbered output and stable exit codes for
reading, searching, editing, running programs and handling data and media
files. An agent can use it in two ways:

1. **As MCP tools.** Register `kx mcp` (stdio) once. The agent then sees one
   tool per command (`read`, `search`, `edit`, …) with a typed schema. The
   tool output is the same text as on the command line.
2. **Through its shell tool.** Every agent can run `kx …` once kx is on its
   PATH. An instruction file in your project (`AGENTS.md`, `CLAUDE.md`,
   `GEMINI.md`) tells it to prefer kx over `cat`, `grep`, `sed` and throwaway
   Python scripts.

**Add the instruction file in both cases.** In our tests with Claude Code, an agent
that had kx connected over MCP, but no instructions that name it, did not use it.

Setup instructions change often. Everything below was checked against each
tool's documentation on 2026-12-19. If a step no longer matches, the tool's
own MCP page (linked in each section) wins. Please open an issue so we can
fix this page.

## 1. Install kx

Linux and macOS. This puts `kx` in `~/.local/bin`:

```sh
curl -fsSL https://github.com/christiankakesa/kitnix/releases/latest/download/install.sh | sh
```

Windows (PowerShell). This puts `kx.exe` in `%LOCALAPPDATA%\Programs\kx` and
adds that folder to your user PATH:

```powershell
irm https://github.com/christiankakesa/kitnix/releases/latest/download/install.ps1 | iex
```

Homebrew, Scoop, Go, archives and options: [install.md](../install.md).

Check it: `kx --version` prints the version, and `kx doctor` shows the optional
external tools (ffmpeg, whisper.cpp). If your agent does not find kx afterwards,
see [troubleshooting](../troubleshooting.md#the-agent-does-not-find-kx).

## 2. Register the MCP server

Most tools accept this entry, in a file that differs from tool to tool:

```json
{ "mcpServers": { "kx": { "command": "kx", "args": ["mcp"] } } }
```

The sections below give the exact command or file for each tool. "Project"
means the setting is stored in the repository and shared with your team;
"user" means it applies to all your projects on this machine.

### Claude Code

```sh
claude mcp add kx -- kx mcp                     # this project, just for you
claude mcp add --scope user kx -- kx mcp        # all your projects
claude mcp add --scope project kx -- kx mcp     # shared: writes .mcp.json
```

The project scope writes `.mcp.json` at the repository root, with the entry
above. Claude Code asks once before using a project server. Check it with
`claude mcp list`, or `/mcp` in a session.
Docs: [code.claude.com/docs/en/mcp](https://code.claude.com/docs/en/mcp).

**Instructions:** copy [`CLAUDE.md`](CLAUDE.md) into your project, or append
it to your `CLAUDE.md`. Claude Code reads `AGENTS.md` only when the project has
neither `CLAUDE.md` nor `CLAUDE.local.md`; if you keep one of them too, add the
line `@AGENTS.md` to it.

### OpenAI Codex CLI

```sh
codex mcp add kx -- kx mcp
```

That writes to `~/.codex/config.toml`. A project can have its own
`.codex/config.toml`, read only once you trust the project:

```toml
[mcp_servers.kx]
command = "kx"
args = ["mcp"]
```

Docs: [Codex MCP](https://developers.openai.com/codex/mcp).

**Instructions:** copy [`AGENTS.md`](AGENTS.md) into your project
(`~/.codex/AGENTS.md` applies to every project).

### Gemini CLI

```sh
gemini mcp add kx kx mcp             # this project: .gemini/settings.json
gemini mcp add -s user kx kx mcp     # all projects: ~/.gemini/settings.json
```

There is no `--` before the command. Or add the common entry above to
`.gemini/settings.json` by hand. Check it with `/mcp` in a session.
Docs: [geminicli.com/docs/tools/mcp-server](https://geminicli.com/docs/tools/mcp-server/).

**Instructions:** copy [`GEMINI.md`](GEMINI.md) into your project. Gemini CLI
reads only `GEMINI.md` unless told otherwise. To have it read `AGENTS.md`
too, add this to `.gemini/settings.json`:
`{"context": {"fileName": ["AGENTS.md", "GEMINI.md"]}}`.

### OpenCode

```sh
opencode mcp add kx -- kx mcp        # this project; add --global for all
```

Or edit `opencode.json` in the project (`~/.config/opencode/opencode.json`
for all projects). OpenCode has its own format: the command is a list, and
the entry sits under `mcp`. This is the 1.x form, which 2.x still accepts:

```json
{
  "$schema": "https://opencode.ai/config.json",
  "mcp": { "kx": { "type": "local", "command": ["kx", "mcp"], "enabled": true } }
}
```

The native 2.x form puts the entry under `mcp.servers`. Do not use it if you
also run 1.x, which reads the same file:

```json
{
  "$schema": "https://opencode.ai/config.json",
  "mcp": { "servers": { "kx": { "type": "local", "command": ["kx", "mcp"] } } }
}
```

Docs: [opencode.ai/docs/mcp-servers](https://opencode.ai/docs/mcp-servers/).

**Instructions:** copy [`AGENTS.md`](AGENTS.md) into your project. OpenCode
falls back to `CLAUDE.md` when there is no `AGENTS.md`.

### Kimi Code (CLI and desktop app)

Use `/mcp-config` in a session, or add the common entry to an `mcp.json`:

```json
{ "mcpServers": { "kx": { "command": "kx", "args": ["mcp"] } } }
```

Which `mcp.json` depends on how you run Kimi:

- **The `kimi` CLI** reads `.kimi-code/mcp.json` in the project, then
  `~/.kimi-code/mcp.json` for all projects.
- **The Kimi desktop app** runs its own copy of Kimi Code with a separate
  home folder, and does not read `~/.kimi-code`. On Windows it is
  `%APPDATA%\kimi-desktop\daimon-share\daimon\runtime\kimi-code\home\mcp.json`
  (seen in December 2026). If in doubt, ask Kimi where its `mcp.json` is.
- **The desktop app may not find `kx`** even when a terminal does: its
  background runtime keeps the PATH it started with. Use the full path as
  `command` (on Windows, with doubled backslashes:
  `"C:\\Users\\you\\AppData\\Local\\Programs\\kx\\kx.exe"`).

MCP servers load when a session starts: start a new one after editing.
`kimi doctor` checks `config.toml` and `tui.toml`, not `mcp.json`.

Docs: [Kimi Code CLI: MCP](https://www.kimi.com/code/docs/en/kimi-code-cli/customization/mcp.html).
The older Python Kimi CLI (`kimi-cli`) is archived. Its `kimi mcp add`
command is not part of Kimi Code.

**Instructions:** copy [`AGENTS.md`](AGENTS.md) into your project.

### ZCode (Z.ai)

In the app, open Settings → MCP and add a server: Name `kx`, Type "stdio
(local command)", Command `kx`, Arguments `mcp` (or `mcp --tools core --limit 60`
for a small model), Scope "User" for all projects. Two fields matter:

- **Command:** a desktop app may not see a PATH updated after it started,
  or may find an older kx first. The full path is safer, for example
  `C:\Users\you\AppData\Local\Programs\kx\kx.exe` on Windows.
- **Timeout MS:** 30000 (30 seconds) by default, per tool call. Raise it,
  for example to 600000, if you run tests or long conversions through kx.

To add it by hand instead, put this in
`.zcode/config.json` in the project (`~/.zcode/cli/config.json` for all
projects). ZCode nests the servers under `mcp.servers`, and needs `type`:

```json
{ "mcp": { "servers": { "kx": { "type": "stdio", "command": "kx", "args": ["mcp"] } } } }
```

ZCode does not read `.mcp.json`. Its MCP settings page can import the
servers you already set up for Claude Code, Codex, OpenCode or Kiro.
Docs: [zai-org/ZCode](https://github.com/zai-org/ZCode) (`apps/zcode-cli/docs/usage/07-mcp.md`).

**Instructions:** copy [`AGENTS.md`](AGENTS.md) into your project.

### Other tools

| Tool | Add kx | Instruction file |
|---|---|---|
| GitHub Copilot in VS Code | common entry in `.mcp.json` at the workspace root, with `"type": "stdio"` added ([docs](https://code.visualstudio.com/docs/agents/reference/mcp-configuration)) | `AGENTS.md` or `.github/copilot-instructions.md` |
| GitHub Copilot CLI | `copilot mcp add kx -- kx mcp` ([docs](https://docs.github.com/en/copilot/how-tos/copilot-cli/customize-copilot/add-mcp-servers)) | `AGENTS.md` |
| Grok Build (formerly Cursor) | common entry in `.cursor/mcp.json` or `~/.cursor/mcp.json` ([docs](https://docs.grok.com/build/agents-window/mcp)) | `AGENTS.md` |
| Devin Desktop (formerly Windsurf) | `devin mcp add -s project kx -- kx mcp`, or the common entry in `.devin/mcp_config.json` ([docs](https://docs.devin.ai/desktop/cascade/mcp)) | `AGENTS.md` |
| Cline | `cline mcp add kx --yes -- kx mcp`, or Configure in the MCP panel ([docs](https://docs.cline.bot/mcp/configuring-mcp-servers)) | `AGENTS.md` |
| Zed | in settings.json: `{"context_servers": {"kx": {"command": "kx", "args": ["mcp"]}}}` ([docs](https://zed.dev/docs/ai/mcp)) | the first one found of `.rules`, …, `AGENTS.md`, `CLAUDE.md`, `GEMINI.md` |
| Qwen Code | `qwen mcp add -s project kx kx mcp` ([docs](https://qwenlm.github.io/qwen-code-docs/en/users/features/mcp/)) | `QWEN.md`; for `AGENTS.md`, set `context.fileName` as for Gemini CLI |
| Amp | `amp mcp add kx -- kx mcp` ([docs](https://ampcode.com/docs/customize/mcp)) | `AGENTS.md` |
| Kiro | common entry in `.kiro/settings/mcp.json` ([docs](https://kiro.dev/docs/mcp/configuration/)) | `AGENTS.md` |
| Crush | line `mcp add kx --command kx --args mcp` in `.crushrc` ([docs](https://crush.charm.land/integrations/mcps)) | `AGENTS.md` |
| Goose | `goose configure` → Add Extension → Command-line Extension, command `kx mcp` ([docs](https://goose-docs.ai/docs/getting-started/using-extensions)) | `AGENTS.md` or `.goosehints` |
| Aider | no MCP: use kx through `/run`, or let it read the instructions | `--read AGENTS.md`, or `read: AGENTS.md` in `.aider.conf.yml` |

### One setup for several tools

Commit two files at the repository root:

- `.mcp.json` with the common entry. Claude Code (project scope) and both
  GitHub Copilot clients read it, and ZCode can import it.
- `AGENTS.md`, a copy of [`AGENTS.md`](AGENTS.md). Almost every tool reads
  it. Gemini CLI and Qwen Code read it only once `context.fileName` lists
  it, and Claude Code only when there is no `CLAUDE.md` or `CLAUDE.local.md`.

### Windows

`kx.exe` is a real program, so no tool needs the `cmd /c`
wrapper that `npx` servers need. Use `"command": "kx"`, or the full path
such as `C:\\Users\\you\\AppData\\Local\\Programs\\kx\\kx.exe` (with doubled
backslashes in JSON).

### Small or local models

For example through Ollama. All 20 kx tools
take about 31 KB of tool descriptions, 8,000 to 9,000 tokens, before the
agent's own prompt. Four settings help:

- Serve only the core tools (`read`, `search`, `tree`, `edit`, `run`, about
  6 KB): use `"args": ["mcp", "--tools", "core"]`, or add what the project
  needs, as in `"args": ["mcp", "--tools", "core,json,symbols"]`. The other
  commands still work through the shell.
- Shorten kx's output with `"args": ["mcp", "--tools", "core", "--limit", "60"]`.
  A call shows at most 60 lines instead of 200 and ends with the call for the
  rest; the model can still ask for more with `limit`. Two broad searches at
  the default took 7,000 tokens in one session.
- Give the model a larger context window. Ollama's default is small: set
  `OLLAMA_CONTEXT_LENGTH=32768` (or more) for the Ollama server, or
  `PARAMETER num_ctx 32768` in a Modelfile. Otherwise the start of the prompt,
  with the tool descriptions, can be dropped without a word.
- Turn off the agent's own plugins and MCP servers that you do not use: their
  tools are sent with every request too. In one ZCode session with a 32,768
  token window, the first request took 29,000 tokens: 60 tools, of which 5
  were kx's and 20 came from the document, PDF, presentation and spreadsheet
  plugins. Replies were then cut off in the middle.

**A small model can run destructive commands.** In one test, a 4B model
described a sensible plan to reorganise a project, got a "yes", and then
proposed a command with `rm -rf Users`, run from `/`. Only the agent's
approval prompt stopped it. So:

- Keep approval prompts on, and read each command, not just the plan. Never
  give a small model full access.
- Use it to read, search and make small edits. Do large moves and deletions
  yourself, or with a stronger model.
- A copy of the project does not protect the rest of your disk: a command can
  reach outside it. For unattended work, use a container or a virtual machine
  that cannot see your files.
- The rules in `AGENTS.md` help, but they are instructions, not a barrier. kx
  is not one either: `kx run` runs whatever program it is given.

Some agents also limit how long a tool call may run (ZCode: Timeout MS,
30 seconds by default). Raise it, for example to 10 minutes, if you run
tests or convert videos through kx.

## 3. Add the instruction file

The three files in this folder say the same thing in each tool's own file:

| File | For |
|---|---|
| [`AGENTS.md`](AGENTS.md) | Codex, OpenCode, Kimi Code (CLI and desktop app), ZCode, Copilot, Grok Build (Cursor), Devin Desktop (Windsurf), Cline, Amp, Kiro, Crush, Goose |
| [`CLAUDE.md`](CLAUDE.md) | Claude Code |
| [`GEMINI.md`](GEMINI.md) | Gemini CLI (Qwen Code: copy it as `QWEN.md`) |

Copy the file to your project's root. If the project already has one,
append the text instead, for example as a "Tools: kx" section at the end.
After an update of kx, copy it again: it names what the new version can do.
The files hold only rules for the agent: setup stays on this page, so it
does not cost tokens in every session. Adapt them to your project. For
example, name the files that only their tool may change (the files already
exclude Unity scenes, prefabs and assets, lockfiles and generated code from
`kx edit`), and keep kx's exit codes apart from those of your build tools. The files ask the agent to use kx for system tasks,
and to stop writing throwaway Python, Ruby or Node scripts for them.

## 4. Choose what may run without asking

**Your agent's permission rules do not look inside a kx call.** Tested with Claude Code
2.1.358, with all of kx approved:

- With `Bash(touch:*)` denied, `touch f` is blocked, but `kx run -- touch f` is not, nor
  is the same command through the MCP tool `run`. `kx eval` can write the file, too.
- With `Read(./secret.txt)` denied, Claude Code's own Read tool and `cat` are blocked, but
  `kx read secret.txt` shows the file, in the shell and over MCP.

So do not approve all of kx at once (`mcp__kx` or `Bash(kx:*)`). Approve the commands
that only read, and let the agent ask for the others. For Claude Code, in
`.claude/settings.json`:

```json
{
  "permissions": {
    "allow": [
      "Bash(kx read:*)", "Bash(kx search:*)", "Bash(kx tree:*)", "Bash(kx symbols:*)",
      "mcp__kx__read", "mcp__kx__search", "mcp__kx__tree", "mcp__kx__symbols"
    ]
  }
}
```

- `kx run` starts any program, and `kx eval` and `kx edit` can change files: approve them
  case by case.
- If some files must stay unread, leave these commands out of `allow` as well: they read
  any file that you can. Denying `kx read` alone is not enough, because `search`, `diff`,
  `json`, `eval` and others read files, too.
- Other agents have rules of their own. Try them with a harmless command first.

kx is not a sandbox: [SECURITY.md](../../SECURITY.md) says what it can do. For work that
nobody watches, use a container or a virtual machine.

## 5. Check that it works

Ask the agent: *"Run `kx doctor` and show me the output."* Over MCP, it
calls the `doctor` tool; through the shell, it runs `kx doctor`. Either way
the first line is the kx version (`kx v1.0.0 linux/amd64 …`), then ffmpeg,
ffprobe and whisper.cpp, found or not. Then ask it to find something
in your code. A search through kx ends with a line such as
`3 matches in 2 files (132 files scanned)`.
