package rulehook

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rezzminator/engine-sync/internal/machine"
	"github.com/rezzminator/engine-sync/internal/paths"
	"github.com/rezzminator/engine-sync/internal/ruleproof"
	"github.com/rezzminator/engine-sync/internal/target/codex"
	"github.com/rezzminator/engine-sync/internal/testjail"
)

func TestMain(m *testing.M) { os.Exit(testjail.RunTests(m)) }

func put(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

func contents(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// host is one machine: a project with a path-scoped rule, a machine-global
// one, an OpenCode that has run and a Codex home.
func host(t *testing.T) (home, project, claudeDir, codexHome string) {
	t.Helper()
	home = testjail.Scratch(t)
	project, claudeDir, codexHome = filepath.Join(home, "work"), filepath.Join(home, ".claude"), filepath.Join(home, ".codex")
	t.Setenv("HOME", home)
	t.Setenv("ENGINE_SYNC_HOME", filepath.Join(home, "es-home"))
	t.Setenv("ENGINE_SYNC_STATE", filepath.Join(home, "es-state"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, "data"))
	t.Setenv("PLUGIN_LOG_DIR", filepath.Join(home, "logs"))
	put(t, filepath.Join(home, "data", "opencode", "auth"), "", 0o600)
	put(t, filepath.Join(home, "es-home", "bin", "engine-sync"), "", 0o755)
	put(t, filepath.Join(claudeDir, "engine-sync.json"), `{"version":1,"codex":{"modelMap":{"sonnet":"gpt-5"}}}`, 0o644)
	put(t, filepath.Join(claudeDir, "commands", "tidy.md"), "---\ndescription: Tidy.\n---\nTidy up.\n", 0o644)
	put(t, filepath.Join(claudeDir, "rules", "global.md"), "---\npaths: '*.txt'\n---\nGLOBAL runs /tidy with model: sonnet.\n", 0o644)
	put(t, filepath.Join(project, "CLAUDE.md"), "# Work\n", 0o644)
	put(t, filepath.Join(project, ".claude", "commands", "sweep.md"), "---\ndescription: Sweep.\n---\nSweep.\n", 0o644)
	put(t, filepath.Join(project, ".claude", "rules", "birds.md"), "---\npaths: sub/*.txt\n---\nBIRDS run /sweep.\n", 0o644)
	put(t, filepath.Join(project, "sub", "a.txt"), "x", 0o644)
	return home, project, claudeDir, codexHome
}

// askHook runs one hook and returns the context it adds.
func askHook(t *testing.T, home string, args []string, payload map[string]any) string {
	t.Helper()
	if !Matches(args) {
		t.Fatalf("%v is no form of the hook", args)
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	Answer(args, bytes.NewReader(raw), &stdout, &stderr, paths.Getenv, home)
	if stderr.Len() != 0 {
		t.Fatalf("%v: %s", args, &stderr)
	}
	if stdout.Len() == 0 {
		return ""
	}
	var answer struct {
		Out struct {
			Context string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &answer); err != nil {
		t.Fatalf("%q: %v", &stdout, err)
	}
	return answer.Out.Context
}

// Each engine's hook sends both rules once, in the engine's own command and
// model names, and the two that record their run prove themselves by it: the
// next global and project compile then drop the pointers, and a hook that
// changed or lost its trust brings them back.
func TestHookDeliversAndThenReplacesThePointers(t *testing.T) {
	home, project, claudeDir, codexHome := host(t)
	global := func() {
		t.Helper()
		if report := machine.RunMachine(machine.Options{Home: home}); report.Err != nil {
			t.Fatalf("global: %v", report.Err)
		}
	}
	global()
	trust := ""
	for _, event := range []string{"session_start", "pre_tool_use", "post_tool_use", "post_compact"} {
		trust += fmt.Sprintf("[hooks.state.%q]\ntrusted_hash = \"sha256:%s\"\n", codexHome+"/hooks.json:"+event+":0:0", event)
	}
	put(t, filepath.Join(codexHome, "config.toml"), trust, 0o600)

	plugin := contents(t, ruleproof.OpenCodeFile(home))
	_, version, _ := strings.Cut(plugin, `const VERSION = "`)
	version, _, _ = strings.Cut(version, `"`)
	const compiled = "BIRDS run $sweep.\n|GLOBAL runs $tidy with model: gpt-5.\n"
	for _, tc := range []struct {
		engine string
		args   []string
		want   string
	}{
		{"claude", []string{"claude", "rules"}, "BIRDS run /sweep.\n|GLOBAL runs /tidy with model: sonnet.\n"},
		{"codex", []string{"codex", "rules", codexHome, claudeDir}, compiled},
		{"opencode", []string{"opencode", "rules", claudeDir, version}, compiled},
	} {
		if tc.engine == "claude" {
			t.Setenv("CLAUDE_PROJECT_DIR", project)
		}
		if tc.engine != "opencode" {
			askHook(t, home, tc.args, map[string]any{"hook_event_name": "SessionStart", "session_id": "s", "cwd": project, "source": "startup"})
		}
		call := map[string]any{"hook_event_name": "PreToolUse", "session_id": "s", "cwd": project, "session_root": project, "tool_name": "Bash", "tool_use_id": "1",
			"tool_input": map[string]any{"command": "cd sub && cat a.txt | head"}}
		got := askHook(t, home, tc.args, call)
		for _, body := range strings.Split(tc.want, "|") {
			if strings.Count(got, body) != 1 {
				t.Errorf("%s: %q is not once in\n%s", tc.engine, body, got)
			}
		}
		call["tool_use_id"] = "2"
		if again := askHook(t, home, tc.args, call); again != "" {
			t.Errorf("%s: the second call got\n%s", tc.engine, again)
		}
	}

	build := func() (string, []string) {
		t.Helper()
		result, err := codex.Build(codex.Options{Root: project, Home: home})
		if err != nil || !result.OK {
			t.Fatalf("build: %+v %v", result, err)
		}
		return contents(t, filepath.Join(project, "AGENTS.md")), result.Warnings
	}
	const pointer = "Before working on a file matching"
	doctor := func(message, level string) bool {
		return slices.Contains(machine.Doctor(machine.DoctorOptions{Home: home}), machine.Row{Level: level, Message: message})
	}
	agents := filepath.Join(codexHome, "AGENTS.md")
	if !doctor("global-rules codex "+agents+` state=POINTERS note="the rule hook delivers what these pointers name" hint="run engine-sync global"`, machine.LevelWarn) {
		t.Errorf("doctor does not name the spare pointers: %v", machine.Doctor(machine.DoctorOptions{Home: home}))
	}
	global()
	if _, err := os.Lstat(agents); !os.IsNotExist(err) {
		t.Errorf("a Codex home whose only rules are delivered keeps %s: %v", agents, err)
	}
	if got, warnings := build(); !strings.Contains(got, "# Work\n") || strings.Contains(got, pointer) || len(warnings) != 0 {
		t.Errorf("proven, AGENTS.md is\n%s\nwarnings %q", got, warnings)
	}

	put(t, filepath.Join(codexHome, "config.toml"), "", 0o600)
	const reason = "could not confirm with Codex that the SessionStart hook is trusted: codex app-server ended without an answer"
	if got, warnings := build(); !strings.Contains(got, pointer+" `sub/*.txt`, read .claude/rules/birds.md and follow it.\n") ||
		!slices.Equal(warnings, []string{"ORIENTATION 1 path-scoped project rule(s) reach Codex and OpenCode as AGENTS.md pointers, not by the rule hook: Codex " + codexHome + ": " + reason}) {
		t.Errorf("untrusted, AGENTS.md is\n%s\nwarnings %q", got, warnings)
	}
	if !doctor("global-rules codex "+agents+` state=MISSING hint="run engine-sync global"`, machine.LevelFail) {
		t.Error("doctor passes an AGENTS.md that lost the rule")
	}
	global()
	if got := contents(t, agents); !strings.Contains(got, pointer+" `*.txt`, read ~/.claude/rules/global.md and follow it.\n") {
		t.Errorf("untrusted, the global block is\n%s", got)
	}
}

// The omp form sends a rule as written, with the folder whose context files
// the extension then loads, and a user's rule only when it opted in.
func TestHookAnswersOmp(t *testing.T) {
	home, project, _, _ := host(t)
	raw := `{"hook_event_name":"PreToolUse","session_id":"s","cwd":"` + project + `","session_root":"` + project + `","tool_name":"read","tool_use_id":"1","tool_input":{"path":"sub/a.txt:1-2"}}`
	var stdout, stderr bytes.Buffer
	args := []string{"omp", "rules"}
	if !Matches(args) || Matches([]string{"omp", "rules", "more"}) {
		t.Fatal("`hook omp rules` takes no more arguments")
	}
	Answer(args, strings.NewReader(raw), &stdout, &stderr, paths.Getenv, home)
	var answer struct {
		Folders []string
		Out     struct{ AdditionalContext string } `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &answer); err != nil || stderr.Len() != 0 {
		t.Fatalf("%q: %v %s", &stdout, err, &stderr)
	}
	if !slices.Equal(answer.Folders, []string{filepath.Join(project, "sub")}) || !strings.Contains(answer.Out.AdditionalContext, "BIRDS run /sweep.\n") || strings.Contains(answer.Out.AdditionalContext, "GLOBAL") {
		t.Errorf("answered %+v", answer)
	}
}

// Whatever breaks, the answer is empty and the failure is a log row.
func TestAFailureIsLoggedAndAnswersNothing(t *testing.T) {
	home, project, _, _ := host(t)
	t.Setenv("CLAUDE_PROJECT_DIR", project)
	for _, tc := range []struct{ name, payload, event string }{
		{"no JSON", "{", "rule-payload-unreadable"},
		{"empty", "", "rule-payload-unreadable"},
		{"no session", `{"hook_event_name":"PreToolUse"}`, "rule-payload-unreadable"},
		{"unknown event", `{"hook_event_name":"Other","session_id":"s"}`, "rule-delivery-failed"},
	} {
		logs := filepath.Join(home, "logs-"+strings.ReplaceAll(tc.name, " ", "-"))
		t.Setenv("PLUGIN_LOG_DIR", logs)
		var stdout, stderr bytes.Buffer
		Answer([]string{"claude", "rules"}, strings.NewReader(tc.payload), &stdout, &stderr, paths.Getenv, home)
		if stdout.Len() != 0 {
			t.Errorf("%s answered %q", tc.name, &stdout)
		}
		files, err := filepath.Glob(filepath.Join(logs, "engine-sync", "*"))
		if err != nil || len(files) != 1 {
			t.Fatalf("%s: log files %v %v", tc.name, files, err)
		}
		var row struct{ Level, Event string }
		if err := json.Unmarshal([]byte(contents(t, files[0])), &row); err != nil || row.Level != "error" || row.Event != tc.event {
			t.Errorf("%s logged %+v (%v), want %s", tc.name, row, err, tc.event)
		}
	}
}
