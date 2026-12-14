package hook

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/rezzminator/engine-sync/internal/artifact"
	"github.com/rezzminator/engine-sync/internal/atomicfile"
	"github.com/rezzminator/engine-sync/internal/config"
	"github.com/rezzminator/engine-sync/internal/guard"
	"github.com/rezzminator/engine-sync/internal/paths"
	"github.com/rezzminator/engine-sync/internal/pluginlog"
	"github.com/rezzminator/engine-sync/internal/runlog"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

type StageRunner func([]string) (int, string)
type Payload struct {
	SessionID string `json:"session_id"`
	ToolInput struct {
		FilePath string `json:"file_path"`
	} `json:"tool_input"`
	StopHookActive bool `json:"stop_hook_active"`
}
type Context struct {
	SessionID string `json:"session_id"`
	Get       paths.Env
	Home      func() (string, error)
	State     func(string) string
	Policy    func(string, string, io.Writer) (*config.Config, error)
	Targets   func(string) (bool, error)
	Writer    func() string
	Engines   []string
}

const detailLimit = 4000

// ReadPayload decodes the hook payload; a missing one reads as empty, which
// every hook treats as nothing to do. One that cannot be read or decoded reads
// as empty too, recorded as a hook-payload-unreadable fault.
func ReadPayload(stdin io.Reader, stderr io.Writer, e Context) Payload {
	var payload Payload
	if stdin == nil {
		return payload
	}
	raw, err := io.ReadAll(io.LimitReader(stdin, 1<<20))
	if err != nil {
		recordHook(e, stderr, "hook-payload-unreadable", "ReadPayload", "read the hook payload: "+err.Error(), nil)
		return payload
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return payload
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		recordHook(e, stderr, "hook-payload-unreadable", "ReadPayload", "decode the hook payload: "+err.Error(), nil)
		return Payload{}
	}
	return payload
}

// IsClaudeSource reports whether a written file is one the mirrors compile
// from: the home's global commands, anything under a .claude directory, a
// CLAUDE.md or a .mcp.json.
func IsClaudeSource(path, home string) bool {
	if home != "" && strings.HasPrefix(path, filepath.Join(home, ".claude", "commands")+string(filepath.Separator)) {
		return true
	}
	slash := filepath.ToSlash(path)
	return strings.Contains(slash, "/.claude/") || strings.HasSuffix(slash, "/CLAUDE.md") ||
		strings.HasSuffix(slash, "/.mcp.json")
}

func resolveProjectRoot(e Context, stderr io.Writer, step, dir string, session bool) (string, error) {
	home, err := e.Home()
	if err != nil {
		return "", err
	}
	explicit := e.Get("CLAUDE_PROJECT_DIR")
	if explicit != "" {
		root, err := paths.ProjectRoot(explicit, home)
		if err != nil {
			return "", err
		}
		physical, err := paths.PhysicalPath(dir)
		if err != nil {
			return "", err
		}
		rel, err := filepath.Rel(root, physical)
		if err != nil {
			return "", err
		}
		if session || rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))) || strings.HasPrefix(physical, filepath.Join(home, ".claude", "commands")+string(filepath.Separator)) {
			return root, nil
		}
	}
	marker := ""
	policy, policyErr := e.Policy("", home, io.Discard)
	if policyErr == nil {
		marker = policy.WorkbenchMarker
	}
	root, err := paths.DiscoverRoot(dir, home, marker)
	if err != nil && policyErr != nil {
		return "", errors.Join(policyErr, err)
	}
	if policyErr != nil {
		recordHook(e, stderr, "hook-step-failed", step, policyErr.Error()+"; project root found without the workbench marker: "+root, nil)
	}
	return root, err
}

// noProjectRoot accepts only absence errors. A policy failure joined with
// absence must still be reported, rather than hidden by errors.Is on the join.
func noProjectRoot(err error) bool {
	switch wrapped := err.(type) {
	case interface{ Unwrap() []error }:
		causes := wrapped.Unwrap()
		for _, cause := range causes {
			if !noProjectRoot(cause) {
				return false
			}
		}
		return len(causes) != 0
	case interface{ Unwrap() error }:
		return noProjectRoot(wrapped.Unwrap())
	default:
		return errors.Is(err, paths.ErrHomeRoot) || errors.Is(err, paths.ErrNoProjectRoot)
	}
}

func hookNotice(stdout, stderr io.Writer, message string) {
	fmt.Fprintln(stderr, message)
	if stdout != nil {
		if err := json.NewEncoder(stdout).Encode(map[string]string{"systemMessage": message}); err != nil {
			fmt.Fprintln(stderr, err)
		}
	}
}

