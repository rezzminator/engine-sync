// Package ruledelivery answers a tool-call hook of Claude Code, Codex,
// OpenCode or omp with the full text of every path-scoped rule whose `paths:` globs
// match a file the call names, once per agent context.
//
// Handle is the one entry point. The other files:
//   - payload.go: the hook payload the engines send, and whose context it is
//   - toolfiles.go: the files a tool call names
//   - omp.go: the files and folders an omp tool call names
//   - shell.go: the files a shell command names
//   - native.go: the files Claude Code loads rules for by itself
//   - repository.go: which repository holds a file, and whether it is the session's
//   - applicable.go: the rules that match a file
//   - glob.go: Claude Code's `paths:` matching
//   - ledger.go: which rules an agent context already has
//   - message.go: the text sent, split to the engine's size cap
package ruledelivery

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"time"

	"github.com/rezzminator/engine-sync/internal/source"
)

// outputLimit bounds one answer: Claude Code and Codex cut a hook's context
// near 10,000 bytes. OpenCode and omp have no cap.
const outputLimit = 9500

// Request is one hook run.
type Request struct {
	Engine string // claude, codex, opencode or omp
	// Home bounds every walk up; ClaudeDir holds the machine-global rules.
	Home, ClaudeDir string
	State           string // {engine-sync state}
	// SessionRoot is the session's project directory; "" when the engine names
	// it in the payload (OpenCode, omp) or at SessionStart (Codex).
	SessionRoot string
	// Transform is what a compiled rule body gets for this engine; nil keeps
	// the body. owner is the directory holding the rule's `.claude`, "" for a
	// machine-global rule.
	Transform func(rule source.Rule, owner string) (string, error)
	// FirstCall runs once a session, at its first tool call, when the session's
	// start was recorded too.
	FirstCall func() error
	// Report records a failure; the run goes on without the part that failed.
	Report func(event string, err error)
}

// Handle answers one hook payload with the engine's hook JSON, "" when it adds
// nothing. It never blocks, denies or changes the call.
func (r Request) Handle(in io.Reader) string {
	raw, err := io.ReadAll(in)
	var call payload
	if err == nil {
		err = json.Unmarshal(raw, &call)
	}
	if err != nil {
		r.Report("rule-payload-unreadable", fmt.Errorf("read hook payload: %w", err))
		return ""
	}
	if call.SessionID == "" {
		r.Report("rule-payload-unreadable", errors.New("the hook payload names no session"))
		return ""
	}
	if r.SessionRoot == "" {
		r.SessionRoot = call.SessionRoot
	}
	books := openLedger(r.State, r.Engine, call.SessionID, call.context(r.Engine))
	var text string
	var folders []string
	switch call.Event {
	case "SessionStart":
		r.start(call, books)
	case "PostCompact":
		err = books.reset()
	case "InstructionsLoaded":
		r.loaded(call, books)
	case "PostToolUse", "PostToolUseFailure":
		text = r.followUp(call, books)
	case "PreToolUse":
		text, folders = r.deliver(call, books)
	default:
		err = fmt.Errorf("unknown hook event %q", call.Event)
	}
	if err != nil {
		r.Report("rule-delivery-failed", err)
	}
	if text == "" && len(folders) == 0 {
		return ""
	}
	return hookAnswer(call.Event, text, folders)
}

// start forgets a context the engine dropped, and records a session's project
// directory for an engine whose tool calls do not name it.
//
// shortcut: Claude Code puts the rules of recently read files back into a
// compacted context and tells no hook, so the next matching call sends those a
// second time, once Claude Code reports that load too settle them here.
func (r Request) start(call payload, books ledger) {
	if call.Source == "compact" || call.Source == "clear" {
		if err := books.reset(); err != nil {
			r.Report("rule-ledger-failed", err)
		}
	}
	if r.SessionRoot == "" && call.AgentID == "" && call.CWD != "" {
		if err := books.recordRoot(call.CWD); err != nil {
			r.Report("rule-ledger-failed", err)
		}
	}
	if err := books.sweep(time.Now()); err != nil {
		r.Report("rule-ledger-failed", err)
	}
}

