package machine

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/rezzminator/engine-sync/internal/config"
	"github.com/rezzminator/engine-sync/internal/enginetools"
	"github.com/rezzminator/engine-sync/internal/rewrite"
	"github.com/rezzminator/engine-sync/internal/source"
	"github.com/rezzminator/engine-sync/internal/target/codex"
	"github.com/rezzminator/engine-sync/internal/target/opencode"
)

// spawnedAgent finds the agent a compiled text orders spawned by name.
var spawnedAgent = regexp.MustCompile("subagent_type[\"']?\\s*[:=]\\s*[\"'`]([A-Za-z][A-Za-z0-9_:-]*)[\"'`]")

// quotedID finds a quoted "{plugin}:{name}" id, a command's slash included:
// one a compiled text still carries names nothing its engine has.
var quotedID = regexp.MustCompile("[\"'`](/?([a-z0-9][a-z0-9-]*):[a-z][A-Za-z0-9-]*)[\"'`]")

// engineAgents are the agents each engine brings, Claude Code's own among
// them where the compiled note names what stands for them.
var engineAgents = map[string][]string{
	EngineCodex:    {"general-purpose", "Explore", "default", "explorer", "worker"},
	EngineOpenCode: {"general-purpose", "Explore", "general", "explore", "build", "plan"},
}

// engineTools is an agent's tools line as the policy's rewrites leave it for
// engine.
func engineTools(line, engine string, cfg config.Config) string {
	kinds := []string{"agent-tools"}
	rules := cfg.Rewrites
	if engine == EngineCodex {
		kinds, rules = append(kinds, "agent"), append(slices.Clone(cfg.Machine.Rewrites), cfg.Rewrites...)
	}
	for _, kind := range kinds {
		line = rewrite.Configured(rules).Apply(line, rewrite.Context{Engine: engine, Kind: kind})
	}
	return line
}

func offOn(front source.Frontmatter, engine string) bool {
	return engine == EngineCodex && front.Engines.CodexOff() || engine == EngineOpenCode && front.Engines.OpenCodeOff()
}

// unfitModel is why engine has no model for front's alias, "" when it pins its
// own or maps it. A policy that maps no model for engine says nothing about
// which it lacks.
func unfitModel(front source.Frontmatter, engine string, cfg config.Config) string {
	models, pin := cfg.OpenCode.ModelMap, ""
	if engine == EngineCodex {
		models = cfg.Codex.ModelMap
		if front.Engines.Codex != nil {
			pin = front.Engines.Codex.Model
		}
	} else if front.Engines.OpenCode != nil {
		pin = front.Engines.OpenCode.Model
	}
	alias := strings.TrimSpace(front.Model)
	if len(models) == 0 || strings.TrimSpace(pin) != "" || alias == "" || alias == "inherit" || strings.TrimSpace(models[alias]) != "" {
		return ""
	}
	return fmt.Sprintf("model %s has no entry in %s.modelMap", alias, engine)
}

// ProjectAgentFit is every tool and model of a project's own agents that engine
// has neither under its name nor by a note.
func ProjectAgentFit(p *source.Project, cfg config.Config, engine string) []string {
	servers, _, err := p.Servers(filepath.Join(p.Root, ".mcp.json"))
	if err != nil {
		return nil // the render names a .mcp.json that does not read
	}
	var names, problems []string
	for _, server := range servers {
		names = append(names, server.Name)
	}
	for _, agent := range p.Agents {
		if offOn(agent.Front, engine) || source.Unmet(agent.Front.Requires, cfg.Capabilities) != "" || slices.Contains(cfg.Codex.NeverRegister, agent.Name) {
			continue
		}
		for _, why := range enginetools.Unfit(engineTools(agent.Front.Fields["tools"], engine, cfg), cfg.MCP, names) {
			problems = append(problems, fmt.Sprintf("agent-fit %s %s: %s", engine, agent.Path, why))
		}
		if why := unfitModel(agent.Front, engine, cfg); why != "" {
			problems = append(problems, fmt.Sprintf("agent-fit %s %s: %s", engine, agent.Path, why))
		}
	}
	return problems
}

// agentFit gathers the doctor's rows on whether each compiled agent can do on
// its engine what its text orders.
type agentFit struct {
	options DoctorOptions
	cfg     config.Config
	model   source.Project
	plugins []source.EnabledPlugin
	rows    []Row
}

func (f *agentFit) add(level, format string, args ...any) {
	f.rows = append(f.rows, Row{Level: level, Message: "agent-fit " + fmt.Sprintf(format, args...)})
}