// InScope reports whether a project opted in: it carries the compiler's
// configuration, an output already holds a generated marker, or its
// .codex/config.toml opens with native orientation's owned region.
func InScope(root string) (bool, error) {
	for _, rel := range []string{config.RelPath, config.LegacyRelPath} {
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel))); err == nil {
			return true, nil
		} else if !errors.Is(err, fs.ErrNotExist) {
			return false, fmt.Errorf("inspect %s: %w", root, err)
		}
	}
	for _, path := range []string{filepath.Join(root, "AGENTS.md"), filepath.Join(root, ".opencode", "opencode.jsonc")} {
		raw, err := paths.ReadHeader(path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return false, fmt.Errorf("read %s: %w", path, err)
		}
		if artifact.Claims(string(raw)) {
			return true, nil
		}
	}
	raw, err := paths.ReadHeader(filepath.Join(root, ".codex", "config.toml"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, fmt.Errorf("read %s: %w", filepath.Join(root, ".codex", "config.toml"), err)
	}
	return strings.HasPrefix(string(raw), artifact.DocFallbackBegin+"\n"), nil
}

// DirtyFlag is the project's flag under {engine-sync state}/dirty: the
// directory name (leading dot stripped) for a reader, a hash of the root so
// two projects of one name never share it.
func DirtyFlag(e Context, root string) (string, error) {
	home, err := e.Home()
	if err != nil {
		return "", err
	}
	root, err = paths.PhysicalPath(root)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(root))
	name := strings.TrimPrefix(filepath.Base(root), ".") + "-" + hex.EncodeToString(sum[:])[:16]
	return filepath.Join(e.State(home), "dirty", name), nil
}

func Mark(payload Payload, stderr io.Writer, e Context) int {
	if payload.SessionID != "" {
		e.SessionID = payload.SessionID
	}
	path := payload.ToolInput.FilePath
	if path == "" {
		return 0
	}
	home, homeErr := e.Home()
	if homeErr != nil {
		recordHook(e, stderr, "hook-step-failed", "Mark", homeErr.Error(), nil)
	}
	if !IsClaudeSource(path, home) {
		return 0
	}
	root, rootErr := resolveProjectRoot(e, stderr, "Mark", filepath.Dir(path), false)
	if noProjectRoot(rootErr) {
		return 0
	}
	if rootErr != nil {
		recordHook(e, stderr, "hook-step-failed", "Mark", rootErr.Error(), nil)
		fmt.Fprintf(stderr, "engine-sync hook claude mark: %v\n", rootErr)
		return 0
	}
	if root == "" {
		return 0
	}
	if scoped, err := InScope(root); err != nil || !scoped {
		if err != nil {
			recordHook(e, stderr, "hook-step-failed", "Mark", err.Error(), nil)
			fmt.Fprintf(stderr, "engine-sync hook claude mark: %v\n", err)
		}
		return 0
	}
	flag, err := DirtyFlag(e, root)
	var release func() error
	if err == nil {
		release, err = guard.Lock(e.State(home), "dirty:"+root, 250*time.Millisecond)
	}
	if release != nil {
		defer func() {
			if err := release(); err != nil {
				recordHook(e, stderr, "hook-lock-failed", "Mark", "release dirty lock: "+err.Error(), nil)
				fmt.Fprintln(stderr, "engine-sync hook claude mark: release dirty lock:", err)
			}
		}()
	}
	if err == nil {
		err = os.MkdirAll(filepath.Dir(flag), 0o700)
	}
	if err == nil {
		err = atomicfile.Write(flag, []byte(root+"\n"), 0o600)
	}
	if err != nil {
		recordHook(e, stderr, "hook-lock-failed", "Mark", "set dirty flag: "+err.Error(), nil)
		fmt.Fprintf(stderr, "engine-sync hook claude mark: set the dirty flag: %v\n", err)
	}
	return 0
}

// stopStages are the four stages a Stop runs, in order, each named as the
// block reason names it.
func stopStages(root string, engines []string) [][]string {
	var stages [][]string
	for _, engine := range engines {
		stages = append(stages, []string{engine, "build", root}, []string{engine, "check", root})
	}
	return stages
}

