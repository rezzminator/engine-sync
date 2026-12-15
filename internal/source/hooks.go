package source

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// OrderedObject is a JSON object whose keys keep the order they were written in.
type OrderedObject struct {
	Keys   []string
	Values map[string]json.RawMessage
}

// HookEvent is one event of the settings `hooks` object, its groups in source order.
type HookEvent struct {
	Name   string
	Groups []HookGroup
}

// HookGroup is one `{matcher, hooks}` entry of an event; Matcher is nil when absent.
type HookGroup struct {
	Matcher  json.RawMessage
	Extra    []string
	Handlers []OrderedObject
}

// DecodeOrderedObject reads a JSON object keeping key order: the standard
// library's map decoding loses it and the Codex file follows the source's.
func DecodeOrderedObject(raw []byte) (OrderedObject, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	object := OrderedObject{Values: map[string]json.RawMessage{}}
	if token, err := decoder.Token(); err != nil || token != json.Delim('{') {
		return object, fmt.Errorf("want a JSON object")
	}
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return object, err
		}
		key := token.(string)
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return object, err
		}
		if _, dup := object.Values[key]; !dup {
			object.Keys = append(object.Keys, key)
		}
		object.Values[key] = value
	}
	if _, err := decoder.Token(); err != nil {
		return object, err
	}
	if _, err := decoder.Token(); err != io.EOF {
		return object, fmt.Errorf("trailing data after the object")
	}
	return object, nil
}

// DecodeHooks reads the `hooks` object of a settings.json; none when absent.
func DecodeHooks(raw []byte) ([]HookEvent, error) {
	var settings map[string]json.RawMessage
	if err := json.Unmarshal(raw, &settings); err != nil {
		return nil, fmt.Errorf("parse .claude/settings.json: %w", err)
	}
	body, ok := settings["hooks"]
	if !ok {
		return nil, nil
	}
	object, err := DecodeOrderedObject(body)
	if err != nil {
		return nil, fmt.Errorf("parse .claude/settings.json hooks: %w", err)
	}
	var events []HookEvent
	for _, name := range object.Keys {
		var groups []json.RawMessage
		if err := json.Unmarshal(object.Values[name], &groups); err != nil {
			return nil, fmt.Errorf("parse .claude/settings.json hooks.%s: %w", name, err)
		}
		event := HookEvent{Name: name}
		for i, groupRaw := range groups {
			group, err := decodeHookGroup(groupRaw)
			if err != nil {
				return nil, fmt.Errorf("parse .claude/settings.json hooks.%s[%d]: %w", name, i, err)
			}
			event.Groups = append(event.Groups, group)
		}
		events = append(events, event)
	}
	return events, nil
}

func decodeHookGroup(raw []byte) (HookGroup, error) {
	object, err := DecodeOrderedObject(raw)
	if err != nil {
		return HookGroup{}, err
	}
	group := HookGroup{Matcher: object.Values["matcher"]}
	for _, key := range object.Keys {
		if key != "matcher" && key != "hooks" {
			group.Extra = append(group.Extra, key)
		}
	}
	var handlers []json.RawMessage
	if err := json.Unmarshal(object.Values["hooks"], &handlers); err != nil {
		return HookGroup{}, fmt.Errorf("hooks: %w", err)
	}
	for j, handlerRaw := range handlers {
		handler, err := DecodeOrderedObject(handlerRaw)
		if err != nil {
			return HookGroup{}, fmt.Errorf("hooks[%d]: %w", j, err)
		}
		group.Handlers = append(group.Handlers, handler)
	}
	return group, nil
}

// Hooks reads the project's `.claude/settings.json` hooks; present is false
// when the file is absent. settings.local.json is deliberately not read.
func (p *Project) Hooks() (events []HookEvent, present bool, err error) {
	raw, err := p.Read(filepath.Join(p.Root, ".claude", "settings.json"))
	if os.IsNotExist(err) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	events, err = DecodeHooks(raw)
	return events, true, err
}