// agentFitRows is the closed-world check of the compiled agents: every tool
// mapped, every server configured on the engine, every agent and preloaded
// skill they name there, and no enabled Claude plugin's agents left without
// twins. Sources that do not load are the other rows' to name.
func agentFitRows(options DoctorOptions, cfg config.Config) []Row {
	if len(options.ClaudeConfigDirs) == 0 {
		options.ClaudeConfigDirs = []string{cfg.ClaudeConfigDir}
	}
	if options.CodexHomes == nil {
		options.CodexHomes = []string{filepath.Join(options.Home, ".codex")}
	}
	agentsDir := source.AgentsDirectory(options.Home, options.SourceRepo, cfg)
	model, err := source.LoadMachine(options.Home, agentsDir, source.GeneratedDirectory(options.Home, options.SourceRepo, cfg), machineOptions(&cfg, options.ClaudeConfigDirs))
	if err != nil {
		return nil
	}
	model, _ = filterMachineAgents(model, cfg.Capabilities)
	f := agentFit{options: options, cfg: cfg, model: skipBrokenAgents(model, &cfg)}
	f.unlisted()
	f.engine(EngineCodex, f.codexTexts())
	f.engine(EngineOpenCode, f.openCodeTexts())
	if len(f.rows) == 0 {
		f.add(LevelOK, "agents=%d state=ok", len(f.model.Agents))
	}
	return f.rows
}

// unlisted names each enabled Claude plugin that ships agents and is not in
// machine.plugins, so none has a twin: a failure when a listed plugin comes
// from the same marketplace, else a warning.
func (f *agentFit) unlisted() {
	seen := map[string]bool{}
	listed := map[string]bool{}
	for _, dir := range f.options.ClaudeConfigDirs {
		plugins, err := source.EnabledPlugins(dir)
		if err != nil {
			f.add(LevelWarn, "could not look at every enabled plugin of %s: %v", dir, err)
		}
		f.plugins = append(f.plugins, plugins...)
	}
	for _, plugin := range f.plugins {
		if slices.Contains(f.cfg.Machine.Plugins, plugin.Name) {
			listed[plugin.Marketplace] = true
		}
	}
	for _, plugin := range f.plugins {
		id := plugin.Name + "@" + plugin.Marketplace
		if len(plugin.Agents) == 0 || seen[id] || slices.Contains(f.cfg.Machine.Plugins, plugin.Name) {
			continue
		}
		seen[id] = true
		level := LevelWarn
		if listed[plugin.Marketplace] {
			level = LevelFail
		}
		f.add(level, `plugin %s@%s: its agents %s have no Codex or OpenCode twin hint="add %s to machine.plugins"`, plugin.Name, plugin.Marketplace, strings.Join(plugin.Agents, ","), plugin.Name)
	}
}

func (f *agentFit) codexTexts() map[string]string {
	texts := map[string]string{}
	rosters := codex.MachineRosters(&f.model)
	for _, agent := range f.model.Agents {
		if _, content, err := codex.RenderMachineAgent(agent, f.model.AgentSourceDir, rosters, f.cfg); err == nil && !agent.Front.Engines.CodexOff() {
			texts[agentName(agent)] = content
		}
	}
	return texts
}

func (f *agentFit) openCodeTexts() map[string]string {
	texts := map[string]string{}
	model := f.model
	model.Home = f.options.Home
	artifacts, _ := opencode.Target{}.Render(model, f.cfg)
	for _, a := range artifacts {
		if a.Kept == nil {
			texts[strings.TrimSuffix(filepath.Base(a.Path), ".md")] = string(a.Content)
		}
	}
	return texts
}

// engine checks every agent compiled for engine, texts its compiled files by
// agent name.
func (f *agentFit) engine(engine string, texts map[string]string) {
	needs := map[string][]string{} // MCP server -> the agents naming a tool of it
	for _, agent := range f.model.Agents {
		name := agentName(agent)
		text, compiled := texts[name]
		if !compiled {
			continue
		}
		tools := engineTools(agent.Front.Fields["tools"], engine, f.cfg)
		for _, why := range enginetools.Unfit(tools, f.cfg.MCP, nil) {
			f.add(LevelFail, "%s %s: %s", engine, name, why)
		}
		if why := unfitModel(agent.Front, engine, f.cfg); why != "" {
			f.add(LevelFail, "%s %s: %s", engine, name, why)
		}
		for _, tool := range enginetools.Tools(tools) {
			if server, _, ok := enginetools.Server(tool); ok && slices.Contains(f.cfg.MCP.GlobalServers, server) && !slices.Contains(needs[server], name) {
				needs[server] = append(needs[server], name)
			}
		}
		f.references(engine, name, text, texts)
		for _, skill := range enginetools.Tools(agent.Front.Fields["skills"]) {
			f.preload(engine, name, skill)
		}
	}
	f.servers(engine, needs)
}