func Stop(payload Payload, stdout, stderr io.Writer, e Context, runner StageRunner) int {
	if payload.SessionID != "" {
		e.SessionID = payload.SessionID
	}
	notice := func(event, message string) {
		recordHook(e, stderr, event, "Stop", message, nil)
		hookNotice(stdout, stderr, message)
	}
	cwd, err := os.Getwd()
	if err != nil {
		notice("hook-step-failed", "engine-sync hook claude stop: getwd: "+err.Error())
		return 0
	}
	root, rootErr := resolveProjectRoot(e, stderr, "Stop", cwd, true)
	if noProjectRoot(rootErr) {
		return 0
	}
	if rootErr != nil {
		notice("hook-step-failed", "engine-sync hook claude stop: "+rootErr.Error())
		return 0
	}
	if root == "" {
		return 0
	}
	flag, err := DirtyFlag(e, root)
	if err != nil {
		notice("hook-lock-failed", "engine-sync hook claude stop: "+err.Error())
		return 0
	}
	info, err := os.Lstat(flag)
	if err != nil || !info.Mode().IsRegular() {
		if err == nil {
			err = fmt.Errorf("dirty flag %s is not a regular file", flag)
		}
		if !errors.Is(err, fs.ErrNotExist) {
			message := fmt.Sprintf("engine-sync: cannot inspect dirty flag: %v", err)
			recordHook(e, stderr, "hook-lock-failed", "Stop", message, nil)
			fmt.Fprintln(stderr, message)
			if err := json.NewEncoder(stdout).Encode(map[string]string{"systemMessage": message}); err != nil {
				fmt.Fprintln(stderr, err)
			}
		}
		return 0
	}
	// Keep the durable flag while stages run; a killed process cannot lose it.
	var failed []string
	var detail strings.Builder
	busy := map[string]bool{}
	for _, stage := range stopStages(root, e.Engines) {
		if stage[1] == "check" && busy[stage[0]] {
			// The lock holder is writing this mirror: checking it now judges a half-written tree.
			continue
		}
		code, output := runner(stage)
		if code == 0 {
			continue
		}
		name := stage[0] + " " + stage[1]
		if code == guard.BusyCode {
			busy[stage[0]] = true
			recordBusy(e, stderr, "Stop", name+": "+strings.TrimSpace(output), map[string]any{"stage": name})
			continue
		}
		recordHook(e, stderr, "hook-step-failed", "Stop", stageFailure(name, code, output), map[string]any{"stage": name, "code": code})
		failed = append(failed, name)
		detail.WriteString(name + ":\n" + output + "\n")
	}
	if len(failed) == 0 && len(busy) > 0 {
		// The flag stays set; the next turn's Stop repeats the stages.
		return 0
	}
	if len(failed) == 0 {
		home, err := e.Home()
		if err != nil {
			notice("hook-step-failed", "engine-sync: "+err.Error())
			return 0
		}
		release, err := guard.Lock(e.State(home), "dirty:"+root, 250*time.Millisecond)
		if errors.Is(err, guard.ErrBusy) {
			recordBusy(e, stderr, "Stop", "clear dirty flag: "+err.Error(), nil)
			return 0
		}
		if err != nil {
			notice("hook-lock-failed", "engine-sync: "+err.Error())
			return 0
		}
		current, err := os.Lstat(flag)
		if err == nil && os.SameFile(info, current) && info.ModTime() == current.ModTime() && info.Size() == current.Size() {
			err = os.Remove(flag)
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			notice("hook-lock-failed", "engine-sync: clear dirty flag: "+err.Error())
		}
		if err := release(); err != nil {
			notice("hook-lock-failed", "engine-sync: release dirty lock: "+err.Error())
		}
		return 0
	}
	stages := strings.Join(failed, ", ") + " (binary: " + e.Writer() + ")"
	text := detail.String()
	if len(text) > detailLimit {
		cut := detailLimit
		for cut > 0 && !utf8.RuneStart(text[cut]) {
			cut--
		}
		text = fmt.Sprintf("%s\n[%d bytes cut; run %s check . for the rest]", text[:cut], len(text)-cut, shellPath(e.Writer()))
	}
	var answer any
	if payload.StopHookActive {
		answer = map[string]string{"systemMessage": "engine-sync WARNING: " + stages +
			" failed — the mirror is stale; the flag stays set and the check repeats next turn.\n" + text}
	} else {
		answer = map[string]string{"decision": "block", "reason": "engine-sync: " + stages +
			" failed after this turn's source edits — the mirror is stale. Repair it now, then end the turn: " +
			"a dangling source link → repair its named source; a stale or orphan mirror file → " + shellPath(e.Writer()) + " build .; " +
			"then " + shellPath(e.Writer()) + " check . must pass. Output of the failing stage(s):\n" + text}
	}
	if err := json.NewEncoder(stdout).Encode(answer); err != nil {
		recordHook(e, stderr, "hook-step-failed", "Stop", "write answer: "+err.Error(), nil)
		fmt.Fprintf(stderr, "engine-sync hook claude stop: write the answer: %v\n", err)
	}
	return 0
}

