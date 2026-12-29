package machine

import (
	"path/filepath"
	"testing"

	"github.com/rezzminator/engine-sync/internal/source"
	"github.com/rezzminator/engine-sync/internal/testjail"
)

func TestServersOfEachEngine(t *testing.T) {
	home := testjail.Scratch(t)
	codexHome := filepath.Join(home, ".codex")
	if found, err := codexServers(codexHome); err != nil || found.has("docs") {
		t.Fatalf("absent config: %+v, %v", found, err)
	}
	writeMachineFixture(t, filepath.Join(codexHome, "config.toml"), "[mcp_servers.docs]\ncommand = \"x\"\n[mcp_servers.off]\nenabled = false\n[plugins.\"web@market\"]\nenabled = true\n[plugins.\"gone@market\"]\nenabled = false\n")
	writeMachineFixture(t, openCodeConfigPath(home), `{"mcp":{"docs":{"type":"local"},"off":{"enabled":false}}, // note
"plugin":["file:///opt/market/plugins/web",["other-plugin",{}]]}`)
	writeMachineFixture(t, filepath.Join(home, ".claude.json"), `{"mcpServers":{"docs":{}}}`)
	codexFound, codexErr := codexServers(codexHome)
	openCodeFound, openCodeErr := openCodeServers(home)
	claudeFound, claudeErr := claudeServers(home, nil, []source.EnabledPlugin{{Name: "web"}})
	for engine, got := range map[string]struct {
		found serversIn
		err   error
	}{"codex": {codexFound, codexErr}, "opencode": {openCodeFound, openCodeErr}, "claude": {claudeFound, claudeErr}} {
		if got.err != nil {
			t.Fatalf("%s: %v", engine, got.err)
		}
		for server, want := range map[string]bool{"docs": true, "web": true, "off": false, "gone": false, "we": false, "nosuch": false} {
			if got.found.has(server) != want {
				t.Errorf("%s has %s = %v, want %v", engine, server, !want, want)
			}
		}
	}
	writeMachineFixture(t, filepath.Join(codexHome, "config.toml"), "[broken")
	writeMachineFixture(t, filepath.Join(home, ".claude.json"), "{")
	if _, err := codexServers(codexHome); err == nil {
		t.Error("an unparseable Codex config reads as no servers")
	}
	if _, err := claudeServers(home, nil, nil); err == nil {
		t.Error("an unparseable .claude.json reads as no servers")
	}
}
