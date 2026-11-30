// Package installping is engine-sync's anonymous install count: `engine-sync
// install-ping`, run by an async SessionStart hook, sends at most one ping per
// UTC day — a random id, the plugin version, the OS and arch — in one
// synchronous attempt bounded by 5 s, never failing the session it rides.
//
// Entry points:
//   - Subcommand: the `install-ping` subcommand around Send; exit 0 always.
//   - Send: one attempt, returning what it decided.
//   - Refusal: why nothing may be sent here (opt-out, CI, test binary).
//
// Files:
//   - state.go: the install id file, the last-sent UTC day file and the
//     plugin manifest's version.
package installping

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/rezzminator/engine-sync/internal/paths"
	"github.com/rezzminator/engine-sync/internal/pluginlog"
	"github.com/rezzminator/engine-sync/internal/runlog"
)

const (
	// Product is the contract's product name: the manifest's name.
	Product = "engine-sync"
	// EnvOffline turns the install count off.
	EnvOffline = "ENGINE_SYNC_INSTALL_PING_OFFLINE"
	// Notice is the systemMessage of the run that creates the id file.
	Notice             = "engine-sync: anonymous install count on (random id, version, OS, arch); set ENGINE_SYNC_INSTALL_PING_OFFLINE=1 to turn it off"
	productionEndpoint = "https://install-ping.rezzminator.workers.dev/v1/ping"
	// Timeout bounds the whole request.
	Timeout = 5 * time.Second
	// Event values the contract accepts.
	EventInstall = "install"
	EventDaily   = "daily"
)

// endpoint is the one seam a test points at its own server; production never
// changes it, and Refusal refuses productionEndpoint inside any test binary.
var endpoint = productionEndpoint

// Payload is the contract's request body, in its field order.
type Payload struct {
	ID      string   `json:"id"`
	Product string   `json:"product"`
	Version string   `json:"version"`
	OS      string   `json:"os"`
	Arch    string   `json:"arch"`
	Plugins []string `json:"plugins"`
	Event   string   `json:"event"`
}

// Settings is what one Send needs; a zero field takes the process default
// (Getenv paths.Getenv, Now time.Now, Home $HOME, PluginRoot
// $CLAUDE_PLUGIN_ROOT, Stdout and Stderr io.Discard).
type Settings struct {
	Home       string
	PluginRoot string
	Getenv     paths.Env
	Now        func() time.Time
	Stdout     io.Writer
	Stderr     io.Writer
}

// Subcommand is `engine-sync install-ping`: one Send over the process environment, bounded by Timeout, the notice on
// stdout as a hook systemMessage. It returns 0 on every path, so a hook never fails by it.
func Subcommand(stdout, stderr io.Writer, getenv paths.Env) int {
	ctx, cancel := context.WithTimeout(context.Background(), Timeout)
	defer cancel()
	_, _ = Send(ctx, Settings{Getenv: getenv, Stdout: stdout, Stderr: stderr})
	return 0
}

// Send makes one attempt and returns what it decided: "refused: {why}",
// "skipped: sent {day}" or "sent {event}". A failure is logged as a warning
// row naming its step, endpoint and path, and returned; it is never retried.
func Send(ctx context.Context, settings Settings) (string, error) {
	if settings.Getenv == nil {
		settings.Getenv = paths.Getenv
	}
	if why := Refusal(settings.Getenv); why != "" {
		return "refused: " + why, nil
	}
	if settings.Now == nil {
		settings.Now = time.Now
	}
	if settings.Stdout == nil {
		settings.Stdout = io.Discard
	}
	if settings.Stderr == nil {
		settings.Stderr = io.Discard
	}
	if settings.PluginRoot == "" {
		settings.PluginRoot = settings.Getenv("CLAUDE_PLUGIN_ROOT")
	}
	warn := func(step, path string, err error) error {
		runlog.Record(settings.Getenv, settings.Stderr, pluginlog.Row{Level: "warning", Event: "installping-failed", Msg: "install count not sent",
			Where: "internal/installping/installping.go#Send", Detail: map[string]string{"step": step, "endpoint": endpoint, "path": path, "error": err.Error()}})
		return err
	}
	manifest := manifestPath(settings.PluginRoot)
	version, err := manifestVersion(manifest)
	if err != nil {
		return "", warn("version", manifest, err)
	}
	if settings.Home == "" {
		settings.Home = settings.Getenv("HOME")
	}
	if settings.Home == "" {
		home, err := paths.Home()
		if err != nil {
			return "", warn("id", "", err)
		}
		settings.Home = home
	}
	state := paths.EngineSyncState(settings.Getenv, settings.Home)
	id, created, err := loadID(settings.Getenv, settings.Stderr, state)
	if err != nil {
		return "", warn("id", idPath(state), err)
	}
	if created {
		notice, _ := json.Marshal(map[string]string{"systemMessage": Notice})
		fmt.Fprintln(settings.Stdout, string(notice))
	}
	today := settings.Now().UTC().Format(time.DateOnly)
	last, err := lastDay(state)
	if err != nil {
		return "", warn("day", dayPath(state), err)
	}
	if last == today {
		return "skipped: sent " + today, nil
	}
	event := EventDaily
	if created || last == "" {
		event = EventInstall
	}
	payload := Payload{ID: id, Product: Product, Version: version, OS: runtime.GOOS, Arch: runtime.GOARCH, Plugins: []string{}, Event: event}
	if err := post(ctx, payload); err != nil {
		return "", warn("post", "", err)
	}
	if err := recordDay(state, today); err != nil {
		return "", warn("record", dayPath(state), err)
	}
	return "sent " + event, nil
}

// Refusal names why nothing may be sent, or "" when a ping may go: an opt-out
// (EnvOffline or DO_NOT_TRACK set to anything but 0/false), CI (CI likewise,
// or GITHUB_ACTIONS=true), or a test binary still aimed at the real endpoint —
// so no test anywhere can reach it.
func Refusal(getenv paths.Env) string {
	switch {
	case enabled(getenv(EnvOffline)):
		return EnvOffline
	case enabled(getenv("DO_NOT_TRACK")):
		return "DO_NOT_TRACK"
	case enabled(getenv("CI")):
		return "CI"
	case getenv("GITHUB_ACTIONS") == "true":
		return "GITHUB_ACTIONS"
	case testing.Testing() && endpoint == productionEndpoint:
		return "test binary"
	}
	return ""
}

// enabled is the contract's switch rule: any non-empty value but 0 or false.
func enabled(value string) bool {
	value = strings.TrimSpace(value)
	return value != "" && value != "0" && !strings.EqualFold(value, "false")
}

func post(ctx context.Context, payload Payload) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("encode the ping: %w", err)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("build the ping request: %w", err)
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := (&http.Client{Timeout: Timeout}).Do(request)
	if err != nil {
		return fmt.Errorf("send the ping: %w", err)
	}
	defer response.Body.Close()
	reason, _ := io.ReadAll(io.LimitReader(response.Body, 512))
	if response.StatusCode < 200 || response.StatusCode > 299 {
		return fmt.Errorf("the install counter answered %d: %s", response.StatusCode, strings.TrimSpace(string(reason)))
	}
	return nil
}