// loaded settles a rule Claude Code loaded by itself, so no hook sends it.
func (r Request) loaded(call payload, books ledger) {
	rule, err := source.ReadRule(call.FilePath)
	if err == nil {
		err = books.settle(ruleKey(rule))
	}
	if err != nil {
		r.Report("rule-ledger-failed", fmt.Errorf("record the loaded rule %s: %w", call.FilePath, err))
	}
}

// deliver is the text of the rules the call's files bring and, for omp, the
// folders of this project the call names.
func (r Request) deliver(call payload, books ledger) (string, []string) {
	if err := books.touch(time.Now()); err != nil {
		r.Report("rule-ledger-failed", err)
	}
	if r.SessionRoot == "" {
		root, err := books.root()
		if err != nil {
			r.Report("rule-session-unknown", fmt.Errorf("only machine-global rules apply: %w", err))
		}
		r.SessionRoot = root
	}
	if r.SessionRoot != "" && r.FirstCall != nil && books.first() {
		if err := r.FirstCall(); err != nil {
			r.Report("rule-proof-failed", err)
		}
	}
	named, native := call.files(r)
	var folders []string
	if r.Engine == "omp" {
		named, folders = call.ompNames(r)
	}
	if len(named) == 0 {
		return "", folders
	}
	matches, problems := applicable(named, r)
	for _, problem := range problems {
		r.Report("rule-unreadable", problem)
	}
	var out message
	out.limit = outputLimit
	if r.Engine == "opencode" || r.Engine == "omp" {
		out.limit = 0
	}
	for _, match := range matches {
		if !match.rule.Reaches(call.loop(), r.Engine == "codex" || r.Engine == "opencode") {
			continue
		}
		key := ruleKey(match.rule)
		mine, err := books.claim(key, call.ToolUseID, time.Now())
		if err != nil {
			// Sent all the same: a rule twice costs less than a rule lost.
			r.Report("rule-ledger-failed", err)
		} else if !mine {
			continue
		}
		if wait := native.load(match.files); wait != "" && err == nil {
			if err = books.expect(key, match.rule.Path, call.ToolUseID, wait); err == nil {
				continue
			}
			r.Report("rule-ledger-failed", err)
		}
		out.add(r.block(key, match))
	}
	text, rest := out.pack()
	for _, block := range rest {
		if err := books.hold(block, call.ToolUseID); err != nil {
			r.Report("rule-ledger-failed", err)
			text += block.pointer()
		}
	}
	return text, folders
}

// followUp sends what the call's PreToolUse left: text past the size cap, and
// a rule Claude Code was expected to load but did not.
func (r Request) followUp(call payload, books ledger) string {
	kinds := []string{waitOverflow}
	if call.Event == "PostToolUseFailure" {
		kinds = append(kinds, waitNative, waitOutput)
	} else if call.silent() {
		kinds = append(kinds, waitOutput)
	}
	held, err := books.take(call.ToolUseID, kinds)
	if err != nil {
		r.Report("rule-ledger-failed", err)
	}
	out := message{limit: outputLimit}
	for _, block := range held {
		if block.Text == "" {
			rule, err := source.ReadRule(block.Path)
			if err != nil {
				r.Report("rule-unreadable", err)
				continue
			}
			block = r.block(block.Key, match{rule: rule, owner: block.Owner})
		}
		out.add(block)
	}
	text, rest := out.pack()
	for _, block := range rest {
		text += block.pointer()
	}
	return text
}

func (r Request) block(key string, m match) block {
	body := m.rule.Body
	if r.Transform != nil {
		transformed, err := r.Transform(m.rule, m.owner)
		if err != nil {
			r.Report("rule-transform-failed", fmt.Errorf("%s: %w; sent as written", m.rule.Path, err))
		} else {
			body = transformed
		}
	}
	return newBlock(key, m, filepath.ToSlash(m.rule.Path), body)
}
