package installping

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rezzminator/engine-sync/internal/paths"
	"github.com/rezzminator/engine-sync/internal/testjail"
)

func TestMain(m *testing.M) { os.Exit(testjail.RunTests(m)) }

const storedID = "3f9c2a7e-1b4d-4e8a-9c2f-6d1e0b7a5c43"

// counter is a stand-in install counter: it keeps every request and answers status.
type counter struct {
	mu       sync.Mutex
	requests []string
	types    []string
	status   int
}

func serve(t *testing.T, status int) *counter {
	t.Helper()
	c := &counter{status: status}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		c.mu.Lock()
		c.requests = append(c.requests, r.Method+" "+r.URL.Path+" "+string(body))
		c.types = append(c.types, r.Header.Get("Content-Type"))
		c.mu.Unlock()
		w.WriteHeader(c.status)
		if c.status >= 400 {
			io.WriteString(w, "invalid body: version\n")
		}
	}))
	t.Cleanup(server.Close)
	previous := endpoint
	endpoint = server.URL + "/v1/ping"
	t.Cleanup(func() { endpoint = previous })
	return c
}

func (c *counter) seen() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.requests...)
}

func request(id, event string) string {
	return `POST /v1/ping {"id":"` + id + `","product":"engine-sync","version":"0.9.1","os":"` + runtime.GOOS + `","arch":"` + runtime.GOARCH + `","plugins":[],"event":"` + event + `"}`
}

// plugin is a scratch plugin root whose manifest holds version; "" writes no manifest.
func plugin(t *testing.T, version string) string {
	t.Helper()
	root := testjail.Scratch(t)
	if version != "" {
		writeState(t, filepath.Join(root, ".claude-plugin", "plugin.json"), `{"name":"engine-sync","version":"`+version+`"}`)
	}
	return root
}

func writeState(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(content)
}

// at is a clock stopped at now.
func at(now time.Time) func() time.Time { return func() time.Time { return now } }

// with is values plus name set to value, values left as given.
func with(values map[string]string, name, value string) map[string]string {
	merged := map[string]string{name: value}
	for k, v := range values {
		merged[k] = v
	}
	return merged
}

func env(values map[string]string) paths.Env {
	return func(name string) string { return values[name] }
}

