package codex

import (
	"github.com/rezzminator/engine-sync/internal/artifact"
	"github.com/rezzminator/engine-sync/internal/config"
	"github.com/rezzminator/engine-sync/internal/diag"
	"github.com/rezzminator/engine-sync/internal/paths"
	reconciler "github.com/rezzminator/engine-sync/internal/reconcile"
	"github.com/rezzminator/engine-sync/internal/source"
	"path/filepath"
	"strings"
)

func machineRoots(p source.Project, cfg config.Config) []artifact.Root {
	var roots []artifact.Root
	if p.MachineCommands {
		for _, home := range p.CodexHomes {
			for _, name := range []string{"agents", "config.toml"} {
				roots = append(roots, artifact.Root{Path: filepath.Join(home, name), ValidateOnly: true})
			}
			for _, kind := range []string{"skills", "prompts"} {
				roots = append(roots, artifact.Root{Path: filepath.Join(home, kind), SourceRoots: []string{filepath.Join(p.SourceHome, ".claude", "commands"), filepath.Join(p.Home, ".claude", "commands")}})
			}
		}
		return roots
	}
	// The generated directory, when machine.sourceGeneratedAgentsDir names
	// one, is bounded inside the source repository.
	sources := []string{p.AgentSourceDir, p.Root}
	if p.GeneratedDir != "" {
		boundary := p.Home
		if rel, err := filepath.Rel(p.Home, p.GeneratedDir); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			boundary = filepath.Dir(p.GeneratedDir)
		}
		roots = append(roots, artifact.Root{Path: p.GeneratedDir, Boundary: boundary, Suffix: ".md", SourceRoots: []string{p.AgentSourceDir}})
		sources = append(sources, p.GeneratedDir)
	}
	for _, home := range p.CodexHomes {
		roots = append(roots, artifact.Root{Path: filepath.Join(home, "agents"), SourceRoots: sources, InspectForeign: true})
		roots = append(roots, artifact.Root{Path: filepath.Join(home, "config.toml"), ValidateOnly: true})
	}
	// Each Claude registry link is its own root, so its claim test keeps these
	// sources with no Codex home, without walking the rest of the registry.
	for _, a := range p.Agents {
		if a.Plugin != nil {
			continue
		}
		for _, dir := range p.ClaudeConfigDirs {
			path := filepath.Join(dir, "agents", filepath.Base(a.Path))
			roots = append(roots, artifact.Root{Path: path, SourceRoots: sources, ValidateOnly: true})
		}
	}

	return roots
}

