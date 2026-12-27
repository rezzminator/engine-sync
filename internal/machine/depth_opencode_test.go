package machine

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/rezzminator/engine-sync/internal/testjail"
)

// TestOpenCodeSpawnDepth: a compiled agent that spawns agents gets a config
// that allows it; the operator's own value and engine-sync's removal of only
// its own are kept apart by the receipt.
func TestOpenCodeSpawnDepth(t *testing.T) {
	const spawner = "---\nname: gamma\ndescription: Gamma role.\ntools: Read, Agent\n---\nGamma.\n"
	const single = "---\nname: gamma\ndescription: Gamma role.\ntools: Read\n---\nGamma.\n"
	const set = "{\n  // mine\n  \"theme\": \"x\",\n\n  \"subagent_depth\": 5\n}\n"
	for _, tc := range []struct {
		name, agent, before, after string
		uninstalled                string
	}{
		{"no spawning agent changes nothing", single, "{\"theme\":\"x\"}\n", "{\"theme\":\"x\"}\n", "{\"theme\":\"x\"}\n"},
		{"absent is set and taken back", spawner, "{\n  // mine\n  \"theme\": \"x\"\n}\n", set, "{\n  // mine\n  \"theme\": \"x\"\n\n  \n}\n"},
		{"the operator's value stays", spawner, "{\"subagent_depth\":2}\n", "{\"subagent_depth\":2}\n", "{\"subagent_depth\":2}\n"},
		{"the operator's same value stays", spawner, "{\"subagent_depth\":5}\n", "{\"subagent_depth\":5}\n", "{\"subagent_depth\":5}\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, repo := fixture(t)
			writeMachineFixture(t, filepath.Join(repo, "agents", "gamma.md"), tc.agent)
			writeMachineFixture(t, openCodeConfigPath(home), tc.before)
			read := func() string {
				raw, err := os.ReadFile(openCodeConfigPath(home))
				if err != nil {
					t.Fatal(err)
				}
				return string(raw)
			}
			options := Options{Home: home, SourceRepo: repo, Plan: true}
			if report := RunMachine(options); report.Err != nil || read() != tc.before {
				t.Fatalf("plan: %v, config %q", report.Err, read())
			}
			options.Plan = false
			for range 2 {
				if report := RunMachine(options); report.Err != nil || read() != tc.after {
					t.Fatalf("install: %v\n got %q\nwant %q", report.Err, read(), tc.after)
				}
			}
			// A source that no longer parses says nothing about spawning.
			writeMachineFixture(t, filepath.Join(repo, "agents", "gamma.md"), "---\nname: [\n---\n")
			if RunMachine(options); read() != tc.after {
				t.Fatalf("broken source: config %q, want %q", read(), tc.after)
			}
			if report := RunMachine(Options{Home: home, SourceRepo: repo, Uninstall: true}); report.Err != nil || read() != tc.uninstalled {
				t.Fatalf("uninstall: %v\n got %q\nwant %q", report.Err, read(), tc.uninstalled)
			}
			if _, err := os.Lstat(depthReceiptPath(home)); !os.IsNotExist(err) {
				t.Fatalf("uninstall left the receipt: %v", err)
			}
		})
	}
}

// TestOpenCodeSpawnDepthKeepsNoReceiptForAnUnwrittenValue: a receipt left by a
// failed config write would claim the operator's later value.
func TestOpenCodeSpawnDepthKeepsNoReceiptForAnUnwrittenValue(t *testing.T) {
	if testjail.RanUnprivileged(t) {
		return
	}
	home, repo := fixture(t)
	writeMachineFixture(t, filepath.Join(repo, "agents", "gamma.md"), "---\nname: gamma\ndescription: Gamma role.\ntools: Read, Agent\n---\nGamma.\n")
	writeMachineFixture(t, openCodeConfigPath(home), "{}\n")
	dir := filepath.Dir(openCodeConfigPath(home))
	if report := RunMachine(Options{Home: home, SourceRepo: repo, Plan: true}); report.Err != nil {
		t.Fatal(report.Err)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	report := RunMachine(Options{Home: home, SourceRepo: repo})
	if report.Err == nil {
		t.Fatal("a config that cannot be written reported no error")
	}
	if _, err := os.Lstat(depthReceiptPath(home)); !os.IsNotExist(err) {
		t.Fatalf("receipt for an unwritten value: %v", err)
	}
}
