package codex

import (
	"fmt"
	"github.com/rezzminator/engine-sync/internal/artifact"
	"github.com/rezzminator/engine-sync/internal/config"
	"github.com/rezzminator/engine-sync/internal/paths"
	"github.com/rezzminator/engine-sync/internal/rewrite"
	claudesource "github.com/rezzminator/engine-sync/internal/source"
	"os"
	"path/filepath"
	"strings"
)

func discoverCommandRoster(root string, cfg Config, result *Result) map[string]string {
	return discoverCommandRosterIn(filepath.Join(root, ".claude", "commands"), cfg.ExcludeDirs, result)
}

func discoverCommandRosterIn(sourceRoot string, exclusions []string, result *Result) map[string]string {
	roster := map[string]string{}
	entries := discoverMarkdown(sourceRoot, exclusions, result)
	for _, entry := range entries {
		rel := entry.Rel
		if !entry.SkillDir {
			var err error
			rel, err = filepath.Rel(sourceRoot, entry.Path)
			if err != nil {
				continue
			}
		}
		name := claudesource.CommandName(rel)
		roster[name] = "$" + flatName(filepath.ToSlash(rel))
	}
	return roster
}

// machineCommandRoster maps every command id a machine text may name, the
// commands under sourceRoot and each listed plugin's commands and skills, to
// its Codex name.
func machineCommandRoster(sourceRoot string, result *Result) map[string]string {
	roster := map[string]string{}
	if sourceRoot != "" {
		roster = discoverCommandRosterIn(sourceRoot, nil, result)
	}
	if result.Source == nil {
		return roster
	}
	// A plugin that could not be read keeps every "/{plugin}:…" on its
	// flattened twin name (rewrite.CommandsIn's prefix key).
	for _, failure := range result.Source.PluginFailures {
		roster[failure.Plugin+":"] = "$" + claudesource.PluginTwinName(failure.Plugin, "")
	}
	for _, plugin := range result.Source.Plugins {
		for _, entry := range plugin.Commands {
			roster[claudesource.CommandName(entry.Rel)] = "$" + flatName(filepath.ToSlash(entry.Rel))
		}
		for _, skill := range plugin.Skills {
			roster[claudesource.CommandName(skill.Rel)] = "$" + flatName(filepath.ToSlash(skill.Rel))
		}
	}
	return roster
}

func discoverMarkdown(dir string, excludes []string, result *Result) []claudesource.Entry {
	entries := result.Source.Markdown(dir, excludes, codexReporter(result))
	out := make([]claudesource.Entry, 0, len(entries))
	for _, e := range entries {
		out = append(out, claudesource.Entry{Path: e.Path, Rel: e.Rel, SkillDir: e.SkillDir})
	}
	return out
}

func compileRepoCommands(
	root string,
	cfg Config,
	options TransformOptions,
	_ map[string]string,
	add func(artifact.Artifact),
	problem, warn func(string),
	result *Result,
) {
	sourceRoot := filepath.Join(root, ".claude", "commands")
	for _, entry := range markdownSources(sourceRoot, cfg.ExcludeDirs, result) {
		if entry.Target != "" {
			if entry.DirLink || strings.HasSuffix(entry.Rel, ".md") {
				for _, twin := range keptDirArtifacts(root, entry, problem) {
					add(twin)
				}
				continue
			}
			add(keptCommandArtifact(root, entry))
			continue
		}
		if entry.SkillDir {
			dst := filepath.Join(root, ".codex", "skills", flatName(filepath.ToSlash(entry.Rel)))
			add(artifact.Artifact{Path: dst, Target: relativeLink(dst, entry.Path)})
			continue
		}
		compileCommandFile(
			root,
			sourceRoot,
			entry,
			".claude/commands",
			filepath.Join(root, ".codex", "skills"),
			options,
			add,
			problem,
			warn,
			result,
			false,
		)
	}
}

func compileGlobalCommands(
	_, sourceHome, outputHome string,
	_ Config,
	options TransformOptions,
	add func(artifact.Artifact),
	problem, warn func(string),
	result *Result,
) {
	sourceRoot := filepath.Join(sourceHome, ".claude", "commands")
	if options.Source != nil && options.Source.SourceCommandDir != "" {
		sourceRoot = options.Source.SourceCommandDir
	}
	for _, entry := range markdownSources(sourceRoot, nil, result) {
		if entry.Target != "" {
			for _, twin := range keptGlobalCommandArtifacts(outputHome, entry, problem) {
				add(twin)
			}
			continue
		}
		if entry.SkillDir {
			dst := filepath.Join(outputHome, ".codex", "skills", flatName(filepath.ToSlash(entry.Rel)))
			link := entry.Path
			add(artifact.Artifact{Path: dst, Target: link})
			continue
		}
		compileCommandFile(
			outputHome,
			sourceRoot,
			entry,
			"$HOME/.claude/commands",
			"",
			options,
			add,
			problem,
			warn,
			result,
			true,
		)
	}
}

// compileInstalledGlobalCommands is the single planner for installer-owned
// host commands. Full repository build/check and install reconciliation must
// use the same source roster and defaults or they can disagree about the
// bytes under $HOME/.codex immediately after a successful install.
func compileInstalledGlobalCommands(
	sourceHome, outputHome string,
	add func(artifact.Artifact),
	problem, warn func(string),
	result *Result,
	policies ...config.Config,
) {
	policy := config.Default()
	if len(policies) > 0 {
		policy = policies[0]
	}
	cfg := policy.Codex
	sourceRoot := filepath.Join(sourceHome, ".claude", "commands")
	if result.Source != nil && result.Source.SourceCommandDir != "" {
		sourceRoot = result.Source.SourceCommandDir
	}
	roster := machineCommandRoster(sourceRoot, result)
	var plugins []claudesource.Plugin
	var agents map[string]string
	if result.Source != nil {
		plugins, agents = result.Source.Plugins, result.Source.AgentRoster
	}
	transform := TransformOptions{Review: cfg.Review, ModelMap: cfg.ModelMap, Commands: roster, Source: result.Source, RetiredFiles: policy.Machine.RetiredFiles, Rewrites: policy.Rewrites, ManagedBy: policy.Machine.ManagedBy, Agents: agents}
	compileGlobalCommands(outputHome, sourceHome, outputHome, cfg, transform, add, problem, warn, result)
	for _, plugin := range plugins {
		compilePluginCommands(outputHome, plugin, transform, add, problem, warn, result)
	}
}

