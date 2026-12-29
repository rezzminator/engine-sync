// Package enginetools knows which Claude Code tools Codex and OpenCode have
// under another name or not at all: the note a compiled agent carries about
// them, and the tools of an agent no engine map covers.
package enginetools

import (
	"fmt"
	"slices"
	"strings"

	"github.com/rezzminator/engine-sync/internal/config"
)

// The engines a note is written for, as the renderers spell them.
const (
	codex    = "codex"
	opencode = "opencode"
)

// builtin is what stands for one Claude Code tool on each other engine; an
// empty text is a tool the engine's own model reaches without being told.
type builtin struct{ codex, opencode string }

func both(text string) builtin { return builtin{text, text} }

// builtins is every Claude Code tool engine-sync maps. A tool absent from it
// is Unfit on both engines, never silently dropped.
var builtins = map[string]builtin{
	"Agent": {
		"call `spawn_agent` with `agent_type` set to the agent's name, `fork_turns` set to \"none\" and the whole brief as `message`, then `wait_agent` for its answer. `general-purpose` is `default`, `Explore` is `explorer`. Several at once are several `spawn_agent` calls before the first wait.",
		"call `task` with `subagent_type` set to the agent's name and the whole brief as `prompt`; the call returns its answer. `general-purpose` is `general`, `Explore` is `explore`. Several at once are several `task` calls in one message.",
	},
	"AskUserQuestion": both("put the question in your final message."),
	"Artifact":        both("there is no artifact page here. Write the page to a file and return its absolute path."),
	"Bash":            {},
	"Edit":            {},
	"Glob":            {},
	"Grep":            {},
	"LSP":             {},
	"Monitor":         both("wait inside one shell command that ends when the condition holds or its limit is reached."),
	"MultiEdit":       {},
	"NotebookEdit":    both("edit the .ipynb file as JSON."),
	"Read":            {},
	"SendMessage": {
		"call `send_message` with the running agent's name as `target`. What your parent must hear goes into your final message.",
		"no agent can be messaged while it runs. What your parent must hear goes into your final message; go on with the choice you made.",
	},
	"Skill": {
		"open the skill's `SKILL.md`, listed in your instructions, and follow it.",
		"call `skill` with its name. One that is not offered is a command file: read it in `.opencode/command/` or `~/.config/opencode/command/`.",
	},
	"TaskOutput": both("read the output file of the command you started."),
	"TaskStop":   both("end the process you started, by its PID."),
	"TodoRead":   {},
	"TodoWrite":  {},
	"ToolSearch": both("nothing has to be loaded first. Every tool you have is listed already."),
	"WebFetch":   {},
	"WebSearch":  {"", "where no `websearch` is listed, use another search tool you have, else `webfetch` on a search page."},
	"Write":      {},
}

// Tools splits an agent's tools line into tool names, a Claude permission
// pattern ("Bash(git *)") cut to its tool.
func Tools(line string) []string {
	var tools []string
	for _, tool := range splitOutsideParens(line) {
		tool, _, _ = strings.Cut(tool, "(")
		if tool = strings.TrimSpace(tool); tool != "" {
			tools = append(tools, tool)
		}
	}
	return tools
}

// splitOutsideParens splits line at its commas, a permission pattern's own
// commas ("Bash(git add *, git commit *)") kept inside it.
func splitOutsideParens(line string) []string {
	var parts []string
	depth, from := 0, 0
	for i, r := range line {
		switch r {
		case '(':
			depth++
		case ')':
			depth = max(depth-1, 0)
		case ',':
			if depth == 0 {
				parts = append(parts, line[from:i])
				from = i + 1
			}
		}
	}
	return append(parts, line[from:])
}

// Server is an MCP tool's server and tool name; ok is false for any other
// tool.
func Server(tool string) (server, name string, ok bool) {
	rest, mcp := strings.CutPrefix(tool, "mcp__")
	if !mcp {
		return "", "", false
	}
	server, name, ok = strings.Cut(rest, "__")
	return server, name, ok && server != "" && name != ""
}

