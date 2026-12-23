package ruledelivery

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rezzminator/engine-sync/internal/testjail"
)

func TestEachContextGetsARuleOnce(t *testing.T) {
	const all = "RULE-WREN RULE-SEEN RULE-GLOBAL"
	call := shell("wc sub/a.txt")
	for _, engine := range []string{"claude", "codex", "opencode"} {
		s := newSite(t, engine)
		main, sub := fields{}, fields{"agent_id": "a1", "agent_type": "pack-jay"}
		if engine == "codex" {
			main, sub = fields{"transcript_path": "/t/main.jsonl"}, merged(sub, fields{"transcript_path": "/t/sub.jsonl"})
			s.send(merged(main, fields{"hook_event_name": "SessionStart", "source": "startup"}))
		}
		inSub := all
		if engine == "claude" {
			inSub = "RULE-WREN RULE-GLOBAL" // it spells the type pack:jay
		}
		for _, step := range []struct {
			name, want string
			call       fields
		}{
			{"first", all, merged(call, main)},
			{"again", "", merged(call, main)},
			{"sub-agent", inSub, merged(call, sub)},
			{"sub-agent again", "", merged(call, sub)},
			{"other context", all, merged(merged(call, main), fields{"transcript_path": "/t/other.jsonl"})},
			{"sub-agent compacts", "", merged(sub, fields{"hook_event_name": "SessionStart", "source": "compact"})},
			{"main keeps", "", merged(call, main)},
			{"sub-agent gets it again", inSub, merged(call, sub)},
			{"main compacts", "", merged(main, fields{"hook_event_name": map[string]string{"claude": "SessionStart", "codex": "PostCompact", "opencode": "PostCompact"}[engine], "source": "compact"})},
			{"main gets it again", all, merged(call, main)},
			{"resume keeps", "", merged(main, fields{"hook_event_name": "SessionStart", "source": "resume"})},
			{"after the resume", "", merged(call, main)},
		} {
			if step.name == "other context" && engine != "codex" {
				step.call = merged(call, fields{"session_id": "s2"})
			}
			if got := s.send(step.call); got != step.want {
				t.Errorf("%s, %s: got %q, want %q", engine, step.name, got, step.want)
			}
		}
		if len(s.reported) != 0 {
			t.Errorf("%s: reported %q", engine, s.reported)
		}
	}
}

func TestARuleClaudeCodeLoadsIsNotSentToo(t *testing.T) {
	read := fields{"tool_name": "Read", "tool_input": fields{"file_path": "BASE/proj/sub/a.txt"}, "tool_use_id": "native"}
	grep := merged(shell("grep x sub/a.txt"), fields{"tool_use_id": "native"})
	const all = "RULE-GLOBAL RULE-SEEN RULE-WREN"
	loaded := fields{"hook_event_name": "InstructionsLoaded", "file_path": "BASE/proj/.claude/rules/birds.md"}
	for _, tc := range []struct {
		name  string
		steps []fields
		want  string // the last step's answer, sorted
	}{
		{"left to it", []fields{read}, ""},
		{"then the call failed", []fields{read, merged(read, fields{"hook_event_name": "PostToolUseFailure"})}, all},
		{"the search printed nothing", []fields{grep, merged(grep, fields{"hook_event_name": "PostToolUse", "tool_response": fields{"stdout": ""}})}, all},
		{"the search printed", []fields{grep, merged(grep, fields{"hook_event_name": "PostToolUse", "tool_response": fields{"stdout": "x"}})}, ""},
		{"a parallel call leaves it", []fields{read, shell("wc sub/a.txt")}, ""},
		{"a later call sends what never loaded", []fields{read, loaded, {"later": true}, shell("wc sub/a.txt")}, "RULE-GLOBAL RULE-SEEN"},
		{"loaded unasked", []fields{loaded, shell("wc sub/a.txt")}, "RULE-GLOBAL RULE-SEEN"},
	} {
		s := newSite(t, "claude")
		got := ""
		for _, step := range tc.steps {
			if step["later"] == true {
				s.age(parallelWindow)
				continue
			}
			got = s.send(step)
		}
		words := strings.Fields(got)
		slices.Sort(words)
		if strings.Join(words, " ") != tc.want || len(s.reported) != 0 {
			t.Errorf("%s: got %q (reported %q), want %q", tc.name, words, s.reported, tc.want)
		}
	}
}

// age moves every waiting entry of the ledger back by d.
func (s *site) age(d time.Duration) {
	s.t.Helper()
	entries, err := filepath.Glob(s.base + "/state/rules/*/*/agents/*/*/*")
	if err != nil || len(entries) == 0 {
		s.t.Fatalf("no waiting rule to age: %v", err)
	}
	for _, entry := range entries {
		target, err := os.Readlink(entry)
		if err == nil {
			// A link's own time cannot be set portably; a file stands in for it.
			err = errors.Join(os.Remove(entry), os.WriteFile(entry, []byte(target), 0o600), os.Chtimes(entry, time.Now().Add(-d), time.Now().Add(-d)))
		}
		if err != nil {
			s.t.Fatal(err)
		}
	}
}

func TestATouchedSessionOutlivesTheSweep(t *testing.T) {
	root := testjail.Scratch(t)
	open := ledger{session: filepath.Join(root, "sessions", "open"), waiting: filepath.Join(root, "waiting")}
	other := ledger{session: filepath.Join(root, "sessions", "other"), waiting: open.waiting}
	old := time.Now().Add(-sessionAge - time.Hour)
	for _, l := range []ledger{open, other} {
		if err := os.MkdirAll(l.session, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(l.session, old, old); err != nil {
			t.Fatal(err)
		}
	}
	if err := open.touch(time.Now()); err != nil {
		t.Fatal(err)
	}
	sweeper := ledger{session: filepath.Join(root, "sessions", "sweeper"), waiting: open.waiting}
	if err := sweeper.sweep(time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(open.session); err != nil {
		t.Fatalf("the touched session was swept: %v", err)
	}
	if _, err := os.Stat(other.session); !os.IsNotExist(err) {
		t.Fatalf("the untouched session survived: %v", err)
	}
}
