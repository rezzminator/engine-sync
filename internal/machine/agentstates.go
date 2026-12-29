package machine

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/rezzminator/engine-sync/internal/artifact"
	"github.com/rezzminator/engine-sync/internal/config"
	"github.com/rezzminator/engine-sync/internal/diag"
	"github.com/rezzminator/engine-sync/internal/paths"
	reconciler "github.com/rezzminator/engine-sync/internal/reconcile"
	"github.com/rezzminator/engine-sync/internal/source"
	"github.com/rezzminator/engine-sync/internal/target/opencode"
)

// The closed-world states of one declared machine-global agent in one engine
// registry, plus STRAY for an unowned file at an undeclared name.
const (
	StateInstalled = "INSTALLED"
	StateMissing   = string(reconciler.Missing)
	StateStale     = string(reconciler.Stale)
	StateShadowed  = "SHADOWED"
	StateSkipped   = "SKIPPED"
	StateStray     = "STRAY"
	// StateOrphan is a file engine-sync wrote, marked with the installer's
	// managed-by line, that no source produces any more.
	StateOrphan = string(reconciler.Orphan)
	// StateUnreadable is a path that could not be inspected: "could not
	// look", never MISSING's "nothing there"; every other path still classifies.
	StateUnreadable = "UNREADABLE"
)

// The engines a machine-global agent reaches.
const (
	EngineClaude   = "claude"
	EngineCodex    = "codex"
	EngineOpenCode = "opencode"
)

// AgentState is one declared agent's state at one path, or one STRAY file in
// a managed registry. Detail carries what was found when it explains the
// state.
type AgentState struct {
	Engine string `json:"engine"`
	Name   string `json:"name"`
	Path   string `json:"path"`
	State  string `json:"state"`
	Detail string `json:"detail,omitempty"`
}

// Level is the doctor row level of a state: INSTALLED and SKIPPED pass, STRAY
// warns, and every state a run of `engine-sync global` would change fails.
func (s AgentState) Level() string {
	switch s.State {
	case StateInstalled, StateSkipped:
		return LevelOK
	case StateStray:
		return LevelWarn
	}
	return LevelFail
}

// Describe is the one operator-facing line of a state.
func (s AgentState) Describe() string {
	line := fmt.Sprintf("agent %s %s %s %s", s.State, s.Engine, s.Name, s.Path)
	if s.Detail != "" {
		line += " (" + s.Detail + ")"
	}
	switch s.State {
	case StateMissing, StateStale:
		line += ` hint="run engine-sync global"`
	case StateShadowed:
		line += ` hint="move the file aside, or run engine-sync global --adopt"`
	}
	return line
}

// errRenderFailures marks an AgentStates result whose agents loaded but some
// failed to render: the states listed are real, the declared set incomplete.
var errRenderFailures = errors.New("load or render agents")

