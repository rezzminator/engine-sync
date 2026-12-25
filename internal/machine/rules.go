package machine

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/rezzminator/engine-sync/internal/artifact"
	"github.com/rezzminator/engine-sync/internal/atomicfile"
	"github.com/rezzminator/engine-sync/internal/config"
	"github.com/rezzminator/engine-sync/internal/paths"
	reconciler "github.com/rezzminator/engine-sync/internal/reconcile"
	"github.com/rezzminator/engine-sync/internal/rewrite"
	"github.com/rezzminator/engine-sync/internal/ruleproof"
	"github.com/rezzminator/engine-sync/internal/source"
	"github.com/rezzminator/engine-sync/internal/target/codex"
)

// globalRulesBudget is the always-on set's size past which doctor warns: every
// agent of every project pays it. 13 KiB holds the always-on rules plus the
// read-on-match pointers: a plugin's path-scoped rules on every engine, the
// user's where the hook is not proven.
const globalRulesBudget = 13 << 10

// openCodeInstructionsKey is the global OpenCode config's array of extra
// instruction files.
const openCodeInstructionsKey = "instructions"

// globalRules is the always-on set of one Claude rules directory and of the
// listed plugins' rules folders, compiled.
type globalRules struct {
	Dir   string
	Label string // the directory as the compiled text names it
	codex.RuleSet
	// Warnings name the command links the /command roster skipped.
	Warnings []string
}

func openCodeConfigPath(home string) string {
	return filepath.Join(home, ".config", "opencode", "opencode.jsonc")
}

func compiledRulesFile(home string) string {
	return filepath.Join(paths.EngineSyncHome(paths.Getenv, home), "rules", "global-always-on.md")
}

func instructionReceiptPath(home string) string {
	return filepath.Join(paths.EngineSyncState(paths.Getenv, home), "opencode-instructions.json")
}

// loadGlobalRules reads every rule under {configDirs[0]}/rules, then each
// machine.plugins root's rules/*.md, the root resolved across configDirs. An
// absent directory holds no rules; one that cannot be read, or a plugin whose
// root cannot be looked up, is an error, never an empty set. A rule that
// cannot be read is a RULE-UNREADABLE row, skipped as a rule that does not
// parse is, and every other rule still compiles.
func loadGlobalRules(home string, configDirs []string, policy config.Config) (globalRules, error) {
	claudeDir := configDirs[0]
	set := globalRules{Dir: filepath.Join(claudeDir, "rules")}
	set.Label = homeRelative(home, set.Dir)
	rules, err := source.Rules(set.Dir, paths.ReadRegular)
	if err != nil {
		return globalRules{}, err
	}
	plugin, err := pluginRules(home, configDirs, policy.Machine.Plugins)
	if err != nil {
		return globalRules{}, err
	}
	transform, warnings, err := GlobalRuleTransform(home, configDirs, policy)
	if err != nil {
		return globalRules{}, err
	}
	set.Warnings = warnings
	set.RuleSet = codex.CompileRules(mergeRules(rules, plugin), set.Label, transform)
	return set, nil
}

// homeRelative is path as compiled text names it: "~/…" below home.
func homeRelative(home, path string) string {
	if rel, err := filepath.Rel(home, path); err == nil && !strings.HasPrefix(rel, "..") {
		return "~/" + filepath.ToSlash(rel)
	}
	return path
}

// pluginRules are the listed plugins' rules in the list's order, then by file
// name, each labelled "{plugin}/rules/{file}". A plugin no config dir
// resolves has none, as it has no twins; the agents step warns of it. One that
// could not be looked up and no dir resolves is an error, never "none".
func pluginRules(home string, configDirs, names []string) ([]source.Rule, error) {
	resolved, failed, _ := source.ResolvePlugins(names, configDirs)
	for _, failure := range failed {
		if !slices.ContainsFunc(resolved, func(p source.Plugin) bool { return p.Name == failure.Plugin }) {
			return nil, errors.New(failure.Problem)
		}
	}
	var all []source.Rule
	for _, plugin := range resolved {
		rules, err := source.PluginRules(plugin.Root, paths.ReadRegular)
		if err != nil {
			return nil, fmt.Errorf("plugin %s: %w", plugin.Name, err)
		}
		for _, rule := range rules {
			rule.Label = plugin.Name + "/rules/" + rule.Rel
			rule.ReadAt, rule.Unhooked = homeRelative(home, rule.Path), true
			rule.Body = rewrite.PluginRootIn(rule.Body, plugin.Root)
			all = append(all, rule)
		}
	}
	return all, nil
}

