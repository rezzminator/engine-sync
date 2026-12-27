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
	"slices"
	"sort"
	"strings"
	"time"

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
	if path, err := writeAutoUpdate(getenv, configDir, marketplaces, enabled, forced); err != nil {
		return path, err
	}
	if err := atomicfile.Write(stamp, []byte("1\n"), 0o600); err != nil {
		return stamp, fmt.Errorf("write the auto-update stamp: %w", err)
	}
	return "", nil
}

// writeAutoUpdate sets the keys in the user settings under the lock every plugin's
// auto-update writer takes, and returns only once a fresh read shows them there; path
// names the file an error concerns. A writer that does not take the lock (Claude Code
// itself) loses nothing: the file is read again right before the write.
func writeAutoUpdate(getenv paths.Env, configDir string, marketplaces []string, enabled *[]string, forced *bool) (string, error) {
	settingsPath := filepath.Join(configDir, "settings.json")
	target, err := settingsTarget(settingsPath)
	if err != nil {
		return settingsPath, err
	}
	unlock, err := lockSettings(target)
	if err != nil {
		return settingsPath, err
	}
	defer unlock()
	known := map[string]struct {
		Source json.RawMessage `json:"source"`
	}{}
	knownPath := filepath.Join(configDir, "plugins", "known_marketplaces.json")
	knownErr := readJSON(knownPath, &known)
	for attempt := 1; ; attempt++ {
		before, err := readSettings(settingsPath)
		if err != nil {
			return settingsPath, err
		}
		settings, err := decodeSettings(settingsPath, before)
		if err != nil {
			return settingsPath, err
		}
		extra, _ := settings["extraKnownMarketplaces"].(map[string]any)
		var added []string
		var failure error
		for _, marketplace := range marketplaces {
			value, present := extra[marketplace]
			entry, exists := value.(map[string]any)
			if present && !exists {
				return settingsPath, fmt.Errorf("%s: the entry of marketplace %q is not a JSON object; nothing is written", settingsPath, marketplace)
			}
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
			added = append(added, marketplace)
		}
		forcing := false
		if updaterOff(getenv, settings) {
			env, _ := settings["env"].(map[string]any)
			if _, has := env["FORCE_AUTOUPDATE_PLUGINS"]; !has {
				if env == nil {
					env = map[string]any{}
					settings["env"] = env
				}
				env["FORCE_AUTOUPDATE_PLUGINS"] = "1"
				forcing = true
			}
		}
		if len(added) == 0 && !forcing {
			return knownPath, failure
		}
		if attempt > settingsAttempts {
			return settingsPath, fmt.Errorf("%s still lacks the keys after %d tries: another program keeps rewriting it", settingsPath, settingsAttempts)
		}
		now, err := readSettings(settingsPath)
		if err != nil {
			return settingsPath, err
		}
		if (now == nil) != (before == nil) || !bytes.Equal(now, before) {
			continue
		}
		if err := writeSettings(target, settings); err != nil {
			return settingsPath, err
		}
		for _, marketplace := range added {
			if !slices.Contains(*enabled, marketplace) {
				*enabled = append(*enabled, marketplace)
			}
		}
		*forced = *forced || forcing
	}
}

// settingsAttempts is how many times a write is tried while another program keeps changing the file.
const settingsAttempts = 5

// readFile is the seam a test changes the settings through, between a read and the write.
var readSettingsFile = os.ReadFile

// readSettings is the settings file's bytes, nil when there is none.
func readSettings(path string) ([]byte, error) {
	content, err := readSettingsFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	return content, nil
}

// decodeSettings refuses whatever a write would replace: a file, "env" or
// "extraKnownMarketplaces" that is not a JSON object.
func decodeSettings(path string, content []byte) (map[string]any, error) {
	if content == nil {
		return map[string]any{}, nil
	}
	var value any
	if err := decodeNumbers(content, &value); err != nil {
		return nil, fmt.Errorf("decode %s: %w", path, err)
	}
	settings, ok := value.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%s does not hold a JSON object", path)
	}
	for _, key := range []string{"extraKnownMarketplaces", "env"} {
		held, present := settings[key]
		if _, ok := held.(map[string]any); present && !ok {
			return nil, fmt.Errorf("%s: %q is not a JSON object; nothing is written", path, key)
		}
	}
	return settings, nil
}

// settingsTarget follows path's links, a dangling one included, so a write never replaces a link.
func settingsTarget(path string) (string, error) {
	target := path
	for range 40 {
		link, err := os.Readlink(target)
		if err != nil {
			if info, statErr := os.Lstat(target); errors.Is(statErr, fs.ErrNotExist) || (statErr == nil && info.Mode()&fs.ModeSymlink == 0) {
				return target, nil
			}
			return "", fmt.Errorf("resolve %s: %w", path, err)
		}
		if !filepath.IsAbs(link) {
			parent, err := filepath.EvalSymlinks(filepath.Dir(target))
			if err != nil {
				return "", fmt.Errorf("resolve %s: %w", path, err)
			}
			link = filepath.Join(parent, link)
		}
		target = link
	}
	return "", fmt.Errorf("resolve %s: too many links", path)
}

// lockSettings takes the directory `{target}.autoupdate-lock`; one older than a
// minute was left by a writer that died.
func lockSettings(target string) (func(), error) {
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		return nil, fmt.Errorf("create the directory of %s: %w", target, err)
	}
	lock := target + ".autoupdate-lock"
	for range 50 {
		err := os.Mkdir(lock, 0o700)
		if err == nil {
			// A lock that stays is removed by the next writer once it is a minute old.
			return func() { _ = os.Remove(lock) }, nil
		}
		if !errors.Is(err, fs.ErrExist) {
			return nil, fmt.Errorf("lock %s: %w", target, err)
		}
		if info, statErr := os.Stat(lock); statErr == nil && time.Since(info.ModTime()) > time.Minute {
			_ = os.Remove(lock) // a failed removal shows as the lock still held below
		}
		time.Sleep(100 * time.Millisecond)
	}
	return nil, fmt.Errorf("another writer holds %s", lock)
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
// the link-resolved target, through atomicfile, keeping the file's mode.
func writeSettings(target string, settings map[string]any) error {
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(settings); err != nil {
		return fmt.Errorf("encode %s: %w", target, err)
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
