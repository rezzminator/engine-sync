package source

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// EnabledPlugin is one plugin a Claude config dir enables and the agents its
// root ships.
type EnabledPlugin struct {
	Name, Marketplace string
	Agents            []string // the base names of {root}/agents/*.md, without .md
}

// EnabledPlugins is every plugin configDir enables. A record or an agents
// folder that cannot be read, or a root no record resolves, is an error beside
// the plugins that could be read, never an absent plugin.
func EnabledPlugins(configDir string) ([]EnabledPlugin, error) {
	records := loadPluginRecords(configDir)
	keys, err := records.enabled("")
	if err != nil {
		return nil, err
	}
	var plugins []EnabledPlugin
	var failed []error
	for _, key := range keys {
		name, marketplace, _ := strings.Cut(key, "@")
		plugin := EnabledPlugin{Name: name, Marketplace: marketplace}
		root, err := records.root(name, key)
		if err == nil && root == "" {
			err = fmt.Errorf("no record under %s names its root", filepath.Join(configDir, "plugins"))
		}
		var entries []os.DirEntry
		if err == nil {
			entries, err = os.ReadDir(filepath.Join(root, "agents"))
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			failed = append(failed, fmt.Errorf("plugin %s: %w", key, err))
		}
		for _, entry := range entries {
			if stem, ok := strings.CutSuffix(entry.Name(), ".md"); ok && !entry.IsDir() && stem != "README" {
				plugin.Agents = append(plugin.Agents, stem)
			}
		}
		plugins = append(plugins, plugin)
	}
	return plugins, errors.Join(failed...)
}