// claudeRegistryLinks names the link each Claude config directory owes agent.
func claudeRegistryLinks(p source.Project, agent string) ([]string, error) {
	var links []string
	for _, dir := range p.ClaudeConfigDirs {
		path := filepath.Join(dir, "agents", filepath.Base(agent))
		same, e := paths.SameEntry(path, agent)
		if e != nil {
			return nil, e
		}
		if !same {
			links = append(links, path)
		}
	}
	return links, nil
}
func renderCodexMachine(p source.Project, cfg config.Config) ([]artifact.Artifact, []diag.Diagnostic) {
	var outputs []artifact.Artifact
	var diagnostics []diag.Diagnostic
	if p.MachineCommands {
		result := Result{Source: &p}
		add := func(a artifact.Artifact) { outputs = append(outputs, codexArtifact(a)) }
		problem := func(s string) { diagnostics = append(diagnostics, diag.Diagnostic{Severity: diag.Error, Message: s}) }
		warn := func(s string) { diagnostics = append(diagnostics, diag.Diagnostic{Severity: diag.Warning, Message: s}) }
		for _, s := range p.Problems {
			problem(s)
		}
		for _, s := range p.Warnings {
			warn(s)
		}
		for _, home := range p.CodexHomes {
			first := len(outputs)
			compileInstalledGlobalCommands(p.SourceHome, filepath.Dir(home), add, problem, warn, &result, cfg) // destinations are retargeted below, independent of home basename
			for i := first; i < len(outputs); i++ {
				base := filepath.Join(filepath.Dir(home), ".codex")
				if rel, e := filepath.Rel(base, outputs[i].Path); e == nil && !strings.HasPrefix(rel, "..") {
					outputs[i].Path = filepath.Join(home, rel)
				}
			}
		}
		for _, failure := range p.PluginFailures {
			kept := ""
			for _, home := range p.CodexHomes {
				for _, kind := range []string{"skills", "prompts"} {
					outputs = append(outputs, failure.Kept(filepath.Join(home, kind)))
					kept = outputs[len(outputs)-1].Path
				}
			}
			diagnostics = append(diagnostics, diag.PluginFailed(failure, kept))
		}
		for _, s := range result.Dangling {
			found := false
			for i := range diagnostics {
				if diagnostics[i].Message == s {
					diagnostics[i].State = reconciler.Dangling
					diagnostics[i].Remedy = "retire the stale link; `engine-sync global` prunes an orphaned global-command link automatically"
					found = true
				}
			}
			if !found {
				diagnostics = append(diagnostics, diag.Diagnostic{Severity: diag.Warning, State: reconciler.Dangling, Message: s, Remedy: "retire the stale link; `engine-sync global` prunes an orphaned global-command link automatically"})
			}
		}

		return outputs, diagnostics
	}

	for _, s := range p.Problems {
		diagnostics = append(diagnostics, diag.Diagnostic{Severity: diag.Error, Message: s})
	}
	for _, s := range p.Warnings {
		diagnostics = append(diagnostics, diag.Diagnostic{Severity: diag.Warning, Message: s})
	}
	for _, failure := range p.PluginFailures {
		// A plugin whose records could not be read keeps every twin it owns.
		kept := ""
		for _, home := range p.CodexHomes {
			outputs = append(outputs, failure.Kept(filepath.Join(home, "agents")))
			kept = outputs[len(outputs)-1].Path
		}
		diagnostics = append(diagnostics, diag.PluginFailed(failure, kept))
	}
	for _, name := range p.Failed {
		// An agent skipped for an error keeps its installed role and generated agent.
		for _, home := range p.CodexHomes {
			outputs = append(outputs, artifact.Artifact{Path: filepath.Join(home, "agents", name+".toml"), Kept: &artifact.SourceLink{Path: name}})
		}
		// With no generated directory there is no generated copy to keep.
		if p.GeneratedDir != "" {
			outputs = append(outputs, artifact.Artifact{Path: filepath.Join(p.GeneratedDir, name+".md"), Kept: &artifact.SourceLink{Path: name}})
		}
	}
	// A generated directory inside the source repository holds every
	// declaration's render, capability or not: only links and roles are
	// gated, so the repository copy never depends on the host.
	if cfg.Machine.SourceGeneratedAgentsDir != "" {
		for _, a := range p.Excluded {
			outputs = append(outputs, artifact.Artifact{Path: a.Path, Content: a.Raw, Source: filepath.Join(p.AgentSourceDir, a.Name+".md"), Syntax: artifact.YAMLFront})
		}
	}
	rosters := MachineRosters(&p)
	for _, a := range p.Agents {
		problems, warnings := source.ValidateAgent(a.Path, a.Front, cfg.Agents.PassthroughKeys, a.Generated)
		for _, w := range warnings {
			diagnostics = append(diagnostics, diag.Diagnostic{Severity: diag.Warning, Path: a.Path, Message: w})
		}
		for _, e := range problems {
			diagnostics = append(diagnostics, diag.Diagnostic{Severity: diag.Error, Path: a.Path, Message: e})
		}
		if len(problems) > 0 {
			continue
		}
		if !a.Front.Engines.CodexOff() {
			name, text, warning, err := renderGlobalAgentTOML(a, p.AgentSourceDir, rosters, cfg)
			if err != nil {
				diagnostics = append(diagnostics, diag.Diagnostic{Severity: diag.Error, Path: a.Path, Message: err.Error()})
				continue
			}
			if warning != "" && len(p.CodexHomes) > 0 {
				diagnostics = append(diagnostics, diag.Diagnostic{Severity: diag.Warning, Path: a.Path, Message: warning})
			}
			for _, home := range p.CodexHomes {
				outputs = append(outputs, artifact.Artifact{Path: filepath.Join(home, "agents", name+".toml"), Content: []byte(text), Source: a.Path, Syntax: artifact.TOML})
			}
		}
		if a.Generated {
			outputs = append(outputs, artifact.Artifact{Path: a.Path, Content: a.Raw, Source: filepath.Join(p.AgentSourceDir, a.Name+".md"), Syntax: artifact.YAMLFront})
		}
		if a.Plugin != nil {
			continue // Claude loads a plugin agent natively: no registry link
		}
		links, e := claudeRegistryLinks(p, a.Path)
		if e != nil {
			diagnostics = append(diagnostics, diag.Diagnostic{Severity: diag.Error, Path: a.Path, Message: e.Error()})
			continue
		}
		for _, path := range links {
			outputs = append(outputs, artifact.Artifact{Path: path, Kind: artifact.Link, Target: a.Path, Source: a.Path})
		}
	}
	return outputs, diagnostics
}
