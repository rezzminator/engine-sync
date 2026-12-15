package source

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestDecodeHooks(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		want    []HookEvent
		wantErr string
	}{
		{"no hooks key", `{"model":"x"}`, nil, ""},
		{"not json", `{"hooks":`, nil, "parse .claude/settings.json:"},
		{"hooks not an object", `{"hooks":[]}`, nil, "parse .claude/settings.json hooks:"},
		{"event not a list", `{"hooks":{"Stop":{}}}`, nil, "parse .claude/settings.json hooks.Stop:"},
		{"group without hooks list", `{"hooks":{"Stop":[{"matcher":"a"}]}}`, nil, "parse .claude/settings.json hooks.Stop[0]: hooks:"},
		{
			"source order and extras kept",
			`{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"b","timeout":5}]}],"PreToolUse":[{"matcher":"Bash","extra":1,"hooks":[{"timeout":1,"type":"command"}]}]}}`,
			[]HookEvent{
				{Name: "Stop", Groups: []HookGroup{{Handlers: []OrderedObject{{Keys: []string{"type", "command", "timeout"}, Values: map[string]json.RawMessage{"type": json.RawMessage(`"command"`), "command": json.RawMessage(`"b"`), "timeout": json.RawMessage(`5`)}}}}}},
				{Name: "PreToolUse", Groups: []HookGroup{{Matcher: []byte(`"Bash"`), Extra: []string{"extra"}, Handlers: []OrderedObject{{Keys: []string{"timeout", "type"}, Values: map[string]json.RawMessage{"timeout": json.RawMessage(`1`), "type": json.RawMessage(`"command"`)}}}}}},
			},
			"",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := DecodeHooks([]byte(tc.raw))
			if tc.wantErr != "" {
				if err == nil || !strings.HasPrefix(err.Error(), tc.wantErr) {
					t.Fatalf("DecodeHooks(%s) error = %v, want prefix %q", tc.raw, err, tc.wantErr)
				}
				return
			}
			if err != nil || !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("DecodeHooks(%s) = %#v, %v\nwant %#v", tc.raw, got, err, tc.want)
			}
		})
	}
}
