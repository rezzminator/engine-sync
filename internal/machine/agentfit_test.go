package machine

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/rezzminator/engine-sync/internal/config"
	"github.com/rezzminator/engine-sync/internal/source"
)

// TestAgentFitRows plants one fault at a time in an installed host whose
// agents all fit, and wants the row naming it.
func TestAgentFitRows(t *testing.T) {
	const agent = "---\nname: gamma\ndescription: Gamma role.\nskills: [flights:inventory]\ntools: Read, Agent, SendMessage, mcp__docs__read, mcp__seat__save\n---\n" +
		"Spawn `subagent_type: \"flights:lander\"`, or `Explore`; then `/flights:doctor`.\n"
	const unlisted = " names an MCP server that neither mcp.globalServers, mcp.claudeOnly nor the project's .mcp.json lists"
	const hint = ` hint="install it for this engine, or move it to mcp.claudeOnly"`
	policy := `{"version":1,"codex":{"modelMap":{"opus":"x"}},"opencode":{"modelMap":{"opus":"y"}},"mcp":{"globalServers":["docs"],"claudeOnly":["seat"]},"machine":{"sourceGeneratedAgentsDir":"generated/agents","plugins":["flights"]}}`
	for _, tc := range []struct {
		name  string
		files map[string]string // home-relative path -> body, "" removes it
		edit  [2]string         // a replacement in the agent's source
		links []string          // home-relative links to nothing
		want  []Row
	}{
		{name: "every agent fits", want: []Row{{LevelOK, "agent-fit agents=3 state=ok"}}},
		{name: "a tool no engine has", edit: [2]string{"Read, Agent", "Read, Teleport"}, want: []Row{
			{LevelFail, "agent-fit codex gamma: tool Teleport has no counterpart engine-sync knows"},
			{LevelFail, "agent-fit opencode gamma: tool Teleport has no counterpart engine-sync knows"}}},
		{name: "a server no policy lists", edit: [2]string{"mcp__docs__read", "mcp__nosuch__read"}, want: []Row{
			{LevelFail, "agent-fit codex gamma: tool mcp__nosuch__read" + unlisted},
			{LevelFail, "agent-fit opencode gamma: tool mcp__nosuch__read" + unlisted}}},
		{name: "an agent that does not exist", edit: [2]string{`"flights:lander"`, `"reviewer"`},
			links: []string{".codex/agents/reviewer.toml", ".config/opencode/agents/reviewer.md"}, want: []Row{
				{LevelFail, "agent-fit codex gamma: names reviewer, which is no agent, command or skill there"},
				{LevelFail, "agent-fit opencode gamma: names reviewer, which is no agent, command or skill there"}}},
		{name: "a plugin command that does not exist", edit: [2]string{"/flights:doctor", "/flights:gone"}, want: []Row{
			{LevelFail, "agent-fit codex gamma: names /flights:gone, which is no agent, command or skill there"},
			{LevelFail, "agent-fit opencode gamma: names /flights:gone, which is no agent, command or skill there"}}},
		{name: "a model no engine maps", edit: [2]string{"description: Gamma role.\n", "description: Gamma role.\nmodel: nosuch\n"}, want: []Row{
			{LevelFail, "agent-fit codex gamma: model nosuch has no entry in codex.modelMap"},
			{LevelFail, "agent-fit opencode gamma: model nosuch has no entry in opencode.modelMap"}}},
		{name: "a preloaded skill without a twin", edit: [2]string{"flights:inventory", "flights:gone"}, want: []Row{
			{LevelFail, "agent-fit codex gamma: its preloaded skill flights:gone has no twin at {home}/.codex/skills/flights-gone/SKILL.md or {home}/.codex/prompts/flights-gone.md"},
			{LevelFail, "agent-fit opencode gamma: its preloaded skill flights:gone has no twin at {home}/.config/opencode/command/flights-gone.md or {home}/.claude/skills/flights-gone/SKILL.md"}}},
		{name: "a server one engine lacks", files: map[string]string{".codex/config.toml": ""}, want: []Row{
			{LevelFail, "agent-fit codex: MCP server docs is not in {home}/.codex/config.toml; its tools fail in gamma" + hint}}},
		{name: "a server this host has nowhere", files: map[string]string{".codex/config.toml": "", ".claude.json": ""}, want: []Row{
			{LevelWarn, "agent-fit codex: MCP server docs is not in {home}/.codex/config.toml; its tools fail in gamma" + hint}}},
		{name: "a config that does not parse is not an absent server", files: map[string]string{".config/opencode/opencode.jsonc": `{"mcp":`}, want: []Row{
			{LevelFail, "agent-fit opencode: could not look for its MCP servers: parse OpenCode config {home}/.config/opencode/opencode.jsonc: "}}},
		{name: "a server OpenCode gets from a plugin file", files: map[string]string{
			".config/opencode/opencode.jsonc": `{}`, ".config/opencode/plugins/docs.js": "export {}\n",
		}, want: []Row{{LevelOK, "agent-fit agents=3 state=ok"}}},
		{name: "a plugin file in the singular folder", files: map[string]string{
			".config/opencode/opencode.jsonc": `{}`, ".config/opencode/plugin/docs.ts": "export {}\n",
		}, want: []Row{{LevelOK, "agent-fit agents=3 state=ok"}}},
		{name: "neither a folder nor another kind of file is a plugin", files: map[string]string{
			".config/opencode/opencode.jsonc": `{}`, ".config/opencode/plugins/docs.js/x": "x", ".config/opencode/plugins/docs.md": "x",
			".config/opencode/plugins/other.js": "export {}\n",
		}, want: []Row{{LevelFail, "agent-fit opencode: MCP server docs is not in {home}/.config/opencode/opencode.jsonc; its tools fail in gamma" + hint}}},
		{name: "a plugin folder that cannot be listed is not an empty one", files: map[string]string{".config/opencode/plugin": "x"}, want: []Row{
			{LevelFail, "agent-fit opencode: could not look for its MCP servers: list OpenCode plugins {home}/.config/opencode/plugin: "}}},
		{name: "a plugin of the family whose agents have no twin", files: map[string]string{
			".claude/settings.json":                  `{"enabledPlugins":{"flights@team-market":true,"extra@team-market":true}}`,
			"market/plugins/extra/agents/one.md":     "---\ndescription: One.\n---\nOne.\n",
			"market/.claude-plugin/marketplace.json": `{"plugins":[{"name":"flights","source":"./plugins/flights"},{"name":"extra","source":"./plugins/extra"}]}`,
		}, want: []Row{{LevelFail, `agent-fit plugin extra@team-market: its agents one have no Codex or OpenCode twin hint="add extra to machine.plugins"`}}},
		{name: "a stranger's plugin only warns", files: map[string]string{
			".claude/settings.json":                  `{"enabledPlugins":{"flights@team-market":true,"extra@other":true}}`,
			".claude/plugins/installed_plugins.json": `{"plugins":{"extra@other":[{"installPath":"{home}/other"}]}}`,
			"other/agents/one.md":                    "---\ndescription: One.\n---\nOne.\n",
		}, want: []Row{{LevelWarn, `agent-fit plugin extra@other: its agents one have no Codex or OpenCode twin hint="add extra to machine.plugins"`}}},
		{name: "one plugin name in two marketplaces", files: map[string]string{
			".claude/settings.json":                  `{"enabledPlugins":{"flights@team-market":true,"extra@other":true,"extra@team-market":true}}`,
			".claude/plugins/installed_plugins.json": `{"plugins":{"extra@other":[{"installPath":"{home}/other"}]}}`,
			"other/agents/one.md":                    "---\ndescription: One.\n---\nOne.\n",
			"market/plugins/extra/agents/two.md":     "---\ndescription: Two.\n---\nTwo.\n",
			"market/.claude-plugin/marketplace.json": `{"plugins":[{"name":"flights","source":"./plugins/flights"},{"name":"extra","source":"./plugins/extra"}]}`,
		}, want: []Row{
			{LevelWarn, `agent-fit plugin extra@other: its agents one have no Codex or OpenCode twin hint="add extra to machine.plugins"`},
			{LevelFail, `agent-fit plugin extra@team-market: its agents two have no Codex or OpenCode twin hint="add extra to machine.plugins"`}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, repo := pluginHome(t)
			writeMachineFixture(t, filepath.Join(home, ".claude", "engine-sync.json"), policy)
			writeMachineFixture(t, filepath.Join(repo, "agents", "gamma.md"), agent)
			if err := os.Remove(filepath.Join(repo, "agents", "gamma-deep.md")); err != nil {
				t.Fatal(err)
			}
			writeMachineFixture(t, filepath.Join(home, ".codex", "config.toml"), "[mcp_servers.docs]\ncommand = \"x\"\n")
			writeMachineFixture(t, openCodeConfigPath(home), `{"mcp":{"docs":{}}}`)
			writeMachineFixture(t, filepath.Join(home, ".claude.json"), `{"mcpServers":{"docs":{}}}`)
			if err := os.MkdirAll(filepath.Join(os.Getenv("XDG_DATA_HOME"), "opencode"), 0o755); err != nil {
				t.Fatal(err)
			}
			if report := RunMachine(Options{Home: home, SourceRepo: repo}); report.Err != nil {
				t.Fatal(report.Err)
			}
			for rel, body := range tc.files {
				path := filepath.Join(home, rel)
				if body != "" {
					writeMachineFixture(t, path, strings.ReplaceAll(body, "{home}", home))
				} else if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			}
			if tc.edit[0] != "" {
				writeMachineFixture(t, filepath.Join(repo, "agents", "gamma.md"), strings.Replace(agent, tc.edit[0], tc.edit[1], 1))
			}
			for _, rel := range tc.links {
				path := filepath.Join(home, rel)
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(filepath.Join(home, "gone"), path); err != nil {
					t.Fatal(err)
				}
			}
			cfg, err := config.LoadConfigLayers("", home)
			if err != nil {
				t.Fatal(err)
			}
			got := agentFitRows(DoctorOptions{Home: home, SourceRepo: repo}, cfg)
			for i, row := range got {
				if i < len(tc.want) && strings.HasSuffix(tc.want[i].Message, ": ") { // the parser's own words follow
					row.Message = row.Message[:min(len(row.Message), len(strings.ReplaceAll(tc.want[i].Message, "{home}", home)))]
				}
				got[i].Message = strings.ReplaceAll(row.Message, home, "{home}")
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("rows\n got %+v\nwant %+v", got, tc.want)
			}
		})
	}
}

