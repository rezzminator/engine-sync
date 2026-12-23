package ruleproof

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/rezzminator/engine-sync/internal/testjail"
)

func TestMain(m *testing.M) { os.Exit(testjail.RunTests(m)) }

var noon = time.Date(2027, 3, 4, 12, 0, 0, 0, time.UTC)

// installed is a home with a working program, a Codex home and an OpenCode.
func installed(t *testing.T) (Install, string) {
	t.Helper()
	home := testjail.Scratch(t)
	i := Install{Home: home, ClaudeDir: filepath.Join(home, ".claude"), Now: func() time.Time { return noon },
		Get: func(string) string { return "" }}
	putProofFile(t, i.binary(), "#!/bin/sh\n", 0o755)
	putProofFile(t, filepath.Join(home, ".config", "opencode", "opencode.jsonc"), "{}", 0o600)
	return i, filepath.Join(home, ".codex")
}

func putProofFile(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
