package ruleproof

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const foreignHooks = `{
  "hooks": {
    "PreToolUse": [
      {
        "hooks": [
          {
            "command": "/opt/other/tool & <x>",
            "type": "command"
          }
        ]
      }
    ]
  },
  "note": 12345678901234567890
}
`

func TestPlanCodexKeepsEveryOtherEntryInPlace(t *testing.T) {
	i, codexHome := installed(t)
	next, changed, err := i.PlanCodex(codexHome, []byte(foreignHooks), true)
	must(t, err)
	var document struct {
		Hooks map[string][]struct {
			Matcher string
			Hooks   []struct {
				Type, Command string
				Timeout       int
			}
		}
	}
	must(t, json.Unmarshal(next, &document))
	run := fmt.Sprintf("'%s/.local/share/engine-sync/bin/engine-sync' hook codex rules '%s' '%s/.claude'; exit 0", i.Home, codexHome, i.Home)
	got := ""
	for _, event := range []string{"SessionStart", "PreToolUse", "PostToolUse", "PostCompact"} {
		for _, group := range document.Hooks[event] {
			got += fmt.Sprintf("%s|%s|%s|%s|%d\n", event, group.Matcher, group.Hooks[0].Type, group.Hooks[0].Command, group.Hooks[0].Timeout)
		}
	}
	want := "SessionStart||command|" + run + "|10\n" +
		"PreToolUse||command|/opt/other/tool & <x>|0\n" +
		"PreToolUse|Bash|apply_patch|command|" + run + "|10\n" +
		"PostToolUse|Bash|apply_patch|command|" + `[ -z "$(ls -A '` + i.Home + `/.local/state/engine-sync/rules/waiting' 2>/dev/null)" ] || ` + run + "|10\n" +
		"PostCompact||command|" + run + "|10\n"
	if !changed || got != want {
		t.Fatalf("changed %v, entries\n%swant\n%s", changed, got, want)
	}
	if _, changed, err := i.PlanCodex(codexHome, next, true); changed || err != nil {
		t.Fatalf("a second plan changes the file again: %v %v", changed, err)
	}
	i.ClaudeDir = "/moved"
	moved, changed, err := i.PlanCodex(codexHome, next, true)
	if must(t, err); !changed || strings.Count(string(moved), "'/moved'") != 4 || strings.Count(string(moved), ownedCommand) != 4 {
		t.Fatalf("a changed entry is not replaced in place:\n%s", moved)
	}
	back, changed, err := i.PlanCodex(codexHome, moved, false)
	if must(t, err); !changed || string(back) != foreignHooks {
		t.Fatalf("after removal:\n%s\nwant\n%s", back, foreignHooks)
	}
	alone, _, err := i.PlanCodex(codexHome, nil, true)
	must(t, err)
	if none, changed, err := i.PlanCodex(codexHome, alone, false); err != nil || !changed || none != nil {
		t.Fatalf("a file holding only the hook leaves %q, %v", none, err)
	}
	for _, broken := range []string{"{", `{"hooks":[]}`, `{"hooks":{"PreToolUse":{}}}`} {
		if _, changed, err := i.PlanCodex(codexHome, []byte(broken), true); err == nil || changed {
			t.Errorf("%s: planned over, want an error", broken)
		}
	}
}

// trust writes config.toml as Codex does once the user trusted the entries.
func trust(t *testing.T, codexHome, hash, extra string) {
	t.Helper()
	config := extra + "\n"
	for _, key := range []string{"session_start:0", "pre_tool_use:0", "post_tool_use:0", "post_compact:0"} {
		config += fmt.Sprintf("[hooks.state.%q]\ntrusted_hash = %q\n", codexHome+"/hooks.json:"+key+":0", hash+key)
	}
	putProofFile(t, filepath.Join(codexHome, "config.toml"), config, 0o600)
}

