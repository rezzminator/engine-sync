package pluginhealth

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/rezzminator/engine-sync/internal/guard"
	"github.com/rezzminator/engine-sync/internal/testjail"
)

var pluginHealthGrammar = regexp.MustCompile(`^(ok|WARN|FAIL) [a-z0-9][a-z0-9.-]*: .+$`)

// Health prints every check in order, each line in the contract's grammar; a
// newer writer's record fails the writer check and a broken machine policy
// the config check; a usage fault exits 2 with nothing on stdout.
func TestPluginHealthSubcommand(t *testing.T) {
	home, logs := testjail.Scratch(t), testjail.Scratch(t)
	get := func(k string) string {
		return map[string]string{"HOME": home, "PLUGIN_LOG_DIR": logs}[k]
	}
	state := filepath.Join(home, ".local", "state", "engine-sync")
	if err := guard.Save(state, "/out", "0.3.0", "/bin/newer"); err != nil {
		t.Fatal(err)
	}
	pluginHealthTestWrite(t, filepath.Join(home, ".claude", "engine-sync.json"), "{")
	var out, stderr bytes.Buffer
	if code := Subcommand([]string{"--since", "2026-11-30T12:00:00Z"}, &out, &stderr, get, "0.2.0"); code != 0 || stderr.Len() != 0 {
		t.Fatalf("exit %d, stderr %q", code, &stderr)
	}
	lines := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
	var checks []string
	for _, line := range lines {
		if !pluginHealthGrammar.MatchString(line) {
			t.Errorf("line outside the grammar: %q", line)
		}
		checks = append(checks, strings.SplitN(line, ":", 2)[0])
	}
	want := []string{"ok log-dir", "ok errors", "ok warnings", "ok lock", "ok log-size", "ok binary", "FAIL config", "FAIL writer"}
	if !reflect.DeepEqual(checks, want) {
		t.Fatalf("checks: got %q, want %q\n%s", checks, want, &out)
	}
	if got, wantWriter := lines[7], "FAIL writer: 1 outputs were last written by a newer engine-sync, newest 0.3.0 (/bin/newer) at /out; this engine-sync 0.2.0 refuses to write them — fix: make the hooks run engine-sync 0.3.0 or newer: update the plugin, or point ENGINE_SYNC_BIN at that binary"; got != wantWriter {
		t.Errorf("writer: got %q, want %q", got, wantWriter)
	}
	if got := lines[1]; got != "ok errors: no error rows since 2026-11-30T12:00:00Z" {
		t.Errorf("errors: got %q", got)
	}
	if err := os.Remove(filepath.Join(home, ".claude", "engine-sync.json")); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	Subcommand(nil, &out, &stderr, get, "0.3.0")
	if got := strings.Split(out.String(), "\n")[6:8]; !reflect.DeepEqual(got, []string{"ok config: machine policy and targets resolve", "ok writer: no output was last written by an engine-sync newer than 0.3.0"}) {
		t.Errorf("healthy config and writer: got %q", got)
	}
	for _, args := range [][]string{{"--since"}, {"--since", "yesterday"}, {"--bogus", "x"}} {
		out.Reset()
		stderr.Reset()
		if code := Subcommand(args, &out, &stderr, get, "0.2.0"); code != 2 || out.Len() != 0 || stderr.Len() == 0 {
			t.Errorf("%q: exit %d stdout %q stderr %q, want 2, nothing on stdout, a cause on stderr", args, code, &out, &stderr)
		}
	}
}