// AgentStates classifies every declared machine-global agent, original and
// generated agent, closed-world per engine: one state per Claude registry link, per
// Codex role file and per OpenCode agent file, then every STRAY in the Codex
// and OpenCode registries. The Claude registry is shared with hand-installed
// agents, so it reports no STRAY. An owned file at an undeclared name is
// STALE: `engine-sync global` retires it. A path that cannot be inspected is
// UNREADABLE, and every other path still classifies.
func AgentStates(home, sourceRepo string, cfg *config.Config, claudeConfigDirs, codexHomes []string) ([]AgentState, error) {
	if sourceRepo != "" {
		abs, err := filepath.Abs(sourceRepo)
		if err != nil {
			return nil, fmt.Errorf("resolve source repository %q: %w", sourceRepo, err)
		}
		sourceRepo = abs
	}
	if len(claudeConfigDirs) == 0 {
		claudeConfigDirs = []string{cfg.ClaudeConfigDir}
	}
	agentsDir := source.AgentsDirectory(home, sourceRepo, *cfg)
	model, err := source.LoadMachine(home, agentsDir, source.GeneratedDirectory(home, sourceRepo, *cfg), machineOptions(cfg, claudeConfigDirs))
	if err != nil {
		return nil, fmt.Errorf("load machine agents from %s: %w", agentsDir, err)
	}
	sourceRoot, err := filepath.Abs(paths.GlobalSourceRoot(home, sourceRepo, cfg.ClaudeConfigDir))
	if err != nil {
		return nil, fmt.Errorf("resolve global agents source repository %q: %w", sourceRepo, err)
	}
	var states []AgentState
	for _, agent := range model.Agents {
		if missing := source.Unmet(agent.Front.Requires, cfg.Capabilities); missing != "" {
			states = append(states, AgentState{Engine: "all", Name: agentName(agent), Path: agent.Path, State: StateSkipped, Detail: "requires " + missing + " unmet"})
		}
	}
	filtered, _ := filterMachineAgents(model, cfg.Capabilities)
	filtered = skipBrokenAgents(filtered, cfg)
	compiled, err := compileMachineAgents(filtered, cfg)
	if err != nil {
		return nil, err
	}
	if codexHomes == nil {
		codexHomes = []string{filepath.Join(home, ".codex")}
	}
	ownedLinkDirs := []string{agentsDir}
	declaredRoles := map[string]bool{}
	for _, name := range filtered.Failed {
		for _, codexHome := range codexHomes {
			declaredRoles[filepath.Join(codexHome, "agents", name+".toml")] = true // kept, never STALE
		}
	}
	for _, agent := range compiled {
		for _, dir := range agent.claudeDirs(claudeConfigDirs) {
			path := filepath.Join(dir, "agents", filepath.Base(agent.mdSource))
			if same, err := paths.SameEntry(path, agent.mdSource); err != nil {
				states = append(states, unreadableState(EngineClaude, agent.name, path, err))
				continue
			} else if same {
				// The registry is the source directory itself.
				states = append(states, AgentState{Engine: EngineClaude, Name: agent.name, Path: path, State: StateInstalled})
				continue
			}
			state, found, err := reconciler.ClassifyGlobalLink(path, agent.mdSource, filepath.Clean(sourceRoot), reconciler.GlobalLinkFile)
			if err != nil {
				states = append(states, unreadableState(EngineClaude, agent.name, path, err))
				continue
			}
			s := AgentState{Engine: EngineClaude, Name: agent.name, Path: path, Detail: found}
			switch state {
			case reconciler.GlobalLinkCorrect:
				s.State, s.Detail = StateInstalled, ""
				if agent.mdContent != nil {
					same, err := sameGlobalAgentFile(agent.mdSource, agent.mdContent)
					if err != nil {
						s.State, s.Detail = StateUnreadable, err.Error()
					} else if !same {
						s.State, s.Detail = StateStale, "rendered variant "+agent.mdSource+" is not current"
					}
				}
			case reconciler.GlobalLinkMissing:
				s.State = StateMissing
			case reconciler.GlobalLinkConflict:
				s.State = StateShadowed
			default:
				s.State = StateStale
			}
			states = append(states, s)
		}
		if agent.tomlContent == nil {
			continue
		}
		for _, codexHome := range codexHomes {
			path := filepath.Join(codexHome, "agents", agent.name+".toml")
			declaredRoles[path] = true
			state, found, err := reconciler.ClassifyGlobalRole(path, agent.tomlContent, ownedLinkDirs)
			if err != nil {
				states = append(states, unreadableState(EngineCodex, agent.name, path, err))
				continue
			}
			s := AgentState{Engine: EngineCodex, Name: agent.name, Path: path, Detail: found}
			switch state {
			case reconciler.GlobalRoleCurrent:
				s.State = StateInstalled
			case reconciler.GlobalRoleMissing:
				s.State = StateMissing
			case reconciler.GlobalRoleForeign:
				s.State = StateShadowed
			default:
				s.State = StateStale
			}
			states = append(states, s)
		}
	}
	for _, codexHome := range codexHomes {
		states = append(states, registryStrays(EngineCodex, filepath.Join(codexHome, "agents"), ".toml", declaredRoles, ownedLinkDirs)...)
	}
	filtered.Home = home
	rendered, diagnostics := opencode.Target{}.Render(filtered, *cfg)
	renderFailures := append([]string(nil), filtered.Problems...)
	for _, d := range diagnostics {
		if d.Severity == diag.Error {
			renderFailures = append(renderFailures, d.Message)
		}
	}
	declaredOpenCode := map[string]bool{}
	for _, a := range rendered {
		declaredOpenCode[a.Path] = true
		if a.Kept != nil {
			continue // an agent skipped for an error: its copy is kept as it is
		}
		name := strings.TrimSuffix(filepath.Base(a.Path), ".md")
		state, err := classifyOwnedFile(a.Path, a.Content)
		if err != nil {
			states = append(states, unreadableState(EngineOpenCode, name, a.Path, err))
			continue
		}
		states = append(states, AgentState{Engine: EngineOpenCode, Name: name, Path: a.Path, State: state})
	}
	if len(renderFailures) > 0 {
		// The declared set is unknown, so no owned file is called STALE.
		return states, fmt.Errorf("%w: %s", errRenderFailures, strings.Join(renderFailures, "; "))
	}
	return append(states, registryStrays(EngineOpenCode, opencode.MachineAgentsDir(home), ".md", declaredOpenCode, nil)...), nil
}

