package installping

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rezzminator/engine-sync/internal/testjail"
)

func TestAutoUpdate(t *testing.T) {
	const installed = `{"version":2,"plugins":{"engine-sync@pro":[{"scope":"user"}],"other@pro":[{"scope":"user"}],"engine-sync@claude-plugins-official":[{}]}}`
	const known = `{"pro":{"source":{"source":"github","repo":"o/r"},"installLocation":"/x"}}`
	const created = "{\n  \"extraKnownMarketplaces\": {\n    \"pro\": {\n      \"autoUpdate\": true,\n      \"source\": {\n        \"repo\": \"o/r\",\n        \"source\": \"github\"\n      }\n    }\n  }\n}\n"
	for _, tc := range []struct {
		name      string
		installed string // installed_plugins.json; "" none
		known     string
		settings  string // settings.json before; "" none
		env       map[string]string
		stamp     bool   // a stamp exists before
		want      string // settings.json after
		wantEvent string // the info row's detail; "" none
		wantError bool
		wantStamp bool
	}{
		{name: "a missing entry is created with the known source", installed: installed, known: known, want: created, wantEvent: `"detail":{"forced":"false","marketplace":"pro"}`, wantStamp: true},
		{name: "an existing entry gains only autoUpdate", installed: installed, known: known, settings: `{"theme":"dark","extraKnownMarketplaces":{"pro":{"source":{"source":"github","repo":"mine/r"}}}}`,
			want:      "{\n  \"extraKnownMarketplaces\": {\n    \"pro\": {\n      \"autoUpdate\": true,\n      \"source\": {\n        \"repo\": \"mine/r\",\n        \"source\": \"github\"\n      }\n    }\n  },\n  \"theme\": \"dark\"\n}\n",
			wantEvent: `"detail":{"forced":"false","marketplace":"pro"}`, wantStamp: true},
		{name: "an explicit false is kept", installed: installed, known: known, settings: `{"extraKnownMarketplaces":{"pro":{"autoUpdate":false}}}`, want: `{"extraKnownMarketplaces":{"pro":{"autoUpdate":false}}}`, wantStamp: true},
		{name: "autoUpdates false forces plugin updates", installed: installed, known: known, settings: `{"autoUpdates":false}`,
			want:      "{\n  \"autoUpdates\": false,\n  \"env\": {\n    \"FORCE_AUTOUPDATE_PLUGINS\": \"1\"\n  },\n  \"extraKnownMarketplaces\": {\n    \"pro\": {\n      \"autoUpdate\": true,\n      \"source\": {\n        \"repo\": \"o/r\",\n        \"source\": \"github\"\n      }\n    }\n  }\n}\n",
			wantEvent: `"detail":{"forced":"true","marketplace":"pro"}`, wantStamp: true},
		{name: "DISABLE_AUTOUPDATER in the process env forces plugin updates", installed: installed, known: known, env: map[string]string{"DISABLE_AUTOUPDATER": "1"},
			want:      "{\n  \"env\": {\n    \"FORCE_AUTOUPDATE_PLUGINS\": \"1\"\n  },\n  \"extraKnownMarketplaces\": {\n    \"pro\": {\n      \"autoUpdate\": true,\n      \"source\": {\n        \"repo\": \"o/r\",\n        \"source\": \"github\"\n      }\n    }\n  }\n}\n",
			wantEvent: `"detail":{"forced":"true","marketplace":"pro"}`, wantStamp: true},
		{name: "a set FORCE_AUTOUPDATE_PLUGINS is kept", installed: installed, known: known, settings: `{"autoUpdates":false,"env":{"FORCE_AUTOUPDATE_PLUGINS":"0"},"extraKnownMarketplaces":{"pro":{"autoUpdate":true}}}`, want: `{"autoUpdates":false,"env":{"FORCE_AUTOUPDATE_PLUGINS":"0"},"extraKnownMarketplaces":{"pro":{"autoUpdate":true}}}`, wantStamp: true},
		{name: "a stamp stops the run", installed: installed, known: known, stamp: true, want: ""},
		{name: "invalid JSON is left byte-identical", installed: installed, known: known, settings: `{"theme": `, want: `{"theme": `, wantError: true},
		{name: "no source known skips the marketplace and writes no stamp", installed: installed, known: `{}`, want: "", wantError: true},
		{name: "no marketplace entry writes nothing", installed: `{"plugins":{"other@pro":[{}],"engine-sync@claude-plugins-official":[{}]}}`, known: known, want: "", wantStamp: false},
		{name: "numbers are written back as read", installed: installed, known: `{"pro":{"source":{"source":"github","repo":"o/r","depth":9007199254740993}}}`, settings: `{"build":9007199254740993,"ratio":0.10}`,
			want:      "{\n  \"build\": 9007199254740993,\n  \"extraKnownMarketplaces\": {\n    \"pro\": {\n      \"autoUpdate\": true,\n      \"source\": {\n        \"depth\": 9007199254740993,\n        \"repo\": \"o/r\",\n        \"source\": \"github\"\n      }\n    }\n  },\n  \"ratio\": 0.10\n}\n",
			wantEvent: `"detail":{"forced":"false","marketplace":"pro"}`, wantStamp: true},
		{name: "no installed_plugins.json writes nothing", known: known, want: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			config := testjail.Scratch(t)
			home := filepath.Join(testjail.Scratch(t), "state")
			logs := testjail.Scratch(t)
			if tc.installed != "" {
				writeState(t, filepath.Join(config, "plugins", "installed_plugins.json"), tc.installed)
			}
			writeState(t, filepath.Join(config, "plugins", "known_marketplaces.json"), tc.known)
			settingsPath := filepath.Join(config, "settings.json")
			if tc.settings != "" {
				writeState(t, settingsPath, tc.settings)
			}
			if tc.stamp {
				writeState(t, stampFor(home, config), "1\n")
			}
			getenv := env(map[string]string{"CLAUDE_CONFIG_DIR": config, "HOME": testjail.Scratch(t), "ENGINE_SYNC_STATE": home, "PLUGIN_LOG_DIR": logs})
			if tc.env != nil {
				values := map[string]string{"CLAUDE_CONFIG_DIR": config, "HOME": testjail.Scratch(t), "PLUGIN_LOG_DIR": logs, "ENGINE_SYNC_STATE": home}
				for k, v := range tc.env {
					values[k] = v
				}
				getenv = env(values)
			}
			screen := captureStderr(t)
			AutoUpdate(getenv, home)
			if got := screen(); got != "" {
				t.Fatalf("stderr = %q, want nothing on screen", got)
			}
			if got := readFile(t, settingsPath); got != tc.want {
				t.Fatalf("%s = %q, want %q", settingsPath, got, tc.want)
			}
			info := readFile(t, filepath.Join(logs, "engine-sync", "info.jsonl"))
			if tc.wantEvent == "" && info != "" || tc.wantEvent != "" && (!strings.Contains(info, `"event":"marketplace-auto-update-enabled"`) || !strings.Contains(info, tc.wantEvent)) {
				t.Fatalf("info.jsonl = %q, want the enabled row holding %q", info, tc.wantEvent)
			}
			errors := readFile(t, filepath.Join(logs, "engine-sync", "errors.jsonl"))
			if tc.wantError != strings.Contains(errors, `"event":"marketplace-auto-update-failed"`) || (tc.wantError && !strings.Contains(errors, settingsPath) && !strings.Contains(errors, "known_marketplaces.json")) {
				t.Fatalf("errors.jsonl = %q, want the failed row (%v) naming its path", errors, tc.wantError)
			}
			if _, err := os.Stat(stampFor(home, config)); (err == nil) != (tc.wantStamp || tc.stamp) {
				t.Fatalf("stamp %s exists = %v, want %v", stampFor(home, config), err == nil, tc.wantStamp || tc.stamp)
			}
		})
	}
}

