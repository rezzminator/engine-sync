// Package ruleproof is what installs the path-scoped rule hook into Codex and
// OpenCode, and how a compiler knows it works there: a compiled AGENTS.md
// drops its "Before working on a file matching" pointers only for an engine
// whose hook is installed, allowed to run, and has run.
//
//   - codex.go: the hooks.json entries of a Codex home and their proof
//   - opencode.go: the OpenCode plugin file and its proof
//   - project.go: one verdict for a project's AGENTS.md, which every engine reads
package ruleproof

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path/filepath"
	"strings"
	"time"

	"github.com/rezzminator/engine-sync/internal/atomicfile"
	"github.com/rezzminator/engine-sync/internal/paths"
)

// receiptAge is how long one run proves the hook: an engine unused for longer
// gets its pointers back until its next session.
const receiptAge = 30 * 24 * time.Hour

// refreshAge is how old a receipt grows before a run writes it again.
const refreshAge = 24 * time.Hour

// Verdict is one engine's state; Reason says why it is not proven.
type Verdict struct {
	Proven bool
	Reason string
}

func unproven(format string, args ...any) Verdict {
	return Verdict{Reason: fmt.Sprintf(format, args...)}
}

// Install names the binary, rules and state one machine's hooks run with.
type Install struct {
	Home, ClaudeDir string
	Get             paths.Env
	Now             func() time.Time
}

func (i Install) state() string { return paths.EngineSyncState(i.Get, i.Home) }

func (i Install) binary() string {
	return filepath.Join(paths.EngineSyncHome(i.Get, i.Home), "bin", "engine-sync")
}

// receipt is what a hook run saw: the installed text it ran from, and for
// Codex the trust each entry had.
type receipt struct {
	Installed string            `json:"installed"`
	Trusted   map[string]string `json:"trusted,omitempty"`
	At        time.Time         `json:"at"`
}

func (i Install) proofFile(name string) string {
	return filepath.Join(i.state(), "rules", "proof", name+".json")
}

// proves compares the installed text with the last run's receipt.
func (i Install) proves(name string, want receipt) Verdict {
	have, err := readRecord[receipt](i.proofFile(name))
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return unproven("the hook has not run yet; start one session and make one tool call")
	case err != nil:
		return unproven("the hook's run record cannot be read: %v", err)
	case have.Installed != want.Installed || !maps.Equal(have.Trusted, want.Trusted):
		return unproven("the hook has not run since it last changed; start one session and make one tool call")
	case i.Now().Sub(have.At) > receiptAge:
		return unproven("the hook last ran on %s; start one session and make one tool call", have.At.Format(time.DateOnly))
	}
	return Verdict{Proven: true}
}

func (i Install) record(name string, ran receipt) error {
	have, err := readRecord[receipt](i.proofFile(name))
	if err == nil && have.Installed == ran.Installed && maps.Equal(have.Trusted, ran.Trusted) && i.Now().Sub(have.At) < refreshAge {
		return nil
	}
	ran.At = i.Now().UTC()
	return writeRecord(i.proofFile(name), ran)
}

func readRecord[T any](path string) (value T, err error) {
	raw, err := paths.ReadRegular(path)
	if err != nil {
		return value, err
	}
	if err := json.Unmarshal(raw, &value); err != nil {
		return value, fmt.Errorf("parse %s: %w", path, err)
	}
	return value, nil
}

func writeRecord(path string, value any) error {
	raw, err := json.Marshal(value)
	if err == nil {
		err = atomicfile.Write(path, append(raw, '\n'), 0o600)
	}
	if err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}

func textDigest(text []byte) string {
	sum := sha256.Sum256(text)
	return hex.EncodeToString(sum[:])
}

// shellQuote is value as one POSIX shell word.
func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}