func wire(t *testing.T, i Install, codexHome string) {
	t.Helper()
	file := filepath.Join(codexHome, "hooks.json")
	current, err := os.ReadFile(file)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	next, _, err := i.PlanCodex(codexHome, current, true)
	must(t, err)
	must(t, i.ForgetCodexTrust(codexHome))
	putProofFile(t, file, string(next), 0o600)
}

func TestCodexIsProvenOnlyWhileItsHookRuns(t *testing.T) {
	i, codexHome := installed(t)
	first := i.ClaudeDir
	expect := func(step, want string) {
		t.Helper()
		if got := i.Codex(codexHome); got.Reason != want || got.Proven != (want == "") {
			t.Fatalf("%s: proven %v, %q; want %q", step, got.Proven, got.Reason, want)
		}
	}
	const notRun = "the hook has not run yet; start one session and make one tool call"
	const rerun = "the hook has not run since it last changed; start one session and make one tool call"
	const untrusted = "the SessionStart hook is not trusted; open Codex and trust it under /hooks"
	expect("nothing", "the hook is not installed; run engine-sync global")
	wire(t, i, codexHome)
	expect("installed", untrusted)
	must(t, i.RecordCodex(codexHome))
	expect("ran without trust", untrusted)
	trust(t, codexHome, "one-", "")
	expect("trusted since", rerun)
	must(t, i.RecordCodex(codexHome))
	expect("ran", "")

	i.ClaudeDir = "/moved"
	wire(t, i, codexHome)
	expect("entries changed", untrusted)
	must(t, i.RecordCodex(codexHome))
	expect("the old trust proves nothing", untrusted)
	trust(t, codexHome, "two-", "")
	must(t, i.RecordCodex(codexHome))
	expect("trusted and ran again", "")

	// Only the entry that changed loses its trust.
	file := filepath.Join(codexHome, "hooks.json")
	current, err := os.ReadFile(file)
	must(t, err)
	putProofFile(t, file, strings.Replace(string(current), "Bash|apply_patch", "Bash", 1), 0o600)
	wire(t, i, codexHome)
	expect("one entry restored", "the PostToolUse hook is not trusted; open Codex and trust it under /hooks")

	// The first entries back: the trust they were given proves them again.
	i.ClaudeDir = first
	wire(t, i, codexHome)
	trust(t, codexHome, "one-", "")
	must(t, i.RecordCodex(codexHome))
	expect("reverted and trusted", "")

	i.Now = func() time.Time { return noon.Add(receiptAge) }
	expect("at the age limit", "")
	i.Now = func() time.Time { return noon.Add(receiptAge + time.Second) }
	expect("past it", "the hook last ran on 2027-03-04; start one session and make one tool call")
	must(t, i.RecordCodex(codexHome))
	expect("a run refreshes it", "")

	trust(t, codexHome, "two-", "[features]\nhooks = false")
	expect("hooks off", codexHome+"/config.toml turns hooks off (features.hooks)")
	trust(t, codexHome, "two-", "")
	config, err := os.ReadFile(filepath.Join(codexHome, "config.toml"))
	must(t, err)
	putProofFile(t, filepath.Join(codexHome, "config.toml"), strings.Replace(string(config), "trusted_hash", "enabled = false\ntrusted_hash", 1), 0o600)
	expect("one turned off", "the SessionStart hook is turned off in Codex; turn it on under /hooks")
	trust(t, codexHome, "two-", "")
	must(t, os.Remove(i.binary()))
	expect("no program", "the hook's program "+i.binary()+" is missing")
	putProofFile(t, i.binary(), "", 0o755)
	must(t, i.ForgetCodex(codexHome))
	expect("forgotten", notRun)
	putProofFile(t, i.proofFile(codexName(codexHome)), "{", 0o600)
	if got := i.Codex(codexHome); got.Proven || !strings.HasPrefix(got.Reason, "the hook's run record cannot be read: ") {
		t.Fatalf("broken record: %+v", got)
	}
}
