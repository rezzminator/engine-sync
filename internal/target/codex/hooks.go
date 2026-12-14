package codex

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/rezzminator/engine-sync/internal/artifact"
	claudesource "github.com/rezzminator/engine-sync/internal/source"
)

// hooksDocs lists the events Codex runs; hooksEvents is that list, one table.
const hooksDocs = "https://learn.chatgpt.com/docs/hooks"

var hooksEvents = map[string]bool{
	"PreToolUse": true, "PermissionRequest": true, "PostToolUse": true, "PreCompact": true,
	"PostCompact": true, "UserPromptSubmit": true, "SubagentStart": true, "SubagentStop": true,
	"Stop": true, "SessionStart": true, "SessionEnd": true,
}

// hookHandlerFields are the handler fields copied verbatim; any other field is one Codex cannot run exactly.
var hookHandlerFields = map[string]bool{"type": true, "command": true, "timeout": true, "statusMessage": true}

// hooksProjectDir gives a carried command the variable Codex does not set.
const hooksProjectDir = `CLAUDE_PROJECT_DIR="$(git rev-parse --show-toplevel 2>/dev/null || pwd)"; export CLAUDE_PROJECT_DIR; `

const hooksSource = ".claude/settings.json"

type hooksResult struct {
	// Content is empty when nothing is carriable.
	Content  []byte
	Warnings []string
}

// jsonText marshals one value without HTML escaping, so a command stays as written.
func jsonText(value any) []byte {
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	_ = encoder.Encode(value) // strings and RawMessages from a decoded document cannot fail
	return bytes.TrimRight(buffer.Bytes(), "\n")
}

// renderHooks carries the project's settings hooks into Codex's hooks.json
// shape; a handler it cannot express exactly is skipped with a warning.
func renderHooks(model *claudesource.Project) (hooksResult, error) {
	events, present, err := model.Hooks()
	if !present || err != nil {
		return hooksResult{}, err
	}
	var result hooksResult
	warn := func(format string, args ...any) {
		result.Warnings = append(result.Warnings, fmt.Sprintf(format, args...))
	}
	var body bytes.Buffer
	carriedEvents := 0
	for _, event := range events {
		if !hooksEvents[event.Name] {
			warn("hooks %s: event skipped, not a codex hook event (%s)", event.Name, hooksDocs)
			continue
		}
		var groups []string
		for i, group := range event.Groups {
			if len(group.Extra) > 0 {
				warn("hooks %s[%d]: group skipped, field %q is not carried to codex", event.Name, i, group.Extra[0])
				continue
			}
			if group.Matcher != nil && !bytes.HasPrefix(group.Matcher, []byte(`"`)) {
				warn("hooks %s[%d]: group skipped, matcher is not a string", event.Name, i)
				continue
			}
			var handlers []string
			for j, handler := range group.Handlers {
				text, reason := renderHookHandler(handler)
				if reason != "" {
					warn("hooks %s[%d].hooks[%d]: handler skipped, %s", event.Name, i, j, reason)
					continue
				}
				handlers = append(handlers, text)
			}
			if len(handlers) == 0 {
				continue
			}
			fields := []string{}
			if group.Matcher != nil {
				fields = append(fields, `"matcher":`+string(group.Matcher))
			}
			groups = append(groups, "{"+strings.Join(append(fields, `"hooks":[`+strings.Join(handlers, ",")+"]"), ",")+"}")
		}
		if len(groups) == 0 {
			continue
		}
		if carriedEvents > 0 {
			body.WriteByte(',')
		}
		carriedEvents++
		body.Write(jsonText(event.Name))
		body.WriteString(":[" + strings.Join(groups, ",") + "]")
	}
	if carriedEvents == 0 {
		return result, nil
	}
	compact := `{"description":` + string(jsonText(artifact.Line(hooksSource))) + `,"hooks":{` + body.String() + "}}"
	var out bytes.Buffer
	if err := json.Indent(&out, []byte(compact), "", "  "); err != nil {
		return result, fmt.Errorf("render hooks.json: %w", err)
	}
	out.WriteByte('\n')
	result.Content = out.Bytes()
	return result, nil
}

// renderHookHandler returns the handler as compact JSON in source key order,
// or the reason Codex cannot run it exactly.
func renderHookHandler(handler claudesource.OrderedObject) (string, string) {
	if string(handler.Values["type"]) != `"command"` {
		return "", fmt.Sprintf("type %s is not carried to codex, only \"command\"", orMissing(handler.Values["type"]))
	}
	for _, key := range handler.Keys {
		if !hookHandlerFields[key] {
			return "", fmt.Sprintf("field %q is not carried to codex", key)
		}
	}
	var command string
	if err := json.Unmarshal(handler.Values["command"], &command); err != nil || command == "" {
		return "", `field "command" is not a non-empty string`
	}
	if strings.Contains(command, "CLAUDE_PROJECT_DIR") {
		command = hooksProjectDir + command
	}
	fields := make([]string, 0, len(handler.Keys))
	for _, key := range handler.Keys {
		value := string(handler.Values[key])
		if key == "command" {
			value = string(jsonText(command))
		}
		fields = append(fields, string(jsonText(key))+":"+value)
	}
	return "{" + strings.Join(fields, ",") + "}", ""
}

func orMissing(raw json.RawMessage) string {
	if raw == nil {
		return "(missing)"
	}
	return string(raw)
}
