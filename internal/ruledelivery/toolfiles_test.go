package ruledelivery

import (
	"encoding/json"
	"strings"
	"testing"
)

// Every engine's file tools name their files in their own fields.
func TestToolFiles(t *testing.T) {
	root := ruleTree(t, map[string]string{"sub/a.txt": "", "sub/b.txt": ""})
	const patch = `*** Begin Patch\n*** Add File: sub/new.txt\n+x\n*** Update File: ROOT/sub/a.txt\n*** Move to: moved.txt\n*** Delete File: sub/b.txt\n*** End Patch`
	for _, tc := range []struct{ engine, tool, input, want, native string }{
		{"claude", "Read", `{"file_path":"ROOT/sub/a.txt"}`, "sub/a.txt", "sub/a.txt"},
		{"claude", "Read", `{"file_path":"/elsewhere/a.txt"}`, "/elsewhere/a.txt", ""},
		{"claude", "NotebookEdit", `{"notebook_path":"ROOT/sub/a.txt"}`, "sub/a.txt", "sub/a.txt"},
		{"claude", "Grep", `{"path":"ROOT/sub"}`, "", ""},
		{"claude", "Monitor", `{"command":"tail -f sub/a.txt | grep x"}`, "sub/a.txt", ""},
		{"opencode", "write", `{"filePath":"sub/new.txt"}`, "sub/new.txt", ""},
		{"opencode", "bash", `{"command":"wc a.txt","workdir":"sub"}`, "sub/a.txt", ""},
		{"opencode", "apply_patch", `{"patchText":"` + patch + `"}`, "moved.txt sub/a.txt sub/b.txt sub/new.txt", ""},
		{"codex", "apply_patch", `{"command":"` + patch + `"}`, "moved.txt sub/a.txt sub/b.txt sub/new.txt", ""},
		{"codex", "Bash", `{"command":7}`, "", ""},
	} {
		var call payload
		raw := `{"cwd":"ROOT","tool_name":"` + tc.tool + `","tool_input":` + tc.input + `}`
		if err := json.Unmarshal([]byte(strings.ReplaceAll(raw, "ROOT", root)), &call); err != nil {
			t.Fatal(err)
		}
		named, native := call.files(Request{Engine: tc.engine, Home: root + "/home", SessionRoot: root})
		loads := []string{}
		for _, path := range named {
			if native[path] != "" {
				loads = append(loads, path)
			}
		}
		short := func(paths []string) string { return strings.ReplaceAll(strings.Join(paths, " "), root+"/", "") }
		if short(named) != tc.want || short(loads) != tc.native {
			t.Errorf("%s %s %s names %q, natively %q; want %q, %q", tc.engine, tc.tool, tc.input, short(named), short(loads), tc.want, tc.native)
		}
	}
}
