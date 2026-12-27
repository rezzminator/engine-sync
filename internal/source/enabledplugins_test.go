package source

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/rezzminator/engine-sync/internal/testjail"
)

// TestEnabledPlugins: only enabled plugins, each with its own agents; one no
// record resolves is an error beside the others.
func TestEnabledPlugins(t *testing.T) {
	dir := testjail.Scratch(t)
	for path, body := range map[string]string{
		"settings.json":                  `{"enabledPlugins":{"kit@m":true,"bare@m":true,"off@m":false,"lost@m":true}}`,
		"plugins/installed_plugins.json": `{"plugins":{"kit@m":[{"installPath":"` + dir + `/kit"}],"bare@m":[{"installPath":"` + dir + `/bare"}],"off@m":[{"installPath":"` + dir + `/kit"}]}}`,
		"kit/agents/scan.md":             "x",
		"kit/agents/README.md":           "x",
		"kit/agents/notes.txt":           "x",
		"bare/plugin.json":               "{}",
	} {
		full := filepath.Join(dir, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := EnabledPlugins(dir)
	want := []EnabledPlugin{{Name: "bare", Marketplace: "m"}, {Name: "kit", Marketplace: "m", Agents: []string{"scan"}}, {Name: "lost", Marketplace: "m"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("plugins %+v, want %+v", got, want)
	}
	if err == nil || !strings.HasPrefix(err.Error(), "plugin lost@m: no record under ") {
		t.Errorf("error %v does not name the unresolved plugin", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := EnabledPlugins(dir); got != nil || err == nil {
		t.Errorf("broken settings: %v, %v; want an error and no plugin", got, err)
	}
}
