// Package pluginhealth is the plugin's own doctor: `engine-sync plugin-health`,
// which `libexec/doctor` runs, prints one `ok|WARN|FAIL {check}: {text}` line
// per check of the plugin's logs, locks, binary, config and writer records.
// It writes nothing.
//
//   - Health: the entry point; parses --since, runs every check in order.
//   - rows.go: the log checks (log-dir, errors, warnings, log-size) and the
//     event table naming each error and warning event's status and fix.
//   - locks.go: the lock check over every lock the binary and the wrapper take.
package pluginhealth

import (
	"fmt"
	"io"
	"os"
	"strings"
	"time"
	"unicode"

	"github.com/rezzminator/engine-sync/internal/config"
	"github.com/rezzminator/engine-sync/internal/guard"
	"github.com/rezzminator/engine-sync/internal/paths"
	"github.com/rezzminator/engine-sync/internal/runlog"
)

// Subcommand prints every check's lines on stdout and returns 0 once it ran; a usage
// fault returns 2 with its cause on stderr.
func Subcommand(args []string, stdout, stderr io.Writer, get paths.Env, version string) int {
	now := time.Now().UTC()
	since := now.Add(-24 * time.Hour)
	switch {
	case len(args) == 0:
	case len(args) == 2 && args[0] == "--since":
		parsed, err := time.Parse(time.RFC3339, args[1])
		if err != nil {
			fmt.Fprintf(stderr, "engine-sync plugin-health: --since %q is not RFC3339: %v\n", args[1], err)
			return 2
		}
		since = parsed.UTC()
	default:
		fmt.Fprintln(stderr, "usage: engine-sync plugin-health [--since RFC3339]")
		return 2
	}
	home := get("HOME")
	if home == "" {
		if found, err := paths.Home(); err == nil {
			home = found
		}
	}
	var lines []string
	logs := runlog.LogDir(get)
	lines = append(lines, pluginHealthLogDir(logs)...)
	lines = append(lines, pluginHealthRows(logs, "errors", since)...)
	lines = append(lines, pluginHealthRows(logs, "warnings", since)...)
	lines = append(lines, pluginHealthLocks(get, home, now)...)
	lines = append(lines, pluginHealthLogSize(logs)...)
	lines = append(lines, pluginHealthBinary(version))
	lines = append(lines, pluginHealthConfig(get, home)...)
	lines = append(lines, pluginHealthWriter(paths.EngineSyncState(get, home), version)...)
	for _, line := range lines {
		fmt.Fprintln(stdout, line)
	}
	return 0
}

// pluginHealthLine is one doctor line in the contract's grammar: the text and
// fix on one line, control characters removed.
func pluginHealthLine(status, check, text, fix string) string {
	clean := func(s string) string {
		return strings.Map(func(r rune) rune {
			if unicode.IsControl(r) {
				return ' '
			}
			return r
		}, s)
	}
	line := status + " " + check + ": " + clean(text)
	if fix != "" {
		line += " — fix: " + clean(fix)
	}
	return line
}

func pluginHealthBinary(version string) string {
	exe, err := os.Executable()
	if err != nil {
		return pluginHealthLine("WARN", "binary", "engine-sync "+version+" running; its path could not be read: "+err.Error(), "")
	}
	return pluginHealthLine("ok", "binary", "engine-sync "+version+" at "+exe, "")
}

// pluginHealthConfig resolves the machine policy and targets the session-start
// hook resolves; a project's own file is the project's doctor's.
func pluginHealthConfig(get paths.Env, home string) []string {
	file := paths.EngineSyncConfig(home)
	cfg, err := config.Resolve("", home, get)
	if err != nil {
		return []string{pluginHealthLine("FAIL", "config", "machine policy does not load: "+err.Error(), "correct "+file)}
	}
	if _, err := config.ResolveTargets(get, home, cfg, config.Targets{}); err != nil {
		return []string{pluginHealthLine("FAIL", "config", "machine targets do not resolve: "+err.Error(), "correct the targets in "+file)}
	}
	if len(cfg.Warnings) > 0 {
		return []string{pluginHealthLine("WARN", "config", fmt.Sprintf("%d notices; first: %s", len(cfg.Warnings), cfg.Warnings[0]), "act on each notice `engine-sync config validate` prints")}
	}
	return []string{pluginHealthLine("ok", "config", "machine policy and targets resolve", "")}
}

// pluginHealthWriter names the outputs this binary refuses to write because a
// newer engine-sync wrote them last: every hook run on them fails NEWER-WRITER.
// A record it could not read is a FAIL line of its own beside the refusals
// the readable records prove.
func pluginHealthWriter(state, version string) []string {
	refusals, err := guard.Refusals(state, version)
	var lines []string
	for _, fault := range pluginHealthFaults(err) {
		lines = append(lines, pluginHealthLine("FAIL", "writer", "could not read the writer records: "+fault.Error(), ""))
	}
	if len(refusals) == 0 {
		if len(lines) > 0 {
			return lines
		}
		return []string{pluginHealthLine("ok", "writer", "no output was last written by an engine-sync newer than "+version, "")}
	}
	newest := refusals[0].Record
	for _, r := range refusals[1:] {
		if guard.Newer(r.Record.Version, newest.Version) {
			newest = r.Record
		}
	}
	return append(lines, pluginHealthLine("FAIL", "writer", fmt.Sprintf("%d outputs were last written by a newer engine-sync, newest %s (%s) at %s; this engine-sync %s refuses to write them",
		len(refusals), newest.Version, newest.Writer, newest.Root, version),
		"make the hooks run engine-sync "+newest.Version+" or newer: update the plugin, or point ENGINE_SYNC_BIN at that binary"))
}

// pluginHealthFaults splits a joined error into its faults, one doctor line each.
func pluginHealthFaults(err error) []error {
	if err == nil {
		return nil
	}
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		return joined.Unwrap()
	}
	return []error{err}
}
