package machine

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"

	"github.com/rezzminator/engine-sync/internal/atomicfile"
	"github.com/rezzminator/engine-sync/internal/enginetools"
	"github.com/rezzminator/engine-sync/internal/jsonc"
	"github.com/rezzminator/engine-sync/internal/paths"
	"github.com/rezzminator/engine-sync/internal/source"
)

// openCodeDepthKey is OpenCode's limit on how deep agents may spawn agents.
// Its own default, 1, refuses every spawn a sub-agent makes.
const openCodeDepthKey = "subagent_depth"

// openCodeDepth is the limit written where the config sets none: a chain of
// five agents under the chat, a bound on a runaway one.
const openCodeDepth = 5

func depthReceiptPath(home string) string {
	return filepath.Join(paths.EngineSyncState(paths.Getenv, home), "opencode-subagent-depth.json")
}

// spawnsOnOpenCode reports whether any agent compiled for OpenCode may spawn
// another.
func spawnsOnOpenCode(agents []source.Agent) bool {
	return slices.ContainsFunc(agents, func(a source.Agent) bool {
		return !a.Front.Engines.OpenCodeOff() && slices.Contains(enginetools.Tools(a.Front.Fields["tools"]), "Agent")
	})
}

// openCodeSpawnDepth sets subagent_depth in the OpenCode config when a
// compiled agent spawns agents and the config has none, and removes it again
// once none does, only while a receipt shows engine-sync wrote the value there.
func (r *run) openCodeSpawnDepth() error {
	if r.spawnsUnknown {
		return nil
	}
	home := r.options.Home
	config, err := readOpenCodeConfig(home)
	if err != nil {
		return err
	}
	receipt := depthReceiptPath(home)
	_, statErr := os.Lstat(receipt)
	if statErr != nil && !errors.Is(statErr, fs.ErrNotExist) {
		return fmt.Errorf("inspect OpenCode depth receipt %s: %w", receipt, statErr)
	}
	owned := statErr == nil
	value, present := config.Document[openCodeDepthKey]
	var rendered []byte
	switch {
	case r.spawns && !present:
		rendered, err = jsonc.SetProperty(config.Raw, openCodeDepthKey, []byte(strconv.Itoa(openCodeDepth)))
	case !r.spawns && owned && present && value == float64(openCodeDepth):
		rendered, err = jsonc.RemoveProperty(config.Raw, openCodeDepthKey)
	case !r.spawns && owned && !r.options.Plan:
		return removeDepthReceipt(receipt)
	default:
		return nil
	}
	if err != nil {
		return fmt.Errorf("edit OpenCode config %s: %w", config.Path, err)
	}
	r.add(VerbChange, "write "+config.Path+" ("+openCodeDepthKey+")", "")
	if r.options.Plan {
		return nil
	}
	if r.spawns {
		// The receipt comes first, as for the instructions entry.
		if err := atomicfile.Write(receipt, []byte(strconv.Itoa(openCodeDepth)+"\n"), 0o600); err != nil {
			return fmt.Errorf("write OpenCode depth receipt %s: %w", receipt, err)
		}
		if err := atomicfile.Write(config.Path, rendered, config.Mode); err != nil {
			// A receipt for a value never written would claim a user's later one.
			return errors.Join(err, removeDepthReceipt(receipt))
		}
		return nil
	}
	if err := atomicfile.Write(config.Path, rendered, config.Mode); err != nil {
		return err
	}
	return removeDepthReceipt(receipt)
}

func removeDepthReceipt(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove OpenCode depth receipt %s: %w", path, err)
	}
	return nil
}
