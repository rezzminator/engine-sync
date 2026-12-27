package opencode

import (
	"github.com/rezzminator/engine-sync/internal/config"
	"github.com/rezzminator/engine-sync/internal/testjail"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const openCodeBuiltinDenialsForReadBashAgent = "tools:\n" +
	"  apply_patch: false\n  edit: false\n  execute: false\n  glob: false\n  grep: false\n" +
	"  invalid: false\n  lsp: false\n  plan_exit: false\n  question: false\n  skill: false\n" +
	"  todowrite: false\n  webfetch: false\n  websearch: false\n  write: false\n  task: true\n"

const openCodeBuiltinDenialsForReadOnly = "tools:\n" +
	"  apply_patch: false\n  bash: false\n  edit: false\n  execute: false\n  glob: false\n  grep: false\n" +
	"  invalid: false\n  lsp: false\n  plan_exit: false\n  question: false\n  skill: false\n" +
	"  task: false\n  todowrite: false\n  webfetch: false\n  websearch: false\n  write: false\n"

func TestRenderOpenCodeToolsBlockDisablesToolsOutsideClaudeAllowList(t *testing.T) {
	got, _ := renderOpenCodeToolsBlock("worker.md", "Read, Bash, Agent", nil)
	for _, denied := range []string{
		"apply_patch", "edit", "execute", "glob", "grep", "invalid", "lsp", "plan_exit", "question",
		"skill", "todowrite", "webfetch", "websearch", "write",
	} {
		if !strings.Contains(got, "  "+denied+": false\n") {
			t.Errorf("tools block did not disable %q:\n%s", denied, got)
		}
	}
	for _, allowed := range []string{"bash", "read", "task"} {
		if strings.Contains(got, "  "+allowed+": false\n") {
			t.Errorf("tools block disabled allowed tool %q:\n%s", allowed, got)
		}
	}
}

// OpenCode reads a deny of any of its three file tools as a deny of all, so an
// agent granted one of Claude's two is denied none.
func TestRenderOpenCodeToolsBlockLetsWriteAndEditReachEveryFileTool(t *testing.T) {
	want := openCodeBuiltinDenialsForReadOnly
	for _, tool := range []string{"apply_patch", "edit", "write"} {
		want = strings.Replace(want, "  "+tool+": false\n", "", 1)
	}
	for _, allowList := range []string{"Read, Write", "Read, Edit", "Read, Write, Edit", "Read, MultiEdit", "Read, NotebookEdit"} {
		if got, _ := renderOpenCodeToolsBlock("worker.md", allowList, nil); got != want {
			t.Fatalf("%s: tools block = %q; want %q", allowList, got, want)
		}
	}
}

func TestRenderOpenCodeToolsBlockWithoutMCPEntriesDeniesEveryKnownServer(t *testing.T) {
	got, warnings := renderOpenCodeToolsBlock("worker.md", "Read, Bash, Agent", []string{"local", "chat", "docs"})
	want := openCodeBuiltinDenialsForReadBashAgent + "  chat_*: false\n  docs_*: false\n  local_*: false\n"
	if got != want || len(warnings) != 0 {
		t.Fatalf("tools block = %q, warnings %q; want %q", got, warnings, want)
	}
}

func TestRenderOpenCodeToolsBlockAllowsListedMCPTools(t *testing.T) {
	known := []string{"alpha", "chat", "docs", "my_server"}
	for _, tc := range []struct {
		name      string
		allowList string
		mcpLines  string
	}{
		{
			name:      "one server",
			allowList: "Read, mcp__docs__read, mcp__docs__search_web",
			mcpLines: "  alpha_*: false\n  chat_*: false\n" +
				"  docs_*: false\n" +
				"  docs_read: true\n" +
				"  docs_search_web: true\n" +
				"  my_server_*: false\n",
		},
		{
			name:      "family servers sorted, ids sorted and de-duplicated",
			allowList: "Read, mcp__docs__search_web, mcp__alpha__zeta, mcp__chat__call, mcp__docs__read, mcp__alpha__beta, mcp__alpha__zeta",
			mcpLines: "  alpha_*: false\n" +
				"  alpha_beta: true\n" +
				"  alpha_zeta: true\n" +
				"  chat_*: false\n" +
				"  chat_call: true\n" +
				"  docs_*: false\n" +
				"  docs_read: true\n" +
				"  docs_search_web: true\n" +
				"  my_server_*: false\n",
		},
		{
			name:      "sanitized server keeps its underscores",
			allowList: "Read, mcp__my.server__do-it",
			mcpLines:  "  alpha_*: false\n  chat_*: false\n  docs_*: false\n  my_server_*: false\n  my_server_do-it: true\n",
		},
		{
			name:      "server wildcard grants the whole server",
			allowList: "Read, mcp__docs__*, mcp__docs__read",
			mcpLines:  "  alpha_*: false\n  chat_*: false\n  docs_*: true\n  my_server_*: false\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, warnings := renderOpenCodeToolsBlock("worker.md", tc.allowList, known)
			if got != openCodeBuiltinDenialsForReadOnly+tc.mcpLines || len(warnings) != 0 {
				t.Fatalf(
					"tools block = %q, warnings %q; want %q",
					got,
					warnings,
					openCodeBuiltinDenialsForReadOnly+tc.mcpLines,
				)
			}
		})
	}
}

