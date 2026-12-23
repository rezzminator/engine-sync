package ruledelivery

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/rezzminator/engine-sync/internal/atomicfile"
	"github.com/rezzminator/engine-sync/internal/source"
)

// Why a claimed rule is not in the context yet.
const (
	waitNative   = "native"   // Claude Code loads it with the call's result
	waitOutput   = "output"   // so does a search, when it prints a match
	waitOverflow = "overflow" // past the size cap: the call's next hook sends it
)

// parallelWindow is how long another call's waiting rule counts as on its way:
// parallel calls start within it, the next turn's call after it.
const parallelWindow = 2 * time.Second

// ledger is one agent context's record: a directory for each rule it has,
// holding a `{tool use id}.{why}` entry while the rule is still on its way.
// Making a directory is atomic, so of two parallel calls one sends the rule.
type ledger struct {
	session, dir string
	waiting      string // one entry for each call a PostToolUse hook must look at
}

func openLedger(state, engine, session, context string) ledger {
	base := filepath.Join(state, "rules")
	home := filepath.Join(base, engine, entryName(session))
	return ledger{session: home, dir: filepath.Join(home, "agents", entryName(context)), waiting: WaitingDir(state)}
}

// WaitingDir has an entry exactly while some call's PostToolUse hook has
// something to send; the wrapper and the Codex command read it to skip the run.
func WaitingDir(state string) string { return filepath.Join(state, "rules", "waiting") }

