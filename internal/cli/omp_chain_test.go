package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestOmpAgentsReachEveryEngine drives omp agents the whole way: `omp claude`
// writes them into a plugin's agents folder, and `global` makes the plugin's
// Codex and OpenCode twins, with the spawn and the tools each engine knows.
func TestOmpAgentsReachEveryEngine(t *testing.T) {
	home, _, e := auditEnv(t)
	market := filepath.Join(home, "market")
	putGeneratedDir(t, home)
	for name, text := range map[string]string{
		".claude/engine-sync.json":                `{"version":1,"machine":{"sourceGeneratedAgentsDir":"generated/agents","plugins":["library"]}}`,
		".claude/settings.json":                   `{"enabledPlugins":{"library@shelf":true}}`,
		".claude/plugins/known_marketplaces.json": `{"shelf":{"source":{"source":"directory","path":"` + market + `"},"installLocation":"` + market + `"}}`,
		"clone/CLAUDE.md":                         "Clone\n",
		"clone/agents/lead.md":                    "---\nname: lead\ndescription: Leads.\n---\nLead.\n",
		"market/.git/HEAD":                        "",
		"market/.claude-plugin/marketplace.json":  `{"name":"shelf","plugins":[{"name":"library","source":"./plugins/library"}]}`,
		"market/omp/map.json":                     `{"version":1,"plugin":"library","tools":["WebFetch"]}`,
		"market/omp/agents/finder.md":             "---\nname: finder\ndescription: Finds.\ntools: web_search, read\nspawns: sub-finder\n---\ntask({ agent: \"sub-finder\" })\n",
		"market/omp/agents/sub-finder.md":         "---\nname: sub-finder\ndescription: One part of finder.\ntools: read, write\nhidden: true\n---\nReport to finder.\n",
	} {
		putProjectFile(t, home, name, text)
	}
	auditOK(t, e, "omp", "claude", "--source", filepath.Join(market, "omp", "agents"), "--output", filepath.Join(market, "plugins", "library", "agents"), "--map", filepath.Join(market, "omp", "map.json"))
	out := auditOK(t, e, "global", "--source-repo", filepath.Join(home, "clone"))

	for name, want := range map[string][]string{
		".codex/agents/library-finder.toml":             {"name = \"library-finder\"", "sandbox_mode = \"read-only\"", "subagent_type: \"library-sub-finder\"", "- `Agent`: call `spawn_agent`"},
		".codex/agents/library-sub-finder.toml":         {"description = \"One part of library-finder.\"", "Report to library-finder."},
		".config/opencode/agents/library-finder.md":     {"  write: false\n", "  task: true\n", "subagent_type: \"library-sub-finder\"", "- `WebSearch`: "},
		".config/opencode/agents/library-sub-finder.md": {"  websearch: false\n", "  task: false\n", "Report to library-finder."},
	} {
		text, err := os.ReadFile(filepath.Join(home, filepath.FromSlash(name)))
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		for _, part := range want {
			if !strings.Contains(string(text), part) {
				t.Errorf("%s misses %q:\n%s", name, part, text)
			}
		}
		if strings.Contains(string(text), "library:") || strings.Contains(string(text), "agent: \"") {
			t.Errorf("%s keeps another engine's spelling:\n%s", name, text)
		}
	}
}
