# engine-sync — carries a project's Claude Code configuration to Codex and OpenCode

engine-sync is the single writer of every Codex and OpenCode artifact derived from Claude sources, in every project and Codex home on the host: a wrong byte it writes lands in every mirror at the next turn's `Stop`, and a newer copy's records refuse an older one.

# Vocabulary

- binary: the Go program behind every command in `docs/interface.md` § Commands · `cmd/engine-sync/` · contract `docs/interface.md`
- configuration: validated project `.claude/engine-sync.json` and global `~/.claude/engine-sync.json`, with provenance and schema · `internal/config/`
- orientation: the configuration key naming the project file Codex and OpenCode read first — `compiled`, the default: `AGENTS.md` compiled from `CLAUDE.md`, its `.claude/rules` and `codex.rootAdapter`; `native`, opt-in: `CLAUDE.md`, reached by Codex through `project_doc_fallback_filenames`, no `AGENTS.md` written, no always-on rule or adapter carried · `internal/config/orientation.go` · contract `docs/interface.md`
- source model: one Claude parser and discovery, shared across targets · `internal/source/`
- declaration: a machine agent source carrying `from:` · `internal/source/declarations.go` · contract `docs/interface.md` § Declarations
- shared file: an `.md` below a subdirectory of the source agents directory, layered into a declaration through `extends` · `internal/source/declarations.go` · contract `docs/interface.md` § Declarations
- generated agent: the Claude agent file a declaration renders to; render is the verb · `internal/source/declarations.go` · contract `docs/interface.md` § Declarations
- variant: spelled only in the published `variants pin` verb and the printed `VARIANT-INVALID`; everywhere else, declaration
- Codex compiler: `.codex/**`, the project skills link `{project}/.agents/skills`, `AGENTS.md` under `compiled` orientation, the role TOMLs and the global commands · `internal/target/codex/`
- OpenCode compiler: `.opencode/**` · `internal/target/opencode/`
- omp agent: an agent written for omp, the oh-my-pi coding agent; `omp claude` writes its Claude Code form · `internal/omp/` · contract `docs/interface.md` § omp agents
- omp extension: carries project rules, opted-in user rules, the context files of the folders whose files a call opens or edits, project agents and the project commands omp cannot expand to omp at runtime · `plugins/engine-sync/omp/{index,nearby,agents,commands}.ts` · contract `docs/interface.md` § omp rules, § Project agents in omp, § Project commands in omp
- machine scope: the machine-level Codex roles, Claude agent links, both targets' commands and the global rules (the user's `rules/` and each `machine.plugins` root's `rules/*.md`), with their retirements and `doctor --machine` rows, where an owned undeclared file marked by `machine.managedBy` fails `ORPHAN` · `internal/machine/`
- rule delivery: answers a tool-call hook with the full text of every path-scoped rule matching a named file, once per agent context · `internal/ruledelivery/`
- rule hook: the program behind `hook {engine} rules`, wiring one run's environment, rule texts, proof and log to rule delivery · `internal/rulehook/`
- rule proof: installs the rule hook into Codex and OpenCode, and proves it is installed, allowed and has run before `AGENTS.md` drops its pointers · `internal/ruleproof/`
- version guard: the per-root writer record and lock; an older binary refuses a root a newer one wrote (`NEWER-WRITER`) · `internal/guard/`, records under `{engine-sync state}/writers/`
- `{engine-sync home}`: `$ENGINE_SYNC_HOME`, else `$XDG_DATA_HOME/engine-sync`, else `~/.local/share/engine-sync`; holds `versions/{version}/engine-sync` and the stable link `bin/engine-sync` · `internal/paths/paths.go`
- `{engine-sync state}`: `$ENGINE_SYNC_STATE`, else `$XDG_STATE_HOME/engine-sync`, else `~/.local/state/engine-sync`; writer records, locks, dirty flags, link and write receipts
- `targets`: the Codex homes and Claude config dirs `global` writes, plus the source clone and capabilities · the `targets` object of `~/.claude/engine-sync.json`
- plugin: what installs into Claude Code · `plugins/engine-sync/`
- manifest: the plugin's version · `plugins/engine-sync/.claude-plugin/plugin.json`
- hooks: `mark` after a Write or Edit; the rule hook before and after each file or shell tool call, when Claude Code itself loads a path-scoped rule, and at session start; `stop`; `start` and `install-ping` at session start (async) · `plugins/engine-sync/hooks/hooks.json`
- wrapper: the POSIX sh entry every hook runs; resolves `$ENGINE_SYNC_BIN` (never linked), then the cache, then a checksum-verified download pinned in `plugins/engine-sync/libexec/SHA256SUMS` · `plugins/engine-sync/libexec/engine-sync`
- `testjail`: every test package's `TestMain` points `HOME`, `TMPDIR` and the XDG roots into temp dirs and clears every engine-sync and Claude env var; a `codex` that only fails shadows the operator's on `PATH`; `RanUnprivileged` re-runs, under root, a test whose fixture is a permission bit as uid 65534 · `internal/testjail/testjail.go`
- wrapper tests: the wrapper against a fake binary and a local release server · `internal/wrappertest/`
- leak gate: the identifying-content scan over a private, untracked terms file · `scripts/leak-check.sh`

