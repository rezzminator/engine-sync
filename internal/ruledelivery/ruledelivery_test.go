package ruledelivery

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/rezzminator/engine-sync/internal/source"
)

func expandBase(text, base string) string { return strings.ReplaceAll(text, "BASE", base) }

func ruleText(scope, marker string) string {
	return "---\npaths: [" + scope + "]\n---\n" + marker + "\n"
}

// site is one machine: a session's project with a worktree beside it, a
// nested project, another project and the global rules.
type site struct {
	t        *testing.T
	base     string
	engine   string
	reported []string
}

func newSite(t *testing.T, engine string) *site {
	base := ruleTree(t, map[string]string{
		"proj/.git/HEAD":                        "",
		"proj/.git/worktrees/side/commondir":    "../..\n",
		"proj/.claude/rules/birds.md":           ruleText(`"sub/*.txt"`, "RULE-WREN"),
		"proj/.claude/rules/always.md":          "RULE-ALWAYS\n",
		"proj/.claude/rules/seen.md":            "---\npaths: ['sub/*.txt']\nvisible-to: {include: [main, 'pack:*'], exclude: ['pack:owl']}\n---\nRULE-SEEN\n",
		"proj/nested/.claude/rules/n.md":        ruleText("in/*.txt", "RULE-NESTED"),
		"proj/sub/a.txt":                        "x",
		"proj/sub/b.txt":                        "x",
		"proj/nested/in/a.txt":                  "x",
		"proj/plain.md":                         "x",
		"side/.claude/rules/birds.md":           ruleText("sub/*.txt", "RULE-SIDE"),
		"side/sub/a.txt":                        "x",
		"foreign/.git/HEAD":                     "",
		"foreign/.claude/rules/f.md":            ruleText("sub/*.txt", "RULE-FOREIGN"),
		"foreign/sub/a.txt":                     "x",
		"home/.claude/rules/g.md":               ruleText("'*.txt'", "RULE-GLOBAL"),
		"home/.claude/rules/nested/anchored.md": ruleText("sub/b.txt", "RULE-ANCHORED"),
	})
	plant(t, base, map[string]string{
		"proj/.git/worktrees/side/gitdir": base + "/side/.git\n",
		"side/.git":                       "gitdir: " + base + "/proj/.git/worktrees/side\n",
	})
	return &site{t: t, base: base, engine: engine}
}

type fields map[string]any

func (s *site) request() Request {
	r := Request{Engine: s.engine, Home: s.base + "/home", ClaudeDir: s.base + "/home/.claude", State: s.base + "/state",
		Report: func(event string, err error) { s.reported = append(s.reported, event) }}
	if s.engine != "codex" {
		r.SessionRoot = s.base + "/proj"
	}
	return r
}

var marker = regexp.MustCompile(`RULE-[A-Z]+`)

