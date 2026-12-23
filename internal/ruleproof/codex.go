package ruleproof

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"
	"github.com/rezzminator/engine-sync/internal/paths"
	"github.com/rezzminator/engine-sync/internal/ruledelivery"
)

// ownedCommand is in every command engine-sync adds to a hooks.json, and in
// no other.
const ownedCommand = "/bin/engine-sync' hook codex rules "

// codexEvents are the events the hook needs, with Codex's name of each in the
// trust table.
var codexEvents = []struct{ Name, Key, Matcher string }{
	{"SessionStart", "session_start", ""},
	{"PreToolUse", "pre_tool_use", "Bash|apply_patch"},
	{"PostToolUse", "post_tool_use", "Bash|apply_patch"},
	{"PostCompact", "post_compact", ""},
}

func (i Install) codexEntry(codexHome, event, matcher string) map[string]any {
	// `exit 0` whatever happened: Codex reads another status as a verdict.
	command := shellQuote(i.binary()) + " hook codex rules " + shellQuote(codexHome) + " " + shellQuote(i.ClaudeDir) + "; exit 0"
	if event == "PostToolUse" {
		command = `[ -z "$(ls -A ` + shellQuote(ruledelivery.WaitingDir(i.state())) + ` 2>/dev/null)" ] || ` + command
	}
	entry := map[string]any{"hooks": []any{map[string]any{"type": "command", "command": command, "timeout": 10}}}
	if matcher != "" {
		entry["matcher"] = matcher
	}
	return entry
}

// PlanCodex is the hooks.json of codexHome with engine-sync's entries in
// place, or removed when wanted is false. Every other entry is kept as it is.
// Codex's trust hangs on an entry's place: adding keeps the others', removing
// moves the later ones, and Codex asks to trust those again. changed is false when the file
// already is that.
func (i Install) PlanCodex(codexHome string, current []byte, wanted bool) (next []byte, changed bool, err error) {
	document, events, err := decodeHooksFile(current)
	if err != nil {
		return nil, false, err
	}
	for _, event := range codexEvents {
		groups, err := hookGroups(events, event.Name)
		if err != nil {
			return nil, false, err
		}
		at := slices.IndexFunc(groups, ownedGroup)
		if !wanted {
			kept := slices.DeleteFunc(slices.Clone(groups), ownedGroup)
			if len(kept) != len(groups) {
				changed, events[event.Name] = true, kept
				if len(kept) == 0 {
					delete(events, event.Name)
				}
			}
			continue
		}
		entry := i.codexEntry(codexHome, event.Name, event.Matcher)
		switch {
		case at < 0:
			changed, events[event.Name] = true, append(groups, entry)
		case !sameJSON(groups[at], entry):
			changed, groups[at] = true, entry
		}
	}
	if !changed {
		return current, false, nil
	}
	if len(events) == 0 {
		delete(document, "hooks")
	} else {
		document["hooks"] = events
	}
	if len(document) == 0 {
		return nil, true, nil
	}
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(document); err != nil {
		return nil, false, fmt.Errorf("encode Codex hooks: %w", err)
	}
	return out.Bytes(), true, nil
}

func decodeHooksFile(raw []byte) (document, events map[string]any, err error) {
	document = map[string]any{}
	if len(bytes.TrimSpace(raw)) != 0 {
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.UseNumber()
		if err := decoder.Decode(&document); err != nil {
			return nil, nil, fmt.Errorf("parse Codex hooks: %w", err)
		}
	}
	if document["hooks"] == nil {
		return document, map[string]any{}, nil
	}
	events, ok := document["hooks"].(map[string]any)
	if !ok {
		return nil, nil, errors.New("parse Codex hooks: `hooks` is not an object")
	}
	return document, events, nil
}

func hookGroups(events map[string]any, name string) ([]any, error) {
	if events[name] == nil {
		return nil, nil
	}
	groups, ok := events[name].([]any)
	if !ok {
		return nil, fmt.Errorf("parse Codex hooks: `hooks.%s` is not an array", name)
	}
	return groups, nil
}

func ownedGroup(group any) bool {
	fields, _ := group.(map[string]any)
	handlers, _ := fields["hooks"].([]any)
	for _, handler := range handlers {
		fields, _ := handler.(map[string]any)
		if command, _ := fields["command"].(string); strings.Contains(command, ownedCommand) {
			return true
		}
	}
	return false
}

func sameJSON(a, b any) bool {
	first, errA := json.Marshal(a)
	second, errB := json.Marshal(b)
	return errA == nil && errB == nil && bytes.Equal(first, second)
}