// compilePluginCommands compiles one Claude plugin's commands as machine
// commands (a prompt, and a skill unless disable-model-invocation) and each
// of its skills as a skill whose SKILL.md is compiled, every other file of
// the skill directory linked beside it. Names flatten "{plugin}/{rel}" as
// machine commands do; markers credit "plugin:{plugin}/{path in its root}".
func compilePluginCommands(outputHome string, plugin claudesource.Plugin, options TransformOptions, add func(artifact.Artifact), problem, warn func(string), result *Result) {
	options.PluginRoot = plugin.Root
	label := "plugin:" + plugin.Name
	for _, entry := range plugin.Commands {
		compileCommandFile(outputHome, plugin.Root, entry, label, "", options, add, problem, warn, result, true)
	}
	skills := filepath.Join(outputHome, ".codex", "skills")
	for _, skill := range plugin.Skills {
		entry := claudesource.Entry{Path: skill.Path, Rel: skill.Rel}
		compileCommandFile(outputHome, plugin.Root, entry, label, skills, options, add, problem, warn, result, false)
		flat := flatName(filepath.ToSlash(skill.Rel))
		for _, file := range skill.Files {
			add(artifact.Artifact{Path: filepath.Join(skills, flat, file), Target: filepath.Join(filepath.Dir(skill.Path), file)})
		}
	}
}

func compileCommandFile(
	outputBase, sourceRoot string,
	entry claudesource.Entry,
	label, outputRoot string,
	options TransformOptions,
	add func(artifact.Artifact),
	problem, _ func(string),
	result *Result,
	global bool,
) {
	options.Kind = "command"
	options.Path = entry.Path
	raw, err := options.Source.Read(entry.Path)
	if err != nil {
		if os.IsNotExist(err) {
			result.RecordDangling(entry.Path, err)
		} else {
			problem(fmt.Sprintf("read %s: %v", entry.Path, err))
		}
		return
	}
	rel, _ := filepath.Rel(sourceRoot, entry.Path)
	rel = filepath.ToSlash(rel)
	relSource := filepath.ToSlash(filepath.Join(label, rel))
	content := string(raw)
	flat := flatName(filepath.ToSlash(entry.Rel))
	if err := paths.ValidateName(flat); err != nil {
		problem(fmt.Sprintf("%s: %v", entry.Path, err))
		return
	}
	dst := filepath.Join(outputRoot, flat, "SKILL.md")
	prompt := ""
	if global {
		dst = filepath.Join(outputBase, ".codex", "skills", flat, "SKILL.md")
		prompt = filepath.Join(outputBase, ".codex", "prompts", flat+".md")
	}
	// The body and a loadable header both come from the parse: a source that
	// does not parse keeps its installed twins until it builds again.
	front, body, parseErr := options.Source.Frontmatter(entry.Path)
	fields := front.Fields
	if parseErr != nil {
		problem(claudesource.DescribeParseError(entry.Path, parseErr))
		if global {
			add(keptArtifact(prompt, entry))
		}
		if !global || !retiredSkill(flat, options.RetiredFiles) {
			add(keptArtifact(dst, entry))
		}
		return
	}
	fm := claudesource.HeaderLines(content)
	// The incumbent compilers only rewrite command references in command
	// frontmatter. Model names there are descriptive metadata, not executable
	// model selections; rewriting them changes user-facing skill descriptions.
	// A /code-review written there IS a command reference, and a Codex seat
	// reading the Claude spelling reviews the whole branch (review.go).
	header := rewriteCodeReviewFrontmatter(swapCommands(strings.Join(fm, "\n"), options.Commands), options.ModelMap, options.Review)
	header = rewrite.PluginRootIn(rewrite.AgentsIn(header, options.Agents), options.PluginRoot)
	header = rewrite.Configured(options.Rewrites).Apply(header, rewrite.Context{Engine: "codex", Kind: "command", Source: entry.Path})
	generated := "---\n" + artifact.Marker(artifact.YAMLFront,
		relSource,
	) + "\nname: " + flat + "\n" + header + "\n---\n" + transformMarkdown(
		body,
		options,
	)
	if global {
		add(artifact.Artifact{Path: prompt, Content: []byte(artifact.WithManagedBy(generated, options.ManagedBy)), Source: entry.Path, Syntax: artifact.YAMLFront})
		if fields["disable-model-invocation"] == "true" || retiredSkill(flat, options.RetiredFiles) {
			return
		}
	}
	add(artifact.Artifact{Path: dst, Content: []byte(generated), Source: entry.Path, Syntax: artifact.YAMLFront})
}

func retiredSkill(name string, files []string) bool {
	for _, path := range files {
		if filepath.ToSlash(path) == ".codex/skills/"+name || filepath.ToSlash(path) == ".codex/skills/"+name+"/SKILL.md" {
			return true
		}
	}
	return false
}

func flatName(rel string) string {
	rel = strings.TrimSuffix(filepath.ToSlash(rel), ".md")
	return strings.ReplaceAll(rel, "/", "-")
}