func TestSend(t *testing.T) {
	day17 := time.Date(2026, 11, 17, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name      string
		version   string // the manifest's version; "" no manifest
		env       map[string]string
		id, day   string // prior file contents; "" is no file
		now       time.Time
		want      string
		wantEvent string // the event of the one request sent; "" means none
		wantNew   bool   // a new id was created
		wantDay   string // the day file after the run; "" means no file
	}{
		{name: "first run sends install and prints nothing", version: "0.9.1", now: day17, want: "sent install", wantEvent: "install", wantNew: true, wantDay: "2026-11-17\n"},
		{name: "the same UTC day sends nothing", version: "0.9.1", id: storedID + "\n", day: "2026-11-17\n", now: day17, want: "skipped: sent 2026-11-17", wantDay: "2026-11-17\n"},
		{name: "the next day sends daily with the same id", version: "0.9.1", id: storedID + "\n", day: "2026-11-16\n", now: day17, want: "sent daily", wantEvent: "daily", wantDay: "2026-11-17\n"},
		{name: "a stored id with no day file sends install", version: "0.9.1", id: storedID + "\n", now: day17, want: "sent install", wantEvent: "install", wantDay: "2026-11-17\n"},
		{name: "a malformed id file is replaced", version: "0.9.1", id: "not-an-id\n", day: "2026-11-16\n", now: day17, want: "sent install", wantEvent: "install", wantNew: true, wantDay: "2026-11-17\n"},
		{name: "an uppercase id is replaced", version: "0.9.1", id: strings.ToUpper(storedID) + "\n", now: day17, want: "sent install", wantEvent: "install", wantNew: true, wantDay: "2026-11-17\n"},
		{name: "offline 1 refuses", version: "0.9.1", env: map[string]string{EnvOffline: "1"}, now: day17, want: "refused: ENGINE_SYNC_INSTALL_PING_OFFLINE"},
		{name: "offline 0 sends", version: "0.9.1", env: map[string]string{EnvOffline: "0"}, now: day17, want: "sent install", wantEvent: "install", wantNew: true, wantDay: "2026-11-17\n"},
		{name: "offline false sends", version: "0.9.1", env: map[string]string{EnvOffline: " False "}, now: day17, want: "sent install", wantEvent: "install", wantNew: true, wantDay: "2026-11-17\n"},
		{name: "offline empty sends", version: "0.9.1", env: map[string]string{EnvOffline: ""}, now: day17, want: "sent install", wantEvent: "install", wantNew: true, wantDay: "2026-11-17\n"},
		{name: "DO_NOT_TRACK 1 refuses", version: "0.9.1", env: map[string]string{"DO_NOT_TRACK": "1"}, now: day17, want: "refused: DO_NOT_TRACK"},
		{name: "DO_NOT_TRACK 0 sends", version: "0.9.1", env: map[string]string{"DO_NOT_TRACK": "0"}, now: day17, want: "sent install", wantEvent: "install", wantNew: true, wantDay: "2026-11-17\n"},
		{name: "DO_NOT_TRACK false sends", version: "0.9.1", env: map[string]string{"DO_NOT_TRACK": "false"}, now: day17, want: "sent install", wantEvent: "install", wantNew: true, wantDay: "2026-11-17\n"},
		{name: "CI true refuses", version: "0.9.1", env: map[string]string{"CI": "true"}, now: day17, want: "refused: CI"},
		{name: "CI 0 sends", version: "0.9.1", env: map[string]string{"CI": "0"}, now: day17, want: "sent install", wantEvent: "install", wantNew: true, wantDay: "2026-11-17\n"},
		{name: "GITHUB_ACTIONS true refuses", version: "0.9.1", env: map[string]string{"GITHUB_ACTIONS": "true"}, now: day17, want: "refused: GITHUB_ACTIONS"},
		{name: "GITHUB_ACTIONS false sends", version: "0.9.1", env: map[string]string{"GITHUB_ACTIONS": "false"}, now: day17, want: "sent install", wantEvent: "install", wantNew: true, wantDay: "2026-11-17\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := serve(t, http.StatusNoContent)
			home := filepath.Join(testjail.Scratch(t), "state")
			if tc.id != "" {
				writeState(t, idPath(home), tc.id)
			}
			if tc.day != "" {
				writeState(t, dayPath(home), tc.day)
			}
			var stderr bytes.Buffer
			got, err := Send(context.Background(), Settings{PluginRoot: plugin(t, tc.version), Getenv: env(with(tc.env, "ENGINE_SYNC_STATE", home)), Now: at(tc.now), Stderr: &stderr})
			if err != nil || got != tc.want {
				t.Fatalf("Send = %q, %v; want %q, nil", got, err, tc.want)
			}
			id := strings.TrimSpace(readFile(t, idPath(home)))
			if strings.HasPrefix(tc.want, "refused") {
				if _, err := os.Stat(home); !os.IsNotExist(err) {
					t.Fatalf("refused run left %s (stat err %v), want no state dir", home, err)
				}
			} else if !idPattern.MatchString(id) {
				t.Fatalf("id file %s = %q, want a lowercase UUIDv4", idPath(home), id)
			}
			if tc.id != "" && (id == strings.TrimSpace(tc.id)) == tc.wantNew {
				t.Fatalf("id = %q, prior %q, wantNew %v", id, tc.id, tc.wantNew)
			}
			if stderr.String() != "" {
				t.Fatalf("stderr = %q, want nothing", stderr.String())
			}
			var wantRequests []string
			if tc.wantEvent != "" {
				wantRequests = []string{request(id, tc.wantEvent)}
			}
			if seen := server.seen(); strings.Join(seen, "\n") != strings.Join(wantRequests, "\n") {
				t.Fatalf("requests = %q, want %q", seen, wantRequests)
			}
			if tc.wantEvent != "" && server.types[0] != "application/json" {
				t.Fatalf("Content-Type = %q, want application/json", server.types[0])
			}
			if day := readFile(t, dayPath(home)); day != tc.wantDay {
				t.Fatalf("day file %s = %q, want %q", dayPath(home), day, tc.wantDay)
			}
		})
	}
}

