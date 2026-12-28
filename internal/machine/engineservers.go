package machine

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/rezzminator/engine-sync/internal/paths"
	"github.com/rezzminator/engine-sync/internal/source"
)

// serversIn is what one engine's configuration declares: its MCP servers, and
// the plugins that may bring a server of their own name.
type serversIn struct {
	Path    string
	Names   []string
	Plugins []string
}

// has reports whether server is declared by name, or by a plugin whose name or
// path holds it as a whole segment.
func (s serversIn) has(server string) bool {
	return slices.Contains(s.Names, server) || slices.ContainsFunc(s.Plugins, func(plugin string) bool {
		return slices.Contains(strings.FieldsFunc(plugin, func(r rune) bool { return r == '/' || r == '@' }), server)
	})
}

type switchable struct {
	Enabled *bool `toml:"enabled" json:"enabled"`
}

func (s switchable) on() bool { return s.Enabled == nil || *s.Enabled }

// codexServers reads {home}/config.toml; an absent file declares nothing.
func codexServers(home string) (serversIn, error) {
	found := serversIn{Path: filepath.Join(home, "config.toml")}
	raw, err := paths.ReadRegular(found.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return found, nil
	}
	if err != nil {
		return found, err
	}
	var document struct {
		Servers map[string]switchable `toml:"mcp_servers"`
		Plugins map[string]switchable `toml:"plugins"`
	}
	if err := toml.Unmarshal(raw, &document); err != nil {
		return found, fmt.Errorf("parse %s: %w", found.Path, err)
	}
	for name, server := range document.Servers {
		if server.on() {
			found.Names = append(found.Names, name)
		}
	}
	for name, plugin := range document.Plugins {
		if plugin.on() {
			found.Plugins = append(found.Plugins, name)
		}
	}
	return found, nil
}

// openCodeServers reads the global OpenCode config's mcp and plugin keys, and
// the plugin files OpenCode loads from the folders beside the config: each
// serves its tools under its own name, as `crosschat.js` does.
func openCodeServers(home string) (serversIn, error) {
	config, err := readOpenCodeConfig(home)
	found := serversIn{Path: config.Path}
	if err != nil {
		return found, err
	}
	servers, _ := config.Document["mcp"].(map[string]any)
	for name, value := range servers {
		if server, _ := value.(map[string]any); server["enabled"] != false {
			found.Names = append(found.Names, name)
		}
	}
	plugins, _ := config.Document["plugin"].([]any)
	for _, value := range plugins {
		if pair, ok := value.([]any); ok && len(pair) > 0 {
			value = pair[0] // [plugin, options]
		}
		if plugin, ok := value.(string); ok {
			found.Plugins = append(found.Plugins, plugin)
		}
	}
	for _, folder := range []string{"plugins", "plugin"} {
		// The folder beside the config as written, never beside a symlink's target.
		dir := filepath.Join(filepath.Dir(openCodeConfigPath(home)), folder)
		entries, err := os.ReadDir(dir)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return found, fmt.Errorf("list OpenCode plugins %s: %w", dir, err)
		}
		for _, entry := range entries {
			extension := filepath.Ext(entry.Name())
			if extension != ".js" && extension != ".ts" {
				continue
			}
			info, err := os.Stat(filepath.Join(dir, entry.Name())) // a link counts as what it names
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				return found, fmt.Errorf("look at OpenCode plugin %s: %w", filepath.Join(dir, entry.Name()), err)
			}
			if !info.IsDir() {
				found.Names = append(found.Names, strings.TrimSuffix(entry.Name(), extension))
			}
		}
	}
	return found, nil
}

// claudeServers is what the served Claude config dirs declare: enabled
// plugins, and the user's own MCP servers.
func claudeServers(home string, configDirs []string, plugins []source.EnabledPlugin) (serversIn, error) {
	found := serversIn{}
	for _, plugin := range plugins {
		found.Plugins = append(found.Plugins, plugin.Name)
	}
	files := []string{filepath.Join(home, ".claude.json")}
	for _, dir := range configDirs {
		files = append(files, filepath.Join(dir, ".claude.json"))
	}
	var failed []error
	for _, file := range files {
		raw, err := paths.ReadRegular(file)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		var document struct {
			Servers map[string]json.RawMessage `json:"mcpServers"`
		}
		if err == nil {
			if err = json.Unmarshal(raw, &document); err != nil {
				err = fmt.Errorf("parse %s: %w", file, err)
			}
		}
		if err != nil {
			failed = append(failed, err)
		}
		for name := range document.Servers {
			found.Names = append(found.Names, name)
		}
	}
	return found, errors.Join(failed...)
}
