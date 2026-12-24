package machine

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/rezzminator/engine-sync/internal/artifact"
	"github.com/rezzminator/engine-sync/internal/atomicfile"
	"github.com/rezzminator/engine-sync/internal/paths"
	"github.com/rezzminator/engine-sync/internal/ruleproof"
)

func ruleInstall(home, claudeDir string) ruleproof.Install {
	return ruleproof.Install{Home: home, ClaudeDir: claudeDir, Get: paths.Getenv, Now: time.Now}
}

// ruleHooks installs the hook that delivers path-scoped rules into every
// Codex home and OpenCode, or removes it on uninstall. A file engine-sync
// cannot edit costs that engine the hook alone: it keeps its pointers.
func (r *run) ruleHooks() error {
	if r.options.skipRules {
		return nil
	}
	install := ruleInstall(r.options.Home, r.rulesClaudeDir())
	var failed []error
	for _, home := range r.codexHomes() {
		failed = append(failed, r.codexRuleHook(install, home))
	}
	return errors.Join(append(failed, r.openCodeRuleHook(install))...)
}

func (r *run) codexRuleHook(install ruleproof.Install, codexHome string) error {
	path := filepath.Join(codexHome, "hooks.json")
	content, mode, err := readOwnedFile(path)
	var next []byte
	var changed bool
	if err == nil {
		next, changed, err = install.PlanCodex(codexHome, []byte(content), !r.options.Uninstall)
	}
	if err != nil {
		if r.options.Uninstall {
			return fmt.Errorf("remove the rule hook from %s: %w", path, err)
		}
		r.skip("rule hook not installed in " + path + ": " + err.Error())
		return nil
	}
	if changed {
		if err := r.writeRuleHook(path, next, mode, func() error { return install.ForgetCodexTrust(codexHome) }); err != nil {
			return err
		}
	}
	if r.options.Uninstall && !r.options.Plan {
		return install.ForgetCodex(codexHome)
	}
	return nil
}

func (r *run) openCodeRuleHook(install ruleproof.Install) error {
	path := ruleproof.OpenCodeFile(install.Home)
	content, mode, err := readOwnedFile(path)
	if err != nil {
		r.skip("rule hook of OpenCode left as it is: " + err.Error())
		return nil
	}
	if content != "" && !artifact.Claims(content) {
		r.skip(path + " is not engine-sync owned; preserved")
		return nil
	}
	if r.options.Uninstall {
		if content != "" {
			if err := r.writeRuleHook(path, nil, mode, nil); err != nil {
				return err
			}
		}
		if r.options.Plan {
			return nil
		}
		return install.ForgetOpenCode()
	}
	uses, err := install.UsesOpenCode()
	if err != nil {
		return err
	}
	if !uses {
		return nil
	}
	want, err := install.OpenCodePlugin()
	if err != nil || content == string(want) {
		return err
	}
	return r.writeRuleHook(path, want, mode, nil)
}

// writeRuleHook writes next to path, nil removing the file; before runs first,
// in a run that writes.
func (r *run) writeRuleHook(path string, next []byte, mode fs.FileMode, before func() error) error {
	verb := "write "
	if next == nil {
		verb = "delete "
	}
	r.add(VerbChange, verb+path+" (rule hook)", "")
	if r.options.Plan {
		return nil
	}
	if before != nil {
		if err := before(); err != nil {
			return err
		}
	}
	if next != nil {
		return atomicfile.Write(path, next, mode)
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove %s: %w", path, err)
	}
	return nil
}

// ruleHookRow is doctor's word on how path-scoped rules reach one engine.
func ruleHookRow(engine string, hook ruleproof.Verdict) Row {
	if hook.Proven {
		return Row{Level: LevelOK, Message: "global-rules HOOK " + engine + " delivers path-scoped rules"}
	}
	return Row{Level: LevelWarn, Message: "global-rules HOOK " + engine + " is not proven, so AGENTS.md pointers stay: " + hook.Reason}
}

// sparePointers is the row of a file that still names the rules a proven hook
// delivers: nothing is lost, and the next run drops them.
func sparePointers(subject string) Row {
	return Row{Level: LevelWarn, Message: "global-rules " + subject + ` state=POINTERS note="the rule hook delivers what these pointers name" hint="run engine-sync global"`}
}
