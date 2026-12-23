package ruledelivery

import "testing"

func TestWhichRulesReachWhichFile(t *testing.T) {
	const all = "RULE-WREN RULE-SEEN RULE-GLOBAL"
	for _, tc := range []struct {
		name, want string
		call       fields
	}{
		{"shell", all, shell("cd sub && cat a.txt | head")},
		{"no match", "", shell("cat plain.md | head")},
		{"no file", "", shell("ls")},
		{"global globs start at the session's project", all + " RULE-ANCHORED", shell("cat sub/b.txt | wc")},
		{"nested project", "RULE-NESTED RULE-GLOBAL", shell("cat nested/in/a.txt | wc")},
		{"worktree", "RULE-SIDE RULE-GLOBAL", shell("cat BASE/side/sub/a.txt | wc")},
		{"another project gives only global rules", "RULE-GLOBAL", shell("cat BASE/foreign/sub/a.txt | wc")},
		{"no project at all", "RULE-GLOBAL", shell("cat BASE/loose.txt | wc")},
		{"read outside the session's project", "RULE-SIDE RULE-GLOBAL", fields{"tool_name": "Read", "tool_input": fields{"file_path": "BASE/side/sub/a.txt"}}},
		{"sub-agent outside visible-to", "RULE-WREN RULE-GLOBAL", merged(shell("wc sub/a.txt"), fields{"agent_id": "a1", "agent_type": "general"})},
		{"sub-agent inside visible-to", all, merged(shell("wc sub/a.txt"), fields{"agent_id": "a1", "agent_type": "pack:jay"})},
		{"sub-agent visible-to excludes", "RULE-WREN RULE-GLOBAL", merged(shell("wc sub/a.txt"), fields{"agent_id": "a1", "agent_type": "pack:owl"})},
		{"sub-agent of unknown type", all, merged(shell("wc sub/a.txt"), fields{"agent_id": "a1"})},
		{"search in one file", all, fields{"tool_name": "Grep", "tool_input": fields{"path": "sub/a.txt", "pattern": "x"}}},
		{"another tool's input", "", fields{"tool_name": "Other", "tool_input": []int{1}}},
	} {
		s := newSite(t, "claude")
		if got := s.send(tc.call); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
		if len(s.reported) != 0 {
			t.Errorf("%s: reported %q", tc.name, s.reported)
		}
	}
}
