package machine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rezzminator/engine-sync/internal/ruleproof"
)

const otherHooks = "{\n  \"hooks\": {\n    \"Stop\": [\n      {\n        \"hooks\": [\n          {\n            \"command\": \"other\",\n            \"type\": \"command\"\n          }\n        ]\n      }\n    ]\n  }\n}\n"

// The rule hook lands beside another tool's entries, a second run writes
// nothing, and uninstall takes out engine-sync's alone.
func TestRuleHooksInstallAndUninstall(t *testing.T) {
	home, codexHome := rulesFixture(t)
	hooks, plugin := filepath.Join(codexHome, "hooks.json"), ruleproof.OpenCodeFile(home)
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, "data"))
	t.Setenv("PATH", "")
	writeMachineFixture(t, hooks, otherHooks)
	runRules(t, home, codexHome, false, false)
	want, _, err := ruleInstall(home, filepath.Join(home, ".claude")).PlanCodex(codexHome, []byte(otherHooks), true)
	if err != nil {
		t.Fatal(err)
	}
	if got := readFixture(t, hooks); got != string(want) || got == otherHooks {
		t.Fatalf("hooks.json:\n%s\nwant:\n%s", got, want)
	}
	if _, err := os.Lstat(plugin); !os.IsNotExist(err) {
		t.Fatalf("a machine without OpenCode got %s: %v", plugin, err)
	}
	if rows := rulesRowsOf(t, home, codexHome); hasRow(rows, LevelWarn, "HOOK opencode") ||
		!hasRow(rows, LevelWarn, "global-rules HOOK codex "+codexHome+" is not proven, so AGENTS.md pointers stay: the hook's program ") {
		t.Fatalf("doctor's hook rows: %v", rows)
	}

	writeMachineFixture(t, filepath.Join(home, "data", "opencode", "auth"), "")
	runRules(t, home, codexHome, false, false)
	if got := readFixture(t, plugin); !strings.Contains(got, "\nexport const EngineSyncRules = ") {
		t.Fatalf("OpenCode's hook:\n%s", got)
	}
	if !hasRow(rulesRowsOf(t, home, codexHome), LevelWarn, "HOOK opencode is not proven") {
		t.Fatal("doctor names no OpenCode hook")
	}
	for _, event := range runRules(t, home, codexHome, false, false).Events {
		if strings.Contains(event.Message, "rule hook") {
			t.Errorf("an unchanged run wrote: %v", event)
		}
	}

	runRules(t, home, codexHome, false, true)
	if got := readFixture(t, hooks); got != otherHooks {
		t.Errorf("uninstall left hooks.json:\n%s", got)
	}
	if _, err := os.Lstat(plugin); !os.IsNotExist(err) {
		t.Errorf("uninstall left %s: %v", plugin, err)
	}
}

// A file engine-sync cannot edit costs its engine the hook, never the run.
func TestRuleHooksLeaveWhatTheyCannotEdit(t *testing.T) {
	home, codexHome := rulesFixture(t)
	hooks, plugin := filepath.Join(codexHome, "hooks.json"), ruleproof.OpenCodeFile(home)
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, "data"))
	writeMachineFixture(t, filepath.Join(home, "data", "opencode", "auth"), "")
	writeMachineFixture(t, hooks, "{broken")
	writeMachineFixture(t, plugin, "hand-written\n")
	report := runRules(t, home, codexHome, false, false)
	for _, want := range []string{"rule hook not installed in " + hooks + ": ", plugin + " is not engine-sync owned; preserved"} {
		named := false
		for _, event := range report.Events {
			named = named || event.Verb == VerbSkip && strings.HasPrefix(event.Message, want)
		}
		if !named {
			t.Errorf("no skip row starts %q: %v", want, report.Events)
		}
	}
	if got := readFixture(t, hooks) + readFixture(t, plugin); got != "{brokenhand-written\n" {
		t.Errorf("the files changed: %q", got)
	}
	if got := readFixture(t, filepath.Join(codexHome, "AGENTS.md")); !strings.Contains(got, wantRulesBody()) {
		t.Errorf("the pointers are gone from AGENTS.md:\n%s", got)
	}
}
