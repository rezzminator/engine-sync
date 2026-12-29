package rulehook

import (
	"path/filepath"
	"testing"

	"github.com/rezzminator/engine-sync/internal/paths"
	"github.com/rezzminator/engine-sync/internal/source"
	"github.com/rezzminator/engine-sync/internal/testjail"
)

// A plugin enabled only in a second targeted config dir is named by its Codex
// role in a delivered global rule, as `global` names it in a compiled one.
func TestADeliveredGlobalRuleNamesThePluginsOfEveryTargetedDir(t *testing.T) {
	home := testjail.Scratch(t)
	first, second := filepath.Join(home, ".claude"), filepath.Join(home, "second")
	market := filepath.Join(home, "market")
	for path, body := range map[string]string{
		filepath.Join(first, "engine-sync.json"):                    `{"version":1,"machine":{"plugins":["flights"]},"targets":{"claudeConfigDirs":["` + first + `","` + second + `"]}}`,
		filepath.Join(second, "settings.json"):                      `{"enabledPlugins":{"flights@team-market":true}}`,
		filepath.Join(second, "plugins", "known_marketplaces.json"): `{"team-market":{"source":{"source":"directory","path":"` + market + `"},"installLocation":"` + market + `"}}`,
		filepath.Join(market, ".claude-plugin", "marketplace.json"): `{"name":"team-market","plugins":[{"name":"flights","source":"./flights"}]}`,
		filepath.Join(market, "flights", "agents", "lander.md"):     "---\nname: lander\ndescription: lands\n---\nLand.\n",
	} {
		put(t, path, body, 0o600)
	}
	got, err := compiledBody(paths.Getenv, source.Rule{Body: "Hand to flights:lander.", Path: filepath.Join(first, "rules", "a.md")}, "", home, first)
	if err != nil || got != "Hand to flights-lander." {
		t.Errorf("delivered %q, %v", got, err)
	}
}
