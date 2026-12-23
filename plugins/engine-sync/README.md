# engine-sync

**Carries a project's Claude Code agents, commands, skills and MCP servers to Codex and OpenCode, and keeps the mirrors in step after marked Write/Edit turns**

## Install

```sh
claude plugin marketplace add rezzminator/professor
claude plugin install engine-sync@professor
```

## What it does

- After Write or Edit marks an in-scope Claude source (anything under `.claude/`, a `CLAUDE.md`, a `.mcp.json`, a global command), the `Stop` hook rebuilds and checks the Codex mirror (`.codex/`, `.agents/skills`) and the OpenCode mirror (`.opencode/`). Both engines read `CLAUDE.md` in place; set `"orientation": "compiled"` in `.claude/engine-sync.json` to have `AGENTS.md` compiled instead. A mirror that fails its check blocks the turn's end, naming the failing stage, so the model repairs it.
- At session start it rebuilds a mirror a `git pull` left stale, and refreshes the machine-level Codex roles using the common machine target resolver, including default destinations.
- At each tool call that names a file, in a shell command too, it gives the agent the full text of every `.claude/rules` file whose `paths:` matches, once per agent context, where Claude Code does not load the rule itself. `engine-sync global` installs the same hook in Codex, which asks you to trust it under `/hooks`, and in OpenCode.
- A project is in scope for the mirrors when it carries `.claude/engine-sync.json`, the legacy `.claude/codex-build.json`, or a mirror engine-sync generated; every other project is left alone.

## The binary

Every hook runs `libexec/engine-sync`, a POSIX sh wrapper. It runs an explicit `$ENGINE_SYNC_BIN` as a child when it names an executable regular file, warns on an unusable override, else adopts a checksum-reverified cached binary for this plugin version under `${ENGINE_SYNC_HOME:-${XDG_DATA_HOME:-$HOME/.local/share}/engine-sync}/versions/`, else downloads the release binary and checks it against `libexec/SHA256SUMS`. `bin/engine-sync` beside the cache is a stable path to the newest version the wrapper resolved, for callers outside Claude Code.

Source, design and issues: [github.com/rezzminator/engine-sync](https://github.com/rezzminator/engine-sync).

Built and maintained with [Professor](https://github.com/rezzminator/professor).

Hook children preserve stdin and the wrapper exits zero even after a child failure. Stop validates child JSON. A failed download backs off for 60 seconds, and download locks never wait; PostToolUse has a 20-second bound. When no binary is available, Stop reports that mirrors were not checked and source edits await an equipped turn. Bash-driven source edits need an explicit build/check because the automatic marker matches Write and Edit.