// TestProjectAgentFit: check names a project agent's tool its engine lacks,
// and a server of the project's own .mcp.json is known.
func TestProjectAgentFit(t *testing.T) {
	home, _ := fixture(t)
	root := filepath.Join(home, "project")
	path := filepath.Join(root, ".claude", "agents", "scan.md")
	writeMachineFixture(t, path, "---\nname: scan\ndescription: Scan.\ntools: Read, Teleport, mcp__local__x\nmodel: nosuch\nengines:\n  opencode: false\n---\nScan.\n")
	writeMachineFixture(t, filepath.Join(root, ".mcp.json"), `{"mcpServers":{"local":{"command":"x"}}}`)
	cfg := config.Default()
	cfg.Codex.ModelMap = map[string]string{"opus": "x"}
	p := source.LoadProject(root, home, cfg)
	if got, want := ProjectAgentFit(&p, cfg, EngineCodex), []string{"agent-fit codex " + path + ": tool Teleport has no counterpart engine-sync knows", "agent-fit codex " + path + ": model nosuch has no entry in codex.modelMap"}; !reflect.DeepEqual(got, want) {
		t.Errorf("codex %q, want %q", got, want)
	}
	if got := ProjectAgentFit(&p, cfg, EngineOpenCode); len(got) != 0 {
		t.Errorf("an agent not emitted for OpenCode: %q", got)
	}
}