// Mapped reports whether engine has tool, or a note saying what stands for it.
func Mapped(tool string) bool {
	_, ok := builtins[tool]
	return ok
}

// Unfit is every tool of an agent's tools line that no engine map covers and
// no MCP server policy names, each with why; projectServers are the servers of
// the project's own .mcp.json.
func Unfit(line string, policy config.MCP, projectServers []string) []string {
	var unfit []string
	for _, tool := range Tools(line) {
		if !strings.HasPrefix(tool, "mcp__") {
			if !Mapped(tool) {
				unfit = append(unfit, fmt.Sprintf("tool %s has no counterpart engine-sync knows", tool))
			}
			continue
		}
		server, _, ok := Server(tool)
		switch {
		case !ok:
			unfit = append(unfit, fmt.Sprintf("tool %s is not mcp__server__tool", tool))
		case slices.Contains(policy.GlobalServers, server), slices.Contains(policy.ClaudeOnly, server), slices.Contains(projectServers, server):
		case policy.Renamed[server] != "":
			unfit = append(unfit, fmt.Sprintf("tool %s names a retired MCP server, now %s", tool, policy.Renamed[server]))
		default:
			unfit = append(unfit, fmt.Sprintf("tool %s names an MCP server that neither mcp.globalServers, mcp.claudeOnly nor the project's .mcp.json lists", tool))
		}
	}
	return unfit
}

// SkillFiles are the paths, first match first, where engine holds the twin of
// a Claude skill or command an agent's skills: key preloads.
func SkillFiles(engine, skill string) []string {
	flat := strings.ReplaceAll(skill, ":", "-")
	if engine == codex {
		return []string{".codex/skills/" + flat + "/SKILL.md", "$CODEX_HOME/skills/" + flat + "/SKILL.md", "$CODEX_HOME/prompts/" + flat + ".md"}
	}
	return []string{".opencode/command/" + flat + ".md", ".opencode/skills/" + flat + "/SKILL.md", "~/.config/opencode/command/" + flat + ".md", "~/.claude/skills/" + flat + "/SKILL.md"}
}

// shellHomes spells SkillFiles' home prefixes so a shell expands them inside
// double quotes, CODEX_HOME unset included.
var shellHomes = strings.NewReplacer("$CODEX_HOME/", "${CODEX_HOME:-$HOME/.codex}/", "~/", "$HOME/")

// Note is the section a compiled agent ends with: per tool of its tools line
// that engine lacks or names otherwise, what to do instead, and per skill
// Claude Code preloads, the file to read. "" when the agent needs none.
func Note(engine, tools, skills string, policy config.MCP) string {
	var lines, absent []string
	for _, skill := range Tools(skills) {
		var files []string
		for _, file := range SkillFiles(engine, skill) {
			files = append(files, `"`+shellHomes.Replace(file)+`"`)
		}
		lines = append(lines, fmt.Sprintf("- Before your first step, read `%s` in full, which Claude Code would have loaded for you: run `for f in %s; do [ -f \"$f\" ] && cat \"$f\" && break; done`; without a shell, read the first of those files that exists, every one tried.", strings.ReplaceAll(skill, ":", "-"), strings.Join(files, " ")))
	}
	for _, tool := range Tools(tools) {
		if server, name, ok := Server(tool); ok {
			if slices.Contains(policy.ClaudeOnly, server) {
				if name == "*" {
					name = "mcp__" + server + "__*"
				}
				absent = append(absent, "`"+name+"`")
			}
			continue
		}
		text := builtins[tool].codex
		if engine == opencode {
			text = builtins[tool].opencode
		}
		if text != "" {
			lines = append(lines, "- `"+tool+"`: "+text)
		}
	}
	if len(absent) != 0 {
		lines = append(lines, "- "+strings.Join(absent, ", ")+": not available here. Skip an order to call one. Where the work needs its result, use the fallback the text above names, else get that result with the tools you have and name the missing tool in your answer.")
	}
	if len(lines) == 0 {
		return ""
	}
	return "\n\n## Tools in this engine\n\nThe text above was written for Claude Code. Where it orders one of these, do this instead:\n\n" + strings.Join(lines, "\n")
}
