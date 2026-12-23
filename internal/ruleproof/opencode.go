package ruleproof

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/rezzminator/engine-sync/internal/artifact"
	"github.com/rezzminator/engine-sync/internal/paths"
)

//go:embed opencode.js
var openCodeSource string

const openCodeName = "opencode"

// OpenCodeFile is the plugin file OpenCode loads at start.
func OpenCodeFile(home string) string {
	return filepath.Join(home, ".config", "opencode", "plugins", "engine-sync-rules.js")
}

// OpenCodePlugin is that file's bytes. The command it runs carries the
// digest of the file, so a session still running an older one proves nothing.
func (i Install) OpenCodePlugin() ([]byte, error) {
	command, err := json.Marshal([]string{i.binary(), "hook", "opencode", "rules", i.ClaudeDir})
	if err != nil {
		return nil, fmt.Errorf("encode the OpenCode hook command: %w", err)
	}
	text := artifact.GlobalMarker(artifact.JSONC, "engine-sync's own OpenCode hook") + "\n" + strings.ReplaceAll(openCodeSource, `["COMMAND"]`, string(command))
	return []byte(strings.ReplaceAll(text, "DIGEST", textDigest([]byte(text)))), nil
}

// UsesOpenCode reports whether this machine has an OpenCode to read anything:
// its program on PATH, or the data directory it makes at its first run. The
// configuration directory says nothing, since engine-sync writes there too.
func (i Install) UsesOpenCode() (bool, error) {
	for _, dir := range filepath.SplitList(i.Get("PATH")) {
		if info, err := os.Stat(filepath.Join(dir, "opencode")); err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
			return true, nil
		}
	}
	data := i.Get("XDG_DATA_HOME")
	if !filepath.IsAbs(data) {
		data = filepath.Join(i.Home, ".local", "share")
	}
	_, err := os.Stat(filepath.Join(data, "opencode"))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return true, fmt.Errorf("look for OpenCode: %w", err)
	}
	return true, nil
}

// OpenCode is the verdict on this home's OpenCode.
func (i Install) OpenCode() Verdict {
	want, err := i.OpenCodePlugin()
	if err != nil {
		return unproven("%v", err)
	}
	have, err := paths.ReadRegular(OpenCodeFile(i.Home))
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return unproven("the hook is not installed; run engine-sync global")
	case err != nil:
		return unproven("read %s: %v", OpenCodeFile(i.Home), err)
	case string(have) != string(want):
		return unproven("%s is not this version's; run engine-sync global", OpenCodeFile(i.Home))
	}
	if info, err := os.Stat(i.binary()); err != nil || info.Mode()&0o111 == 0 {
		return unproven("the hook's program %s is missing", i.binary())
	}
	return i.proves(openCodeName, receipt{Installed: openCodeDigest(want)})
}

// openCodeDigest is the digest a plugin file hands its command.
func openCodeDigest(file []byte) string {
	_, rest, _ := strings.Cut(string(file), `const VERSION = "`)
	version, _, _ := strings.Cut(rest, `"`)
	return version
}

// RecordOpenCode is the hook's own word that it ran, from the plugin file
// whose digest is version.
func (i Install) RecordOpenCode(version string) error {
	return i.record(openCodeName, receipt{Installed: version})
}

// ForgetOpenCode removes the record of a plugin file that is gone.
func (i Install) ForgetOpenCode() error { return i.forget(openCodeName) }