// references names each agent the text spawns, and each plugin id it still
// quotes, that engine has no agent, command or skill for.
func (f *agentFit) references(engine, name, text string, texts map[string]string) {
	unknown := map[string]bool{}
	for _, match := range spawnedAgent.FindAllStringSubmatch(text, -1) {
		if _, ok := texts[match[1]]; !ok && !slices.Contains(engineAgents[engine], match[1]) && !f.installed(engine, match[1]) {
			unknown[match[1]] = true
		}
	}
	for _, match := range quotedID.FindAllStringSubmatch(text, -1) {
		if slices.Contains(f.cfg.Machine.Plugins, match[2]) {
			unknown[match[1]] = true
		}
	}
	for _, id := range slices.Sorted(maps.Keys(unknown)) {
		f.add(LevelFail, "%s %s: names %s, which is no agent, command or skill there", engine, name, id)
	}
}

// installed reports whether the operator's own agent of that name stands in
// engine's registry.
func (f *agentFit) installed(engine, name string) bool {
	files := []string{filepath.Join(opencode.MachineAgentsDir(f.options.Home), name+".md")}
	if engine == EngineCodex {
		files = nil
		for _, home := range f.options.CodexHomes {
			files = append(files, filepath.Join(home, "agents", name+".toml"))
		}
	}
	return slices.ContainsFunc(files, func(file string) bool {
		_, err := os.Stat(file) // a dangling link loads nothing
		return err == nil
	})
}

// preload checks that a skill Claude Code loads with the agent has a file on
// engine for the agent to read.
func (f *agentFit) preload(engine, name, skill string) {
	homes := []string{""}
	if engine == EngineCodex {
		homes = f.options.CodexHomes
	}
	for _, home := range homes {
		var looked []string
		found := false
		for _, file := range enginetools.SkillFiles(engine, skill) {
			rest, underCodex := strings.CutPrefix(file, "$CODEX_HOME/")
			path := filepath.Join(home, filepath.FromSlash(rest))
			if !underCodex {
				tail, underHome := strings.CutPrefix(file, "~/")
				if !underHome {
					continue // a project's own file: no project here
				}
				path = filepath.Join(f.options.Home, filepath.FromSlash(tail))
			}
			looked = append(looked, path)
			_, err := os.Stat(path)
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				f.add(LevelFail, "%s %s: could not look for its preloaded skill %s: %v", engine, name, skill, err)
			}
			found = found || err == nil
		}
		if !found {
			f.add(LevelFail, "%s %s: its preloaded skill %s has no twin at %s", engine, name, skill, strings.Join(looked, " or "))
		}
	}
}

// servers names each MCP server agents name that engine does not have: a
// failure when Claude Code has it, a warning when this host has it nowhere.
func (f *agentFit) servers(engine string, needs map[string][]string) {
	if len(needs) == 0 {
		return
	}
	if engine == EngineOpenCode {
		if used, err := ruleInstall(f.options.Home, "").UsesOpenCode(); err == nil && !used {
			return // no OpenCode on this host reads the agents
		}
	}
	claude, err := claudeServers(f.options.Home, f.options.ClaudeConfigDirs, f.plugins)
	if err != nil {
		f.add(LevelWarn, "could not look at every MCP server of Claude Code: %v", err)
	}
	look := func(found serversIn, err error) {
		if err != nil {
			f.add(LevelFail, "%s: could not look for its MCP servers: %v", engine, err)
			return
		}
		for _, server := range slices.Sorted(maps.Keys(needs)) {
			if found.has(server) {
				continue
			}
			level := LevelWarn
			if claude.has(server) {
				level = LevelFail
			}
			f.add(level, `%s: MCP server %s is not in %s; its tools fail in %s hint="install it for this engine, or move it to mcp.claudeOnly"`, engine, server, found.Path, strings.Join(needs[server], ","))
		}
	}
	if engine == EngineOpenCode {
		look(openCodeServers(f.options.Home))
		return
	}
	for _, home := range f.options.CodexHomes {
		look(codexServers(home))
	}
}
