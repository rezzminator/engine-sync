package enginetools

import (
	"reflect"
	"testing"

	"github.com/rezzminator/engine-sync/internal/config"
)

var policy = config.MCP{GlobalServers: []string{"docs"}, ClaudeOnly: []string{"seat"}, Renamed: map[string]string{"old": "docs"}}

// TestUnfit: a tool no map or policy covers is named; every other passes.
func TestUnfit(t *testing.T) {
	const unlisted = " names an MCP server that neither mcp.globalServers, mcp.claudeOnly nor the project's .mcp.json lists"
	for _, tc := range []struct {
		line string
		want []string
	}{
		{"", nil},
		{"Read, Bash(git add *, git commit *), Write", nil},
		{"Read, Bash(git *), Agent, SendMessage, mcp__docs__read, mcp__docs__*, mcp__seat__save, mcp__local__x", nil},
		{"Read, Teleport", []string{"tool Teleport has no counterpart engine-sync knows"}},
		{"mcp__nosuch__x", []string{"tool mcp__nosuch__x" + unlisted}},
		{"mcp__old__read", []string{"tool mcp__old__read names a retired MCP server, now docs"}},
		{"mcp__broken", []string{"tool mcp__broken is not mcp__server__tool"}},
	} {
		if got := Unfit(tc.line, policy, []string{"local"}); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("Unfit(%q)\n got %q\nwant %q", tc.line, got, tc.want)
		}
	}
}

// TestNote: a compiled agent says what stands for each tool its engine lacks,
// and nothing when it lacks none.
func TestNote(t *testing.T) {
	const head = "\n\n## Tools in this engine\n\nThe text above was written for Claude Code. Where it orders one of these, do this instead:\n\n"
	const absent = ": not available here. Skip an order to call one. Where the work needs its result, use the fallback the text above names, else get that result with the tools you have and name the missing tool in your answer."
	for _, tc := range []struct{ engine, tools, skills, want string }{
		{"codex", "Read, Write, WebSearch, mcp__docs__read", "", ""},
		{"opencode", "Read, Write, Edit, Bash", "", ""},
		{"opencode", "WebSearch", "", head + "- `WebSearch`: where no `websearch` is listed, use another search tool you have, else `webfetch` on a search page."},
		{"codex", "SendMessage, mcp__seat__save, mcp__seat__*", "", head + "- `SendMessage`: call `send_message` with the running agent's name as `target`. What your parent must hear goes into your final message.\n- `save`, `mcp__seat__*`" + absent},
		{"opencode", "SendMessage", "", head + "- `SendMessage`: no agent can be messaged while it runs. What your parent must hear goes into your final message; go on with the choice you made."},
		{"codex", "Read", "kit:guide", head + "- Before your first step, read `kit-guide` in full, which Claude Code would have loaded for you: run `for f in \".codex/skills/kit-guide/SKILL.md\" \"${CODEX_HOME:-$HOME/.codex}/skills/kit-guide/SKILL.md\" \"${CODEX_HOME:-$HOME/.codex}/prompts/kit-guide.md\"; do [ -f \"$f\" ] && cat \"$f\" && break; done`; without a shell, read the first of those files that exists, every one tried."},
		{"opencode", "Read", "guide", head + "- Before your first step, read `guide` in full, which Claude Code would have loaded for you: run `for f in \".opencode/command/guide.md\" \".opencode/skills/guide/SKILL.md\" \"$HOME/.config/opencode/command/guide.md\" \"$HOME/.claude/skills/guide/SKILL.md\"; do [ -f \"$f\" ] && cat \"$f\" && break; done`; without a shell, read the first of those files that exists, every one tried."},
	} {
		if got := Note(tc.engine, tc.tools, tc.skills, policy); got != tc.want {
			t.Errorf("Note(%s, %q, %q)\n got %q\nwant %q", tc.engine, tc.tools, tc.skills, got, tc.want)
		}
	}
}