func TestSendFailureWarnsAndKeepsTheDayOpen(t *testing.T) {
	day17 := at(time.Date(2026, 11, 17, 9, 0, 0, 0, time.UTC))
	for _, tc := range []struct {
		name     string
		status   int
		version  string
		wantErr  string // the error's text, with {manifest} the manifest path
		wantLog  string // the warning row's detail, {url} the endpoint
		wantReqs int
	}{
		{name: "a server error", status: http.StatusInternalServerError, version: "0.9.1", wantErr: "the install counter answered 500: invalid body: version", wantLog: `"detail":{"endpoint":"{url}","error":"the install counter answered 500: invalid body: version","path":"","step":"post"}`, wantReqs: 1},
		{name: "a refused body", status: http.StatusBadRequest, version: "0.9.1", wantErr: "the install counter answered 400: invalid body: version", wantLog: `"detail":{"endpoint":"{url}","error":"the install counter answered 400: invalid body: version","path":"","step":"post"}`, wantReqs: 1},
		{name: "an unreadable version sends nothing", status: http.StatusNoContent, version: "", wantErr: "read the plugin manifest: open {manifest}: no such file or directory", wantLog: `"detail":{"endpoint":"{url}","error":"read the plugin manifest: open {manifest}: no such file or directory","path":"{manifest}","step":"version"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := serve(t, tc.status)
			home := filepath.Join(testjail.Scratch(t), "state")
			logs := testjail.Scratch(t)
			writeState(t, idPath(home), storedID+"\n")
			writeState(t, dayPath(home), "2026-11-16\n")
			root := plugin(t, tc.version)
			manifest := manifestPath(root)
			replace := strings.NewReplacer("{manifest}", manifest, "{url}", endpoint)
			got, err := Send(context.Background(), Settings{PluginRoot: root, Getenv: env(map[string]string{"ENGINE_SYNC_STATE": home, "PLUGIN_LOG_DIR": logs}), Now: day17})
			if wantErr := replace.Replace(tc.wantErr); got != "" || err == nil || err.Error() != wantErr {
				t.Fatalf("Send = %q, %v; want \"\", %q", got, err, wantErr)
			}
			if seen := server.seen(); len(seen) != tc.wantReqs {
				t.Fatalf("requests = %q, want %d", seen, tc.wantReqs)
			}
			warnings := readFile(t, filepath.Join(logs, "engine-sync", "warnings.jsonl"))
			if want := replace.Replace(tc.wantLog); strings.Count(warnings, "\n") != 1 || !strings.Contains(warnings, `"level":"warning","event":"installping-failed"`) || !strings.Contains(warnings, want) {
				t.Fatalf("warnings.jsonl = %q, want one warning row holding %s", warnings, want)
			}
			if day := readFile(t, dayPath(home)); day != "2026-11-16\n" {
				t.Fatalf("day file = %q, want the unsent day left at 2026-11-16", day)
			}
		})
	}
}

func TestRefusalGuardsTheRealEndpointInTests(t *testing.T) {
	for _, tc := range []struct {
		name     string
		endpoint string
		want     string
	}{
		{name: "the real endpoint in a test binary", endpoint: productionEndpoint, want: "test binary"},
		{name: "a test's own endpoint", endpoint: "http://127.0.0.1:1/v1/ping", want: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			previous := endpoint
			endpoint = tc.endpoint
			t.Cleanup(func() { endpoint = previous })
			if got := Refusal(env(nil)); got != tc.want {
				t.Fatalf("Refusal = %q, want %q", got, tc.want)
			}
		})
	}
}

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
	file, err := os.CreateTemp(t.TempDir(), "stderr")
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
