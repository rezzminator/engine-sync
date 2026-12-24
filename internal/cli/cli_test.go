package cli

import (
	"bytes"
	"strings"
	"testing"
)

func TestCommandExitCodes(t *testing.T) {
	_, e := project(t)
	for _, tc := range []struct {
		args []string
		want int
	}{
		{[]string{"version"}, 0},
		{[]string{}, 2},
		{[]string{"bogus"}, 2},
		{[]string{"codex", "bogus"}, 2},
		{[]string{"opencode", "bogus"}, 2},
		{[]string{"hook", "claude"}, 2},
		{[]string{"hook", "codex", "rules"}, 2},
		{[]string{"hook", "opencode", "rules", "dir"}, 2},
		{[]string{"hook", "claude", "rules", "before"}, 2},
	} {
		var stdout, stderr bytes.Buffer
		if got := dispatch(tc.args, &stdout, &stderr, e); got != tc.want {
			t.Errorf("run %q = %d, want %d (stderr %q)", tc.args, got, tc.want, stderr.String())
		}
	}
}

func TestMachineUsageNamesCapability(t *testing.T) {
	_, e := project(t)
	for _, args := range [][]string{{"global", "--help"}, {"codex", "agents", "--help"}, {"doctor", "--machine", "--help"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			dispatch(args, &stdout, &stderr, e)
			first, _, _ := strings.Cut(stderr.String(), "\n")
			if !strings.Contains(first, "--capability NAME") {
				t.Fatalf("usage omits the capability flag: %q", first)
			}
		})
	}
}

// The rule hook never fails a tool call, a run without a home directory included.
func TestRuleHookWithoutAHomeExitsZero(t *testing.T) {
	t.Setenv("HOME", "")
	var stdout, stderr strings.Builder
	code := runHook([]string{"claude", "rules"}, &stdout, &stderr, env{get: func(string) string { return "" }})
	if code != 0 || stdout.String() != "" || stderr.String() != "resolve home directory: $HOME is not defined\n" {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, stdout.String(), stderr.String())
	}
}