// codexState is what Codex would run from codexHome: engine-sync's entries,
// the digest of each event's group and the trust config.toml gives it. The
// error is the first thing keeping the hook from running; the digests and the
// trust of the other events are filled all the same.
func (i Install) codexState(codexHome string) (receipt, map[string]string, error) {
	file := filepath.Join(codexHome, "hooks.json")
	raw, err := paths.ReadRegular(file)
	if errors.Is(err, fs.ErrNotExist) {
		return receipt{}, nil, errors.New("the hook is not installed; run engine-sync global")
	}
	if err != nil {
		return receipt{}, nil, fmt.Errorf("read %s: %w", file, err)
	}
	_, events, err := decodeHooksFile(raw)
	if err != nil {
		return receipt{}, nil, fmt.Errorf("%s: %w", file, err)
	}
	var config struct {
		Features map[string]any `toml:"features"`
		Hooks    struct {
			State map[string]struct {
				TrustedHash string `toml:"trusted_hash"`
				Enabled     *bool  `toml:"enabled"`
			} `toml:"state"`
		} `toml:"hooks"`
	}
	settings := filepath.Join(codexHome, "config.toml")
	raw, err = paths.ReadRegular(settings)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return receipt{}, nil, fmt.Errorf("read %s: %w", settings, err)
	}
	if _, err := toml.Decode(string(raw), &config); err != nil {
		return receipt{}, nil, fmt.Errorf("parse %s: %w", settings, err)
	}
	var problem error
	first := func(err error) {
		if problem == nil {
			problem = err
		}
	}
	if config.Features["hooks"] == false {
		first(fmt.Errorf("%s turns hooks off (features.hooks)", settings))
	}
	real, err := paths.PhysicalPath(file)
	if err != nil {
		return receipt{}, nil, err
	}
	state, installed, groupDigests := receipt{Trusted: map[string]string{}}, []any{}, map[string]string{}
	for _, event := range codexEvents {
		groups, err := hookGroups(events, event.Name)
		if err != nil {
			return receipt{}, nil, fmt.Errorf("%s: %w", file, err)
		}
		at := slices.IndexFunc(groups, ownedGroup)
		if at < 0 {
			first(fmt.Errorf("the %s hook is not installed; run engine-sync global", event.Name))
			continue
		}
		installed = append(installed, groups[at])
		group, err := json.Marshal(groups[at])
		if err != nil {
			return receipt{}, nil, fmt.Errorf("encode Codex hooks: %w", err)
		}
		groupDigests[event.Name] = textDigest(group)
		for _, path := range []string{file, real} {
			entry, ok := config.Hooks.State[fmt.Sprintf("%s:%s:%d:0", path, event.Key, at)]
			if ok && entry.Enabled != nil && !*entry.Enabled {
				first(fmt.Errorf("the %s hook is turned off in Codex; turn it on under /hooks", event.Name))
			}
			if ok && entry.TrustedHash != "" {
				state.Trusted[event.Name] = entry.TrustedHash
			}
		}
	}
	encoded, err := json.Marshal(installed)
	if err != nil {
		return receipt{}, nil, fmt.Errorf("encode Codex hooks: %w", err)
	}
	state.Installed = textDigest(encoded)
	return state, groupDigests, problem
}

func codexName(codexHome string) string { return "codex-" + textDigest([]byte(codexHome))[:16] }

// staleTrust is each trust hash seen at a change of the entries, with the
// digest of the group it was first seen on: Codex keeps a hash after the entry
// it was given for has changed, and it proves only that entry.
type staleTrust struct {
	Given map[string]string `json:"given"`
}

// ForgetCodexTrust records which entries codexHome's trust was given for,
// before they change.
func (i Install) ForgetCodexTrust(codexHome string) error {
	// An incomplete or turned-off hook still names what each trust was for.
	state, groups, err := i.codexState(codexHome)
	if err != nil && len(state.Trusted) == 0 {
		return nil // no earlier trust to forget
	}
	file := i.proofFile(codexName(codexHome) + "-stale")
	stale, err := readRecord[staleTrust](file)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if stale.Given == nil {
		stale.Given = map[string]string{}
	}
	for event, hash := range state.Trusted {
		if _, known := stale.Given[hash]; !known {
			stale.Given[hash] = groups[event]
		}
	}
	return writeRecord(file, stale)
}

// ForgetCodex removes the records of a Codex home the hook left.
func (i Install) ForgetCodex(codexHome string) error { return i.forget(codexName(codexHome)) }

func (i Install) forget(name string) error {
	var failed []error
	for _, file := range []string{name, name + "-stale"} {
		if err := os.Remove(i.proofFile(file)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			failed = append(failed, fmt.Errorf("remove the hook's run record: %w", err))
		}
	}
	return errors.Join(failed...)
}

// Codex is the verdict on one Codex home.
func (i Install) Codex(codexHome string) Verdict {
	state, groups, err := i.codexState(codexHome)
	if err != nil {
		return unproven("%v", err)
	}
	if info, err := os.Stat(i.binary()); err != nil || info.Mode()&0o111 == 0 {
		return unproven("the hook's program %s is missing", i.binary())
	}
	stale, err := readRecord[staleTrust](i.proofFile(codexName(codexHome) + "-stale"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return unproven("%v", err)
	}
	for _, event := range codexEvents {
		hash := state.Trusted[event.Name]
		if given, seen := stale.Given[hash]; hash == "" || seen && given != groups[event.Name] {
			return unproven("the %s hook is not trusted; open Codex and trust it under /hooks", event.Name)
		}
	}
	return i.proves(codexName(codexHome), state)
}

// RecordCodex is the hook's own word that it ran from codexHome.
func (i Install) RecordCodex(codexHome string) error {
	state, _, err := i.codexState(codexHome)
	if err != nil {
		return fmt.Errorf("record the Codex hook's run: %w", err)
	}
	return i.record(codexName(codexHome), state)
}
