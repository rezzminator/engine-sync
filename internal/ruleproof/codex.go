package ruleproof

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
	"github.com/rezzminator/engine-sync/internal/guard"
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

func ownedGroup(group any) bool { return ownedHandler(group) != "" }

// ownedHandler is engine-sync's command in group, "" when it holds none.
func ownedHandler(group any) string {
	fields, _ := group.(map[string]any)
	handlers, _ := fields["hooks"].([]any)
	for _, handler := range handlers {
		fields, _ := handler.(map[string]any)
		if command, _ := fields["command"].(string); strings.Contains(command, ownedCommand) {
			return command
		}
	}
	return ""
}

func sameJSON(a, b any) bool {
	first, errA := json.Marshal(a)
	second, errB := json.Marshal(b)
	return errA == nil && errB == nil && bytes.Equal(first, second)
}

// codexPlace is engine-sync's group of one event in hooks.json: its digest,
// the keys Codex may name it by and the command it runs.
type codexPlace struct {
	Digest, Command string
	Keys            []string
}

// codexState is what Codex would run from codexHome: engine-sync's entries,
// the place of each event's group and the trust config.toml gives it. The
// error is the first thing keeping the hook from running; the places and the
// trust of the other events are filled all the same.
func (i Install) codexState(codexHome string) (receipt, map[string]codexPlace, error) {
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
	state, installed, places := receipt{Trusted: map[string]string{}}, []any{}, map[string]codexPlace{}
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
		place := codexPlace{Digest: textDigest(group), Command: ownedHandler(groups[at])}
		for _, path := range []string{file, real} {
			key := fmt.Sprintf("%s:%s:%d:0", path, event.Key, at)
			place.Keys = append(place.Keys, key)
			entry, ok := config.Hooks.State[key]
			if ok && entry.Enabled != nil && !*entry.Enabled {
				first(fmt.Errorf("the %s hook is turned off in Codex; turn it on under /hooks", event.Name))
			}
			if ok && entry.TrustedHash != "" {
				state.Trusted[event.Name] = entry.TrustedHash
			}
		}
		places[event.Name] = place
	}
	encoded, err := json.Marshal(installed)
	if err != nil {
		return receipt{}, nil, fmt.Errorf("encode Codex hooks: %w", err)
	}
	state.Installed = textDigest(encoded)
	return state, places, problem
}

func codexName(codexHome string) string { return "codex-" + textDigest([]byte(codexHome))[:16] }

// staleTrust is each trust hash seen at a change of the entries, with the
// digest of the group it was first seen on: Codex keeps a hash after the entry
// it was given for has changed, and it proves only that entry. First seen is
// not proof of given for, so another digest only raises a doubt for Codex.
type staleTrust struct {
	Given map[string]string `json:"given"`
}

// ForgetCodexTrust records which entries codexHome's trust was given for,
// before they change.
func (i Install) ForgetCodexTrust(codexHome string) error {
	// An incomplete or turned-off hook still names what each trust was for.
	state, places, err := i.codexState(codexHome)
	if err != nil && len(state.Trusted) == 0 {
		return nil // no earlier trust to forget
	}
	return i.amendStale(codexHome, true, func(given map[string]string) {
		for event, hash := range state.Trusted {
			if _, known := given[hash]; !known {
				given[hash] = places[event].Digest
			}
		}
	})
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
	state, places, err := i.codexState(codexHome)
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
	var doubted []string
	for _, event := range codexEvents {
		hash := state.Trusted[event.Name]
		if given, seen := stale.Given[hash]; hash == "" || seen && given != places[event.Name].Digest {
			doubted = append(doubted, event.Name)
		}
	}
	if len(doubted) != 0 {
		if verdict := i.settleDoubt(codexHome, doubted, state.Trusted, places); !verdict.Proven {
			return verdict
		}
	}
	return i.proves(codexName(codexHome), state)
}

// settleDoubt asks Codex once about the doubted events. Proven means it trusts
// each at its place; the stale rows that said otherwise are then corrected, so
// the next check does not ask.
func (i Install) settleDoubt(codexHome string, doubted []string, trusted map[string]string, places map[string]codexPlace) Verdict {
	const unconfirmed = "could not confirm with Codex that the %s hook is trusted: %v"
	hooks, err := i.askCodex(codexHome)
	if err != nil {
		return unproven(unconfirmed, doubted[0], err)
	}
	corrected := map[string]string{}
	for _, event := range doubted {
		at := slices.IndexFunc(hooks, func(hook codexHook) bool {
			return hook.Command == places[event].Command && slices.Contains(places[event].Keys, hook.Key)
		})
		switch {
		case at < 0:
			return unproven(unconfirmed, event, "codex app-server does not list it")
		case !hooks[at].Enabled:
			return unproven("the %s hook is turned off in Codex; turn it on under /hooks", event)
		}
		switch status := hooks[at].TrustStatus; status {
		case "trusted", "managed":
		case "untrusted", "modified":
			return unproven("the %s hook is not trusted; open Codex and trust it under /hooks", event)
		default:
			return unproven(unconfirmed, event, fmt.Sprintf("codex app-server answered trust status %q", status))
		}
		// config.toml may hold two hashes, one per path of hooks.json: only
		// the one Codex computes for this entry was given for it.
		if hash := trusted[event]; hash != "" && hash == hooks[at].CurrentHash {
			corrected[hash] = places[event].Digest
		}
	}
	if len(corrected) == 0 {
		return Verdict{Proven: true}
	}
	err = i.amendStale(codexHome, false, func(given map[string]string) { maps.Copy(given, corrected) })
	if err != nil {
		return unproven("cannot record that Codex trusts the hook: %v", err)
	}
	return Verdict{Proven: true}
}

// staleWait bounds the wait for another writer of a stale record.
const staleWait = 2 * time.Second

// amendStale changes codexHome's stale record, one writer at a time; create
// says whether a home without a record gets one.
func (i Install) amendStale(codexHome string, create bool, amend func(given map[string]string)) (err error) {
	file := i.proofFile(codexName(codexHome) + "-stale")
	release, err := guard.Lock(i.state(), file, staleWait)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, release()) }()
	stale, err := readRecord[staleTrust](file)
	if errors.Is(err, fs.ErrNotExist) {
		if !create {
			return nil
		}
	} else if err != nil {
		return err
	}
	if stale.Given == nil {
		stale.Given = map[string]string{}
	}
	amend(stale.Given)
	return writeRecord(file, stale)
}

// RecordCodex is the hook's own word that it ran from codexHome.
func (i Install) RecordCodex(codexHome string) error {
	state, _, err := i.codexState(codexHome)
	if err != nil {
		return fmt.Errorf("record the Codex hook's run: %w", err)
	}
	return i.record(codexName(codexHome), state)
}