// Start rebuilds a stale mirror (a `git pull` lands here) and refreshes
// the machine targets when the global file's `targets` names them. A build that fails sets
// the dirty flag, so the session's first Stop reports it.
func Start(stderr io.Writer, e Context, runner StageRunner) int {
	cwd, err := os.Getwd()
	if err != nil {
		recordHook(e, stderr, "hook-step-failed", "Start", "getwd: "+err.Error(), nil)
		fmt.Fprintf(stderr, "engine-sync hook claude start: getwd: %v\n", err)
		return 0
	}
	root, rootErr := resolveProjectRoot(e, stderr, "Start", cwd, true)
	// No project skips only the project refresh; the machine refresh below
	// does not depend on one.
	if noProjectRoot(rootErr) {
		root, rootErr = "", nil
	}
	if rootErr != nil {
		recordHook(e, stderr, "hook-step-failed", "Start", rootErr.Error(), nil)
		fmt.Fprintf(stderr, "engine-sync hook claude start: %v\n", rootErr)
	}
	if root != "" {
		if scoped, err := InScope(root); err != nil {
			recordHook(e, stderr, "hook-step-failed", "Start", err.Error(), nil)
			fmt.Fprintf(stderr, "engine-sync hook claude start: %v\n", err)
		} else if scoped {
			if code, _ := runner([]string{"check", root}); code != 0 {
				if code, output := runner([]string{"build", root}); code != 0 {
					if code == guard.BusyCode {
						// The holder is writing this mirror; the flag hands its check to the next Stop.
						recordBusy(e, stderr, "Start", "build: "+strings.TrimSpace(output), nil)
					} else {
						recordHook(e, stderr, "hook-step-failed", "Start", stageFailure("build", code, output), nil)
						fmt.Fprintf(stderr, "engine-sync hook claude start: build %s failed:\n%s", root, output)
					}
					flag, flagErr := DirtyFlag(e, root)
					if flagErr == nil {
						flagErr = os.MkdirAll(filepath.Dir(flag), 0700)
					}
					if flagErr == nil {
						flagErr = atomicfile.Write(flag, []byte(root+"\n"), 0600)
					}
					if flagErr != nil {
						recordHook(e, stderr, "hook-lock-failed", "Start", "set dirty flag: "+flagErr.Error(), nil)
						fmt.Fprintf(stderr, "engine-sync hook claude start: set the dirty flag: %v\n", flagErr)
					}
				}
			}
		}
	}
	home, err := e.Home()
	if err != nil {
		recordHook(e, stderr, "hook-step-failed", "Start", err.Error(), nil)
		return 0
	}
	if found, err := e.Targets(home); err != nil {
		recordHook(e, stderr, "hook-step-failed", "Start", err.Error(), nil)
		fmt.Fprintf(stderr, "engine-sync hook claude start: %v\n", err)
	} else if found {
		if code, output := runner([]string{"global"}); code == guard.BusyCode {
			recordBusy(e, stderr, "Start", "global: "+strings.TrimSpace(output), nil)
		} else if code != 0 {
			recordHook(e, stderr, "hook-step-failed", "Start", stageFailure("global", code, output), nil)
			fmt.Fprintf(stderr, "engine-sync hook claude start: global failed:\n%s", output)
		}
	}
	return 0
}

// stageFailure names a failed stage with its cause: the stage's own output
// reaches only the hook's discarded stderr, so the row carries its last
// fault lines (never its ok, skip, change or CONFIG provenance lines).
func stageFailure(name string, code int, output string) string {
	var faults []string
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		verb, _, _ := strings.Cut(line, " ")
		if line != "" && verb != "ok" && verb != "skip" && verb != "change" && verb != "CONFIG" {
			faults = append(faults, line)
		}
	}
	if len(faults) > 5 {
		faults = faults[len(faults)-5:]
	}
	if len(faults) == 0 {
		faults = []string{"no output"}
	}
	return fmt.Sprintf("%s failed (exit %d): %s", name, code, strings.Join(faults, "; "))
}

func shellPath(path string) string { return "'" + strings.ReplaceAll(path, "'", "'\\''") + "'" }

// hookLogEnv uses the hook's resolved home even for an injected minimal environment.
func hookLogEnv(e Context) paths.Env {
	return func(key string) string {
		value := ""
		if e.Get != nil {
			value = e.Get(key)
		}
		if key == "HOME" && value == "" && e.Home != nil {
			home, err := e.Home()
			if err == nil {
				return home
			}
		}
		return value
	}
}

// recordBusy records a lock a live process holds: an info row, never a screen line.
func recordBusy(e Context, stderr io.Writer, step, msg string, detail any) {
	runlog.Record(hookLogEnv(e), stderr, pluginlog.Row{Level: "info", Event: "lock-busy", Msg: msg, Where: "internal/hook/hook.go#" + step, Session: e.SessionID, Detail: detail})
}

func recordHook(e Context, stderr io.Writer, event, step, msg string, detail any) {
	runlog.Record(hookLogEnv(e), stderr, pluginlog.Row{Level: "error", Event: event, Msg: msg, Where: "internal/hook/hook.go#" + step, Session: e.SessionID, Detail: detail})
}