var plainName = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9._-]{0,119}$`)

// entryName is id as one safe file name.
func entryName(id string) string {
	if plainName.MatchString(id) {
		return id
	}
	sum := sha256.Sum256([]byte(id))
	return "id-" + hex.EncodeToString(sum[:12])
}

// ruleKey is the rule's text: one rule read in two checkouts is one rule, and
// a rule edited since is another.
func ruleKey(rule source.Rule) string {
	sum := sha256.Sum256([]byte(rule.Body))
	return hex.EncodeToString(sum[:12])
}

// claim reports whether the caller delivers the rule: no call of this context
// took it, or the one that did never got it there.
func (l ledger) claim(key, call string, now time.Time) (bool, error) {
	dir := filepath.Join(l.dir, key)
	if err := os.MkdirAll(l.dir, 0o700); err != nil {
		return false, fmt.Errorf("open the rule record %s: %w", l.dir, err)
	}
	err := os.Mkdir(dir, 0o700)
	if err == nil {
		return true, nil
	}
	if !errors.Is(err, fs.ErrExist) {
		return false, fmt.Errorf("record rule in %s: %w", l.dir, err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false, fmt.Errorf("read rule record %s: %w", dir, err)
	}
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil || strings.HasPrefix(entry.Name(), entryName(call)+".") || now.Sub(info.ModTime()) < parallelWindow {
			continue
		}
		if os.Remove(filepath.Join(dir, entry.Name())) == nil {
			return true, nil
		}
	}
	return false, nil
}

// expect records that Claude Code itself brings the claimed rule.
func (l ledger) expect(key, path, call, why string) error {
	return l.wait(block{Key: key, Path: path}, call, why)
}

// hold keeps a claimed rule's text for the call's next hook.
func (l ledger) hold(b block, call string) error { return l.wait(b, call, waitOverflow) }

func (l ledger) wait(b block, call, why string) error {
	path := filepath.Join(l.dir, b.Key, entryName(call)+"."+why)
	var err error
	if why == waitOverflow {
		var raw []byte
		if raw, err = json.Marshal(b); err == nil {
			err = atomicfile.Write(path, raw, 0o600)
		}
	} else {
		// A link holds the rule's path without a synced write.
		err = atomicfile.SymlinkScratch(b.Path, path)
	}
	if err == nil && why != waitNative {
		err = os.MkdirAll(filepath.Join(l.waiting, entryName(call)), 0o700)
	}
	if err != nil {
		return fmt.Errorf("hold rule in %s: %w", path, err)
	}
	return nil
}

// settle records a rule as in the context.
func (l ledger) settle(key string) error {
	dir := filepath.Join(l.dir, key)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("record rule in %s: %w", l.dir, err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("read rule record %s: %w", dir, err)
	}
	for _, entry := range entries {
		if err := os.Remove(filepath.Join(dir, entry.Name())); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("settle rule record %s: %w", dir, err)
		}
	}
	return nil
}

// take removes and returns what waits for call under one of the kinds.
func (l ledger) take(call string, kinds []string) ([]block, error) {
	if err := os.Remove(filepath.Join(l.waiting, entryName(call))); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("clear the waiting call: %w", err)
	}
	keys, err := os.ReadDir(l.dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read rule records %s: %w", l.dir, err)
	}
	var held []block
	var failed []error
	for _, key := range keys {
		for _, kind := range kinds {
			path := filepath.Join(l.dir, key.Name(), entryName(call)+"."+kind)
			b := block{Key: key.Name()}
			if kind == waitOverflow {
				var raw []byte
				if raw, err = os.ReadFile(path); err == nil {
					err = json.Unmarshal(raw, &b)
				}
			} else {
				b.Path, err = os.Readlink(path)
			}
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err == nil {
				err = os.Remove(path)
			}
			if errors.Is(err, fs.ErrNotExist) {
				continue // another hook took it
			}
			if err != nil {
				failed = append(failed, fmt.Errorf("take the held rule %s: %w", path, err))
				continue
			}
			held = append(held, b)
		}
	}
	return held, errors.Join(failed...)
}

// reset forgets the context: its rules left it, so the next match sends them.
func (l ledger) reset() error {
	if err := os.RemoveAll(l.dir); err != nil {
		return fmt.Errorf("forget rule records %s: %w", l.dir, err)
	}
	return nil
}

func (l ledger) rootFile() string { return filepath.Join(l.session, "root") }

// recordRoot keeps the project directory a session started in.
func (l ledger) recordRoot(root string) error {
	if have, err := l.root(); err == nil && have == root {
		return nil
	}
	if err := atomicfile.Write(l.rootFile(), []byte(root), 0o600); err != nil {
		return fmt.Errorf("record the session's project directory: %w", err)
	}
	return nil
}

func (l ledger) root() (string, error) {
	raw, err := os.ReadFile(l.rootFile())
	if err != nil {
		return "", fmt.Errorf("read the session's project directory: %w", err)
	}
	return string(raw), nil
}

// first reports the session's first tool call, once.
func (l ledger) first() bool {
	return os.MkdirAll(l.session, 0o700) == nil && os.Mkdir(filepath.Join(l.session, "called"), 0o700) == nil
}

const (
	sessionAge = 30 * 24 * time.Hour
	waitingAge = time.Hour
)

// sweep removes the records of sessions untouched for sessionAge, and calls
// whose PostToolUse hook never came.
func (l ledger) sweep(now time.Time) error {
	var failed []error
	for dir, age := range map[string]time.Duration{filepath.Dir(l.session): sessionAge, l.waiting: waitingAge} {
		entries, err := os.ReadDir(dir)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			failed = append(failed, fmt.Errorf("sweep rule records: %w", err))
		}
		for _, entry := range entries {
			path := filepath.Join(dir, entry.Name())
			if info, err := entry.Info(); err != nil || path == l.session || now.Sub(newest(path, info)) < age {
				continue
			}
			if err := os.RemoveAll(path); err != nil {
				failed = append(failed, fmt.Errorf("sweep rule records: %w", err))
			}
		}
	}
	return errors.Join(failed...)
}

// touch marks the session live: a rule claimed inside an existing record
// changes no directory sweep reads.
func (l ledger) touch(now time.Time) error {
	// A session path that is no directory is the next claim's failure to report.
	err := os.Chtimes(l.session, now, now)
	if err != nil && !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR) {
		return fmt.Errorf("mark the session's rule records live: %w", err)
	}
	return nil
}

// newest is when a record was last written: a claim changes only the
// directory of its own agent.
func newest(path string, info fs.FileInfo) time.Time {
	last := info.ModTime()
	contexts, _ := filepath.Glob(filepath.Join(path, "agents", "*"))
	for _, context := range contexts {
		if info, err := os.Stat(context); err == nil && info.ModTime().After(last) {
			last = info.ModTime()
		}
	}
	return last
}