// unreadableState is one path that could not be inspected, err naming why.
func unreadableState(engine, name, path string, err error) AgentState {
	return AgentState{Engine: engine, Name: name, Path: path, State: StateUnreadable, Detail: err.Error()}
}

// classifyOwnedFile is one generated regular file's state: absent is
// MISSING, the exact bytes are INSTALLED, any other marker-owned file is
// STALE, and anything else at the path is SHADOWED.
func classifyOwnedFile(path string, want []byte) (string, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return StateMissing, nil
	}
	if err != nil {
		return "", fmt.Errorf("inspect %s: %w", path, err)
	}
	if !info.Mode().IsRegular() {
		return StateShadowed, nil
	}
	found, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read %s: %w", path, err)
	}
	switch {
	case bytes.Equal(found, want):
		return StateInstalled, nil
	case artifact.Claims(string(found)):
		return StateStale, nil
	}
	return StateShadowed, nil
}

// registryStrays walks one managed registry for files at undeclared names:
// an owned one (a marker-carrying file, or a link into ownedLinkDirs) is
// STALE, or an ORPHAN when its file carries a managed-by line; anything else
// is a STRAY warning. An absent registry has none; an unreadable one is one
// UNREADABLE state, never an empty registry, and an entry that cannot be
// inspected is UNREADABLE while the others still classify.
func registryStrays(engine, registry, suffix string, declared map[string]bool, ownedLinkDirs []string) []AgentState {
	entries, err := os.ReadDir(registry)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return []AgentState{unreadableState(engine, "registry", registry, err)}
	}
	var states []AgentState
	for _, entry := range entries {
		path := filepath.Join(registry, entry.Name())
		if !strings.HasSuffix(entry.Name(), suffix) || declared[path] {
			continue
		}
		name := strings.TrimSuffix(entry.Name(), suffix)
		info, err := os.Lstat(path)
		if err != nil {
			states = append(states, unreadableState(engine, name, path, err))
			continue
		}
		owned := false
		managedBy := ""
		switch {
		case info.Mode()&os.ModeSymlink != 0:
			target, err := os.Readlink(path)
			if err != nil {
				states = append(states, unreadableState(engine, name, path, err))
				continue
			}
			if !filepath.IsAbs(target) {
				target = filepath.Join(registry, target)
			}
			for _, dir := range ownedLinkDirs {
				owned = owned || within(filepath.Clean(target), dir)
			}
		case info.Mode().IsRegular():
			content, err := os.ReadFile(path)
			if err != nil {
				states = append(states, unreadableState(engine, name, path, err))
				continue
			}
			owned = artifact.Claims(string(content))
			managedBy, _ = artifact.ManagedBy(string(content))
		}
		s := AgentState{Engine: engine, Name: name, Path: path, State: StateStray}
		switch {
		case owned && managedBy != "":
			s.State, s.Detail = StateOrphan, "managed-by "+managedBy
		case owned:
			s.State, s.Detail = StateStale, "owned, no longer declared"
		}
		states = append(states, s)
	}
	sort.SliceStable(states, func(i, j int) bool { return states[i].Path < states[j].Path })
	return states
}