# Runtime

## Local

- One package: `go test ./internal/{pkg}/ -count=1`, or `./cmd/engine-sync/`; one test: add `-run {Test}`
- omp extension tests: `node --test tests/omp-*.test.mjs` with Node.js 22.18 or later.
- Every test: `go test ./...`; full check: `make check`; permanent project and machine fixtures live in `testdata/projects/`.
- Golden: `scripts/golden-projects.py --binary PATH --fixture {plain|integration}` rewrites `testdata/projects/{fixture}/golden/artifacts.json` (`compiled` orientation) and `testdata/projects/{fixture}/golden/artifacts-native.json` (`native`).
- Tree: `scripts/check-tree_test.sh`, then `LEAK_TERMS={checkout}/scripts/leak-terms.txt scripts/check-tree.sh` (`LEAK_TERMS` defaults to `{checkout}/scripts/leak-terms.txt`). With no terms supplied, `publication` prints GAP and the run exits 3 when nothing else failed: no pass, no red; a named unusable file is ERROR.
- Static: install the staticcheck version in `scripts/tool-versions.txt`, then `staticcheck ./...`.
- Lint: `go vet ./...`, and `"$(go env GOROOT)/bin/gofmt" -l .` printing nothing.
- Leak gate: `scripts/leak-check.sh`; in a worktree, `LEAK_TERMS={checkout}/scripts/leak-terms.txt scripts/leak-check.sh`.
- Fence: a parent project's dev container that mounts this checkout may export that project's own terms as `LEAK_TERMS`; there, set it inline to `{checkout}/scripts/leak-terms.txt` for the tree and leak gates, else they scan against the wrong denylist.
- Validate: `claude plugin validate --strict plugins/engine-sync`
- Release check: `make release-check`, after `git fetch origin main`, runs every check the release pull request runs: `make check` (the leak gate last), `make tree`, `make release-version`, `make release`; `make release` fails on `develop` between releases by design (undated heading, stale `SHA256SUMS`).
- Scratch: `/tmp/engine-sync/{purpose}/`

## CI

- `.github/workflows/ci.yml` on every pull request to `main`, never on a push: `check` (gofmt, vet, pinned staticcheck, tree gates, tests, the plugin validate, the leak gate) on Linux and macOS, `release` on each of the four native runners (`release-version`: the native release asset prints the version) and, on one of them, `release` (the version moved past main's, `scripts/release-check.sh --release`, non-empty CHANGELOG notes), each a `make` target, and `ci`, green only when every one succeeded; merging it runs `.github/workflows/publish.yml`: `publish` tags `v{version}` and publishes the four assets, then `verify` checks them. A fork's pull request runs every public gate and fails at the leak gate, which has no terms; private leak terms reach only trusted runs.

# Rules

## Sacred ground

- **Byte identity:** a compiler change that alters a mirror's bytes is a release note, never a refactor; markers are rendered only in `internal/artifact/marker.go`; legacy headers are read-only ownership claims, never emitted.
- **Publication:** every commit on `develop` or a work branch is pushed at once, unasked; NEVER tag or release without the user's explicit ask in the current turn.
- **Nothing identifying** ships in a tracked file: no machine-absolute path, no private term; the leak gate is the backstop.
- **The real home:** a test NEVER reads or writes the real `$HOME`, Codex home or Claude config dir; `testjail` refuses to run on it.

## Git

- Git writes go through the `gitter` agent.
- Work lands on `develop`; `develop` is protected by the ruleset `develop keeps its history`: never force-push or delete it.
- `main` is protected by `main is release-only`: it moves only by merging the `develop` -> `main` pull request with a merge commit, after `ci` passes; never a direct push, never an admin override.
- Every pull request merged into `main` publishes: its version moves past main's, and a pre-release version (`-dev.N`) is bumped to the real release version in that pull request.
- When the new version reaches the `X.Y.Z` of `cli.Version`, the release commit moves `cli.Version` (`internal/cli/main.go`, `docs/interface.md`) to the next minor's `-alpha`, then rebuilds the checksums with `scripts/build-release.sh --write-sums`.
- Before opening it: `git fetch origin main`, then `make release-check` passes.
- After the merge, the `publish` job tags `v{version}` on the merge commit and creates the GitHub release; nobody pushes a tag by hand.

## Plugin

- `plugins/engine-sync/` holds only what installs: manifest, hooks, wrapper, doctor, checksums, the `omp/` extension, README, LICENSE and SECURITY.md; compiler source stays outside it.
- A hook never fails a turn by its exit code: every hook exits 0; a failing stage answers a `Stop` block or a `systemMessage`.
- Text the model reads (hook output, block reasons) stays unbranded; Professor's credit lives only in the READMEs and the `author` and `keywords` of the manifest.
