package ruleproof

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestOpenCodeIsProvenOnlyByItsOwnFile(t *testing.T) {
	i, _ := installed(t)
	file := OpenCodeFile(i.Home)
	expect := func(step, want string) {
		t.Helper()
		if got := i.OpenCode(); got.Reason != want || got.Proven != (want == "") {
			t.Fatalf("%s: proven %v, %q; want %q", step, got.Proven, got.Reason, want)
		}
	}
	expect("nothing", "the hook is not installed; run engine-sync global")
	plugin, err := i.OpenCodePlugin()
	must(t, err)
	putProofFile(t, file, string(plugin), 0o600)
	expect("installed", "the hook has not run yet; start one session and make one tool call")
	must(t, i.RecordOpenCode("an older file"))
	expect("an older file ran", "the hook has not run since it last changed; start one session and make one tool call")
	must(t, i.RecordOpenCode(openCodeDigest(plugin)))
	expect("ran", "")
	putProofFile(t, file, string(plugin)+" ", 0o600)
	expect("edited", file+" is not this version's; run engine-sync global")
}

// The plugin file runs under node as OpenCode would run it, against a program
// that prints what it was given.
func TestOpenCodePluginFile(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatalf("node runs the plugin file: %v", err)
	}
	i, _ := installed(t)
	putProofFile(t, i.binary(), `#!/bin/sh
in=$(cat); printf '%s %s\n' "$5" "$in" >> "$HOME/calls"
case $in in *BREAK*) echo broken >&2; exit 3;; *QUIET*) exit 0;; esac
printf '{"hookSpecificOutput":{"hookEventName":"PreToolUse","additionalContext":"RULE\\n"}}'
`, 0o755)
	plugin, err := i.OpenCodePlugin()
	must(t, err)
	file := filepath.Join(i.Home, "plugin.mjs")
	putProofFile(t, file, string(plugin), 0o600)
	putProofFile(t, filepath.Join(i.Home, "drive.mjs"), `
import { EngineSyncRules } from "./plugin.mjs"
const logs = []
const client = { app: { log: async (row) => { logs.push(row.body.message) } }, session: { get: async ({ path }) => path.id === "gone" ? {} : ({ data: { id: path.id, parentID: path.id === "child" ? "main" : undefined, agent: "scout" } }) } }
const hooks = await EngineSyncRules({ client, directory: "/work" })
await hooks.event({ event: { type: "session.created", properties: { info: { id: "born", parentID: "main", agent: "jay" } } } })
const call = async (sessionID, tool, args, output = "out") => { const o = { output }; await hooks["tool.execute.after"]({ tool, sessionID, callID: "c", args }, o); return o.output }
console.log(JSON.stringify([
  await call("main", "bash", { command: "x" }), await call("child", "read", { filePath: "f" }), await call("born", "edit", {}), await call("gone", "edit", {}),
  await call("main", "bash", { command: "QUIET" }), await call("main", "bash", { command: "BREAK" }), await call("main", "todo", {}), await call("main", "bash", {}, 7),
]))
await hooks.event({ event: { type: "session.compacted", properties: { sessionID: "child" } } })
console.log(JSON.stringify(logs))
`, 0o600)
	command := exec.Command(node, filepath.Join(i.Home, "drive.mjs"))
	command.Env = []string{"HOME=" + i.Home, "PATH=" + os.Getenv("PATH")}
	out, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	const sent = `"out\n\n<system-reminder>\nRULE\n</system-reminder>"`
	want := "[" + sent + "," + sent + "," + sent + "," + sent + `,"out","out","out",7]` + "\n" + `["path-scoped rules for bash: Error: exit 3: broken"]` + "\n"
	if string(out) != want {
		t.Errorf("answers\n%swant\n%s", out, want)
	}
	calls, err := os.ReadFile(filepath.Join(i.Home, "calls"))
	must(t, err)
	version := openCodeDigest(plugin) + " "
	common := `"cwd":"/work","session_root":"/work",`
	wantCalls := version + `{"hook_event_name":"PreToolUse","session_id":"main",` + common + `"tool_name":"bash","tool_use_id":"c","tool_input":{"command":"x"}}` + "\n" +
		version + `{"hook_event_name":"PreToolUse","session_id":"child","agent_id":"child","agent_type":"scout",` + common + `"tool_name":"read","tool_use_id":"c","tool_input":{"filePath":"f"}}` + "\n" +
		version + `{"hook_event_name":"PreToolUse","session_id":"born","agent_id":"born","agent_type":"jay",` + common + `"tool_name":"edit","tool_use_id":"c","tool_input":{}}` + "\n" +
		version + `{"hook_event_name":"PreToolUse","session_id":"gone","agent_id":"gone",` + common + `"tool_name":"edit","tool_use_id":"c","tool_input":{}}` + "\n" +
		version + `{"hook_event_name":"PreToolUse","session_id":"main",` + common + `"tool_name":"bash","tool_use_id":"c","tool_input":{"command":"QUIET"}}` + "\n" +
		version + `{"hook_event_name":"PreToolUse","session_id":"main",` + common + `"tool_name":"bash","tool_use_id":"c","tool_input":{"command":"BREAK"}}` + "\n" +
		version + `{"hook_event_name":"PostCompact","session_id":"child","agent_id":"child","agent_type":"scout"}` + "\n"
	if string(calls) != wantCalls {
		t.Errorf("payloads\n%swant\n%s", calls, wantCalls)
	}
}
