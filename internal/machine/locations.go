package machine

import (
	"fmt"
	"github.com/rezzminator/engine-sync/internal/config"
	"github.com/rezzminator/engine-sync/internal/paths"
	"github.com/rezzminator/engine-sync/internal/target/opencode"
	"path/filepath"
	"time"
)

// GlobalRoot is the guard root of a home's machine-level outputs: its Codex
// roles, Claude agent links and global commands.
func GlobalRoot(home string) string { return "global:" + home }

// GuardRoots are the writer-guard roots of every machine registry a global
// run may write: the home's global commands, OpenCode commands and agents,
// each Codex home, and each Claude config dir's agents.
func GuardRoots(home string, codexHomes, claudeConfigDirs []string) []string {
	roots := []string{GlobalRoot(home), GlobalRoot(filepath.Join(home, ".config", "opencode", "command")), GlobalRoot(opencode.MachineAgentsDir(home))}
	for _, h := range codexHomes {
		roots = append(roots, GlobalRoot(h))
	}
	for _, d := range claudeConfigDirs {
		roots = append(roots, GlobalRoot(filepath.Join(d, "agents")))
	}
	return roots
}

// ResolveOptions resolves a global run's locations for an absolute home under
// policy: the flags override the policy's targets, every path made absolute.
func ResolveOptions(
	get paths.Env, home string, policy *config.Config, sourceRepo, sourceHome string, claudeDirs, codexHomes []string, noCodex bool,
) (Options, error) {
	options := Options{Home: home, SourceRepo: sourceRepo, ClaudeConfigDirs: claudeDirs, SourceHome: sourceHome, Config: policy}
	override := config.Targets{SourceRepo: sourceRepo, ClaudeConfigDirs: claudeDirs}
	if noCodex {
		v := []string{}
		override.CodexHomes = &v
	} else if len(codexHomes) > 0 {
		v := codexHomes
		override.CodexHomes = &v
	}
	resolved, err := config.ResolveTargets(get, home, *policy, override)
	if err != nil {
		return Options{}, err
	}
	options.SourceRepo, options.ClaudeConfigDirs, options.CodexHomes = resolved.SourceRepo, resolved.ClaudeConfigDirs, *resolved.CodexHomes
	for _, path := range []*string{&options.SourceRepo, &options.SourceHome} {
		if *path == "" {
			continue
		}
		if *path, err = filepath.Abs(*path); err != nil {
			return Options{}, fmt.Errorf("resolve %s: %w", *path, err)
		}
	}
	return options, nil
}

// AdoptDir is where one `global --adopt` run moves the unowned files it
// replaces: {state}/adopted/{UTC timestamp}.
func AdoptDir(state string, now time.Time) string {
	return filepath.Join(state, "adopted", now.UTC().Format("20060102T150405Z"))
}

type Mode uint8

const (
	ModeBuild Mode = iota
	ModeCheck
	actionWrite = "write"
	actionLink  = "link"
)

func resolveMachineHome(home string) (string, error) {
	if home == "" {
		var e error
		home, e = paths.Home()
		if e != nil {
			return "", e
		}
	}
	p, e := filepath.Abs(home)
	if e != nil {
		return "", fmt.Errorf("resolve home: %w", e)
	}
	return filepath.Clean(p), nil
}