// mergeRules puts the plugin rules after the user's. A user rule that is the
// same file as a plugin rule (a link to it) compiles once, as the plugin's;
// the rule hook reads it from the user's folder, so it counts as hooked.
func mergeRules(user, plugin []source.Rule) []source.Rule {
	linked := map[int]bool{}
	for i := range plugin {
		info, err := os.Stat(plugin[i].Path)
		if err != nil {
			continue // its read already names it
		}
		for j, rule := range user {
			if other, err := os.Stat(rule.Path); err == nil && os.SameFile(info, other) {
				linked[j], plugin[i].Unhooked = true, false
			}
		}
	}
	var merged []source.Rule
	for j, rule := range user {
		if !linked[j] {
			merged = append(merged, rule)
		}
	}
	return append(merged, plugin...)
}

// GlobalRuleTransform is the transform a machine-global rule's body gets for
// Codex and OpenCode: the /commands of configDirs[0] and the plugin agents
// resolved across configDirs; warnings name the command links its roster
// skipped.
func GlobalRuleTransform(home string, configDirs []string, policy config.Config) (transform func(body, source string) string, warnings []string, err error) {
	// The plugin agent roster the agent and command twins use, so a rule names
	// "flights:lander" by its Codex role "flights-lander" too.
	roster := source.LoadMachineCommands(home, home, false, configDirs, policy).AgentRoster
	transform, problems, warnings := codex.RuleTransform(filepath.Join(configDirs[0], "commands"), roster, policy)
	if len(problems) != 0 {
		return nil, nil, fmt.Errorf("read the /command roster for rules: %s", strings.Join(problems, "; "))
	}
	return transform, warnings, nil
}

func (r *run) rulesClaudeDir() string {
	return r.claudeConfigDirs()[0]
}

// globalRules compiles the always-on global rules into every Codex home's
// AGENTS.md block and the OpenCode instructions entry; uninstall removes
// both and reads no rule.
func (r *run) globalRules() error {
	if r.options.skipRules {
		return nil
	}
	var set globalRules
	if !r.options.Uninstall {
		var err error
		if set, err = loadGlobalRules(r.options.Home, r.claudeConfigDirs(), r.policy); err != nil {
			return fmt.Errorf("global rules: %w", err)
		}
		for _, broken := range set.Broken {
			r.skip(broken + " — rule skipped")
		}
		for _, warning := range set.Warnings {
			r.skip("global rules /command roster: " + warning)
		}
	}
	return errors.Join(r.codexRules(set), r.openCodeRules(set))
}

func rulesBlock(body string) string {
	if body == "" {
		return ""
	}
	return artifact.RulesBegin + "\n" + body + artifact.RulesEnd + "\n"
}

func (r *run) codexRules(set globalRules) error {
	install := ruleInstall(r.options.Home, r.rulesClaudeDir())
	var failed []error
	for _, home := range r.codexHomes() {
		block := rulesBlock(set.For(install.Codex(home)))
		path := filepath.Join(home, "AGENTS.md")
		content, mode, err := readOwnedFile(path)
		if err != nil {
			failed = append(failed, err)
			continue
		}
		next, err := spliceRulesBlock(content, block)
		if err != nil {
			failed = append(failed, fmt.Errorf("%s: %w", path, err))
			continue
		}
		if next == content {
			continue
		}
		if next == "" {
			r.add(VerbChange, "delete "+path+" (global rules block, all it held)", "")
			if !r.options.Plan {
				if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
					failed = append(failed, fmt.Errorf("remove %s: %w", path, err))
				}
			}
			continue
		}
		r.add(VerbChange, "write "+path+" (global rules block)", "")
		if !r.options.Plan {
			if err := atomicfile.Write(path, []byte(next), mode); err != nil {
				failed = append(failed, err)
			}
		}
	}
	return errors.Join(failed...)
}