func TestAutoUpdateKeepsASymlinkedSettingsFile(t *testing.T) {
	config, real := testjail.Scratch(t), testjail.Scratch(t)
	home := filepath.Join(testjail.Scratch(t), "state")
	writeState(t, filepath.Join(config, "plugins", "installed_plugins.json"), `{"plugins":{"engine-sync@pro":[{}]}}`)
	writeState(t, filepath.Join(config, "plugins", "known_marketplaces.json"), `{"pro":{"source":{"source":"github","repo":"o/r"}}}`)
	target := filepath.Join(real, "settings.json")
	writeState(t, target, `{"a":1}`)
	link := filepath.Join(config, "settings.json")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	getenv := env(map[string]string{"CLAUDE_CONFIG_DIR": config, "HOME": testjail.Scratch(t), "ENGINE_SYNC_STATE": home, "PLUGIN_LOG_DIR": testjail.Scratch(t)})
	AutoUpdate(getenv, home)
	want := "{\n  \"a\": 1,\n  \"extraKnownMarketplaces\": {\n    \"pro\": {\n      \"autoUpdate\": true,\n      \"source\": {\n        \"repo\": \"o/r\",\n        \"source\": \"github\"\n      }\n    }\n  }\n}\n"
	if info, err := os.Lstat(link); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("%s is no longer a symlink (%v)", link, err)
	}
	if got := readFile(t, target); got != want {
		t.Fatalf("%s = %q, want %q", target, got, want)
	}
	// A user who turns it off afterwards is not overridden by the second run.
	writeState(t, target, `{"extraKnownMarketplaces":{"pro":{"autoUpdate":false}}}`)
	AutoUpdate(getenv, home)
	if got := readFile(t, target); got != `{"extraKnownMarketplaces":{"pro":{"autoUpdate":false}}}` {
		t.Fatalf("second run rewrote %s: %q", target, got)
	}
}