// send runs one hook and returns the rule markers of its answer, in order.
func (s *site) send(more fields) string {
	s.t.Helper()
	call := fields{"session_id": "s1", "hook_event_name": "PreToolUse", "cwd": s.base + "/proj", "tool_use_id": fmt.Sprint("call-", time.Now().UnixNano())}
	for key, value := range more {
		call[key] = value
	}
	raw, err := json.Marshal(call)
	if err != nil {
		s.t.Fatal(err)
	}
	answer := s.request().Handle(strings.NewReader(expandBase(string(raw), s.base)))
	if answer == "" {
		return ""
	}
	var out struct {
		Specific map[string]string `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal([]byte(answer), &out); err != nil {
		s.t.Fatalf("answer %q: %v", answer, err)
	}
	if out.Specific["hookEventName"] != call["hook_event_name"] || len(out.Specific) != 2 {
		s.t.Fatalf("answer %q decides more than context, or for another event", answer)
	}
	return strings.Join(marker.FindAllString(out.Specific["additionalContext"], -1), " ")
}

func shell(command string) fields {
	return fields{"tool_name": "Bash", "tool_input": fields{"command": command}}
}

func merged(base fields, more fields) fields {
	out := fields{}
	for _, set := range []fields{base, more} {
		for key, value := range set {
			out[key] = value
		}
	}
	return out
}

func TestTextPastTheCapComesAfterTheCall(t *testing.T) {
	s := newSite(t, "codex")
	s.send(fields{"hook_event_name": "SessionStart", "source": "startup"})
	filler := strings.Repeat("filler line\n", 500)
	plant(t, s.base, map[string]string{
		"proj/.claude/rules/birds.md": ruleText("sub/*.txt", "RULE-ONE\n"+filler),
		"proj/.claude/rules/seen.md":  ruleText("sub/*.txt", "RULE-TWO\n"+filler),
		"proj/.claude/rules/third.md": ruleText("sub/*.txt", "RULE-THREE\n"+filler),
	})
	call := merged(shell("wc sub/a.txt"), fields{"tool_use_id": "c1"})
	if got := s.send(call); got != "RULE-ONE RULE-GLOBAL" {
		t.Fatalf("before the call: %q", got)
	}
	if waiting, _ := os.ReadDir(WaitingDir(s.base + "/state")); len(waiting) != 1 {
		t.Fatalf("%d calls wait, want 1", len(waiting))
	}
	after := merged(call, fields{"hook_event_name": "PostToolUse"})
	raw, _ := json.Marshal(merged(after, fields{"session_id": "s1", "cwd": s.base + "/proj"}))
	answer := s.request().Handle(strings.NewReader(string(raw)))
	if len(answer) > 10000 || len(marker.FindAllString(answer, -1)) != 1 || strings.Count(answer, " in full and follow it: its text did not fit here.") != 1 {
		t.Fatalf("after the call: %d bytes, markers %q", len(answer), marker.FindAllString(answer, -1))
	}
	if waiting, _ := os.ReadDir(WaitingDir(s.base + "/state")); len(waiting) != 0 {
		t.Fatalf("%d calls still wait", len(waiting))
	}
	if got := s.send(after) + s.send(shell("wc sub/a.txt")); got != "" {
		t.Fatalf("sent again: %q", got)
	}
}

func TestAFailureIsReportedAndTheCallGoesOn(t *testing.T) {
	good := `{"session_id":"s1","hook_event_name":"PreToolUse","tool_use_id":"c","cwd":"BASE/proj","tool_name":"Bash","tool_input":{"command":"wc sub/a.txt"}}`
	for _, tc := range []struct {
		name, payload, want, markers string
		change                       func(*site, *Request)
	}{
		{"not JSON", "{", "rule-payload-unreadable", "", nil},
		{"no session", "{}", "rule-payload-unreadable", "", nil},
		{"unknown event", `{"session_id":"s","hook_event_name":"Other"}`, "rule-delivery-failed", "", nil},
		{"a rule that does not parse", good, "rule-unreadable", "RULE-SEEN RULE-GLOBAL", func(s *site, _ *Request) {
			plant(t, s.base, map[string]string{"proj/.claude/rules/birds.md": "---\npaths:\n  - a: [unclosed\n---\nx"})
		}},
		{"no ledger still sends", good, "rule-ledger-failed rule-ledger-failed rule-ledger-failed", "RULE-WREN RULE-SEEN RULE-GLOBAL", func(s *site, _ *Request) {
			plant(t, s.base, map[string]string{"state": "a file"})
		}},
		{"no recorded project", good, "rule-session-unknown", "RULE-GLOBAL", func(_ *site, r *Request) { r.Engine, r.SessionRoot = "codex", "" }},
		{"transform", good, "rule-transform-failed rule-transform-failed rule-transform-failed", "RULE-WREN RULE-SEEN RULE-GLOBAL", func(_ *site, r *Request) {
			r.Transform = func(source.Rule, string) (string, error) { return "", errors.New("no roster") }
		}},
		{"first call", good, "rule-proof-failed", "RULE-WREN RULE-SEEN RULE-GLOBAL", func(_ *site, r *Request) {
			r.FirstCall = func() error { return errors.New("no proof") }
		}},
	} {
		s := newSite(t, "claude")
		request := s.request()
		if tc.change != nil {
			tc.change(s, &request)
		}
		answer := request.Handle(strings.NewReader(expandBase(tc.payload, s.base)))
		if got := strings.Join(marker.FindAllString(answer, -1), " "); got != tc.markers || strings.Join(s.reported, " ") != tc.want {
			t.Errorf("%s: sent %q, reported %q; want %q, %q", tc.name, got, s.reported, tc.markers, tc.want)
		}
	}
}