// readOwnedFile reads a file engine-sync edits a part of: absent is empty
// with mode 0644; a link or special file is refused, never replaced.
func readOwnedFile(path string) (string, fs.FileMode, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", 0o644, nil
	}
	if err != nil {
		return "", 0, fmt.Errorf("inspect %s: %w", path, err)
	}
	if !info.Mode().IsRegular() {
		return "", 0, fmt.Errorf("%s is not a regular file; preserved", path)
	}
	raw, err := paths.ReadRegular(path)
	if err != nil {
		return "", 0, fmt.Errorf("read %s: %w", path, err)
	}
	return string(raw), info.Mode().Perm(), nil
}

// spliceRulesBlock replaces the owned block of content with block, appends it
// when content has none, and removes it when block is empty. The append puts
// one "\n" before the block: a blank line after a file ending in a newline,
// the line end of one that does not. Removing a block that ends the file
// takes that one "\n" back, so append then remove returns the original bytes;
// a block with text after it is cut out alone. Text outside the fence is kept
// byte for byte; a fence that is not exactly one BEGIN before one END is
// refused.
func spliceRulesBlock(content, block string) (string, error) {
	begins, ends := strings.Count(content, artifact.RulesBegin), strings.Count(content, artifact.RulesEnd)
	if begins == 0 && ends == 0 {
		switch {
		case block == "":
			return content, nil
		case content == "":
			return block, nil
		}
		return content + "\n" + block, nil
	}
	start, stop := strings.Index(content, artifact.RulesBegin), strings.Index(content, artifact.RulesEnd)
	if begins != 1 || ends != 1 || stop < start {
		return "", fmt.Errorf("the engine-sync rules fence is not one BEGIN line before one END line; preserved")
	}
	end := stop + len(artifact.RulesEnd)
	switch {
	case strings.HasPrefix(content[end:], "\r\n"):
		end += 2
	case strings.HasPrefix(content[end:], "\n"):
		end++
	}
	before := content[:start]
	if block == "" && end == len(content) && strings.HasSuffix(before, "\n") {
		before = before[:len(before)-1]
	}
	return before + block + content[end:], nil
}

// rulesRows are doctor's global-rules rows: the source set, each Codex home's
// block and the OpenCode file and entry. A rules directory that cannot be
// read is one ERROR row and nothing is compared, never "no rules".
func rulesRows(options DoctorOptions) []Row {
	cfg := options.Config
	if cfg == nil {
		resolved, err := config.LoadConfigLayers("", options.Home)
		if err != nil {
			return []Row{{Level: LevelFail, Message: "global-rules NOT CHECKED — the config did not load: " + err.Error()}}
		}
		cfg = &resolved
	}
	claudeDir := cfg.ClaudeConfigDir
	if len(options.ClaudeConfigDirs) != 0 {
		claudeDir = options.ClaudeConfigDirs[0]
	} else if options.ClaudeConfigDir != "" {
		claudeDir = options.ClaudeConfigDir
	}
	configDirs := options.ClaudeConfigDirs
	if len(configDirs) == 0 {
		configDirs = []string{claudeDir}
	}
	set, err := loadGlobalRules(options.Home, configDirs, *cfg)
	if err != nil {
		return []Row{{Level: LevelFail, Message: "global-rules ERROR " + err.Error() + " — no rule compiled or checked"}}
	}
	rows := []Row{{Level: LevelOK, Message: fmt.Sprintf("global-rules source=%s always-on bytes=%d", set.Dir, len(set.Body))}}
	for _, broken := range set.Broken {
		rows = append(rows, Row{Level: LevelFail, Message: broken})
	}
	for _, warning := range set.Warnings {
		rows = append(rows, Row{Level: LevelWarn, Message: "global-rules /command roster: " + warning})
	}
	for _, scoped := range set.Scoped {
		rows = append(rows, Row{Level: LevelOK, Message: "global-rules PATH-SCOPED " + scoped + ` delivered to Codex and OpenCode by the rule hook where its HOOK row says so, as a read-on-match pointer elsewhere`})
	}
	for _, pointed := range set.Pointed {
		rows = append(rows, Row{Level: LevelOK, Message: "global-rules PATH-SCOPED " + pointed + " delivered to Codex and OpenCode as a read-on-match pointer: the rule hook reads no plugin rule"})
	}
	for _, targeted := range set.Targeted {
		rows = append(rows, Row{Level: LevelOK, Message: "global-rules VISIBLE-TO " + targeted + ` delivered to every Codex and OpenCode loop note="visible-to narrows a rule on Claude Code only; Codex and OpenCode have no per-loop delivery"`})
	}
	codexHomes := options.CodexHomes
	if codexHomes == nil {
		codexHomes = []string{filepath.Join(options.Home, ".codex")}
	}
	install, largest := ruleInstall(options.Home, claudeDir), 0
	for _, home := range codexHomes {
		hook := install.Codex(home)
		rows = append(rows, ruleHookRow("codex "+home, hook), codexRulesRow(home, set, hook))
		largest = max(largest, len(set.For(hook)))
	}
	switch uses, err := install.UsesOpenCode(); {
	case err != nil:
		rows = append(rows, ruleHookRow("opencode", ruleproof.Verdict{Reason: err.Error()}))
	case uses:
		rows = append(rows, ruleHookRow("opencode", install.OpenCode()))
	}
	hook := install.OpenCode()
	rows = append(rows, openCodeRulesRows(options.Home, set, hook)...)
	if largest = max(largest, len(set.For(hook))); largest > globalRulesBudget {
		rows = append(rows, Row{Level: LevelWarn, Message: fmt.Sprintf("GLOBAL-BUDGET %d > %d bytes of always-on global rules, paid by every agent of every project", largest, globalRulesBudget)})
	}
	return rows
}