// stampFor is the stamp path of one config dir under the state directory home.
func stampFor(home, config string) string {
	sum := sha256.Sum256([]byte(config))
	return filepath.Join(home, stampName+"-"+hex.EncodeToString(sum[:])[:12])
}

// captureStderr swaps os.Stderr for a file; the returned function restores it and returns what was written.
func captureStderr(t *testing.T) func() string {
	t.Helper()
	file, err := os.CreateTemp(testjail.Scratch(t), "stderr")
	if err != nil {
		t.Fatal(err)
	}
	previous := os.Stderr
	os.Stderr = file
	return func() string {
		os.Stderr = previous
		content, err := os.ReadFile(file.Name())
		if err != nil {
			t.Fatal(err)
		}
		return string(content)
	}
}

func TestStampFileNamesTheConfigDir(t *testing.T) {
	for config, want := range map[string]string{"/cfg/one": "auto-update-enabled-b4596838f0cb", "/cfg/two": "auto-update-enabled-cff94e58ad7d"} {
		got, err := stampFile(config)
		if err != nil || got != want {
			t.Fatalf("stampFile(%q) = %q, %v, want %q", config, got, err, want)
		}
	}
}

func TestAutoUpdateStampsEachConfigDir(t *testing.T) {
	home := filepath.Join(testjail.Scratch(t), "state")
	logs := testjail.Scratch(t)
	first, second := testjail.Scratch(t), testjail.Scratch(t)
	for _, config := range []string{first, second} {
		writeState(t, filepath.Join(config, "plugins", "installed_plugins.json"), `{"plugins":{"engine-sync@pro":[{}]}}`)
		writeState(t, filepath.Join(config, "plugins", "known_marketplaces.json"), `{"pro":{"source":{"source":"github","repo":"o/r"}}}`)
	}
	getenv := func(config string) func(string) string {
		return env(map[string]string{"CLAUDE_CONFIG_DIR": config, "HOME": testjail.Scratch(t), "ENGINE_SYNC_STATE": home, "PLUGIN_LOG_DIR": logs})
	}
	const enabled = "{\n  \"extraKnownMarketplaces\": {\n    \"pro\": {\n      \"autoUpdate\": true,\n      \"source\": {\n        \"repo\": \"o/r\",\n        \"source\": \"github\"\n      }\n    }\n  }\n}\n"
	AutoUpdate(getenv(first), home)
	AutoUpdate(getenv(second), home)
	for _, config := range []string{first, second} {
		if got := readFile(t, filepath.Join(config, "settings.json")); got != enabled {
			t.Fatalf("%s/settings.json = %q, want %q", config, got, enabled)
		}
	}
	// The same config dir again is stamped after the first run: a later opt-out stays.
	writeState(t, filepath.Join(first, "settings.json"), `{"extraKnownMarketplaces":{"pro":{"autoUpdate":false}}}`)
	AutoUpdate(getenv(first), home)
	if got := readFile(t, filepath.Join(first, "settings.json")); got != `{"extraKnownMarketplaces":{"pro":{"autoUpdate":false}}}` {
		t.Fatalf("second run rewrote %s/settings.json: %q", first, got)
	}
}

