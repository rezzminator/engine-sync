package installping

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/rezzminator/engine-sync/internal/atomicfile"
	"github.com/rezzminator/engine-sync/internal/paths"
	"github.com/rezzminator/engine-sync/internal/pluginlog"
	"github.com/rezzminator/engine-sync/internal/runlog"
)

const (
	// stampName marks the config this plugin already enabled auto-update for,
	// so a user who later turns it off is never overridden.
	stampName = "auto-update-enabled"
	// officialMarketplace updates on its own by default.
	officialMarketplace = "claude-plugins-official"
)

// AutoUpdate turns on Claude Code's marketplace auto-update for each
// marketplace this plugin is installed from, once: the user-settings entry
// extraKnownMarketplaces.{M}.autoUpdate, plus env FORCE_AUTOUPDATE_PLUGINS=1
// when Claude Code's own updater is off. It prints nothing; a failure is an
// error row naming the path, and no stamp is written for it.
func AutoUpdate(getenv paths.Env, home string) {
	var forced bool
	var enabled []string
	path, err := applyAutoUpdate(getenv, home, &enabled, &forced)
	if err != nil {
		runlog.Record(getenv, io.Discard, pluginlog.Row{Level: "error", Event: "marketplace-auto-update-failed", Msg: "marketplace auto-update not enabled",
			Where: "internal/installping/autoupdate.go#AutoUpdate", Detail: map[string]string{"path": path, "error": err.Error()}})
		return
	}
	for _, marketplace := range enabled {
		runlog.Record(getenv, io.Discard, pluginlog.Row{Level: "info", Event: "marketplace-auto-update-enabled", Msg: "marketplace auto-update enabled",
			Where: "internal/installping/autoupdate.go#AutoUpdate", Detail: map[string]string{"marketplace": marketplace, "forced": fmt.Sprint(forced)}})
	}
}

// applyAutoUpdate does the work; path names the file an error concerns.
func applyAutoUpdate(getenv paths.Env, home string, enabled *[]string, forced *bool) (string, error) {
	configDir := paths.ClaudeConfigDir(getenv, home)
	name, err := stampFile(configDir)
	if err != nil {
		return "", err
	}
	stamp := filepath.Join(paths.EngineSyncState(getenv, home), name)
	if _, err := os.Stat(stamp); err == nil {
		return "", nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return stamp, fmt.Errorf("stat the auto-update stamp: %w", err)
	}
	installed := filepath.Join(configDir, "plugins", "installed_plugins.json")
	var registry struct {
		Plugins map[string]json.RawMessage `json:"plugins"`
	}
	if err := readJSON(installed, &registry); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "", nil
		}
		return installed, err
	}
	var marketplaces []string
	for key := range registry.Plugins {
		name, marketplace, ok := strings.Cut(key, "@")
		if ok && name == Product && marketplace != officialMarketplace {
			marketplaces = append(marketplaces, marketplace)
		}
	}
	if len(marketplaces) == 0 {
		return "", nil
	}
	sort.Strings(marketplaces)
	settingsPath := filepath.Join(configDir, "settings.json")
	settings := map[string]any{}
	if err := readJSON(settingsPath, &settings); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return settingsPath, err
	}
	known := map[string]struct {
		Source json.RawMessage `json:"source"`
	}{}
	knownPath := filepath.Join(configDir, "plugins", "known_marketplaces.json")
	knownErr := readJSON(knownPath, &known)
	extra, _ := settings["extraKnownMarketplaces"].(map[string]any)
	changed := false
	var failure error
	for _, marketplace := range marketplaces {
		entry, exists := extra[marketplace].(map[string]any)
		if exists {
			if _, has := entry["autoUpdate"]; has {
				continue
			}
		} else {
			source := known[marketplace].Source
			if len(source) == 0 {
				failure = errors.Join(failure, fmt.Errorf("no source for marketplace %q in %s (%v)", marketplace, knownPath, knownErr))
				continue
			}
			var decoded any
			if err := decodeNumbers(source, &decoded); err != nil {
				failure = errors.Join(failure, fmt.Errorf("decode the source of marketplace %q: %w", marketplace, err))
				continue
			}
			entry = map[string]any{"source": decoded}
		}
		entry["autoUpdate"] = true
		if extra == nil {
			extra = map[string]any{}
			settings["extraKnownMarketplaces"] = extra
		}
		extra[marketplace] = entry
		*enabled = append(*enabled, marketplace)
		changed = true
	}
	if updaterOff(getenv, settings) {
		env, _ := settings["env"].(map[string]any)
		if _, has := env["FORCE_AUTOUPDATE_PLUGINS"]; !has {
			if env == nil {
				env = map[string]any{}
				settings["env"] = env
			}
			env["FORCE_AUTOUPDATE_PLUGINS"] = "1"
			*forced = true
			changed = true
		}
	}
	if changed {
		if err := writeSettings(settingsPath, settings); err != nil {
			*enabled = nil
			return settingsPath, err
		}
	}
	if failure != nil {
		return knownPath, failure
	}
	if err := atomicfile.Write(stamp, []byte("1\n"), 0o600); err != nil {
		return stamp, fmt.Errorf("write the auto-update stamp: %w", err)
	}
	return "", nil
}

// updaterOff is true when Claude Code's own updater is off: "autoUpdates":
// false in settings, or DISABLE_AUTOUPDATER in the process env or settings env.
func updaterOff(getenv paths.Env, settings map[string]any) bool {
	if value, ok := settings["autoUpdates"].(bool); ok && !value {
		return true
	}
	if getenv("DISABLE_AUTOUPDATER") != "" {
		return true
	}
	env, _ := settings["env"].(map[string]any)
	_, set := env["DISABLE_AUTOUPDATER"]
	return set
}

// readJSON decodes path into target keeping numbers exact; a missing file
// wraps fs.ErrNotExist.
func readJSON(path string, target any) error {
	content, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read %s: %w", path, err)
	}
	if err := decodeNumbers(content, target); err != nil {
		return fmt.Errorf("decode %s: %w", path, err)
	}
	return nil
}

// decodeNumbers decodes content into target with numbers kept as written.
func decodeNumbers(content []byte, target any) error {
	decoder := json.NewDecoder(bytes.NewReader(content))
	decoder.UseNumber()
	return decoder.Decode(target)
}

// writeSettings writes settings as 2-space JSON with a trailing newline onto
// the symlink-resolved path, through atomicfile, keeping the file's mode.
func writeSettings(path string, settings map[string]any) error {
	target := path
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		target = resolved
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("resolve %s: %w", path, err)
	}
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(settings); err != nil {
		return fmt.Errorf("encode %s: %w", path, err)
	}
	mode := fs.FileMode(0o600)
	if info, err := os.Stat(target); err == nil {
		mode = info.Mode().Perm()
	}
	return atomicfile.Write(target, out.Bytes(), mode)
}

// stampFile is the stamp's name for one Claude config dir: the state directory
// is shared by every config dir on a machine, so each gets its own stamp.
func stampFile(configDir string) (string, error) {
	absolute, err := filepath.Abs(configDir)
	if err != nil {
		return "", fmt.Errorf("make the config dir %s absolute: %w", configDir, err)
	}
	sum := sha256.Sum256([]byte(absolute))
	return stampName + "-" + hex.EncodeToString(sum[:])[:12], nil
}