// CheckSourceDeclarations validates the machine-global agents a project carries
// in {root}/{machine.sourceAgentsDir}, its declarations included: every
// source and every rendered agent must parse,
// validate and compile, and each agent whose requires the capabilities do
// not meet is a SKIPPED warning. Each agent global would skip as broken is a
// problem with global's message: both run skipBrokenAgents. A project whose
// directory holds no from: source has nothing to render and
// reports nothing. A failed render is a problem, never an absent agent.
func CheckSourceDeclarations(root, home string, cfg config.Config) (problems, warnings []string) {
	// Resolve the project root before joining its configured agents directory.
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return []string{fmt.Sprintf("resolve project root %q: %v", root, err)}, nil
	}
	agentsDir := filepath.Join(absRoot, filepath.FromSlash(cfg.Machine.SourceAgentsDir))
	// The roster global installs into: a source inside any of its agents
	// directories is the collision global names.
	// A targets file that does not load is a problem, and the declarations
	// are still validated against the policy's one config dir.
	claudeConfigDirs := []string{cfg.ClaudeConfigDir}
	targets, found, err := config.LoadTargets(paths.Getenv, home)
	if err != nil {
		problems = append(problems, err.Error())
	} else if found && len(targets.ClaudeConfigDirs) != 0 {
		claudeConfigDirs = targets.ClaudeConfigDirs
	}
	model, err := source.LoadMachine(home, agentsDir, source.GeneratedDirectory(home, absRoot, cfg), source.MachineOptions{MarkerDir: cfg.Machine.AgentMarkerDir, ClaudeConfigDirs: claudeConfigDirs})
	if err != nil {
		return append(problems, err.Error()), nil
	}
	if !model.Declares {
		return problems, nil
	}
	problems = append(problems, model.Problems...)
	for _, agent := range model.Agents {
		p, w := source.ValidateAgent(agent.Path, agent.Front, cfg.Agents.PassthroughKeys, agent.Generated)
		problems = append(problems, p...)
		warnings = append(warnings, w...)
	}
	filtered, skipped := filterMachineAgents(model, cfg.Capabilities)
	warnings = append(warnings, skipped...)
	checked := skipBrokenAgents(filtered, &cfg)
	problems = append(problems, checked.Problems[len(filtered.Problems):]...)
	return problems, warnings
}

// retireOwnedEntries retires every engine-sync-owned entry of a directory the
// user shares, leaving each unowned entry and the directory itself in place.
func (r *run) retireOwnedEntries(dir, reason string) error {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read %s: %w", dir, err)
	}
	for _, entry := range entries {
		path := filepath.Join(dir, entry.Name())
		owned, err := reconciler.Claimable(path, nil)
		if err != nil {
			return fmt.Errorf("inspect %s: %w", path, err)
		}
		if !owned {
			continue
		}
		if err := r.retire(path, reason); err != nil {
			return err
		}
	}
	return nil
}

// machineOptions is what every machine-agent load of cfg passes
// source.LoadMachine.
func machineOptions(cfg *config.Config, claudeConfigDirs []string) source.MachineOptions {
	return source.MachineOptions{MarkerDir: cfg.Machine.AgentMarkerDir, ClaudeConfigDirs: claudeConfigDirs, Plugins: cfg.Machine.Plugins, CommandDir: filepath.Join(cfg.ClaudeConfigDir, "commands")}
}

// claudeDirs is the Claude config dirs of dirs owed a registry link to the
// agent: none for a plugin agent, which Claude loads natively.
func (agent compiledAgent) claudeDirs(dirs []string) []string {
	if agent.plugin {
		return nil
	}
	return dirs
}