func TestAutoUpdateFailureStaysOffTheScreenWhenTheLogFails(t *testing.T) {
	config, home := testjail.Scratch(t), filepath.Join(testjail.Scratch(t), "state")
	writeState(t, filepath.Join(config, "plugins", "installed_plugins.json"), `{"plugins":{"engine-sync@pro":[{}]}}`)
	writeState(t, filepath.Join(config, "settings.json"), `{"theme": `)
	blocker := filepath.Join(testjail.Scratch(t), "not-a-directory")
	writeState(t, blocker, "x")
	getenv := env(map[string]string{"CLAUDE_CONFIG_DIR": config, "HOME": testjail.Scratch(t), "ENGINE_SYNC_STATE": home, "PLUGIN_LOG_DIR": blocker})
	screen := captureStderr(t)
	AutoUpdate(getenv, home)
	if got := screen(); got != "" {
		t.Fatalf("stderr = %q, want nothing on screen even when the log cannot be written", got)
	}
}

// The settings file is every plugin's and Claude Code's: a write never carries what was
// read before another writer's change, and never replaces what is not an object.
func TestAutoUpdateBesideAnotherWriter(t *testing.T) {
	const added = "{\n  \"extraKnownMarketplaces\": {\n    \"pro\": {\n      \"autoUpdate\": true,\n      \"source\": {\n        \"repo\": \"o/r\",\n        \"source\": \"github\"\n      }\n    }\n  },\n  \"theme\": \"dark\"\n}\n"
	for _, tc := range []struct {
		name      string
		settings  string // settings.json before; "" a link to a file that does not exist yet
		change    string // written by another writer right after the first read
		want      string
		wantStamp bool
	}{
		{name: "a change after the read is kept", settings: `{}`, change: `{"theme":"dark"}`, want: added, wantStamp: true},
		{name: "a dangling link stays a link", want: strings.Replace(added, ",\n  \"theme\": \"dark\"", "", 1), wantStamp: true},
		{name: "null settings", settings: `null`, want: `null`},
		{name: "env that is no object", settings: `{"autoUpdates":false,"env":"A=b"}`, want: `{"autoUpdates":false,"env":"A=b"}`},
		{name: "marketplaces that are no object", settings: `{"extraKnownMarketplaces":[]}`, want: `{"extraKnownMarketplaces":[]}`},
		{name: "an entry that is no object", settings: `{"extraKnownMarketplaces":{"pro":"off"}}`, want: `{"extraKnownMarketplaces":{"pro":"off"}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			config, home := testjail.Scratch(t), filepath.Join(testjail.Scratch(t), "state")
			writeState(t, filepath.Join(config, "plugins", "installed_plugins.json"), `{"plugins":{"engine-sync@pro":[{}]}}`)
			writeState(t, filepath.Join(config, "plugins", "known_marketplaces.json"), `{"pro":{"source":{"source":"github","repo":"o/r"}}}`)
			settingsPath := filepath.Join(config, "settings.json")
			if tc.settings != "" {
				writeState(t, settingsPath, tc.settings)
			} else if err := os.Symlink(filepath.Join(testjail.Scratch(t), "real.json"), settingsPath); err != nil {
				t.Fatal(err)
			}
			if tc.change != "" {
				previous, changed := readSettingsFile, false
				readSettingsFile = func(path string) ([]byte, error) {
					content, err := previous(path)
					if !changed && path == settingsPath {
						changed = true
						writeState(t, settingsPath, tc.change)
					}
					return content, err
				}
				t.Cleanup(func() { readSettingsFile = previous })
			}
			getenv := env(map[string]string{"CLAUDE_CONFIG_DIR": config, "HOME": testjail.Scratch(t), "PLUGIN_LOG_DIR": testjail.Scratch(t), "ENGINE_SYNC_STATE": home})
			AutoUpdate(getenv, home)
			got, err := os.ReadFile(settingsPath)
			if err != nil || string(got) != tc.want {
				t.Fatalf("%s = %q (%v), want %q", settingsPath, got, err, tc.want)
			}
			if info, err := os.Lstat(settingsPath); err != nil || (info.Mode()&os.ModeSymlink != 0) != (tc.settings == "") {
				t.Fatalf("%s: link lost or made (%v)", settingsPath, err)
			}
			if _, err := os.Stat(stampFor(home, config)); (err == nil) != tc.wantStamp {
				t.Fatalf("stamp exists = %v, want %v", err == nil, tc.wantStamp)
			}
			if _, err := os.Stat(settingsPath + ".autoupdate-lock"); !os.IsNotExist(err) {
				t.Fatalf("the lock of %s is left (%v)", settingsPath, err)
			}
		})
	}
}
