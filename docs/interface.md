# engine-sync caller interface

A caller execs the binary; it never imports implementation packages or writes compiler-owned mirrors.

## Contents

- [Binary and exits](#binary-and-exits)
- [Project commands](#project-commands)
- [Policy resolution and schemas](#policy-resolution-and-schemas)
- [Agent fit](#agent-fit)
- [Agent frontmatter](#agent-frontmatter)
- [Declarations](#declarations)
- [Global commands](#global-commands)
- [Global rules](#global-rules)
- [Project rules](#project-rules)
- [Project orientation](#project-orientation)
- [Project skills](#project-skills)
- [Project hooks](#project-hooks)
- [Machine targets](#machine-targets)
- [Project agents in omp](#project-agents-in-omp)
- [Project commands in omp](#project-commands-in-omp)
- [omp agents](#omp-agents)
- [Generated ownership](#generated-ownership)
- [Claude hooks](#claude-hooks)
- [Environment](#environment)

## Binary and exits

Resolve an executable regular `$ENGINE_SYNC_BIN` first, then `{engine-sync home}/bin/engine-sync`. An unavailable binary is a visible failure; no silent skip. `version` prints `engine-sync {version}`: `0.15.0-alpha` for development, the plugin manifest version for release assets.

Every command exits `0` on pass, `1` on a finding or failure, `2` on usage error or a configuration refusal (§ Policy resolution and schemas). Hooks preserve the hook protocol described below. `--json` prints exactly one stdout object for exits 0 and 1 and for a configuration refusal; usage errors print no JSON. Legacy-config deprecation notices go to stderr even with `--json`.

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
| `global` | Machine roles, OpenCode agents and commands, global rules and the path-scoped rule hook of Codex and OpenCode; `--plan`, `--uninstall`, `--adopt`, `--capability NAME`, account flags. |
| `variants` | `pin [name]…`; rewrite only the `pins:` block of source declarations or shared files (a shared file named by its path relative to the agents directory). |
| `omp` | `claude --source DIR --output DIR --map FILE`; write the Claude Code form of agents written for omp; `--check` (§ omp agents). |
| `hook` | `claude mark`, `stop`, `start`; `claude rules`, `codex rules`, `opencode rules` for path-scoped rules; hook protocol on stdin/stdout. |
| `plugin-health` | The plugin's health check `plugins/engine-sync/libexec/doctor` runs: one `ok`, `WARN` or `FAIL` line per check; `--since RFC3339` (default 24 hours ago); writes nothing, downloads nothing; exit 0 once it ran, 2 on a usage fault. |
| `version` | Print the binary version; `--version` is an alias. |
| `help` | Print usage and registered targets; `-h` and `--help` are aliases. |

## Project commands

| Command | Flags | Human stdout on pass |
| --- | --- | --- |
| `codex build\|check [repo]` | `--home`, `--model alias=value`, `--root-adapter`, `--agent-preamble`, `--exclude-dir`, `--exclude-project`, `--never-register`, `--suffix-mode`, `--suffix-prefix`, `--adopt` (`build` only), `--json` | `CODEX BUILD PASS` / `CODEX CHECK PASS` |
| `opencode build\|check\|doctor [repo]` | `--home`, `--adopt` (`build` only), `--json` | `OPENCODE BUILD PASS wrote=N unchanged=N deleted=N` / `OPENCODE CHECK PASS` / `OPENCODE DOCTOR PASS` |
| `build\|check\|doctor [repo]` | Both-engine options above | Codex then OpenCode reports |

`--adopt` (`codex build`, `opencode build`, `build`, `plan`) moves every unowned regular file sitting at the path of a planned whole-file artifact to `{engine-sync state}/adopted/{UTC timestamp}/{path relative to the project root}`, then writes the artifact; the build reports each as `adopted {from} -> {to}`, and `plan --adopt` prints one `adopt {from} -> {to}` row each and moves nothing. Never adopted, and still a `CONFLICT`: a region inside a hand-written file, a directory, a link. `check` and `doctor` reject the flag (exit 2), and no hook passes it.

Repeatable Codex flags are `--model`, `--exclude-dir`, `--exclude-project`, `--never-register`. Flags may precede or follow the positional root. Both engines run even if the first fails; `doctor` runs Codex check then OpenCode doctor.

`ENGINE_SYNC_DISABLE` (§ Environment) switches engines off for a project: every project command above, and so every `stop` and `start` stage, leaves a disabled engine's mirror files (`.codex/**`, `.agents/skills` and, in compiled orientation mode, `AGENTS.md` for Codex; `.opencode/**` for OpenCode) exactly as they are — no write, no check, no global command write for it, no `STALE` row, OpenCode's compiled-`AGENTS.md` check included when Codex is disabled — and prints `{ENGINE} {ACTION} SKIP disabled by ENGINE_SYNC_DISABLE` (`CODEX BUILD SKIP disabled by ENGINE_SYNC_DISABLE`) in that engine's place; with `--json` the object adds `"skipped":["{engine}",…]`, and a run whose every named engine is disabled reads no policy or source and prints `{"ok":true,…,"skipped":[…]}`, exit 0. An unknown name is a configuration refusal, exit 2, naming the variable, the name and the valid names. Machine scope (`global`, `doctor --machine`, `codex agents`, `start`'s machine refresh) never reads it.

Without an explicit root, resolve the nearest ancestor holding `.claude/engine-sync.json`, the configured workbench marker, `.git`, or a regular `CLAUDE.md`. A workbench suppresses global command writes and is excluded from its parent's project discovery. `ENGINE_SYNC_WORKBENCH_MARKER` overrides the resolved marker.

Project JSON result:

```json
{"ok":false,"problems":["CONFLICT …"],"rebuildable":["STALE …"],"warnings":[],"wrote":0,"unchanged":0,"deleted":0,"error":""}
```

Project commands also accept `--engine codex|opencode`; the neutral selection runs every target in the registry. `build --dry-run` runs the same read-only plan as `plan`. Plan exits 0 for repairable findings, 1 for conflicts or invalid artifacts, and 2 for usage errors. Plan JSON adds `actions`, an array of `{ "kind": "write|link|delete", "path": "…", "target": "…" }`; target is omitted when empty. Doctor JSON adds `configSources`, an array of `{ "key": "…", "value": "…", "source": "…" }`, and human doctor prints `CONFIG` rows. The existing result fields stay present.

`rebuildable` is the multiset subset of `problems` that build repairs. `error` is a run failure, with `ok` false. A problem naming one generated output (an invalid or unparseable artifact, a duplicate output, an unsafe destination, a `codex.rootAdapter` or a project rule (§ Project rules) that fails to compile for `AGENTS.md` under `"orientation": "compiled"`, an `.mcp.json` that does not parse for `.codex/config.toml`, a `.claude/settings.json` that is not valid JSON for `.codex/hooks.json`) refuses only that output: a file already there stays in place with the warning `{source} did not build; output kept: {path}`, every other output is written, and the run still fails. Any other problem stops `build` before it writes: a source or configuration that did not load may have spoiled outputs it does not name.

## Policy resolution and schemas

One typed resolver validates configuration before any stage runs. Layers are built-in neutral defaults < `~/.claude/engine-sync.json` (the global file) < `{project}/.claude/engine-sync.json` < environment < flags. The global file is `{home}/.claude/engine-sync.json`, `{home}` being `--home` or `$HOME`; no environment variable moves it. A project rooted at the home shares it. Maps merge by key, lists replace, and scalars replace. In `opencode.permission`, a lower bare action becomes the leading `*` fallback when a later layer adds tools. Tools and patterns merge across layers. A deny wins when both layers name the same pattern; more specific patterns follow broader ones. Absent policies and empty rule sets deny access. An absent file uses defaults, and an absent `version` is `1`; wrong types and unreadable files fail with the path and key. These are ignored, each with a warning `engine-sync: config {file}: {key}: …` on stderr and a `config-warning` plugin-log row: an unknown key; `machine` or `targets` in a project file (they belong in the global file); an invalid entry of `codex.neverRegister`, `machine.retiredAgents`, `agents.passthroughKeys` or `targets.capabilities`; a malformed `machine.managedBy`. A `{{index .Models "alias"}}` naming an alias outside the engine's `modelMap` renders as the alias itself, with the same warning. A removed key and an old config path are refused naming the key and the file, exit 2. When the global file is absent and `config.json` or `targets.json` exists in `{home}/.config/engine-sync/` or, with an absolute `XDG_CONFIG_HOME`, in `$XDG_CONFIG_HOME/engine-sync/`, every command exits 2 with `engine-sync: {old path} is no longer read; move its keys into {home}/.claude/engine-sync.json` (for `targets.json`, `… under "targets" in …`).

The legacy `.claude/codex-build.json` maps only onto `codex`, and the legacy `.claude/opencode-build.json` only onto `opencode.modelMap`; each is read only while `.claude/engine-sync.json` is absent, with one stderr deprecation notice. Configuration schema version is `1`. Development reports `0.15.0-alpha`; released assets report the plugin manifest version.

```sh
engine-sync config show --json .
engine-sync config validate .
engine-sync config schema
```

`config show` prints every effective leaf value and its source; JSON has `ok`, `config`, `sources`, and `error`. Each source row has `key`, `value`, and `source`. `doctor` also includes provenance. The generated [JSON Schema](engine-sync.schema.json) contains the shared machine shape and a project-only `$defs.project` shape. The loader additionally enforces the file's scope.

| Key | Neutral default | Meaning |
| --- | --- | --- |
| `version` | `1` | Absent reads as `1`; any other value fails. |
| `commandDirs` | `[]` | Additional project-relative command source directories. |
| `codex.review.modelAlias` | `""` | Review model alias; empty inherits the engine model. |
| `codex.review.defaultEffort` | `""` | Effort for a bare review invocation; empty inherits. |
| `codex.review.prompt` | `""` | Optional review scope prompt. |
| `codex.review.slotPrompt` | `""` | Optional scope prompt for the effort slot. |
| `machine.sourceAgentsDir` | `"agents"` | Agents directory relative to an explicit source repository. |
| `machine.agentMarkerDir` | `""` | Marker source directory; empty derives from the source. |
| `orientation` | `"compiled"` | Project and global file. `"native"` or `"compiled"`; any other value is the configuration error `orientation "X" must be "native" or "compiled"`. How a project's `CLAUDE.md` reaches Codex and OpenCode; see [Project orientation](#project-orientation). |
| `codex.hooks` | `true` | Carry the project's `.claude/settings.json` `hooks` into `.codex/hooks.json`; `false` writes nothing and retires an owned file. See [Project hooks](#project-hooks). |
| `codex.globalCommands` | `true` | Include machine Claude commands in the project mirror. A machine policy or targets that do not resolve, or a refused global root, is a `global commands: …` problem of the run (exit 1, 2 or 75 when the project passed); the project is still built or checked. |
| `agents.passthroughKeys` | `[]` | Extra agent frontmatter keys this host accepts without an `UNKNOWN-KEY` warning. |
| `codex.modelMap` | `{}` | Alias to native Codex model for project and machine roles; unmapped aliases warn and roles omit model, inheriting the engine default. |
| `codex.rootAdapter` | `Go template (text below)` | Go template appended to the generated root orientation; applies only under `"orientation": "compiled"`. |
| `codex.agentPreamble` | `Go template (text below)` | Go template prepended to project role instructions. |
| `codex.excludeDirs` | `[]` | Source command subtrees excluded from discovery. |
| `codex.projects` | `Automatic discovery` | Omitted: discover direct children; explicit empty list: root only. A listed project is a relative path of any depth (`src/api`) whose directory resolves below the root and holds a regular `CLAUDE.md`; it gets its own orientation (`AGENTS.md` under `"orientation": "compiled"`, its `CLAUDE.md` read in place under native). |
| `codex.excludeProjects` | `[]` | Child project paths excluded from discovery and from `codex.projects`; an entry also excludes every project below it. |
| `codex.neverRegister` | `[]` | Role basenames omitted from native role registration. |
| `codex.suffixMode` | `"project"` | Role naming: an agent's frontmatter `name`, suffixed in a nested project by project, none, or strip-prefix. |
| `codex.suffixPrefix` | `""` | Prefix removed in strip-prefix mode. |
| `opencode.modelMap` | `{}` | Unmapped aliases warn; roles omit model. |
| `opencode.agentPreamble` | `Go template (text below)` | Go template prepended to OpenCode role instructions. |
| `opencode.permission` | `"deny"` | Native action or ordered tool rules; preserve pattern order (last match wins). |
| `opencode.mirrorFiles` | `[]` | Root-relative regular files mirrored into .opencode. |
| `workbenchMarker` | `""` | Optional root-relative workbench marker; empty disables it. |
| `mcp.globalServers` | `[]` | Additional machine-level MCP server names available to roles. |
| `mcp.claudeOnly` | `[]` | MCP server names whose tools exist in Claude Code alone (a mod, a plugin with no build for the other engines). Never also in `mcp.globalServers`. A compiled agent naming one of their tools is told, in its own text, to do without it; see [Agent fit](#agent-fit). |
| `mcp.renamed` | `{}` | Old server name to current server name; project-local old names remain valid. |
| `rewrites` | `[]` | Ordered literal rules; lists replace between layers. |
| `machine.claudeAgentsDir` | `{Claude config dir}/agents` | Defaults to the resolved Claude config directory plus `/agents`; home-relative or absolute. |
| `machine.retiredAgents` | `[]` | Obsolete machine role names retired from owned registries. |
| `machine.retiredFiles` | `[]` | Home-relative paths, including backups; configured retired skill paths suppress model-invocable command skills. |
| `machine.rewrites` | `[]` | Ordered rules applied at machine scope. |
| `machine.codexHomes` | `[]` | Unconfigured: environment/default Codex home; configured empty list: no homes. |
| `machine.plugins` | `[]` | Claude plugin names (`^[a-z0-9][a-z0-9-]*$`, no duplicates; any other entry is refused) whose `agents/*.md`, `commands/**/*.md` and `skills/*/SKILL.md` `global` compiles into Codex and OpenCode twins, and whose `rules/*.md` join the global rules (§ Global rules). Each plugin's root resolves in every Claude config dir `global` serves, in order: the `{plugin}@{marketplace}` keys of `settings.json` `enabledPlugins` set to `true`, then a `directory` marketplace's `installLocation` joined with the plugin's `source` in `{installLocation}/.claude-plugin/marketplace.json`, else `{config dir}/plugins/installed_plugins.json` `plugins["{plugin}@{marketplace}"][0].installPath`; the first dir that resolves wins, a later one naming another root warns. Twin names replace the Claude id's `:` with `-`: agent `{plugin}-{name}`, command `{plugin}-{rel}` flattened as machine commands are, skill `{plugin}-{dir}` (on Codex its `SKILL.md` compiled and every other file of the directory linked beside it; on OpenCode a command, as machine skills are). In every compiled body and frontmatter value, each compiled plugin agent id `{plugin}:{name}` becomes its twin name (word-bounded: `p:a` never touches `p:a-b`) and `${CLAUDE_PLUGIN_ROOT}` becomes the resolved root. Markers credit `plugin:{plugin}/{path in the root}`. Claude loads plugin agents itself: no Claude registry link is written. A plugin agent whose twin name is a machine agent's is a problem naming both; the machine agent keeps the name, even when its own source did not build. A plugin agent that does not read or parse keeps its installed twins, and its id still compiles to its twin name. A plugin no dir enables, or that no record resolves, is a warning naming the files read; a record that exists but cannot be read or parsed, a root that is not a directory, or a plugin `agents` directory that cannot be listed, is a problem (a warning in a config dir read after the one that resolved the plugin): every installed `{plugin}-…` twin is kept as it is, every `{plugin}:…` reference still compiles to its twin name, and `doctor --machine` shows a `BROKEN` row naming `plugin:{plugin}`. |
| `machine.sourceGeneratedAgentsDir` | `""` | Source-repository-relative directory declarations render into, so the rendered agents live beside their sources; empty fails every declaration as `VARIANT-INVALID` naming this key. `--uninstall` never removes it. |
| `machine.managedBy` | absent | The installer's name, `^[a-z][a-z0-9-]{0,31}$`: `global` writes `managed-by: {name}` on the line after the generated header of every Codex role, Codex prompt, OpenCode agent and OpenCode command it writes into a machine registry, and `doctor --machine` names such a file whose source is gone in a failing `ORPHAN` row ending `(managed-by {name})`. Project mirrors and `machine.sourceGeneratedAgentsDir` renders never carry it. A value outside the pattern is ignored with a warning: no managed-by line is written. |
| `targets` | absent | Global file only. The machine's destinations: `codexHomes` (absolute paths; `[]` disables Codex homes), `claudeConfigDirs`, `sourceRepo` (absolute) and `capabilities`; see [Machine targets](#machine-targets). |

Removed keys: `machine.modelMap` (use `codex.modelMap`), `opencode.agent` (use each agent's `engines.opencode.permission`), `machine.generatedAgentsDir` and `machine.legacyCodexAgentsDir` (the home store is gone; set `machine.sourceGeneratedAgentsDir`). A configuration carrying one fails to load, exit 2, naming its replacement.

Adapters and preambles use Go `text/template` fields `{{.Name}}`, `{{.Engine}}` (`Codex` or `OpenCode`), `{{.Source}}`, and `{{.Root}}` (the project orientation file the role is told to read: `CLAUDE.md` under native orientation, `AGENTS.md` under `"orientation": "compiled"`). Unknown fields and malformed templates fail at entry. Legacy `${name}` in a preamble is converted with one deprecation notice; in `codex.rootAdapter` it remains literal for compatibility. The neutral preamble is shared by both targets:

```text
You are the {{.Name}} role in this repository, running as a native {{.Engine}} subagent.
Read the repository root {{.Root}} before starting your task.
```

The neutral root adapter is:

```text
## {{.Engine}} adapter — reading this file in the {{.Engine}} harness

This file is compiled from {{.Source}} by engine-sync build. Translate harness mechanics to the matching {{.Engine}} command or role: edit the source and rebuild.
```

The root adapter applies only under `"orientation": "compiled"`; native orientation compiles no root file, so there is nothing to append it to (§ Project orientation).

A project example:

```json
{"version":1,"codex":{"modelMap":{"smart":"example-model"},"agentPreamble":"Role {{.Name}} in {{.Engine}}. Read {{.Root}}.\n\n"},"opencode":{"permission":{"*":"allow","edit":{"private/**":"deny"}}},"mcp":{"globalServers":[],"renamed":{"old-tools":"tools"}},"rewrites":[{"engines":["codex"],"kinds":["agent"],"literal":"old protocol","replace":"current protocol"}],"workbenchMarker":""}
```

Each rewrite has `engines` and `kinds` lists (empty or omitted means all), a nonempty `literal`, and `replace`. Kinds are `agent`, `agent-tools`, `command`, `skill`, and `orientation`; links carry no emitted body to rewrite. Rewrites apply after built-in rules, in declaration order. OpenCode agent tool allowlists receive a separate `agent-tools` rewrite before their Claude MCP names are parsed into native permissions; keep replacements in `mcp__server__tool` form for that mapping, and use `agent` or `command` rewrites separately when prose needs engine-native tool names.

A machine example:

```json
{"version":1,"machine":{"claudeAgentsDir":".claude/agents","sourceGeneratedAgentsDir":"generated/agents","managedBy":"example-installer","codexHomes":["/example/codex"],"retiredAgents":["old-reader"],"retiredFiles":[".codex/skills/old-workflow"],"rewrites":[{"engines":["codex"],"kinds":["agent"],"literal":"old protocol","replace":"current protocol"}]}}
```

Global roles use the Claude configuration directory by default; `--source-repo R` selects `R/{machine.sourceAgentsDir}/`. An agent's `engines.codex` block overrides its role settings (see [Agent frontmatter](#agent-frontmatter)). `engines.codex.sandbox` accepts `inherit`, `read-only`, or `workspace-write`; otherwise a tools list without Write, Edit, MultiEdit or NotebookEdit selects read-only; Bash alone does not declare write intent. Use `sandbox: inherit` for a role that writes through Bash. No role name has special treatment. `codex.modelMap` maps model aliases for project and machine roles alike.

Generated file markers and rebuild hints name `engine-sync build`. The MCP region opens with `# BEGIN mcp_servers — generated by engine-sync from .mcp.json — edit the source, then run: engine-sync build`; `build` replaces the script fence releases 0.1.0 to 0.5.0 wrote in place, and released 0.1.0 reports the new fence as a `CONFLICT` (an END with no BEGIN) and leaves the file alone. Complete historical ownership headers remain evidence; partial marker phrases do not claim a file; rebuilding migrates owned mirrors in place and preserves unmarked foreign files.

A server with a URL and a non-blank `headersHelper` gets `http_headers_helper = "{the same string}"` in its Codex block. A blank `headersHelper`, or one on a stdio server, is not written and is named in the existing unmapped-fields warning. OpenCode's output is unchanged.

## Agent fit

A compiled agent orders tools by their Claude Code names. Where Codex or OpenCode has a tool under another name, or not at all, the agent's compiled text ends with a `## Tools in this engine` section saying what to do instead: how to spawn an agent, reach its parent or load a skill, which `mcp.claudeOnly` tools to do without, and which file to read for each skill Claude Code preloads (`skills:`). It covers only what the agent's `tools:` and `skills:` lines name; an agent that needs none has no section.

On OpenCode an agent granted `Write` or `Edit` is denied none of `write`, `edit` and `apply_patch`, which OpenCode reads as one permission, and an agent granted `Agent` carries `task: true`, without which a spawned agent cannot spawn. OpenCode also refuses every spawn below the first level unless `subagent_depth` allows it: when a compiled agent spawns agents and the global OpenCode config has no such key, `global` writes `"subagent_depth": 5`. A value you set stays; uninstall, or a policy with no spawning agent left, removes only the one engine-sync wrote.

`doctor --machine` checks each compiled agent against its engine and prints `agent-fit` rows. These fail:

- a tool engine-sync has no counterpart for, or of an MCP server neither `mcp.globalServers` nor `mcp.claudeOnly` lists;
- a `model:` alias missing from a non-empty `modelMap` of the engine, unless the agent pins that engine's own model;
- an MCP server an agent names that Claude Code has and that engine's configuration lacks (a warning when Claude Code lacks it too); OpenCode also has a server for each `.js` or `.ts` file in the `plugins/` or `plugin/` folder beside its config, under the file name;
- a `subagent_type` or a `{plugin}:{name}` id that is no agent, command or skill on that engine, and a preloaded skill with no file there;
- an enabled Claude plugin that ships agents and is not in `machine.plugins`, when it comes from the marketplace of a listed one (else a warning).

A file that cannot be read is named as such, never as an absent server. `check` fails on the first rule for the project's own agents, the project's `.mcp.json` servers counting as known.

## Agent frontmatter

Agent frontmatter is YAML, parsed by one parser for agents, commands, skills and rules; re-rendering keeps comments and key order. A header strict YAML refuses is read once more with each top-level single-line `key: value` whose line does not parse on its own taken as a double-quoted string, as Claude Code reads it (`description: Review: run the checks`); a header that still fails is the problem `FRONTMATTER-INVALID {file}:{line} — {error}` and the artifact is skipped, never dropped silently. The machine-readable shape is [agent.schema.json](agent.schema.json).

engine-sync's own keys are `engines`, `requires` and `role`. Claude Code's native sub-agent keys pass through; `agents.passthroughKeys` names extra keys a host accepts; any other key warns `UNKNOWN-KEY {file}: {key}`. `role` is stamped by the declaration renderer only, so a source carrying it is a problem.

```yaml
engines:
  codex:                     # a map, or false: not emitted for Codex
    model: opus              # a key of codex.modelMap is mapped; any other value is emitted verbatim
    effort: high             # low|medium|high|xhigh|max (Codex receives max as xhigh)
    sandbox: workspace-write # inherit|read-only|workspace-write
  opencode:                  # a map, or false: not emitted for OpenCode
    model: opus              # a key of opencode.modelMap is mapped; any other value verbatim
    mode: subagent           # all|primary|subagent
    permission: {}           # rendered as the agent's OpenCode permission
requires: [example-capability]
```

A skill's `SKILL.md` header carries the same `engines` key, with `codex: false` or `opencode: false` only (§ Project skills).

Model precedence per engine is `engines.{engine}.model`, then the engine's model map applied to `model`, else the model is omitted with a warning. Codex effort is `engines.codex.effort`, then `effort`; an `effort` outside the table is omitted with a warning. An unknown setting under an engine, and a `claude` key under `engines`, are errors. The flat keys `codex-model`, `codex-effort`, `codex-sandbox`, `opencode-model` and `opencode-mode` are errors naming their `engines.{engine}.{setting}` home. An agent whose `requires` names a capability outside the host's set (see `--capability`) is neither linked nor emitted; a `requires` that is not a list of capability names is an error, and the agent's installed copies stay. The Codex role `name` is the frontmatter `name`, verbatim, in projects and on the machine. `rootAdapter` and `agentPreamble` templates receive `.Models`, the engine's model map, as in `{{index .Models "opus"}}`; an alias the map lacks renders as the alias itself, with a warning naming it.

## Declarations

A machine source `{machine.sourceAgentsDir}/{name}.md` carrying `from:` declares a rendered agent. Its kebab-case file base names it; a `name`, when written, must equal that base. `from` names an original, another declaration, or `general-purpose` (empty frontmatter and body). A cycle is an error naming the chain. `machine.variants` is refused with `{machine.sourceAgentsDir}/{name}.md declarations` as its replacement.

```yaml
---
name: reader-pro
from: reader
extends: [shared]
model: sonnet
add:
  tools: Write, Grep
unset: [skills]
retitle:
  Budget: Budget (pro)
pins:
  Budget: sha256:{hex}
prepend: |-
  Follow the return law.
---

## Budget (pro)

Spend more time reviewing.
```

A shared file is any `.md` below a subdirectory of the source agents directory, such as `shared/base.md`: it carries no `name` and no `from`, takes every other layer key, and is never an installed agent, a link or a doctor agent row. `extends: [shared/a.md, shared/b.md]` applies shared files in order, each named by its path relative to the declaring file and each shared file's own `extends` first; a bare name, a path outside a subdirectory, a missing file and a cycle are named errors. A shared file no declaration extends is `SHARED-UNUSED`, and the retired `abstract:` key is `DECLARATION-INVALID`. Layer order is the rendered `from` base, then `extends`, then the declaration itself.

Each layer applies `unset` (a missing dotted path is `UNSET-MISSING`), native frontmatter keys (maps deep-merge, scalars and lists replace), then `add` (lists append, maps deep-merge; a scalar target is an error). `name` and `role` cannot be set, added or unset: the compiler stamps `name` and `role: {root original}` after it, omitting role for `general-purpose`. `tools` accepts a list or comma string and renders `tools: A, B, C`. Controls `from`, `extends`, `add`, `unset`, `rename`, `prepend`, `append`, `pins` and `retitle` never reach rendered frontmatter.

Each real `## Heading` in the source body overrides the base's same-named section; fenced headings do not count. Nonempty text before the first heading overrides `(intro)`, preserving the base's leading blank line; empty intro inherits. `retitle: {old heading: new heading}` names the base section while the body writes the new heading. A section's extent runs to the next heading of the same or higher level. Its pin is `sha256:` followed by SHA-256 of its extent's lines joined with `\n`, leading and trailing blank lines removed. Missing, repeated, unpinned and changed base sections are `SECTION-MISSING`, `SECTION-AMBIGUOUS`, `SECTION-UNPINNED` and `SECTION-DRIFT` respectively. Review an override before running `engine-sync variants pin {name}`.

Later layers win section and rename keys. `rename` replaces whole-name occurrences in the body, simultaneously over the original body (`{a: b, b: c}` turns `a` into `b` and `b` into `c`); an unused key is `RENAME-UNUSED {name}: {key} matched 0 times`. `prepend` and `append` concatenate in layer order and join only nonempty parts with two newlines.

The rendered Claude file is written into `machine.sourceGeneratedAgentsDir` of the source repository and linked; with the key unset every declaration is skipped by name as `VARIANT-INVALID` naming it, and `global` exits 1. `doctor --machine` names each rendered file whose declaration is gone in a failing `ORPHAN` row. Its marker credits the declaration file. Codex and OpenCode follow its rendered `engines`, and `requires` decides installation. `check` validates sources and rendered declarations in the configured source directory. Project `.claude/agents/*.md` files with `from:` or another declaration control are named problems: Claude Code would load them raw, so these controls are machine scope only.

`global` skips each broken source and installs healthy agents, exiting 1. A malformed header is `FRONTMATTER-INVALID`; invalid declarations and rendering failures are named by their own errors. An agent skipped for an error keeps its installed copies; only unmet `requires` retires one.

## Global commands

`--capability NAME` (repeatable) names a capability the host has; it is accepted by `global`, `codex agents`, `doctor --machine` and every project command (`build`, `check`, `doctor`, `plan`, `codex build|check`, `opencode build|check|doctor`). The capability set is the union of every `--capability` and the `capabilities` list of the global file's [`targets`](#machine-targets). Names carry no meaning to engine-sync: an agent whose frontmatter `requires` lists a name outside the set is neither linked nor emitted, owned artifacts left from an earlier run are retired (never an artifact engine-sync does not own), check prints `SKIPPED {agent} — requires {name}`, and machine doctor prints the agent's `agent SKIPPED all {agent} {path} (requires {name} unmet)` row.

```text
engine-sync global [--home H] [--source-repo R] [--claude-config-dir C]… [--codex-home X]…
                   [--no-codex-home] [--source-home S] [--plan] [--uninstall] [--adopt]
                   [--capability NAME]… [--json]
engine-sync codex agents [--home H] [--source-repo R] [--capability NAME]…
engine-sync doctor --machine [--home H] [--source-repo R] [--claude-config-dir C]
                            [--codex-home X]… [--claude-absent] [--capability NAME]… [--json]
engine-sync variants pin [name …] [--home H] [--source-repo R]
```

`--adopt` moves an unowned regular file at a declared agent's destination to `{engine-sync state}/adopted/{UTC timestamp}/{path relative to home}`, then writes the managed artifact in its place; without it the file stays a conflict. A file reached through two spellings moves once; a destination already taken gets the next free `{stem}.{n}{ext}`, so no earlier adopted file is replaced; ownership is checked again right before each move (a file gone, no longer regular, or now carrying the marker stays and is named); across filesystems the move is a copy, synced, then the original removed. `variants pin` recomputes section pins for named declarations or shared files (all when none is named), rewrites only their `pins:` block, and keeps every other byte unchanged. It prints `pinned {name} § {heading} {pin}` for each change. A shared file's rewrite is refused, naming the consumer, if it would make an unasked current declaration drift. A symlinked source is written through to its target.

Global role sources default to `machine.claudeAgentsDir`, whose neutral value is `${CLAUDE_CONFIG_DIR:-$HOME/.claude}/agents/` for all three commands. Explicit `--source-repo R` selects `R/{machine.sourceAgentsDir}/`; targets may select the repository for `global` and machine doctor. Global commands resolve only the machine policy file; a source repository supplies templates, never project policy. `--home` defaults to `$HOME`.

If the machine source agents directory physically resolves to any Claude agents directory being installed into, every source carrying `from:` is a named validation problem: Claude Code loads it raw there. engine-sync never renders, links over, replaces, moves or adopts it, including with `--adopt`. Set `sourceAgentsDir` (or `sourceRepo`) to a directory outside every Claude agents dir. Plain agents in the registry keep their existing behavior. Doctor reports the same validation problem, with no additional state.

`global` plans or applies role TOMLs, generated agents, Claude agent links, retirements and the global command mirror. Codex role TOMLs are marker-owned regular files: Codex refuses symlinked roles. A plain source already in its destination Claude registry stays a regular file. With no source directory, global reports a skip; doctor names `NO-SOURCES` without clone-specific wording. A source agent global skips as broken is one doctor `BROKEN` row naming it, and every healthy agent's registries are still inspected.

`engines.codex.sandbox` accepts `inherit` (no sandbox line), `read-only`, or `workspace-write`. Otherwise a tools allow-list lacking write tools compiles read-only; omitted tools inherit. There is no agent-name exception.

OpenCode receives every machine-global agent, original and generated, as a marker-owned `{home}/.config/opencode/agents/{name}.md` unless its `engines.opencode` is `false`; a file whose source goes is retired.

The global command mirror also writes a twin, as in [Project skills](#project-skills), into `{home}/.config/opencode/command/` for each skill directly in a served Claude config dir's `skills/`, linked or real, outside `synced/` and dot folders. A twin of a config dir other than `{home}/.claude` also names the `SKILL.md` to read, since OpenCode does not load skills from there.

`--plan` writes nothing. `--uninstall` retires managed roles, generated agents and commands, creating nothing. `--source-home` selects the home whose `.claude/commands` supplies global commands; default is `--home`. `--no-codex-home` supplies an explicit empty Codex roster.

Global human output is `change|ok|skip|conflict {message}`. JSON:

```json
{"ok":true,"events":[{"verb":"change","message":"write …"},{"verb":"retire","message":"retire …","path":"…"}],"error":""}
```

Machine doctor reports each declared agent once per engine registry as `agent {STATE} {engine} {name} {path}`: `INSTALLED` (present, owned, current), `MISSING`, `STALE` (owned but not current, or owned at an undeclared name), `ORPHAN` (an owned file at an undeclared name carrying a `managed-by` line, in the Codex or OpenCode registry; the row ends `(managed-by {name})`, and a Codex prompt or OpenCode command whose source is gone is the same row), `SHADOWED` (an unowned file at the declared name), `SKIPPED` (engine `all`; a `requires` name is unmet), `UNREADABLE` (a `fail`: the path could not be inspected; the row ends `({error})`, and every other path still classifies), and `STRAY` (a warning: an unowned file at an undeclared name in the Codex or OpenCode registry; the shared Claude registry reports none). `INSTALLED` and `SKIPPED` rows are `ok`; a failing doctor still prints its `SKIPPED` rows. A `STALE` or `ORPHAN` file is one row: its planned retirement is not repeated. A machine config that fails to load is a `fail` row, and the agent rows give way to `global-agents states NOT SCANNED`: no directory is scanned from a config that never loaded. A source that is a dangling link is a `global-agents source={dir} state=WARNING error=dangling source {path}: …` row; the other sources still report.

`verb` is `change`, `retire`, `ok`, `skip`, or `conflict`; `path` appears only on retire. Conflicts clear `ok`; a plan continues listing them. Machine doctor JSON retains `ok` and `rows` and adds `configSources` with the same key/value/source rows as project doctor. Configuration failures print one object with `ok:false`, empty `rows` and `configSources`, and `error` naming the file and key. Row levels are `ok`, `warn`, `fail`, and a fail exits 1.

## Global rules

`global` reads the rules directory `{claude config dir}/rules` of the first Claude config dir: every `*.md` below it, links followed, in sorted relative-path order. A rule without `paths:` frontmatter is always-on; a rule with it is path-scoped and its body is never compiled: the rule hook delivers it (§ Path-scoped rules). For an engine whose hook is not proven, the compiled body carries in the rule's sorted place a read-on-match pointer, a `<!-- rule: {rules dir}/{relative path} (path-scoped) -->` line, then ``Before working on a file matching `{glob}`, `{glob}`, read {rules dir}/{relative path} and follow it.`` A rule with both `paths:` and `visible-to:` gets no `VISIBLE-TO` row. A rule whose frontmatter does not parse is skipped, never treated as always-on, and so is a rule whose body holds either fence line below. A dangling link that is not a `.md` is passed over. An absent directory holds no rules; one that cannot be read, a rule that cannot, or a `{claude config dir}/commands` roster that cannot, fails the run and writes no rule.

After them come the rules of each `machine.plugins` entry, in the list's order then by file name: every `rules/*.md` directly in the plugin's root (no subdirectory), under `<!-- rule: {plugin}/rules/{file}.md -->`, `${CLAUDE_PLUGIN_ROOT}` become the root. They are treated as the rules above, except that the rule hook reads no plugin rule, so a path-scoped one is a pointer (naming the file's path) on every engine and `doctor` says so in its `PATH-SCOPED` row. A user rule that is a link to a plugin rule's file compiles once, as the plugin's; the hook still reads it from your folder, so a path-scoped one is delivered by the hook as your own rules are, not pointed at. A plugin with no `rules` folder, or one no config dir resolves, adds nothing; a `rules` folder that cannot be listed, or a plugin whose records cannot be read and that no config dir resolves, fails as an unreadable rules directory does, and a rule that cannot be read as an unreadable rule does.

The compiled body is each always-on rule under its `<!-- rule: {rules dir}/{relative path} -->` line (a plugin rule under its own), its body given the same `/command` and model-name transform `CLAUDE.md` gets for a compiled `AGENTS.md`, rules joined by a blank line.

- Codex: each Codex home's `AGENTS.md` carries the body between `<!-- BEGIN engine-sync rules — owned -->` and `<!-- END engine-sync rules — owned -->`. Text outside the fence is kept byte for byte; the block is appended when absent, after a blank line (on the next line when the file does not end in a newline), and replaced in place when present; removing a block that ends the file restores the bytes from before the append; a file is written only when its bytes differ, and created when absent. A symlinked or non-regular `AGENTS.md`, or a malformed fence, is refused.
- OpenCode: the body, under a machine marker, is `{engine-sync home}/rules/global-always-on.md`, and that path is appended to the `instructions` array of `{home}/.config/opencode/opencode.jsonc` by a comment-preserving edit that leaves every other entry. `{engine-sync state}/opencode-instructions.json` records the entry as engine-sync's, written before the config; an entry the operator listed is never claimed or removed. `{home}/.config/opencode/AGENTS.md` is never written.

Nothing to compile, and `--uninstall`, remove the owned block (and an `AGENTS.md` it alone filled), the compiled file and the owned `instructions` entry, nothing else. `--plan` names each planned write and writes nothing.

`doctor --machine` adds `global-rules` rows: `global-rules source={dir} always-on bytes={n}` (`ok`); one `RULE-FRONTMATTER {path}: {error}`, `RULE-FENCE {path}: …` or `RULE-UNREADABLE {path}: {error}` `fail` row per skipped rule; a `global-rules /command roster: …` `warn` row per command link the roster skipped; `global-rules PATH-SCOPED {path} delivered to Codex and OpenCode by the rule hook where its HOOK row says so, as a read-on-match pointer elsewhere` (`ok`); `global-rules VISIBLE-TO {path} delivered to every Codex and OpenCode loop` (`ok`) per always-on rule carrying a `visible-to:` key, which narrows a rule's loops on Claude Code only — the rule compiles like any other, its frontmatter stripped; `GLOBAL-BUDGET {bytes} > 13312 …` (`warn`) when the always-on body passes 13 KiB; then `global-rules HOOK codex {home}` and `global-rules HOOK opencode` (only where OpenCode is installed) rows, each `delivers path-scoped rules` (`ok`) or `is not proven, so AGENTS.md pointers stay: {reason}` (`warn`); then `global-rules codex {AGENTS.md} state=…`, `global-rules opencode {compiled file} state=…` and `global-rules opencode instructions entry {config} state=…`, each `ok`, `MISSING`, `STALE` or, for a file still naming the rules a proven hook delivers, `POINTERS` (`warn`), the Codex row also `SHADOWED` when an `AGENTS.override.md` in that home wins. A rules directory, command roster, file or config that cannot be read is a `global-rules ERROR …` `fail` row, never zero rules.

## Project rules

Under `"orientation": "compiled"` only (native orientation compiles no `AGENTS.md`; § Project orientation), each project, the root and every child project that gets its own `AGENTS.md`, reads its own rules directory `{project}/.claude/rules`: every `*.md` below it, links followed, in sorted relative-path order. Its rules compile through the door § Global rules uses, labelled by the directory's root-relative path (`.claude/rules`, `api/.claude/rules`): an always-on rule is its transformed body under `<!-- rule: {label}/{relative path} -->`; a path-scoped rule is delivered by the rule hook, and only where that hook is not proven for every engine reading the file (§ Path-scoped rules) is it the read-on-match pointer `<!-- rule: {label}/{relative path} (path-scoped) -->`, then ``Before working on a file matching `{glob}`, read {label}/{relative path} and follow it.``; a rule with `visible-to:` and no `paths:` stays always-on. The compiled rules, joined by a blank line, follow the project's compiled `CLAUDE.md` body after a blank line and precede `codex.rootAdapter`, so a project with no rules compiles byte for byte as before. OpenCode reads the same `AGENTS.md` and gets no file of its own.

An absent rules directory holds no rules. A rules directory that cannot be read is a `read rules {dir}: …` problem, a rule that cannot be read a `RULE-UNREADABLE {path}: {error}` problem, a rule whose frontmatter does not parse a `RULE-FRONTMATTER {path}: {error}` problem, and a rule whose body holds a § Global rules fence line a `RULE-FENCE {path}: …` problem; each refuses only that project's `AGENTS.md`, kept as it is (§ Project commands), every other output is written and the run fails, and never reads as no rules.

`codex check` names an `AGENTS.md` whose rules changed since the last build as `STALE {path}`. `opencode build`, `check` and `doctor` compare each engine-sync-owned `AGENTS.md` with its compiled bytes: one that differs is `STALE {path}` with the remedy `OpenCode reads it; run engine-sync codex build`, a warning in a build and a problem in check and doctor; a hand-written or absent `AGENTS.md` gets no row, and one that does not compile is the warning `AGENTS.md unchecked: it does not compile: …`, every other `AGENTS.md` still compared.

Under `"orientation": "compiled"`, Codex reads the `AGENTS.md` chain, repository root down to the working directory, up to `project_doc_max_bytes` and drops the rest. Each compiled `AGENTS.md` whose chain, it and every project `AGENTS.md` above it, passes the `project_doc_max_bytes` Codex applies — the project's `.codex/config.toml`, which wins, else the strictest of the Codex homes' `config.toml` (§ Machine targets), a home without the key at the default 32768; `0` turns the check off, as it turns Codex's project docs off is `AGENTS-BUDGET {path}: its Codex chain is {total} > {limit} bytes ({file} {bytes} + …); Codex reads none past the limit` with the remedy ``shorten CLAUDE.md or an always-on project rule, give a rule `paths:`, or raise project_doc_max_bytes in .codex/config.toml``: a warning in `codex build`, which writes the file whole, and a failure in `codex check`, never a cut. A limit that cannot be read leaves the budget unchecked, a warning in `codex build`, which still writes every `AGENTS.md`, and a failure in `codex check`: a `config.toml` that cannot be read or parsed is `AGENTS-BUDGET read project_doc_max_bytes from {path}: …`, a limit below 0 `AGENTS-BUDGET project_doc_max_bytes in {path} is {n}: it must be 0 or more`, and Codex homes that cannot be resolved `AGENTS-BUDGET resolve the Codex homes: …`.

## Path-scoped rules

`hook claude rules [after]`, `hook codex rules {codex home} {claude config dir}`, `hook opencode rules {claude config dir} {version}` and `hook omp rules` read one hook payload and answer with the text (past the size cap below, a line naming the file) of every path-scoped rule whose `paths:` matches a file the tool call names, as `{"hookSpecificOutput":{"hookEventName":…,"additionalContext":…}}`; nothing matching prints nothing. The hook never blocks, denies or changes a call and always exits 0; a failure is an error row in engine-sync's log and the call goes on.

- Files a call names: the path of a read, write, edit, notebook or search tool; the file headers of a patch; and in a shell command every word, redirect and heredoc target that resolves to a file, after `cd`, `-C {dir}`, quotes, globs, `~`, `git {rev}:{path}`, `--option={path}` and variables the command itself assigns. A command inside `sh -c` is read too. A directory names nothing. Not read: a name the text does not hold (another variable, a loop over output, a script's own files).
- Whose rules: a file inside the session's project gets every `.claude/rules` from its own directory up to the project's git root; a file in another worktree of the same repository gets that worktree's. Any other project's own rules are text its author chose and never reach the session; its files get the machine-global rules alone. A worktree counts only when the repository's own record points back at it, so a `.git` file cannot claim another repository. No walk reaches the home directory.
- Matching is Claude Code's: gitignore patterns, case-insensitive, braces expanded, commas separating globs; a pattern with a slash starts at the directory holding the rule's `.claude`, or for a machine-global rule at the session's project (outside it, at the file's git root).
- Once per context: the main chat and each sub-agent have a record of their own under `{engine-sync state}/rules/{engine}/{session}/`, keyed by the rule's text. A compaction or clear empties it; a session untouched for 30 days is swept.
- `visible-to:` is honoured for the loop the engine names; a loop without a name gets the rule.
- Size: Claude Code and Codex cut one hook's text near 10,000 bytes. Up to 9,500 bytes arrive with the call, the next 9,500 right after it, and a rule past that is a line naming the file to read in full. OpenCode and omp have no cap.

**Claude Code** loads a path-scoped rule itself for its file tools and for a plain read such as `cat {file}`. The hook leaves those to it, watches `InstructionsLoaded` for the load, and sends the rule after all when the call failed or a later call finds it never came. Two copies remain possible: a rule the hook sent and Claude Code then loads for a file tool, and a rule Claude Code puts back into a compacted context, which it reports to no hook. Plugin hooks run it at `PreToolUse`, `PostToolUse`, `PostToolUseFailure`, `InstructionsLoaded` and `SessionStart`, through a fast path of the wrapper that downloads nothing.

**Codex**: `global` adds its own entries for `SessionStart`, `PreToolUse`, `PostToolUse` and `PostCompact` to `{codex home}/hooks.json`, beside any others; `--uninstall` removes only those. Codex runs them once they are trusted: the user trusts them under `/hooks`, unless the installer that called `global` records that trust. A `hooks.json` that does not parse is left alone with a `skip` row.

**OpenCode**: `global` writes the plugin file `{home}/.config/opencode/plugins/engine-sync-rules.js` when OpenCode is on this machine (its program on `PATH`, or its data directory); a file there without engine-sync's marker is left alone. The text is appended to the tool's output. A file read that fails gets no text, since OpenCode calls no plugin then; the next call naming the file does.

**omp**: the omp extension runs the hook after each call (§ omp rules). The answer also holds `folders`: of the session's project or a worktree of its repository, the folder of each file the call opens or edits; a search or a shell command brings none. Of the machine-global rules only those with `omp: true` come. A rule without `paths:` comes too when omp's system prompt lacks it: one in a folder below the session's, or a worktree's that differs.

**Proof.** A pointer leaves a compiled file only when the hook is proven for its readers: installed as this version writes it, its program present, allowed (Codex: every entry trusted, none turned off, `features.hooks` not `false`), and run since, which the hook itself records at a session's first tool call. A trust engine-sync doubts (none in `config.toml`, or one it first saw beside other entries) is put to Codex: the `codex` in an absolute directory of `PATH`, `app-server` with plugins off, `hooks/list`, at most 5 seconds. Codex's `trusted` or `managed` settles it; when Codex cannot be asked or answers another status than those, `untrusted` and `modified`, the reason says the trust could not be confirmed, never that the hook is not trusted. That record counts for 30 days. A Codex home's block needs that home's proof, the OpenCode file OpenCode's, and a project's `AGENTS.md` the proof of every Codex home and OpenCode; one git tracks keeps its pointers, since it reaches machines nobody checked. Anything missing or unreadable is not proof: the pointers stay, and `build`, `check` and `plan` print one `ORIENTATION` row with the reason. The next `build` or `global` after a proof changes, or a Claude session start, rewrites the files.

## Project orientation

`orientation` (global or project file) is `"compiled"` (default) or `"native"`; the mode is decided once per run and every target follows it.

Native (opt-in, `"orientation": "native"`): engine-sync writes no project `AGENTS.md`. Codex reads `CLAUDE.md` through its `project_doc_fallback_filenames` setting, which engine-sync writes into the project's `.codex/config.toml` as an owned fenced region at the very top of the file (before the first table), creating the file when absent and preserving every other byte; OpenCode reads `CLAUDE.md` natively. Codex honours a project's `.codex/config.toml` only in a trusted project, so an untrusted project gets no orientation in Codex. Generated role files, agent preambles and command and skill bodies name `CLAUDE.md` where compiled mode names the project's `AGENTS.md`, and the size check (`AGENTS-BUDGET`) measures each project's `CLAUDE.md` chain against the same limit.

- An `AGENTS.md` carrying engine-sync's marker is retired by the build (an `ORPHAN` row in `plan` and `check`).
- A hand-written `AGENTS.md` is never touched and never a conflict; `plan` and `doctor` print one `ORIENTATION` row naming it, since Codex and OpenCode read it in place of `CLAUDE.md`.
- A hand-written top-level `project_doc_fallback_filenames` that already lists `CLAUDE.md` is in sync and nothing is written; one that does not list it is a `CONFLICT` naming the key, the file untouched, every other output still written.
- Native does not carry `@file` imports, always-on project rule files (`.claude/rules`), the Codex root adapter (`codex.rootAdapter`) or the Codex model and command name rewrites inside the orientation text. A path-scoped one reaches both engines through the rule hook where it is proven (§ Path-scoped rules). When a project has rule files nothing delivers or a non-default root adapter, `plan` and `doctor` print one `ORIENTATION` row saying `"orientation": "compiled"` carries them; the Stop hook stays silent about it.

Compiled: `AGENTS.md` is compiled from `CLAUDE.md`, rules appended (§ Project rules), the root adapter applied (§ Policy resolution and schemas); the fenced region is removed from `.codex/config.toml`. Compiled is the default because native never gets always-on project rules or the Codex adapter to Codex and OpenCode sessions; native stays the opt-in.

Machine scope (Codex homes, machine rules, machine skills and command mirrors) is the same in both modes.

## Project skills

A project's skills reach Codex and OpenCode through one owned relative link `.agents/skills -> ../.claude/skills`. engine-sync writes no link per skill under `.codex/skills/` or `.opencode/skills/`, and retires the ones it owns. Skills compiled from commands stay at `.codex/skills/{name}/SKILL.md`.

- A skill's `SKILL.md` header may carry `engines:` with `codex: false` or `opencode: false`, the same key agents use. With any skill switched off for Codex, `.agents/skills` is a real directory holding one link per carried skill.
- OpenCode's slash menu lists commands, never skills, so each user-invocable skill at `.claude/skills/{dir}/SKILL.md` also compiles to `.opencode/command/{name}.md` (`{name}` is the frontmatter `name`, else `{dir}`): the skill's description, and a body that loads the skill with the request `$ARGUMENTS`, never a copy of it. No twin for `user-invocable: false`, `engines.opencode: false`, or a name a command or your own command file holds. A twin whose skill is gone, renamed or switched off is retired.
- A skill switched off for OpenCode cannot be withheld, because OpenCode reads `.claude/skills` itself: `plan` and `doctor` print one warning naming it.
- An existing `.agents/skills` that is a link resolving to the project's `.claude/skills`, or a real directory that `.claude/skills` itself links to, is in sync; anything else is a `CONFLICT`, untouched.
- With no `.claude/skills`, an owned `.agents/skills` is retired and an `.agents/` engine-sync emptied is removed.

## Project hooks

The `hooks` object of the project's `.claude/settings.json` is carried into an owned `.codex/hooks.json`; the generated marker rides in its top-level `description` string. `codex.hooks` (default `true`) set to `false` writes nothing and retires an owned file. Not read: `settings.local.json`, user settings, plugin hooks. OpenCode gets no hooks file.

- Carried: events Codex knows (`PreToolUse`, `PermissionRequest`, `PostToolUse`, `PreCompact`, `PostCompact`, `UserPromptSubmit`, `SubagentStart`, `SubagentStop`, `Stop`, `SessionStart`, `SessionEnd`), and handlers of `"type": "command"` whose only fields are `type`, `command`, `timeout`, `statusMessage`; `matcher` and those fields are copied verbatim.
- Skipped with a warning naming event, position and field: any other event, handler type or handler field, and a hook group with a field beyond `matcher` and `hooks`.
- A carried command containing `CLAUDE_PROJECT_DIR` is prefixed with `CLAUDE_PROJECT_DIR="$(git rev-parse --show-toplevel 2>/dev/null || pwd)"; export CLAUDE_PROJECT_DIR; `, since Codex sets no project-root variable.
- An unowned `.codex/hooks.json` is a `CONFLICT`, untouched. A settings file that is not valid JSON is a reported problem costing this artifact alone.
- Codex skips every new or changed hook until the user reviews and trusts it.

## Machine targets

Contract path: the `targets` object of `{home}/.claude/engine-sync.json`.

```json
{"version":1,"targets":{"codexHomes":["/example/codex"],"claudeConfigDirs":["/example/claude"],"sourceRepo":"/example/repo","capabilities":["example-capability"]}}
```

Every key is optional. `codexHomes` may be empty (no Codex home); a `targets` object without it means the same Codex homes as no targets, so a capabilities-only object is valid. Explicit CLI values win over targets, which win over environment/defaults. Without targets, Codex homes default to `$CODEX_HOME` when absolute, else `{home}/.codex`. Claude config dirs default to `$CLAUDE_CONFIG_DIR`, else `{home}/.claude`. Target home and config-directory entries must be absolute. Hook start refreshes machine targets only when the global file has `targets`.

OpenCode agents take `engines.opencode.model` as an explicit model and `engines.opencode.mode` as `all`, `primary`, or `subagent`, and `engines.opencode.permission` as their permission; a malformed MCP tool in `tools` (not `mcp__{server}__{tool}`) stays denied, with a warning naming it. Codex settings affect only Codex. Native target validation checks the requested mode. Template `Source` is the project-relative source path.

## omp rules

The `omp/index.ts` extension reads rules for the oh-my-pi coding agent at session runtime. It looks for project `.claude/rules/` from the working directory up toward the home directory, keeping the nearest copy of each relative name. It then adds `.md` files directly inside `~/.claude/rules/` whose top-level frontmatter contains `omp: true`, in filename order. A project rule with the same relative name wins. This extension does not use `CLAUDE_CONFIG_DIR`.

Always-on rule bodies appear in the system prompt. A rule with `paths:` comes whole with the result of the first call that names a file it covers, before the model's next step (§ Path-scoped rules). A rule from above the git checkout, which no call brings, and every rule with `paths:` when the `engine-sync` in `{engine-sync home}/bin` is missing or too old for `hook omp rules`, is a line telling the agent when and where to read it; the reason is logged, and shown once.

Context files (`CLAUDE.md`, `AGENTS.md`) come the same way, for the main chat and for a sub-agent that has the `edit` tool:

- omp itself loads those from the working directory upward. The extension adds the ones of the folder of each file a call opens or edits, outermost first, found by omp's own search, so its settings hold there too. Another repository's never come.
- omp starts a sub-agent without any `AGENTS.md`; one that has `edit` gets the project's context files in its system prompt, as far as omp left them out.
- For an `AGENTS.md` engine-sync compiled, its source `CLAUDE.md` is sent.
- A text comes once per context, and again after a compaction, a clear, a branch or a move in the session tree. What a call inside an `eval` cell brings comes with the cell's result, and so does what belongs to a file whose path stands between quotes in the cell's code; a path the code puts together is not seen.

`visible-to:` still controls which agents see a rule, including rules already in a generated `AGENTS.md`. The extension reads the rules once per working directory in a session.

`omp: true` does not change delivery to Claude Code, Codex or OpenCode. Claude Code ignores the unknown key, and the Codex and OpenCode mirrors use the rule body, not its frontmatter.

## Project agents in omp

omp reads a project's agents from `.omp/agents` alone. The extension keeps a translated copy there of every `.claude/agents/*.md` of the nearest folder, from the working directory up to the home directory, that holds either: at start, before omp looks for agents, and again at each prompt. Each copy opens with a mark naming its source, and a `.gitignore` beside the copies keeps them out of git.

- Kept as written: `name`, `description`, `model` (`inherit` is left out) and the body. `effort` becomes `thinkingLevel`. `tools` gets omp's names: `Agent` is `task`, `Skill` and `WebFetch` are `read`, `mcp__server__tool` is `tool`. Every other key is dropped.
- A file in `.omp/agents` without the mark is the project's own: it is never rewritten, and wins over an agent of the same file name. A copy whose source is gone is deleted.
- An agent linked in from outside the project, and everything in `~/.claude/agents`, stays out.
- `enableClaudeProject: false` in the project's `.omp/config.yml`, omp's switch for Claude Code's commands and skills, turns the copies off and deletes them.

## Project commands in omp

omp reads a project's `.claude/commands` itself, but parses each as a template of its own: a docker format string such as `{{.Names}}` makes the command fail, and a `{{word}}` vanishes. When a typed command's text holds `{{`, `{%` or `{#`, the extension hands omp that text with `$ARGUMENTS`, `$@` and `$1`… filled in, and every brace as written; the chat then shows the whole text. Arguments the text has no place for follow it. Any other command is left to omp. This works for what is typed in a chat or sent over omp's RPC mode; `omp -p "/name"` offers an extension no such moment.

## omp agents

`engine-sync omp claude --source DIR --output DIR --map FILE [--check]` turns agents written for omp (the oh-my-pi coding agent) into Claude Code agent files. Point `--output` at a plugin's `agents/`, and `machine.plugins` makes the Codex and OpenCode versions from there. This command refuses an output in an `.omp` folder.

`--source` holds the agents, `*.md` directly in it (`README.md` aside), inside a git repository; `--output` receives one file of the same name each. Everything is converted before anything is written, so an error changes nothing. An output whose source is gone is removed. A file in the way that this command did not generate from this source is an error and stays as it is; any other file in the folder is ignored, also what another source folder rendered there.

| omp frontmatter | Claude Code |
| --- | --- |
| `name` | The same, bare; it must be the kebab-case file name. |
| `description` | Required; rewritten as the body is. |
| `tools` | `read` `Read`, `write` `Write`, `edit` `Edit`, `grep` `Grep`, `glob` `Glob`, `bash` `Bash`, `web_search` `WebSearch`, `task` `Agent`; then the map's `tools`. Without the key both engines give every tool, so none is listed. |
| `spawns` | Adds the `Agent` tool to the list. |
| `model` | `sonnet`, `opus` or `haiku`. |
| `thinking-level` | `effort`: `minimal` is `low`, and `low` to `max` keep their names. |
| `hidden: true` | `visibility: {visible-to: {include: […]}}` with the agents whose `spawns` name this one; none is an error. omp ignores the key. |

Any other key, tool, model or level is an error naming it.

The map is a JSON file of the repository that holds the agents (`docs/omp-map.schema.json`; unknown and duplicate keys are errors):

```json
{
  "version": 1,
  "plugin": "library",
  "tools": ["WebFetch"],
  "text": [{ "from": "`fetch`", "to": "`WebFetch`", "agents": ["finder"] }]
}
```

- `plugin`: the plugin that ships the agents. In descriptions and bodies every standalone mention of an agent of the folder becomes `{plugin}:{name}`, the form Claude Code spawns by and `machine.plugins` rewrites for Codex and OpenCode, so give agents names that are not everyday words. A spawn's `agent: "name"` becomes `subagent_type: "{plugin}:name"`; one naming an agent of `spawns` that the folder lacks is an error.
- `tools`: Claude Code tools for every agent that lists its tools. omp gives extension tools to every agent unasked; Claude Code must list them.
- `text`: literal replacements in descriptions and bodies, in order and before the names are rewritten; `agents` keeps one to those agents. An entry that matches in none of its agents is an error, so a map that no longer fits its source fails. Tool names in prose change only through the map.

A run ends `OMP CLAUDE PASS wrote=… unchanged=… deleted=…`. `--check` writes nothing and prints one `FAIL stale|missing|extra|unmarked {file}` line per finding, or `OMP CLAUDE CHECK PASS`. Exits: `0` pass, `1` a finding or an error, also in the map, `2` a usage error, `75` when another engine-sync run holds the output folder.

## Generated ownership

Current markers are rendered by `internal/artifact/marker.go`: `Generated by engine-sync from {source} — edit the source, then run: engine-sync build`, `… then run: engine-sync global` on a machine render — a rendered declaration, a Codex global role and an OpenCode machine agent — and `… then run: engine-sync omp claude` on an agent of § omp agents. Markdown uses an HTML comment, TOML and YAML frontmatter use `#`, and JSONC uses `//`. Global rules use the owned `AGENTS.md` fence of § Global rules. A project's `AGENTS.md` is owned only under `"orientation": "compiled"`. Three project things are owned beyond files with a header: the fenced `project_doc_fallback_filenames` region at the top of `.codex/config.toml` (native orientation), the `.agents/skills` link (§ Project skills), and `.codex/hooks.json` (§ Project hooks). Codex MCP fences begin `# BEGIN mcp_servers — generated by .claude/scripts/build-codex.mjs from .mcp.json; do not edit inside this fence` and end `# END mcp_servers — generated`.

Complete historical compiler headers remain ownership evidence; a quoted or partial marker does not. Links require a receipt proving engine-sync created that exact link; location or byte equality alone does not establish ownership. A regular file without a marker, such as a `mirrorFiles` copy, is also owned while its content matches its write receipt, so a source edit rebuilds it; edited by hand, or with no receipt, it stays a conflict. A link whose receipt does not parse is claimed only when its target carries a complete generated marker, with a `link-receipt-unparseable` warning row. Old Codex MCP begin fences are recognized and replaced too. Global role ownership is anchored to its first line. Rebuild migrates old owned files in place; unmarked foreign files remain conflicts.

Writer records and locks live under `{engine-sync state}/writers/`. A root written by a newer binary refuses an older writer with `NEWER-WRITER`. A writer record that does not parse reads as no record, with a `writer-record-unparseable` warning; the next write replaces it. Global writes use the `global:{home}` root. Write receipts under `{engine-sync state}/writes/` hold the digest of the content `build` last wrote to each generated file, or found already right in one carrying its marker: `build` names a replaced file in a `replacing changed generated output` warning only when its content differs from that digest or no receipt exists, so a source edit's regeneration is silent and a direct edit is named. `check` and `plan` write no receipt.

## Claude hooks

`hook claude rules` is § Path-scoped rules. `hook claude mark|stop|start` reads a hook JSON payload on stdin; one that cannot be read or decoded reads as empty and writes a `hook-payload-unreadable` error row. Scope is a project having a new or legacy configuration, or an output carrying a recognized generated marker. Registered hooks and the wrapper exit 0; direct CLI usage errors exit 2; runtime failures appear in diagnostics or the hook response.

`install-ping` sends the anonymous install count (README § Install count): one synchronous request bounded by 5 s, at most one per UTC day, always exit 0; it reads no stdin and prints nothing. Failures are `installping-failed` warning rows.

All three hooks treat root resolution to HOME or an ancestor (`paths.ErrHomeRoot`), or discovery finding no project (`paths.ErrNoProjectRoot`), as no project: exit 0, empty stdout and stderr, no error or warning log rows, and no project refresh; `start` still runs its machine refresh. Other root failures, including a policy error joined with a no-project error, retain their diagnostics and error rows; `stop` also emits a `systemMessage`. A policy that fails to load while discovery still finds a root costs only the workbench marker: the hook goes on with that root and writes a `hook-step-failed` error row naming the policy error and the root. CLI commands still refuse HOME and its ancestors with the same errors and exit codes.

`mark` handles `tool_input.file_path` under a `.claude` directory, a `CLAUDE.md`, a `.mcp.json`, or the home's global commands. Root is the physical session root for sources inside it, otherwise the edited file's nearest configured marker, `.git`, or regular `CLAUDE.md`. A second project is marked independently. It sets `{engine-sync state}/dirty/{project}-{key}`.

`stop` keeps its dirty flag durable while running build/check for each registered target. Success clears only the unchanged generation, under the dirty-store lock, preserving concurrent marks and process termination. Failure retains dirtiness and prints `{"decision":"block","reason":"…"}`; with `stop_hook_active`, prints `{"systemMessage":"…"}`. Reasons name the failed stages, binary and neutral repair commands. No hook passes `--adopt`, and the `ORIENTATION` advisory rows of `plan` and `doctor` never reach the Stop reason. The failing stages' output past 4000 bytes is cut on a character boundary and ends `[{N} bytes cut; run '{binary}' check . for the rest]`.

`start` checks and repairs stale project mirrors and refreshes the common machine roster, including defaults. The wrapper runs hook binaries as children, preserves stdin and always exits zero. Child failure or invalid Stop JSON yields a named diagnostic and a Stop `systemMessage`. An unavailable binary reports that mirrors were not checked; it makes no claim that a dirty flag exists. Unavailable hooks save a deferred refresh for the physical session root; the next equipped hook in that project runs SessionStart recovery before handling its payload. Hook children terminate within 16 seconds. Failed downloads back off for 60 seconds; dead download owners and locks older than 120 seconds are reclaimed without waiting. Hook writer-lock waits are bounded to 250 ms; a lock another live process holds past the wait writes a `lock-busy` info row, keeps the dirty flag set for the next turn and shows nothing on screen. A CLI write refused for a held lock exits 75.

## Environment

| Variable | Meaning and fallback |
| --- | --- |
| `ENGINE_SYNC_BIN` | Caller/wrapper binary override; executable regular file |
| `ENGINE_SYNC_HOME` | Absolute cache home; else absolute `XDG_DATA_HOME/engine-sync`, else `$HOME/.local/share/engine-sync` |
| `ENGINE_SYNC_STATE` | Absolute state root; else absolute `XDG_STATE_HOME/engine-sync`, else `$HOME/.local/state/engine-sync` |
| `ENGINE_SYNC_WORKBENCH_MARKER` | Relative workbench marker overriding either file; empty means no override |
| `ENGINE_SYNC_DISABLE` | Comma-separated engines (`codex`, `opencode`) whose project mirrors every project command and hook leaves alone (§ Project commands); names trimmed, duplicates allowed, empty or unset disables nothing, an unknown name exits 2; machine scope ignores it |
| `CLAUDE_CONFIG_DIR` | Global Claude roles source and default destination config directory; else `$HOME/.claude` |
| `CODEX_HOME` | Default machine Codex target when absolute |
| `CLAUDE_PROJECT_DIR` | Hook project root |
| `HOME` | Default source/output home |

## Recovery

A NEWER-WRITER refusal names the binary and version last admitted to the canonical root. Use that binary or a newer compatible build. Development is newer than the published plugin; a released plugin cannot safely take over its roots. Writer records are proof, so removing them is an operator decision after confirming that a downgrade can consume the current format.

A conflict preserves the named file or link. Move a foreign output aside only after inspecting it, or let `build --adopt` move an unowned whole-file output aside for you (§ Project commands). Keeper symlinks are retained; a fenced region is edited through a link only when its target stays inside the managed root. Garbage collection removes marker-owned files or recorded links, then empty directories; remaining foreign children are a conflict in plan as well as build. Source reads require regular files and are bounded to 8 MiB; ownership probes read at most 4 KiB.

Machine destination precedence is explicit roster flags (including an empty roster), absolute CODEX_HOME, the global file's `targets`, explicitly configured machine.codexHomes (including []), then the default Codex home. An explicit roster permits recovery past a broken `targets` object. Unknown or duplicate keys and relative registry paths are errors. Doctor, global, agents and SessionStart share this resolver and the writer guard. Home OpenCode commands are machine outputs under their own shared destination guard. Project policy never renders or collects those outputs.
