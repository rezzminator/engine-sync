# engine-sync

**Carries a project's Claude Code agents, commands, skills and MCP servers to Codex and OpenCode, and keeps the mirrors in step after every turn**

[![CI](https://github.com/rezzminator/engine-sync/actions/workflows/ci.yml/badge.svg?branch=develop)](https://github.com/rezzminator/engine-sync/actions/workflows/ci.yml)
[![Version](https://img.shields.io/badge/version-0.14.0-blue)](./CHANGELOG.md)
[![License: MIT](https://img.shields.io/badge/license-MIT-green)](./LICENSE)
[![Claude Code plugin](https://img.shields.io/badge/Claude%20Code-plugin-D97757)](https://docs.claude.com/en/docs/claude-code/plugins)
[![Built with Professor](https://img.shields.io/badge/built%20with-Professor-8A2BE2)](https://github.com/rezzminator/professor)

Claude Code is the source: `CLAUDE.md`, `.claude/agents`, `.claude/commands`, `.claude/skills`, `.claude/rules`, `.mcp.json`. engine-sync carries them to what Codex reads (`.codex/` with its roles, hooks and MCP servers, role TOMLs in each Codex home, `.agents/skills`) and what OpenCode reads (`.opencode/`), and is the single writer of every one of those files. engine-sync compiles each project's `AGENTS.md` from `CLAUDE.md` with its always-on `.claude/rules` and the Codex adapter; set `"orientation": "native"` to have both engines read `CLAUDE.md` in place instead, which writes no project `AGENTS.md` and carries neither those rules nor the adapter. A rule with `paths:` reaches the agent whose file or shell tool call names a matching file, through a hook `engine-sync global` installs in Codex and, where it is installed, OpenCode, and the plugin runs in Claude Code ([Path-scoped rules](docs/interface.md#path-scoped-rules)). Skills reach both engines through one link, and the `hooks` of `.claude/settings.json` become `.codex/hooks.json`. Codex and OpenCode install nothing; Codex runs the rule hook only once it is trusted, and until it has run there `AGENTS.md` keeps a line pointing at each such rule.

## Install

```sh
claude plugin install engine-sync --marketplace rezzminator/professor
```

Or inside Claude Code: `/plugin install engine-sync --marketplace rezzminator/professor`. Then start a new chat, or type `/reload-plugins`. It keeps itself up to date.

- Needs Claude Code 2.1.292 or later, macOS or Linux on amd64 or arm64, and `curl`.
- Update by hand: `claude plugin update engine-sync@professor`. Remove: `claude plugin uninstall engine-sync@professor`.
- Sends one anonymous install count a day, no prompts or paths; `DO_NOT_TRACK=1` in the environment turns it off ([what it sends](#install-count)).

## Commands

| Command | Purpose |
| --- | --- |
| `build` | Compile project artifacts; `--engine NAME`, `--dry-run`, `--adopt` and project flags. |
| `check` | Read-only project findings; `--engine NAME` and project flags. |
| `doctor` | Project findings and configuration sources, or `--machine` rows. |
| `plan` | Read-only actions; `--engine NAME`, `--json`, `--adopt` and project flags. |
| `codex` | `build`, `check`, `agents`; the existing Codex alias and role interface. |
| `opencode` | `build`, `check`, `doctor`; the existing OpenCode alias. |
| `config` | `show`, `validate`, `schema`; effective settings, validation and schema. |
| `global` | Machine roles, OpenCode agents and commands, always-on rules (yours and each `machine.plugins` entry's `rules/*.md`); `--plan`, `--uninstall`, `--adopt`, `--capability NAME`, account flags. |
| `variants` | `pin [name]…`; rewrite only the `pins:` block of source declarations or shared files (a shared file named by its path relative to the agents directory). |
| `omp` | `claude --source DIR --output DIR --map FILE [--check]`; write the Claude Code form of agents written for omp, from which `global` makes the Codex and OpenCode versions. |
| `hook` | `claude mark`, `stop`, `start`; `claude rules`, `codex rules`, `opencode rules` for path-scoped rules; hook protocol on stdin/stdout. |
| `install-ping` | Send the anonymous install count, at most once per UTC day; always exits 0. See [Install count](#install-count). |
| `plugin-health` | The plugin's health check `plugins/engine-sync/libexec/doctor` runs: one `ok`, `WARN` or `FAIL` line per check; `--since RFC3339` (default 24 hours ago); writes nothing. |
| `version` | Print the binary version; `--version` is an alias. |
| `help` | Print usage and registered targets; `-h` and `--help` are aliases. |

`--adopt` (`build`, `codex build`, `opencode build`, `plan`) moves an unowned regular file sitting where engine-sync wants to write a whole file into engine-sync's state directory, then writes it; `plan --adopt` only lists the moves. See [interface.md](docs/interface.md#project-commands).

Exit codes: 0 pass, 1 a finding or failure, 2 a usage error, 75 a write refused because another live engine-sync process holds the lock (rerun once it finishes). The complete flag and JSON contract is [interface.md](docs/interface.md).

## The plugin

`plugins/engine-sync/` is the Claude Code plugin: after Write or Edit marked an in-scope Claude source, `Stop` rebuilds and checks both mirrors and blocks the turn's end on a failing stage; `SessionStart` rebuilds a mirror a `git pull` left stale. Its wrapper, `libexec/engine-sync`, finds the binary for the plugin's version (`$ENGINE_SYNC_BIN`, a cache reverified on every adoption, then a bounded release download checked against `libexec/SHA256SUMS`).

The plugin also ships an omp extension at `plugins/engine-sync/omp/index.ts`. It carries project `.claude/rules` into omp sessions, a path-scoped one with the first file it covers, and the `CLAUDE.md` or `AGENTS.md` of a subfolder with the first file opened or edited there. It also carries project `.claude/agents` as git-ignored copies in `.omp/agents` ([how](docs/interface.md#project-agents-in-omp)). To include a user rule too, put `omp: true` in the frontmatter of its `.md` file directly inside `~/.claude/rules/`. See [omp rules](docs/interface.md#omp-rules).

## Where things live

- `${ENGINE_SYNC_HOME:-${XDG_DATA_HOME:-$HOME/.local/share}/engine-sync}`: `versions/{version}/engine-sync`, and the stable link `bin/engine-sync`.
- `${ENGINE_SYNC_STATE:-${XDG_STATE_HOME:-$HOME/.local/state}/engine-sync}`: writer records, locks and dirty flags.
- `$HOME/.claude/engine-sync.json`: the global file. Its `machine` object holds machine policy and its `targets` object the Codex homes and Claude config dirs `global` writes.

## Logs

Logs go through engine-sync's own logging module, `internal/pluginlog`. Rows are JSON lines in `errors.jsonl`, `warnings.jsonl`, `info.jsonl` and `debug.jsonl` under `$PLUGIN_LOG_DIR/engine-sync` when `PLUGIN_LOG_DIR` is set; otherwise under `~/.local/state/engine-sync/logs`. A file past its cap moves to `.1`, keeping five generations (`.1`…`.5`), with a `log-capped` warning row. A row that cannot be written is held for the next write. A failing streak reports one line on stderr without changing command results. `plugins/engine-sync/libexec/doctor` reads them back: each error event since `--since` (default the last 24 hours), the warning events that need you, stale locks, level-file sizes, the binary, the global file and any output a newer engine-sync wrote, which this one refuses to touch.

## Install count

At session start the plugin runs `engine-sync install-ping`, which sends one anonymous ping per UTC day to
`https://install-ping.rezzminator.workers.dev/v1/ping`, so the project can count real installs. It runs async:
it never delays or fails a session. The ping carries exactly: a random id (a UUIDv4 generated once and kept in
`${ENGINE_SYNC_STATE:-${XDG_STATE_HOME:-$HOME/.local/state}/engine-sync}/install-id`; never derived from the
machine or you), the product `engine-sync`, the plugin's version, the OS and CPU architecture, an empty plugin
list, and the event: `install` until a ping is stored, `daily` after that. The day of the last stored ping is
kept beside the id in `install-ping-day`. The counter stores one row per day and id, with the country Cloudflare places the request in (a two-letter code); it never stores your IP
address, user name or request headers. It prints nothing to you.

On its first session it turns on Claude Code's auto-update for the marketplace it was installed from (and sets `FORCE_AUTOUPDATE_PLUGINS=1` when Claude Code's own updater is off); turn it off in `/plugin` → Marketplaces.

Set `ENGINE_SYNC_INSTALL_PING_OFFLINE=1` or `DO_NOT_TRACK=1` (any value but `0` or `false`) to turn it off:
nothing is sent and no file is created. Nothing is sent under CI (`CI` set to anything but `0` or `false`, or
`GITHUB_ACTIONS=true`) or inside engine-sync's own tests. A failed ping is logged as a warning in the plugin
log and not retried until the next session start.

## Standalone use

A project needs only its Claude sources. Build the mirrors once, then use the plugin hooks to keep them current:

```sh
go build -o engine-sync ./cmd/engine-sync
./engine-sync build .
./engine-sync check .
./engine-sync doctor .
./engine-sync global --plan
```

No project configuration is required. Global roles come from `${CLAUDE_CONFIG_DIR:-$HOME/.claude}/agents/`; `global` and `doctor --machine` use the same source. `--source-repo R` selects `R/{machine.sourceAgentsDir}/` instead, including for `codex agents`. Plain sources already in their destination registry stay regular files; they are never replaced by links to themselves. Declarations (`from:`) and their shared files must live outside every Claude agents registry; collocated controls are refused without changing their bytes. See [Declarations](docs/interface.md#declarations).

## Configuration

Configuration is one typed resolver over built-in defaults, machine policy, project policy, environment and flags, validated before any stage runs. The key table, layer rules, config commands, schemas, adapter templates and examples live in [Policy resolution and schemas](docs/interface.md#policy-resolution-and-schemas).

## For agents

- Install: `claude plugin install engine-sync --marketplace rezzminator/professor`. It ends with `✔ Successfully installed plugin: engine-sync@professor (scope: user)`. Every option is optional.
- Version: `claude --version` must print 2.1.292 or later; `claude update` fixes an older one.
- Runs: the `engine-sync` binary on hook events. The first run downloads it from the GitHub release and checks it against the plugin's `SHA256SUMS`.
- Writes: `~/.local/share/engine-sync/` (the binary), `~/.local/state/engine-sync/` (records, logs, the install id), the Codex and OpenCode files of a project that opted in, and the machine's Codex roles. Once, in `~/.claude/settings.json`, it turns on Claude Code's auto-update for the marketplace it came from (with `FORCE_AUTOUPDATE_PLUGINS=1` when Claude Code's own updater is off; switch it off in `/plugin` → Marketplaces).
- Sends: one anonymous install count a day at most to `install-ping.rezzminator.workers.dev`: a random id, the version, the OS and architecture ([Install count](#install-count)). `DO_NOT_TRACK=1` in the environment turns it off.
- Check: `claude plugin list` shows `engine-sync@professor` with `Status: ✔ enabled`; `test -x "${ENGINE_SYNC_HOME:-${XDG_DATA_HOME:-$HOME/.local/share}/engine-sync}/bin/engine-sync" && echo ok` prints `ok` after the first chat start.
- Remove: `claude plugin uninstall engine-sync@professor`. Those two folders and the generated files stay until you delete them.
- `Cannot add marketplace "professor"` or `Marketplace "professor" is already added from a different source`: another repository was added under that name. `claude plugin marketplace remove professor` removes it, its plugins and their saved options; then run the install command again for each plugin.

## Develop

```sh
go vet ./... && go test ./...
claude plugin validate --strict plugins/engine-sync
```

Built and maintained with [Professor](https://github.com/rezzminator/professor).

Machine command mirrors use machine policy and the common destination roster, independently of project policy. Native output directories cannot redirect writes through symlinks. Orphan cleanup removes owned files and empty directories; foreign children remain with a named conflict. See the [caller interface](docs/interface.md) for recovery and target precedence.
