package installping

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/google/uuid"
	"github.com/rezzminator/engine-sync/internal/atomicfile"
	"github.com/rezzminator/engine-sync/internal/paths"
	"github.com/rezzminator/engine-sync/internal/pluginlog"
	"github.com/rezzminator/engine-sync/internal/runlog"
)

// idPattern is the contract's id rule: a lowercase UUIDv4.
var idPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

// versionPattern is the Worker's version rule.
var versionPattern = regexp.MustCompile(`^v?[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]{1,32})?$`)

func idPath(state string) string  { return filepath.Join(state, "install-id") }
func dayPath(state string) string { return filepath.Join(state, "install-ping-day") }

func manifestPath(pluginRoot string) string {
	return filepath.Join(pluginRoot, ".claude-plugin", "plugin.json")
}

// manifestVersion is the version in the plugin manifest at path; an error when
// the file, the field or its shape is not there (nothing is then sent).
func manifestVersion(path string) (string, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read the plugin manifest: %w", err)
	}
	var manifest struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(content, &manifest); err != nil {
		return "", fmt.Errorf("decode the plugin manifest %s: %w", path, err)
	}
	if !versionPattern.MatchString(manifest.Version) {
		return "", fmt.Errorf("the plugin manifest %s holds version %q, want [v]MAJOR.MINOR.PATCH[-suffix]", path, manifest.Version)
	}
	return manifest.Version, nil
}

// loadID returns the install id, creating the id file when it is missing or
// replacing it when it does not hold a valid id; created reports that this
// call wrote it.
func loadID(getenv paths.Env, stderr io.Writer, state string) (id string, created bool, err error) {
	if err := os.MkdirAll(state, 0o700); err != nil {
		return "", false, fmt.Errorf("create the state directory: %w", err)
	}
	path := idPath(state)
	content, err := os.ReadFile(path)
	switch {
	case err == nil:
		id = strings.TrimSpace(string(content))
		if idPattern.MatchString(id) {
			return id, false, nil
		}
		runlog.Record(getenv, stderr, pluginlog.Row{Level: "warning", Event: "installping-id-replaced", Msg: "the id file does not hold a lowercase UUIDv4",
			Where: "internal/installping/state.go#loadID", Detail: map[string]string{"path": path}})
		id = uuid.NewString()
		if err := atomicfile.Write(path, []byte(id+"\n"), 0o600); err != nil {
			return "", false, fmt.Errorf("write the install id: %w", err)
		}
		return id, true, nil
	case !errors.Is(err, fs.ErrNotExist):
		return "", false, fmt.Errorf("read the install id: %w", err)
	}
	return createID(path)
}

// createID publishes a new id only where none exists yet: a complete scratch
// file is hard-linked to path, which fails when path exists, so two first
// starts racing each other keep the winner's id and count as one install.
func createID(path string) (string, bool, error) {
	id := uuid.NewString()
	scratch, cleanup, err := atomicfile.WriteScratch(filepath.Dir(path), "."+filepath.Base(path)+".tmp-*", []byte(id+"\n"))
	if err != nil {
		return "", false, fmt.Errorf("write the install id: %w", err)
	}
	defer cleanup()
	err = os.Link(scratch, path)
	if err == nil {
		return id, true, nil
	}
	if !errors.Is(err, fs.ErrExist) {
		return "", false, fmt.Errorf("publish the install id: %w", err)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		return "", false, fmt.Errorf("read the install id another start created: %w", err)
	}
	id = strings.TrimSpace(string(content))
	if !idPattern.MatchString(id) {
		return "", false, fmt.Errorf("the install id another start created at %s is not a lowercase UUIDv4: %q", path, id)
	}
	return id, false, nil
}

// lastDay is the UTC day (YYYY-MM-DD) of the last stored ping, or "" when none.
func lastDay(state string) (string, error) {
	content, err := os.ReadFile(dayPath(state))
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read the last ping day: %w", err)
	}
	return strings.TrimSpace(string(content)), nil
}

func recordDay(state, day string) error {
	if err := atomicfile.Write(dayPath(state), []byte(day+"\n"), 0o600); err != nil {
		return fmt.Errorf("record the ping day: %w", err)
	}
	return nil
}
