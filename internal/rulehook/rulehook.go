package rulehook

import (
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"runtime/debug"
	"strings"
	"time"

	"github.com/rezzminator/engine-sync/internal/config"
	"github.com/rezzminator/engine-sync/internal/machine"
	"github.com/rezzminator/engine-sync/internal/paths"
	"github.com/rezzminator/engine-sync/internal/pluginlog"
	"github.com/rezzminator/engine-sync/internal/ruledelivery"
	"github.com/rezzminator/engine-sync/internal/ruleproof"
	"github.com/rezzminator/engine-sync/internal/runlog"
	"github.com/rezzminator/engine-sync/internal/source"
	"github.com/rezzminator/engine-sync/internal/target/codex"
)

// Usage lists the argument forms: Codex and OpenCode name their directories
// in the installed command, so a run resolves no configuration.
const Usage = "hook claude rules [after] | hook codex rules CODEX_HOME CLAUDE_DIR | hook opencode rules CLAUDE_DIR VERSION | hook omp rules"

// Matches reports whether args, after `hook`, are one of the Usage forms.
func Matches(args []string) bool {
	if len(args) < 2 || args[1] != "rules" {
		return false
	}
	switch args[0] {
	case "claude":
		return len(args) == 2 || len(args) == 3 && args[2] == "after"
	case "omp":
		return len(args) == 2
	case "codex", "opencode":
		return len(args) == 4
	}
	return false
}

// Answer handles one hook payload for args, which Matches accepted. It
// reports nothing but the hook's answer: a failure is a log row, and the tool
// call goes on.
func Answer(args []string, stdin io.Reader, stdout, stderr io.Writer, get paths.Env, home string) {
	report := func(event string, err error) {
		runlog.Record(get, stderr, pluginlog.Row{Level: "error", Event: event, Msg: err.Error(), Where: "internal/rulehook/rulehook.go#Answer", Detail: map[string]any{"engine": args[0]}})
	}
	defer func() {
		if broken := recover(); broken != nil {
			report("rule-hook-panic", fmt.Errorf("%v\n%s", broken, debug.Stack()))
		}
	}()
	if stdin == nil {
		report("rule-payload-unreadable", errors.New("the hook has no input"))
		return
	}
	request := ruledelivery.Request{Engine: args[0], Home: home, State: paths.EngineSyncState(get, home), Report: report}
	switch args[0] {
	case "claude":
		request.ClaudeDir = paths.ClaudeConfigDir(get, home)
		request.SessionRoot = get("CLAUDE_PROJECT_DIR")
	case "codex":
		request.ClaudeDir = args[3]
		request.FirstCall = func() error { return install(get, home, args[3]).RecordCodex(args[2]) }
	case "omp":
		// The extension reads the user's rules there alone.
		request.ClaudeDir = filepath.Join(home, ".claude")
	case "opencode":
		request.ClaudeDir = args[2]
		request.FirstCall = func() error { return install(get, home, args[2]).RecordOpenCode(args[3]) }
	}
	if args[0] == "codex" || args[0] == "opencode" {
		request.Transform = func(rule source.Rule, owner string) (string, error) {
			return compiledBody(get, rule, owner, home, request.ClaudeDir)
		}
	}
	if _, err := io.WriteString(stdout, request.Handle(stdin)); err != nil {
		report("rule-answer-unwritten", fmt.Errorf("write the hook's answer: %w", err))
	}
}

func install(get paths.Env, home, claudeDir string) ruleproof.Install {
	return ruleproof.Install{Home: home, ClaudeDir: claudeDir, Get: get, Now: time.Now}
}

// compiledBody is the rule's body as a compile for Codex and OpenCode writes
// an always-on rule's: command and model names in their spelling.
// shortcut: a nested project's rule gets the commands and policy of its own
// nearest project root alone, until such a rule names a parent's command.
func compiledBody(get paths.Env, rule source.Rule, owner, home, claudeDir string) (string, error) {
	var transform func(body, source string) string
	if owner == "" {
		policy, err := config.LoadConfigLayers("", home)
		if err != nil {
			return "", err
		}
		// `global` resolves a plugin's agents across every targeted config dir,
		// so the delivered body names them as its compiled rules do.
		targets, _, err := config.LoadTargets(get, home)
		if err != nil {
			return "", err
		}
		dirs := []string{claudeDir}
		for _, dir := range targets.ClaudeConfigDirs {
			if dir != claudeDir {
				dirs = append(dirs, dir)
			}
		}
		if transform, _, err = machine.GlobalRuleTransform(home, dirs, policy); err != nil {
			return "", err
		}
	} else {
		root, err := paths.DiscoverRoot(owner, home, "")
		if errors.Is(err, paths.ErrNoProjectRoot) {
			root, err = owner, nil
		}
		if err != nil {
			return "", err
		}
		policy, err := config.LoadConfigLayers(root, home)
		if err != nil {
			return "", err
		}
		var problems []string
		if transform, problems, _ = codex.RuleTransform(filepath.Join(root, ".claude", "commands"), nil, policy); len(problems) != 0 {
			return "", fmt.Errorf("read the /command roster of %s: %s", root, strings.Join(problems, "; "))
		}
	}
	return strings.TrimSpace(transform(rule.Body, rule.Path)), nil
}
