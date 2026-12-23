package ruledelivery

import (
	"encoding/json"
	"testing"
)

func TestPayloadNamesItsContext(t *testing.T) {
	for _, tc := range []struct {
		engine, payload, context, loop string
		silent                         bool
	}{
		{"claude", `{"transcript_path":"/t/x.jsonl"}`, "main", "main", false},
		{"claude", `{"agent_id":"a1","agent_type":"scout","tool_response":{"stdout":" \n"}}`, "a1", "scout", true},
		{"claude", `{"agent_id":"a1","tool_response":{"stdout":"x"}}`, "a1", "", false},
		{"claude", `{"tool_response":{"content":""}}`, "main", "main", false},
		{"claude", `{"tool_response":"text"}`, "main", "main", false},
		{"codex", `{"transcript_path":"/t/x.jsonl"}`, "x.jsonl", "main", false},
		{"codex", `{"agent_id":"a1","agent_type":"default"}`, "a1", "default", false},
	} {
		var call payload
		if err := json.Unmarshal([]byte(tc.payload), &call); err != nil {
			t.Fatal(err)
		}
		if context, loop, silent := call.context(tc.engine), call.loop(), call.silent(); context != tc.context || loop != tc.loop || silent != tc.silent {
			t.Errorf("%s %s: context %q loop %q silent %v; want %q %q %v", tc.engine, tc.payload, context, loop, silent, tc.context, tc.loop, tc.silent)
		}
	}
}
