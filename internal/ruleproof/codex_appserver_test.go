package ruleproof

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Whatever keeps Codex from answering, the verdict says so and never that the
// hook is not trusted; only its own word about the entry at its place counts.
func TestADoubtCodexCannotSettle(t *testing.T) {
	const unconfirmed = "could not confirm with Codex that the SessionStart hook is trusted: "
	script := func(body string) string { return "#!/bin/sh\n" + body + "\n" }
	says := func(line string) string {
		return script("while read -r line; do case \"$line\" in *hooks/list*) echo '" + line + "'; exit 0 ;; esac; done")
	}
	listed := func(key, command, rest string) string {
		return says(`{"id":1,"result":{"data":[{"hooks":[{"key":"HOME/hooks.json:` + key + `","command":"` + command + `",` + rest + `}]}]}}`)
	}
	const trusted = `"enabled":true,"trustStatus":"trusted"`
	for _, tc := range []struct{ name, codex, want string }{
		{"absent", "", unconfirmed + "codex is not on PATH"},
		{"fails", script("echo boom >&2; echo more >&2; exit 2"), unconfirmed + "codex app-server ended without an answer: boom"},
		{"silent, its child holding the pipe", script("sleep 30 & echo $! >\"${0%/*}/child\"; wait"), unconfirmed + "codex app-server did not answer within 1s"},
		{"cannot start", "not a program", unconfirmed + "start codex app-server: "},
		{"not JSON", says("hello"), unconfirmed + "codex app-server answered what is not JSON: "},
		{"an error", says(`{"id":0,"error":{"message":"no"}}`), unconfirmed + `codex app-server refused: {"message":"no"}`},
		{"no result", says(`{"id":1}`), unconfirmed + "codex app-server answered without a result"},
		{"no hooks", says(`{"id":1,"result":{"data":[]}}`), unconfirmed + "codex app-server does not list it"},
		{"another place", listed("session_start:1:0", "COMMAND", trusted), unconfirmed + "codex app-server does not list it"},
		{"another command", listed("session_start:0:0", "other", trusted), unconfirmed + "codex app-server does not list it"},
		{"silent, a child outside its group holding the pipe", script("perl -MPOSIX -e 'setsid; exec @ARGV' sleep 60 & echo $! >\"${0%/*}/escaped\"; wait"), unconfirmed + "codex app-server did not answer within 1s"},
		{"only in the working directory", says("hello"), unconfirmed + "codex is not on PATH"},
		{"an unknown trust status", listed("session_start:0:0", "COMMAND", `"enabled":true,"trustStatus":"pending"`), unconfirmed + `codex app-server answered trust status "pending"`},
		{"managed counts, the next is asked", listed("session_start:0:0", "COMMAND", `"enabled":true,"trustStatus":"managed"`), "could not confirm with Codex that the PreToolUse hook is trusted: codex app-server does not list it"},
		{"turned off", listed("session_start:0:0", "COMMAND", `"enabled":false,"trustStatus":"trusted"`), "the SessionStart hook is turned off in Codex; turn it on under /hooks"},
		{"untrusted", listed("session_start:0:0", "COMMAND", `"enabled":true,"trustStatus":"untrusted"`), "the SessionStart hook is not trusted; open Codex and trust it under /hooks"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			i, codexHome := installed(t)
			wire(t, i, codexHome)
			dir := filepath.Join(i.Home, "codex-bin")
			if tc.codex != "" {
				command := strings.ReplaceAll(i.codexEntry(codexHome, "SessionStart", "")["hooks"].([]any)[0].(map[string]any)["command"].(string), "'", `'\''`)
				putProofFile(t, filepath.Join(dir, "codex"), strings.NewReplacer("HOME/hooks.json", codexHome+"/hooks.json", "COMMAND", command).Replace(tc.codex), 0o755)
			}
			get := i.Get
			i.Get = func(name string) string {
				if name == "PATH" && tc.name == "only in the working directory" {
					t.Chdir(dir)
					return string(os.PathListSeparator) + "."
				}
				if name == "PATH" {
					return dir
				}
				return get(name)
			}
			if strings.HasPrefix(tc.name, "silent") {
				i.AskLimit = time.Second
				t.Setenv("PATH", "/usr/bin"+string(os.PathListSeparator)+"/bin")
			}
			asked := time.Now()
			got := i.Codex(codexHome)
			if took := time.Since(asked); took > 20*time.Second {
				t.Fatalf("the check took %s", took)
			}
			if strings.Contains(tc.name, "outside its group") {
				// No group kill reaches it: the test ends what it started.
				must(t, syscall.Kill(pidIn(t, filepath.Join(dir, "escaped")), syscall.SIGKILL))
			} else if strings.HasPrefix(tc.name, "silent") {
				ended(t, filepath.Join(dir, "child"))
			}
			// An error of the system's own ends the reason: only ours is exact.
			same := got.Reason == tc.want || strings.HasSuffix(tc.want, ": ") && strings.HasPrefix(got.Reason, tc.want)
			if got.Proven || !same {
				t.Fatalf("proven %v, %q; want %q", got.Proven, got.Reason, tc.want)
			}
		})
	}
}

// ended waits, bounded, for the process whose id pidFile holds to be gone.
func ended(t *testing.T, pidFile string) {
	t.Helper()
	pid := pidIn(t, pidFile)
	for deadline := time.Now().Add(10 * time.Second); syscall.Kill(pid, 0) == nil; time.Sleep(10 * time.Millisecond) {
		// A killed one nobody reaped yet still answers the signal.
		if stat, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat"); err == nil && strings.Contains(string(stat), ") Z ") {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the child %d of a silent codex still runs", pid)
		}
	}
}

func pidIn(t *testing.T, pidFile string) int {
	t.Helper()
	raw, err := os.ReadFile(pidFile)
	must(t, err)
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	must(t, err)
	return pid
}