func TestRenderOpenCodeToolsBlockWarnsOnToolsItCannotMap(t *testing.T) {
	for _, tc := range []struct {
		name      string
		allowList string
		servers   string // the MCP deny lines: an unmapped server is denied outright
		warning   string
	}{
		{
			name:      "retired server prefixes a bare tool",
			allowList: "Read, mcp__archive__read",
			servers:   "  archive_*: false\n  hub_*: false\n",
			warning:   "retired MCP tool mcp__archive__read in worker.md — the hub server serves it as mcp__hub__archive_read",
		},
		{
			name:      "retired server keeps a prefixed tool",
			allowList: "Read, mcp__legacy__legacy_ship",
			servers:   "  hub_*: false\n  legacy_*: false\n",
			warning:   "retired MCP tool mcp__legacy__legacy_ship in worker.md — the hub server serves it as mcp__hub__legacy_ship",
		},
		{
			name:      "unknown server",
			allowList: "Read, mcp__nosuch__x",
			servers:   "  hub_*: false\n  nosuch_*: false\n",
			warning:   "unknown MCP server in tool mcp__nosuch__x in worker.md — no configured or project .mcp.json server serves it; it stays denied",
		},
		{
			name:      "unmapped Claude tool",
			allowList: "Read, Teleport",
			servers:   "  hub_*: false\n",
			warning:   "unmapped Claude tool Teleport in worker.md — no OpenCode equivalent; it stays denied",
		},
		{
			name:      "a tool the agent's note replaces is no warning",
			allowList: "Read, SendMessage, mcp__seat__save, mcp__seat__*",
			servers:   "  hub_*: false\n",
		},
		{
			name:      "malformed MCP tool",
			allowList: "Read, mcp__broken",
			servers:   "  hub_*: false\n",
			warning:   `malformed MCP tool mcp__broken in worker.md — OpenCode MCP tool "mcp__broken" must be mcp__server__tool; it stays denied`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, warnings := renderOpenCodeToolsBlock("worker.md", tc.allowList, []string{"hub"}, config.MCP{ClaudeOnly: []string{"seat"}, Renamed: map[string]string{"legacy": "hub", "archive": "hub"}})
			want := openCodeBuiltinDenialsForReadOnly + tc.servers
			if got != want {
				t.Fatalf("tools block = %q; want %q", got, want)
			}
			if strings.Join(warnings, "\n") != tc.warning {
				t.Fatalf("warnings = %q, want [%q]", warnings, tc.warning)
			}
		})
	}
}

func TestRenderOpenCodeToolsBlockKeepsARetiredNameThatIsAProjectServer(t *testing.T) {
	got, warnings := renderOpenCodeToolsBlock(
		"worker.md",
		"Read, mcp__archive__read",
		[]string{"archive", "hub"},
		config.MCP{Renamed: map[string]string{"archive": "hub"}},
	)
	if len(warnings) != 0 || !strings.Contains(got, "  archive_*: false\n  archive_read: true\n") {
		t.Fatalf("tools block = %q, warnings %q; want the project archive server granted", got, warnings)
	}
}

func TestCompileDeniesAMalformedMCPToolAndKeepsTheAgent(t *testing.T) {
	root := testjail.Scratch(t)
	agent := filepath.Join(root, ".claude", "agents", "broken.md")
	writeOpenCodeFixture(t, agent, "---\ndescription: Broken role.\ntools: Read, mcp__broken\n---\nWork.\n")

	result, err := Compile(Options{Root: root, Home: filepath.Join(root, "home"), Mode: ModeBuild})
	if err != nil || !result.OK {
		t.Fatalf("compile = %#v, %v; want the agent built", result, err)
	}
	warning := "malformed MCP tool mcp__broken in " + agent + ` — OpenCode MCP tool "mcp__broken" must be mcp__server__tool; it stays denied`
	if !slices.Contains(result.Warnings, warning) {
		t.Fatalf("warnings %q, want %q", result.Warnings, warning)
	}
	twin := filepath.Join(root, ".opencode", "agent", "broken.md")
	raw, err := os.ReadFile(twin)
	if err != nil || !strings.Contains(string(raw), "\n"+openCodeBuiltinDenialsForReadOnly+"---\n") {
		t.Fatalf("%s = %q (%v), want the read-only tools block and nothing granted", twin, raw, err)
	}
}
