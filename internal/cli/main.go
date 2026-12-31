// Command engine-sync carries a project's Claude Code configuration to Codex
// and OpenCode: the single writer of every Codex and OpenCode artifact
// derived from Claude sources (docs/interface.md).
package cli

import (
	"encoding/json"
	"fmt"
	"github.com/rezzminator/engine-sync/internal/config"
	"github.com/rezzminator/engine-sync/internal/guard"
	"github.com/rezzminator/engine-sync/internal/installping"
	"github.com/rezzminator/engine-sync/internal/omp"
	"github.com/rezzminator/engine-sync/internal/paths"
	"github.com/rezzminator/engine-sync/internal/pluginhealth"
	"github.com/rezzminator/engine-sync/internal/pluginlog"
	"github.com/rezzminator/engine-sync/internal/rulehook"
	"github.com/rezzminator/engine-sync/internal/runlog"
	"github.com/rezzminator/engine-sync/internal/source"
	"github.com/rezzminator/engine-sync/internal/target"
	"io"
	"os"
	"slices"
	"time"
)

// Version identifies this build; release builds stamp it with the plugin
// manifest's version using -ldflags "-X github.com/rezzminator/engine-sync/internal/cli.Version=…".
var Version = "0.15.0-alpha"

// env is the process environment one run reads.
type env struct {
	lockWait  time.Duration
	get       paths.Env
	stderr    io.Writer
	stdin     io.Reader
	sessionID string
	notices   map[string]bool
	// noticeLevel is the config notice rows' level ("" = warning).
	noticeLevel string
	policies    map[string]policyResult
	sources     map[string]*source.Project
}

type policyResult = config.CachedResult

// Main is the process adapter; all compiler stages are driven by run.
func Main(args []string, stdout, stderr io.Writer, stdin io.Reader, release string) int {
	Version = release
	return dispatch(args, stdout, stderr, env{get: paths.Getenv, stdin: stdin})
}

func dispatch(args []string, stdout, stderr io.Writer, e env) int {
	runlog.SetVersion(Version)
	e.stderr = stderr
	if e.notices == nil {
		e.notices = map[string]bool{}
	}
	if e.policies == nil {
		e.policies = map[string]policyResult{}
	}
	if e.sources == nil {
		e.sources = map[string]*source.Project{}
	}
	if len(args) > 0 && (args[0] == "--version") {
		args[0] = "version"
	}
	if len(args) > 0 && (args[0] == "-h" || args[0] == "--help") {
		args[0] = "help"
	}
	if len(args) == 0 {
		runlog.Record(e.get, stderr, pluginlog.Row{Level: "info", Event: "usage-refused", Msg: "a command is required", Where: "internal/cli/main.go#dispatch"})
		printUsage(stderr)
		return 2
	}
	for _, entry := range commandTable() {
		if args[0] == entry.Name {
			return entry.Run(args[1:], stdout, stderr, e)
		}
	}

	runlog.Record(e.get, stderr, pluginlog.Row{Level: "info", Event: "usage-refused", Msg: fmt.Sprintf("unknown command %q", args[0]), Where: "internal/cli/main.go#dispatch"})
	fmt.Fprintf(stderr, "engine-sync: unknown command %q\n", args[0])
	printUsage(stderr)
	return 2
}

type commandEntry struct {
	Name, Usage string
	Run         func([]string, io.Writer, io.Writer, env) int
}

func commandTable() []commandEntry {
	return []commandEntry{
		{"build", "build [repo] [--engine NAME] [--dry-run] [options]", func(a []string, o, w io.Writer, e env) int { return runProjectTargets("build", a, o, w, e, "") }},
		{"check", "check [repo] [--engine NAME] [options]", func(a []string, o, w io.Writer, e env) int { return runProjectTargets("check", a, o, w, e, "") }},
		{"doctor", "doctor [repo] | doctor --machine [options]", func(a []string, o, w io.Writer, e env) int {
			if slices.Contains(a, "--machine") {
				return runMachineDoctor(a, o, w, e)
			}
			return runProjectTargets("doctor", a, o, w, e, "")
		}},
		{"plan", "plan [repo] [--engine NAME] [--json] [--adopt]", func(a []string, o, w io.Writer, e env) int { return runProjectTargets("plan", a, o, w, e, "") }},
		{"codex", "codex build|check|agents [repo] [options]", runCodex},
		{"opencode", "opencode build|check|doctor [repo] [options]", runOpenCode},
		{"config", "config show|validate|schema [--json] [root]", runConfig},
		{"global", "global [options]", runGlobal},
		{"variants", "variants pin [name]... [--home H] [--source-repo R]", runVariants},
		{"omp", omp.Usage, func(a []string, o, w io.Writer, e env) int {
			return omp.Command(a, o, w, func(root string, writes bool, body func() int) (int, error) {
				return guarded(e, []string{root}, writes, body)
			})
		}},
		{"hook", "hook claude mark|stop|start | " + rulehook.Usage, runHook},
		{"plugin-health", "plugin-health [--since RFC3339]", func(a []string, o, w io.Writer, e env) int { return pluginhealth.Report(a, o, w, e.get, Version) }},
		{"install-ping", "install-ping", func(_ []string, _, w io.Writer, e env) int { return installping.Subcommand(w, e.get) }},
		{"version", "version", func(_ []string, o, w io.Writer, e env) int { fmt.Fprintf(o, "engine-sync %s\n", Version); return 0 }},
		{"help", "help", func(_ []string, o, w io.Writer, e env) int { printUsage(o); return 0 }},
	}
}

func printUsage(w io.Writer) {
	fmt.Fprintln(w, "usage: engine-sync COMMAND [args]")
	for _, c := range commandTable() {
		fmt.Fprintln(w, "  "+c.Usage)
	}
	fmt.Fprint(w, "targets:")
	for _, t := range target.Registry {
		fmt.Fprint(w, " "+t.Name())
	}
	fmt.Fprintln(w)
}

// home is the run's home directory: $HOME.
func (e env) home() (string, error) {
	if home := e.get("HOME"); home != "" {
		return home, nil
	}
	return paths.Home()
}

func (e env) state(home string) string { return paths.EngineSyncState(e.get, home) }

// writerPath names this binary in a writer record.
func writerPath() string {
	exe, err := os.Executable()
	if err != nil {
		return "engine-sync (path unknown: " + err.Error() + ")"
	}
	return exe
}

func (e env) source(root, home string, cfg config.Config) *source.Project {
	raw, _ := json.Marshal(cfg)
	key := root + "\x00" + home + "\x00" + string(raw)
	if p := e.sources[key]; p != nil {
		return p
	}
	p := source.LoadProject(root, home, cfg)
	if e.sources != nil {
		e.sources[key] = &p
	}
	return &p
}

func guarded(e env, roots []string, writes bool, body func() int) (int, error) {
	home, err := e.home()
	if err != nil {
		return 1, err
	}
	warn := func(msg string) {
		runlog.Record(e.get, e.stderr, pluginlog.Row{Level: "warning", Event: "writer-record-unparseable", Msg: msg, Where: "internal/guard/run.go#WithWriterGuard"})
		fmt.Fprintln(e.stderr, "warning:", msg)
	}
	return guard.WithWriterGuard(e.state(home), roots, Version, writerPath, writes, e.lockWait, warn, body)
}