func rulesRow(state reconciler.State, subject string) Row {
	if state == "ok" {
		return Row{Level: LevelOK, Message: "global-rules " + subject + " state=ok"}
	}
	return Row{Level: LevelFail, Message: "global-rules " + subject + " state=" + string(state) + ` hint="run engine-sync global"`}
}

func codexRulesRow(home string, set globalRules, hook ruleproof.Verdict) Row {
	block := rulesBlock(set.For(hook))
	path := filepath.Join(home, "AGENTS.md")
	subject := "codex " + path
	content, _, err := readOwnedFile(path)
	if err != nil {
		return Row{Level: LevelFail, Message: "global-rules ERROR " + subject + ": " + err.Error()}
	}
	next, err := spliceRulesBlock(content, block)
	if err != nil {
		return Row{Level: LevelFail, Message: "global-rules ERROR " + subject + ": " + err.Error()}
	}
	if block != "" {
		override := filepath.Join(home, "AGENTS.override.md")
		if _, err := os.Lstat(override); err == nil {
			return Row{Level: LevelFail, Message: "global-rules " + subject + " state=SHADOWED" + ` note="Codex reads ` + override + ` instead"`}
		} else if !errors.Is(err, fs.ErrNotExist) {
			return Row{Level: LevelFail, Message: "global-rules ERROR " + subject + ": inspect " + override + ": " + err.Error()}
		}
	}
	switch {
	case next == content:
		return rulesRow("ok", subject)
	case hook.Proven && set.Body != "" && strings.Contains(content, rulesBlock(set.Body)):
		return sparePointers(subject)
	case block != "" && !strings.Contains(content, artifact.RulesBegin):
		return rulesRow(reconciler.Missing, subject)
	default:
		return rulesRow(reconciler.Stale, subject)
	}
}

func openCodeRulesRows(home string, set globalRules, hook ruleproof.Verdict) []Row {
	compiled := compiledRulesFile(home)
	want := compiledRules(set, hook)
	var rows []Row
	current, _, err := readOwnedFile(compiled)
	switch {
	case err != nil:
		rows = append(rows, Row{Level: LevelFail, Message: "global-rules ERROR opencode " + err.Error()})
	case current == want:
		rows = append(rows, rulesRow("ok", "opencode "+compiled))
	case hook.Proven && current == compiledRules(set, ruleproof.Verdict{}):
		rows = append(rows, sparePointers("opencode "+compiled))
	case current == "":
		rows = append(rows, rulesRow(reconciler.Missing, "opencode "+compiled))
	default:
		rows = append(rows, rulesRow(reconciler.Stale, "opencode "+compiled))
	}
	plan, err := planInstructions(home, compiled, want != "")
	subject := "opencode instructions entry " + plan.Config
	switch {
	case err != nil:
		rows = append(rows, Row{Level: LevelFail, Message: "global-rules ERROR " + subject + ": " + err.Error()})
	case slices.Equal(plan.Entries, plan.Next):
		rows = append(rows, rulesRow("ok", subject))
	case want != "" && !slices.Contains(plan.Entries, compiled):
		rows = append(rows, rulesRow(reconciler.Missing, subject))
	default:
		rows = append(rows, rulesRow(reconciler.Stale, subject))
	}
	return rows
}
