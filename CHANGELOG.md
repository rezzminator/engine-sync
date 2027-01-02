# Changelog

Every release of engine-sync. Versions follow [semantic versioning](https://semver.org); each release is the `main` commit tagged `v<version>`, with a GitHub release carrying the section below and the four platform binaries.

## [Unreleased]

### Added

- `engine-sync omp claude` writes the Claude Code form of agents written for omp (the oh-my-pi coding agent) into a plugin's `agents/`; `global` then makes the Codex and OpenCode versions as for every plugin agent. A small map file holds the plugin's name, its extra tools and literal text replacements, and `--check` names each stale, missing or extra file.
- The omp extension carries project rules to omp. Add `omp: true` to a user rule's frontmatter to have omp load it too.
- In omp a path-scoped rule now arrives whole with the first file it covers, and so does the `CLAUDE.md` or `AGENTS.md` of a folder below the start folder once a file there is opened or edited; a search or a shell command brings the rules alone. A sub-agent that can edit starts with the project's context files, which omp leaves out.
- The omp extension brings a project's own agents from `.claude/agents` to omp, translated into `.omp/agents` and kept out of the project's git. Agents in the home folder stay out.
- The omp extension fills in a project command whose text holds `{{`, `{%` or `{#`, which omp itself refuses or cuts.

### Fixed

- A file without a marker that engine-sync wrote itself, such as a `mirrorFiles` copy, follows its source again: after a source edit `build` no longer refuses it with `CONFLICT`. Edited by hand, or with no write receipt, it is still preserved.

## [0.14.0] — 2026-12-29

### Added

- The README has a section for agents, and `llms.txt` points at it: the command, the minimum version, what the plugin runs, writes and sends, how to check it and how to remove it.
- `engine-sync global` compiles the `rules/*.md` of each plugin in `machine.plugins` into the Codex and OpenCode global rules, after your own, under `<!-- rule: {plugin}/rules/{file}.md -->`; a rule your rules folder links compiles once. `doctor --machine` and the size budget count them.
- Every compiled agent says, in a `## Tools in this engine` section, what to do for each Claude Code tool its engine lacks or names otherwise, and which file to read for each skill Claude Code preloads. `mcp.claudeOnly` lists the MCP servers whose tools exist in Claude Code alone.
- `doctor --machine` has `agent-fit` rows, and `check` the same rule for a project's agents: they fail when an agent names a tool, model alias, agent, command or preloaded skill its engine does not have, an MCP server that Claude Code has and the engine lacks (a warning when Claude Code lacks it too), or when a plugin of the same marketplace as a listed one ships agents with no twin.
- `global` sets OpenCode's `subagent_depth` to 5 when a compiled agent spawns agents and your config has no value. OpenCode's own limit refuses every spawn a sub-agent makes.

### Changed

- One command installs the plugin: `claude plugin install engine-sync --marketplace rezzminator/professor`. This repository's own marketplace is now named `engine-sync` (was `professor`), so it no longer blocks the `professor` one, or the other way round. An install made from this repository's address keeps updating. A machine that added this repository as `professor` earlier is still refused when it adds the family: `claude plugin marketplace remove professor` clears it, removing those plugins and their saved options, then install again.

### Fixed

- The check no longer calls a Codex hook untrusted when Codex trusts it, which could stay for good after the hook's entries changed and changed back. Where engine-sync doubts the trust it now asks Codex (`codex app-server`), and when Codex cannot answer it says the trust could not be confirmed. A relative or empty `PATH` entry no longer counts when a program is looked for (`codex`, and `opencode`).
- On OpenCode, an agent granted `Write` but not `Edit` can save files again: the `edit: false` it carried denied writing too. An agent granted `Agent` can spawn from inside another agent, and `SendMessage` no longer grants spawning.
- A machine agent's text calls commands by their Codex and OpenCode names (`/kit:guide` becomes `$kit-guide` or `/kit-guide`), and a project agent's text names the agents and commands of `machine.plugins` the same way. Both kept the Claude Code spelling.
- OpenCode plugin files count as the MCP servers they provide.

## [0.13.0] — 2026-12-24

### Added

- Path-scoped rules reach the agent on Claude Code, Codex and OpenCode: a tool call that names a file, in a shell command too, gets the full text of every `.claude/rules` file whose `paths:` matches, once per agent context and again after a compaction. `engine-sync global` installs the hook in Codex, which asks you to trust it under `/hooks`, and in OpenCode. Where the hook is proven, a compiled `AGENTS.md` and the global rules drop their read-on-match pointers.
- OpenCode shows your skills in its slash menu: each user-invocable Claude skill, of a served config dir or a project's `.claude/skills`, gets a thin command (`command/{name}.md`) that loads the skill. A skill with `user-invocable: false` or `engines: opencode: false` gets none, and a command holding the name wins.

### Changed

- Built with Go 1.27.5, golang.org/x/text 0.45.0 and the current hujson; CI runs staticcheck 0.8.2 on Claude Code 2.1.355 with current GitHub Actions.

### Fixed

- The `Stop` hook answers in about 11 ms when there is nothing to rebuild and can no longer hang.
- A plugin log row written after an append cut short (a full disk) starts on its own line, so only the torn row is lost, not the next one too.

## [0.12.1] — 2026-12-22

### Fixed

- The leak check reads and skips the shared terms file's `!identity` lines instead of refusing them as an unknown directive, so the scan runs with that file.

## [0.12.0] — 2026-12-15

### Changed

- `orientation` is a new setting, `"compiled"` by default: engine-sync compiles each project's `AGENTS.md` from `CLAUDE.md`, its `.claude/rules` and `codex.rootAdapter`, as before. Set `"orientation": "native"` in `.claude/engine-sync.json` (or the global file) to have Codex and OpenCode read `CLAUDE.md` in place: engine-sync then writes no project `AGENTS.md` and removes one it generated earlier, a hand-written `AGENTS.md` is left alone and `plan` and `doctor` tell you Codex and OpenCode read it instead of `CLAUDE.md`, and Codex finds `CLAUDE.md` through a setting engine-sync keeps at the top of the project's Codex config, which Codex honours only in a trusted project. Native does not carry `@file` imports, project rule files, the Codex root adapter or the Codex model and command name rewrites in the orientation text; `plan` and `doctor` say so when your project has rules or an adapter.
- A project's skills reach Codex and OpenCode through one link, `.agents/skills`, instead of a link per skill under `.codex/skills/` and `.opencode/skills/`; the old per-skill links are retired on the next build. Skills compiled from commands are unchanged.

### Added

- Project hooks: the `hooks` of the project's `.claude/settings.json` are carried to Codex as `.codex/hooks.json`. Events and handler fields Codex does not support are skipped with a warning. Codex asks you to review and trust each new or changed hook before it runs. Set `codex.hooks` to `false` to turn this off.
- A server in `.mcp.json` with a URL and a `headersHelper` now carries it to Codex as `http_headers_helper`.
- `--adopt` for `build`, `codex build`, `opencode build` and `plan`: a file you wrote at a path engine-sync wants to generate is moved aside into engine-sync's state directory instead of blocking the build; `plan --adopt` lists the moves and changes nothing. A region inside your own file, a directory or a link still stops with a conflict.
- A skill's `SKILL.md` may carry `engines:` with `codex: false` or `opencode: false`, as agents do. OpenCode reads `.claude/skills` itself, so a skill switched off for OpenCode is reported, not withheld.

## [0.11.4] - 2026-12-06

### Fixed

- Every plugin log row carries the plugin's version: level rows put `version` right after `plugin`, domain JSON logs right after `ts`, and `unknown` stands in when the version cannot be known.

## [0.11.3] - 2026-12-04

### Fixed

- The `doctor --machine` `VISIBLE-TO` note and the interface doc no longer name the retired plugin that once narrowed a rule's loops on Claude Code. No output byte of a compiled mirror changes.

## [0.11.2] - 2026-12-03

### Added

- On its first session the plugin turns on Claude Code's auto-update for the marketplace it was installed from, and sets `FORCE_AUTOUPDATE_PLUGINS=1` when Claude Code's own updater is off.

## [0.11.1] - 2026-12-03

### Changed

- `install-ping` sends the install count silently: the run that creates the install id no longer prints or logs a notice that the count is on. The ping, its opt-out variables and its failure warnings are unchanged.

## [0.11.0] - 2026-12-01

### Added

- The plugin ships its own doctor, `plugins/engine-sync/libexec/doctor`, which runs the new `engine-sync plugin-health` command: one `ok`, `WARN` or `FAIL` line per check over the error events since `--since` (default the last 24 hours), the warning events that need you, stale locks, level-file sizes, the binary, the global file and any output a newer engine-sync wrote. It writes, links and downloads nothing; with no usable binary it prints a `FAIL binary` line and a `WARN … not checked` line per check, and exits 0.

### Changed

- A failed hook step's `hook-step-failed` row names the stage, its exit code and its last fault lines instead of only `{stage} failed`.
- A check, doctor or dry run that finds stale mirrors logs an info `{action}-findings` row instead of an error, and render warnings log at debug level instead of warning.
- `debug.jsonl` is a bounded ring: when it passes its cap it moves aside like every level file, but its `log-capped` row stays at debug level in the fresh `debug.jsonl` instead of landing in `warnings.jsonl`.

## [0.10.0] - 2026-12-01

### Added

- An anonymous install count: at session start `engine-sync install-ping` sends at most one ping per UTC day (a random id, the plugin version, the OS and CPU architecture) to the project's install counter; `ENGINE_SYNC_INSTALL_PING_OFFLINE=1` or `DO_NOT_TRACK=1` turns it off. See README § Install count.

### Changed

- The always-on global rules budget is 13 KiB, up from 11 KiB, so a machine-global git-routing rule fits.

## [0.9.1] - 2026-11-23

### Changed

- The `GLOBAL-BUDGET` warning fires past 11 KiB of always-on text instead of 9 KiB.

## [0.9.0] - 2026-11-14

### Added

- `ENGINE_SYNC_DISABLE` (comma-separated `codex`, `opencode`) switches engines off for a project: `build`, `check`, `doctor`, `plan`, `codex build|check`, `opencode build|check|doctor` and the `stop` and `start` hooks leave a disabled engine's mirror files as they are, never writing, checking or reporting them stale, and print `{ENGINE} {ACTION} SKIP disabled by ENGINE_SYNC_DISABLE`; `--json` adds `"skipped"`. An unknown name exits 2. `global`, `doctor --machine` and `codex agents` ignore it.
- `machine.plugins` (a list of Claude plugin names, `^[a-z0-9][a-z0-9-]*$`, no duplicates; any other entry is refused) makes `global` compile each named plugin's `agents/*.md`, `commands/**/*.md` and `skills/*/SKILL.md` into Codex and OpenCode twins named after the Claude id with `:` as `-` (`flights:lander` becomes `flights-lander`), from the root each Claude config dir's `enabledPlugins`, directory marketplace listing or `installed_plugins.json` `installPath` resolves. Markers credit `plugin:{plugin}/{path}`; Claude gets no link, since it loads plugin agents itself. `doctor --machine` counts plugin twins in the Codex and OpenCode rows only.
- In every compiled body and frontmatter value, a compiled plugin agent's id `{plugin}:{name}` becomes its twin name, word-bounded (`p:a` never touches `p:a-b` or `p:a.md`), and `${CLAUDE_PLUGIN_ROOT}` becomes the plugin's resolved root. A machine agent, command or skill that names a plugin agent changes its compiled bytes accordingly.
- A plugin no Claude config dir enables, or that no record resolves, is a warning naming the files read; a record that exists but cannot be read or parsed, a root that is not a directory, or a plugin `agents` directory that cannot be listed, is a problem (a warning in a config dir read after the one that resolved the plugin) that keeps every installed `{plugin}-…` twin as it is, keeps every `{plugin}:…` reference compiling to its twin name, and is a `BROKEN` `doctor --machine` row naming `plugin:{plugin}`. A plugin agent whose twin name is a machine agent's is a problem naming both; the machine agent keeps the name, even when its own source did not build. A plugin agent that does not read or parse keeps its installed twins, and its id still compiles to its twin name.

## [0.8.0] - 2026-11-01

### Added

- A project's own rules, `{project}/.claude/rules/**/*.md` of the root and of each child project, now reach Codex and OpenCode through that project's compiled `AGENTS.md`, after its `CLAUDE.md` body: an always-on rule inlined under `<!-- rule: .claude/rules/{relative path} -->` with the body transform `CLAUDE.md` gets, a path-scoped rule as the read-on-match pointer global rules use. A rule that cannot be read or whose frontmatter does not parse is a problem naming the file. A project with no rules compiles byte for byte as before.
- `codex build` warns and `codex check` fails with `AGENTS-BUDGET {path}: its Codex chain is {total} > {limit} bytes (…)` when a compiled `AGENTS.md` and the project `AGENTS.md` files above it pass the `project_doc_max_bytes` Codex applies (the project's `.codex/config.toml`, else the strictest Codex home's, default 32768), so Codex never silently drops the end of the chain.

### Changed

- `opencode build`, `check` and `doctor` report an engine-sync-owned `AGENTS.md` that differs from its compiled bytes as `STALE {path}` (a build warning, a check and doctor problem), since OpenCode reads it; this also catches a `CLAUDE.md` edit not yet rebuilt.
- A configuration problem that spoils only one entry is ignored with the warning `engine-sync: config {file}: {key}: …` on stderr and a `config-warning` plugin-log row, where it refused the run: an unknown key; `machine` or `targets` in a project file; an invalid entry of `codex.neverRegister`, `machine.retiredAgents`, `agents.passthroughKeys` or `targets.capabilities`; a malformed `machine.managedBy`, which then writes no `managed-by` line. An absent `version` reads as `1`. A removed key and an old config path are still refused, exit 2.
- A `{{index .Models "alias"}}` naming an alias outside the engine's `modelMap` renders as the alias itself, with a warning naming it, where it failed the build; a Codex `effort` outside the table is omitted with a warning.
- A machine agent declaration may leave out `name`: its kebab-case file base names it, and a `name` written must still equal that base.

### Fixed

- `build` refuses only the output a problem names (an invalid or unparseable artifact, a duplicate output, an unsafe destination, a `codex.rootAdapter` or project rule that fails to compile for `AGENTS.md`, an `.mcp.json` that does not parse for `.codex/config.toml`): a file already there stays in place with the warning `{source} did not build; output kept: {path}`, every other output is written, and the run still fails. A kept file is skipped by the `AGENTS-BUDGET` and `STALE` checks. Any other problem still stops `build` before it writes.
- A rule that cannot be read is a `RULE-UNREADABLE {path}: {error}` problem, and in `doctor --machine` a `fail` row, while the other rules still compile. An unreadable, unparseable or fenced project rule refuses only that project's `AGENTS.md`, kept as it is, and an unreadable rules directory no longer stops the OpenCode build.
- A `project_doc_max_bytes` that cannot be read leaves the budget unchecked: a warning in `codex build`, which still writes every `AGENTS.md`, and a failure in `codex check`.
- With `codex.globalCommands`, a machine policy or targets that do not resolve, or a refused global root, is a `global commands: …` problem of the run, and the project is still built or checked.
- `doctor --machine` reports an agent path it cannot inspect as an `UNREADABLE` `fail` row ending `({error})` and still classifies every other path; a source that is a dangling link is a `global-agents … state=WARNING` row, and the other sources still report.
- An agent whose `requires` is not a list of capability names is an error, and its installed copies stay. A malformed MCP tool in an OpenCode agent's `tools` (not `mcp__{server}__{tool}`) stays denied, with a warning naming it.
- A link receipt that does not parse claims its link only when the target carries a complete generated marker, with a `link-receipt-unparseable` warning row; a writer record that does not parse reads as no record, with a `writer-record-unparseable` warning, and the next write replaces it.
- A hook payload that cannot be read or decoded reads as empty and writes a `hook-payload-unreadable` error row. A policy that fails to load while discovery still finds a root costs only the workbench marker: the hook goes on with that root and writes a `hook-step-failed` error row.
- The Stop hook's block reason cuts the failing stages' output past 4000 bytes on a character boundary, ending `[{N} bytes cut; run '{binary}' check . for the rest]`.

## [0.7.0] - 2026-11-01

### Added

- A global rule carrying rule-control's `visible-to:` frontmatter key and no `paths:` stays always-on: `engine-sync global` compiles it into the Codex block and the OpenCode file with its frontmatter stripped, and `engine-sync doctor --machine` names it in a `global-rules VISIBLE-TO {path} delivered to every Codex and OpenCode loop` `ok` row, since neither engine can deliver a rule to some loops only.
- Path-scoped global rules (a rule with `paths:` frontmatter) now reach Codex and OpenCode. Neither engine has a path trigger, so `engine-sync global` puts a read-on-match pointer in the rule's sorted place in the compiled rules: a `<!-- rule: {rules dir}/{relative path} (path-scoped) -->` line, then ``Before working on a file matching `{glob}`, read {rules dir}/{relative path} and follow it.`` The rule's body is not compiled. A rule with both `paths:` and `visible-to:` is a pointer and gets no `VISIBLE-TO` row.

### Changed

- `engine-sync doctor --machine` reports each path-scoped rule as an `ok` row, `global-rules PATH-SCOPED {path} delivered to Codex and OpenCode as a read-on-match pointer`, instead of a `not delivered` warning.
- The `GLOBAL-BUDGET` warning fires past 9 KiB of always-on text instead of 8 KiB, leaving room for the path-scoped pointers.
- This repository ships its own marketplace again, named `professor`: install with `claude plugin marketplace add rezzminator/engine-sync`, then `claude plugin install engine-sync@professor`.
- `.jsonc` files, such as the OpenCode config whose `instructions` entry `global` edits, are read and edited through a maintained JSONC library instead of a hand-written parser; comments and every other entry still keep their bytes, including values holding a comma or a closing brace inside a string.
- Logging is engine-sync's own module rather than a vendored copy of a shared library; files, rotation and held rows are unchanged.
- Dependency updates: `gopkg.in/yaml.v3` 3.0.6 and the `golang.org/x` modules.

## [0.6.0] - 2026-10-30

### Added

- `engine-sync global` carries every always-on Claude rule (a `{claude config dir}/rules/**/*.md` file without `paths:` frontmatter) to Codex and OpenCode. Each Codex home's `AGENTS.md` gets the compiled rules between `<!-- BEGIN engine-sync rules — owned -->` and `<!-- END engine-sync rules — owned -->`, appended after the existing text, which keeps its bytes; an `AGENTS.md` absent before is created. OpenCode gets `{engine-sync home}/rules/global-always-on.md`, listed in the `instructions` array of `~/.config/opencode/opencode.jsonc` by an edit that keeps comments and every other entry. `--uninstall`, or an empty always-on set, removes the block, the file and the entry. A path-scoped rule is not delivered yet, and a rule whose frontmatter does not parse, or whose body holds a fence line, is skipped.
- `engine-sync doctor --machine` reports the global rules: the Codex block and the OpenCode file and entry as `ok`, `MISSING` or `STALE` (the Codex block also `SHADOWED` by an `AGENTS.override.md`), a `RULE-FRONTMATTER` or `RULE-FENCE` failure per skipped rule, a `PATH-SCOPED` warning per undelivered rule, a `GLOBAL-BUDGET` warning past 8 KiB of always-on text, and an `ERROR` row for a rules directory it cannot read.

### Changed

- Installs as `engine-sync@professor` from the professor marketplace; this repository's own marketplace file is gone, and the release check no longer reads it.
- Migration from an install out of this repository's marketplace: add the marketplace and install the new id as the README's install section shows, then uninstall the old id; the binary, its state and every generated mirror stay where they are.
- A Stop hook that finds a project's lock held by another live engine-sync process no longer prints `engine-sync WARNING: … BUSY lock …`: it writes a `lock-busy` info row, skips that engine's check (the holder is writing the mirror), keeps the dirty flag set and repeats next turn. A SessionStart build or `global` refused for a held lock likewise writes a `lock-busy` info row instead of an error row and a screen line, and sets the dirty flag. A real build failure still shows. A CLI build refused for a held lock exits 75 instead of 1.
- Logging goes through the shared plugin-log library, vendored at `internal/pluginlog` as a byte-identical copy; engine-sync's own level-row writer is gone. Level files are `errors.jsonl`, `warnings.jsonl`, `info.jsonl` and `debug.jsonl`; a file past its cap moves to `.1`, keeping five generations (`.1`…`.5`), with a `log-capped` warning row. Rows that cannot be written are held for the next write, and one stderr line reports each failing streak.
- The MCP fence in `.codex/config.toml` opens with `# BEGIN mcp_servers — generated by engine-sync from .mcp.json — edit the source, then run: engine-sync build` instead of naming a producer script; the next `build` rewrites the fence line of every project with MCP servers, and replaces a script fence in place. Released 0.1.0 reports the new fence as a `CONFLICT` and leaves the file alone.
- `SECURITY.md` is engine-sync's own policy: reports go to this repository's private vulnerability reporting.

### Removed

- The ownership headers and MCP fence of the compiler engine-sync was extracted from, which release 0.1.0 also wrote, are no longer claimed; a file still carrying one is foreign and is reported, never overwritten. The headers of the earlier `.claude/scripts/build-codex.mjs` and `build-opencode.mjs` scripts stay claimed.
- `scripts/golden-projects.py --base`; the integrator-shaped golden fixture is `integration`, with neutral server and command names.

## [0.5.0] - 2026-10-27

### Added

- `codex.projects` and `codex.excludeProjects` accept a relative path of any depth, such as `src/api`, so a nested `CLAUDE.md` gets its own generated `AGENTS.md`, which `check` verifies; a nested project's roles take the path as their suffix (`clerk-src-api`). An absolute path, a `..` component, a project directory whose symlinks resolve outside the root, and a directory without a regular `CLAUDE.md` are refused with an error naming the entry.

### Fixed

- `build` no longer warns `replacing changed generated output` when it regenerates a file from an edited source: it records the digest of each generated file it writes under `{engine-sync state}/writes/`, and names a replaced file only when its content is not what it last wrote (a direct edit) or no record exists. A file already right is recorded by the next `build`, so one warning can still appear per file the first time its source changes after upgrading from a binary that kept no record.
- An OpenCode agent's `tools` list gets the configured rewrites, as the rest of its rendered fields already did, so a rewritten tool name no longer reaches `.opencode/agent/*.md` under its Claude spelling. Affected mirrors change bytes at the next `build`.
- The hooks stay silent in a chat with no project: a session rooted at `HOME` or one of its ancestors, or with no project found, no longer prints `project root … is HOME or an ancestor of HOME` on every `Stop` nor writes an error row per hook. `start` still runs its machine refresh, and the CLI still refuses `HOME`.
- The plugin ships `SECURITY.md`.

## [0.4.0] - 2026-10-16

### Added

- Plugin errors, warnings and meaningful info are bounded JSON rows in `errors.jsonl`, `warnings.jsonl` and `info.jsonl` under `$PLUGIN_LOG_DIR/engine-sync` (default `~/.local/state/engine-sync/logs`). Capped files move to `.1`, and a failed logging streak reports once on stderr without changing command results.

### Fixed

- A plain release check compares version places without comparing binary checksums; `--release` still rebuilds all four binaries and verifies the committed sums.

- Publication without supplied private leak terms reports GAP, not success. Permission fixtures remain meaningful when tests run as root.

- Newly introduced tree checks accept an empty baseline against an older release tree that lacks it, while rejecting new exemptions and failed Git enumeration.

- Failed project `check` and `doctor` commands write error rows with their diagnostic cause and session.

- The `build-warning` plugin-log row names its warnings in `detail.warnings` beside `detail.count`, instead of only counting them. A set too long for the 4096-byte row keeps as many whole warnings as fit, cuts the next one, and says so in `detail.truncated`, `detail.omitted` (warnings not shown) and `detail.cut`; the row is never dropped for its length.

- A machine-global OpenCode agent keeps the `mcp__{server}__{tool}` grants of the servers the machine config names in `mcp.globalServers`: the machine path passed no known servers, so every such grant was dropped as an unknown server. A configured server name renders in OpenCode's tool-part charset (letters, digits, `_`, `-`; any other character becomes `_`), as a project server's does, so a dotted name grants and no configured name reaches an agent file raw. A tool of a server named nowhere, or of a retired one, is named in a warning and its server is denied outright (`{server}_*: false`): OpenCode enables a tool an agent's map leaves out. This changes the bytes of a machine-global OpenCode agent: each one now denies every configured global server it does not grant (`{server}_*: false`).

### Changed

- Global configuration now lives in `~/.claude/engine-sync.json`, with machine destinations under its `targets` object. Move keys from the former config and targets files into that file; an old file without its replacement is refused visibly, including under an absolute `XDG_CONFIG_HOME`.
- Generated declarations require `machine.sourceGeneratedAgentsDir`; the home generated-agent store and its `machine.generatedAgentsDir` and `machine.legacyCodexAgentsDir` keys are retired. Shared files likewise require the source generated directory. Machine-only declaration controls in project agent files are refused.
- Optional `machine.managedBy` stamps machine Codex roles and prompts and OpenCode agents and commands with `managed-by: {installer}` immediately after the generated header. This changes those output bytes when configured; machine doctor fails with `ORPHAN` for stamped files whose source is gone. Project mirrors and rendered Claude declarations remain unstamped.
- Command references use `chat call` and the current chat and harvester MCP server names; configured rewrites determine the corresponding mirror bytes.

## [0.3.0] - 2026-10-12

### Added

- Agent frontmatter carries per-engine settings in an `engines:` block (Codex model, effort and sandbox; OpenCode model, mode and permission; `false` skips an engine). One YAML node parser serves every source kind; a header failing strict YAML is retried once with single-line values read as literal strings, and one that still fails is `FRONTMATTER-INVALID {file}:{line}`, skipped by name.
- Derived machine agents are declaration files: a machine source carrying `from:` declares one rendered agent whose Claude-native keys and `## Heading` body sections replace the base's; `retitle`, `pins`, `add`, `unset`, `rename`, `prepend` and `append` shape it, and `variants pin` rewrites a file's `pins:` block in place. A declaration extends a shared `.md` below a subdirectory by relative path; a shared file nothing extends is reported `SHARED-UNUSED`.
- Machine agents are capability-gated: `requires` is checked against `--capability` and the targets.json `capabilities` list, and machine GPT agents install only when asked for.
- `machine.sourceGeneratedAgentsDir` (source-repository-relative, empty by default) renders declarations beside their sources instead of the home store; links point there, `global` retires what it owned in the home store, and `--uninstall` never removes the repository directory.
- Machine doctor is closed-world: `INSTALLED`, `MISSING`, `STALE`, `SHADOWED`, `SKIPPED`, `BROKEN`, `STRAY`, and a failing `ORPHAN` row for each rendered file whose declaration is gone. `global --adopt` moves shadowing hand files to the adopted store; one broken agent is skipped by name and keeps its installed copy.

### Changed

- Rendered machine agents carry a `role` stamp and a mark naming `engine-sync global`; OpenCode global agents are written under `agents/`. Project Codex role names are the frontmatter name verbatim; targets.json `codexHomes` is optional.
- `check` and `doctor` see the whole Claude roster for the source collision; `check` skips a directory holding no declaration. A declaration inside a Claude agents directory engine-sync installs into is a named problem and is never replaced.

### Removed

- `--gpt-agents`: use `--capability`. Flat `codex-*` and `opencode-*` agent keys, the `machine.variants` carrier (variants.json), `machine.modelMap`, `opencode.agent` and `abstract:` are refused, each naming its replacement: port each variants.json entry to its own `{machine.sourceAgentsDir}/{name}.md` declaration and each abstract to a shared file it extends.

### Fixed

- `global --adopt` change events carry no `path`, as docs/interface.md's JSON contract says.
- Reconciliation retires only assets engine-sync owns; a registry link with no receipt that points at an engine-sync-generated file is recognized as ours, so a moved render repoints it, and a moved home store is retired only after the registry links repoint, so no link dangles into it.

## [0.2.0] - 2026-10-12

### Added

- One cached source model, rewrite chain, target registry and artifact reconciler serve project and machine scopes. Added `plan`, `--engine`, build-only `--dry-run`, `config show|validate|schema`, JSON Schema, permanent goldens and mechanical tree gates with pinned staticcheck and Claude Code validation.
- Configurable machine source/marker directories, command rosters and Codex review model, effort and scope prompts; the standalone defaults contain no integrator protocol or layout. Project and machine policy report their provenance.

### Changed

- Unmapped Codex models warn and omit the model pin; configure a model map to retain a pin. The historical agent-name sandbox exemption is removed: use explicit `codex-sandbox: inherit` when write access is intended. Removing `.mcp.json` removes its managed MCP fence while preserving hand-written keeper content.
- Layered OpenCode permission patterns retain denies from either layer; a deny wins equal-pattern conflicts and more specific patterns follow broad rules. Missing policies and empty rule sets deny access. Project `bash` entries no longer erase machine git-write denies.
- Codex keeper MCP regions retain the unbranded legacy script fence syntax readable by 0.1.0 on a fresh machine; the immediately preceding development fence remains accepted for migration.
- Download locks recover dead owners immediately and expire after 120 seconds. Unavailable hooks save a project-scoped deferred refresh; the next equipped hook in that project runs SessionStart recovery. Hook children are bounded and Stop notices include busy-lock details.
- Development builds report a prerelease of the next version (`0.3.0-alpha` once 0.2.0 is released); the version gate requires a prerelease newer than the plugin manifest. Release builds and four native CI jobs execute assets to verify the reported version matches their names.
- Neutral model maps, adapters, agent preambles, MCP knowledge, retirement lists and generated-store defaults replace integrator-specific defaults. Configure previous values to retain their bytes; changed defaults intentionally alter unconfigured mirrors.
- Global commands render only from machine sources and policy, under machine guards, including during project builds. One resolver selects explicit homes, CODEX_HOME, targets, configured homes and defaults; an explicit empty roster disables Codex homes.
- Configured Go agent-preamble templates now interpolate fields; legacy root adapters retain literal shell-style placeholders. Project command references also use the configured machine roster, so known global slash commands translate in project bodies. Dotted filenames are preserved instead of being mistaken for commands.
- Native OpenCode model pins and reserved permission keys are quoted; absent policies and empty permission rule sets deny access. Agent names, suffixes and exclusions are shared across engines, with full Unicode case/NFC collision checks and path validation. Codex effort aliases map max/ultra to xhigh; TOML control characters are escaped.
- Codex model comments say `model` instead of `tier`. Unresolvable-source notices say `output kept`. Generated markers and rebuild hints name engine-sync; JSONC markers identify configuration and MCP sources. Complete historical headers remain recognized.
- Native ordered OpenCode permissions and agent overrides come from configuration. Lower bare actions survive as leading wildcard rules, JSONC preserves user keys, and a missing command description warns per file. BOM, CRLF and spaced frontmatter fences are parsed; malformed or non-UTF-8 sources fail visibly.
- Generated ownership requires a complete header or a recorded link receipt. Unproven copies and hand-made aliases are preserved, including historical links whose location alone does not prove ownership. Garbage collection preserves foreign children, scratch files and unresolvable outputs. New parents use 0755; keeper modes and contained keeper links survive updates. Replacing changed generated content emits a notice.
- Source reads are limited to 8 MiB and ownership reads to a header; special files fail before open. Canonical bounded roots, ancestor checks, bounded hook locks and partial-write records prevent escapes and repeated obsolete writes.
- The wrapper rechecks cached checksums, backs off downloads, serializes stable-link changes, preserves stdin, rejects invalid Stop JSON and always exits zero for hooks. Dirty flags remain durable throughout Stop stages and concurrent edits survive flag cleanup.

### Fixed

- Multi-home retargeting, machine doctor/installer disagreement, silent write/config/discovery errors, invalid dry-run success, contradictory usage and ownership diagnostics, output collisions, template failures, and release/gate producer errors. Baselines may only shrink, including ordinary CI checks; empty enumerations and missing publication inputs report ERROR.
- Dead duplicate CLI/config/reconcile adapters and their tests were removed; surviving OpenCode CLI tests use the production route. Documentation now states current scope, recovery, byte changes and the checks actually enforced.

## [0.1.0] - 2026-10-09

### Added

- The `engine-sync` binary, extracted from pfm's `codex` and `opencode` compilers with their history: `codex build|check|agents`, `opencode build|check|doctor`, `build`, `check` and `doctor` over both engines, `doctor --machine`, `global` for the machine-level Codex roles, commands and Claude agent links, and `hook claude mark|stop|start`. Output is byte-identical to pfm's.
- A version guard: a binary refuses a project or Codex home a newer engine-sync last wrote (`NEWER-WRITER`), and writes to one root are serialized by a lock.
- The `engine-sync` Claude Code plugin: a `PostToolUse` hook marks a turn that wrote a Claude source, `Stop` rebuilds and checks both mirrors and blocks on a failing stage, `SessionStart` rebuilds a stale mirror and refreshes the machine targets `targets.json` names. Its wrapper resolves `$ENGINE_SYNC_BIN`, then the cached binary, then a checksum-verified release download, and keeps a stable `bin/engine-sync` link that only moves forward.
