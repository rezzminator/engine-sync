package ruledelivery

import (
	"encoding/json"
	"strings"
	"testing"
)

// An omp call names its files in the forms of omp's own tools, and only what
// opens or edits a file names its folder back, in the session's project or its worktrees.
func TestOmpNames(t *testing.T) {
	for _, tc := range []struct{ tool, input, files, folders string }{
		{"read", `{"path":"sub/a.txt"}`, "proj/sub/a.txt", "proj/sub"},
		{"read", `{"path":"sub/a.txt:5-16,40:raw"}`, "proj/sub/a.txt", "proj/sub"},
		{"read", `{"path":"sub"}`, "", ""},
		{"read", `{"path":"https://example.com/sub/a.txt"}`, "", ""},
		{"read", `{"path":"local://a.txt"}`, "", ""},
		{"read", `{"path":"sub/gone.txt"}`, "", ""},
		{"read", `{"path":"BASE/side/sub/a.txt"}`, "side/sub/a.txt", "side/sub"},
		{"read", `{"path":"BASE/foreign/sub/a.txt"}`, "foreign/sub/a.txt", ""},
		{"read", `{"path":"~/.claude/rules/g.md"}`, "home/.claude/rules/g.md", ""},
		{"grep", `{"path":"sub/a.txt; nested ;!sub/b.txt"}`, "proj/sub/a.txt", ""},
		{"glob", `{"path":"nested/in/*.txt"}`, "", ""},
		{"glob", `{}`, "", ""},
		{"edit", `{"input":"@@:open sub/a.txt\n@@:find\nx\n@@:rep\ny\n@@:open nested/in/a.txt\n"}`, "proj/nested/in/a.txt proj/sub/a.txt", "proj/nested/in proj/sub"},
		{"edit", `{"input":"[sub/a.txt#1A2B]\n"}`, "proj/sub/a.txt", "proj/sub"},
		{"edit", `{"input":"*** Update File: sub/a.txt\n"}`, "proj/sub/a.txt", "proj/sub"},
		{"edit", `{"path":"sub/a.txt"}`, "proj/sub/a.txt", "proj/sub"},
		{"bash", `{"command":"cd sub && head -2 a.txt"}`, "proj/sub/a.txt", ""},
		{"bash", `{"command":"cat sub/*.txt nested/in/a.txt"}`, "proj/nested/in/a.txt proj/sub/a.txt proj/sub/b.txt", ""},
		{"eval", `{"language":"py","code":"# it's\nprint(read('sub/a.txt', 1, 3), sh(\"ls nested\"), \"gone.txt\")"}`, "proj/sub/a.txt", "proj/sub"},
		{"eval", `{"language":"js","code":"await read(\"nested/in/a.txt\")"}`, "proj/nested/in/a.txt", "proj/nested/in"},
		{"todo", `{"op":"view"}`, "", ""},
	} {
		s := newSite(t, "omp")
		var call payload
		raw := `{"cwd":"BASE/proj","tool_name":"` + tc.tool + `","tool_input":` + tc.input + `}`
		if err := json.Unmarshal([]byte(expandBase(raw, s.base)), &call); err != nil {
			t.Fatal(err)
		}
		files, folders := call.ompNames(s.request())
		short := func(paths []string) string { return strings.ReplaceAll(strings.Join(paths, " "), s.base+"/", "") }
		if short(files) != tc.files || short(folders) != tc.folders {
			t.Errorf("%s %s names %q in %q; want %q in %q", tc.tool, tc.input, short(files), short(folders), tc.files, tc.folders)
		}
	}
}

// omp's system prompt holds the rules without `paths:` of the session's own
// folder; those of a folder below, or a worktree's that differ, come with its
// files. A machine-global rule needs `omp: true`.
func TestWhichRulesReachOmp(t *testing.T) {
	extra := map[string]string{
		"proj/nested/.claude/rules/house.md": "RULE-HOUSE\n",
		"proj/nested/.claude/rules/copy.md":  "RULE-ALWAYS\n",
		"side/.claude/rules/always.md":       "RULE-ALWAYS\n",
		"side/.claude/rules/edited.md":       "RULE-EDITED\n",
		"foreign/.claude/rules/house.md":     "RULE-ALIEN\n",
		"home/.claude/rules/opted.md":        "---\nomp: true\npaths: '*.txt'\n---\nRULE-OPTED\n",
		"home/.claude/rules/stands.md":       "---\nomp: true\n---\nRULE-STANDS\n",
	}
	for _, tc := range []struct{ path, want string }{
		{"sub/a.txt", "RULE-WREN RULE-SEEN RULE-OPTED"},
		{"nested/in/a.txt", "RULE-HOUSE RULE-NESTED RULE-OPTED"},
		{"plain.md", ""},
		{"BASE/side/sub/a.txt", "RULE-SIDE RULE-EDITED RULE-OPTED"},
		{"BASE/foreign/sub/a.txt", "RULE-OPTED"},
	} {
		s := newSite(t, "omp")
		plant(t, s.base, extra)
		call := fields{"tool_name": "read", "tool_input": fields{"path": tc.path}}
		if got := s.send(call); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.path, got, tc.want)
		}
		if got := s.send(call); got != "" {
			t.Errorf("%s again: got %q", tc.path, got)
		}
		s.send(fields{"hook_event_name": "PostCompact"})
		if got := s.send(call); got != tc.want {
			t.Errorf("%s after a compaction: got %q, want %q", tc.path, got, tc.want)
		}
		if len(s.reported) != 0 {
			t.Errorf("%s: reported %q", tc.path, s.reported)
		}
	}
}
