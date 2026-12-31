package omp

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rezzminator/engine-sync/internal/testjail"
)

func putOmp(t *testing.T, file, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// ompRepo is a repository with the three fixture agents and their map.
func ompRepo(t *testing.T) string {
	t.Helper()
	repo := testjail.Scratch(t)
	for name, text := range map[string]string{
		".git/HEAD": "", "omp/map.json": libraryMap,
		"omp/agents/finder.md": finder, "omp/agents/sub-finder.md": subFinder, "omp/agents/finder-mini.md": finderMini,
	} {
		putOmp(t, filepath.Join(repo, name), text)
	}
	return repo
}

// runOmp runs the command on source and output, both relative to repo.
func runOmp(repo, source, output string, more ...string) (int, string) {
	var out bytes.Buffer
	args := append([]string{"claude", "--source", filepath.Join(repo, source), "--output", filepath.Join(repo, output), "--map", filepath.Join(repo, "omp", "map.json")}, more...)
	code := Command(args, &out, &out, func(_ string, _ bool, body func() int) (int, error) { return body(), nil })
	return code, strings.ReplaceAll(out.String(), repo+string(filepath.Separator), "")
}

func wantRun(t *testing.T, step string, code int, out string, wantCode int, want string) {
	t.Helper()
	if code != wantCode || out != want {
		t.Fatalf("%s: exit %d\n%swant exit %d\n%s", step, code, out, wantCode, want)
	}
}

// TestCommandKeepsTheOutputInStep walks one output folder through its life:
// check before and after a render, a second run, a changed and a removed source.
func TestCommandKeepsTheOutputInStep(t *testing.T) {
	repo := ompRepo(t)
	run := func(step string, wantCode int, want string, more ...string) {
		t.Helper()
		code, out := runOmp(repo, "omp/agents", "claude/agents", more...)
		wantRun(t, step, code, out, wantCode, want)
	}
	run("check before a render", 1, "FAIL missing claude/agents/finder-mini.md\nFAIL missing claude/agents/finder.md\nFAIL missing claude/agents/sub-finder.md\n", "--check")
	if _, err := os.Lstat(filepath.Join(repo, "claude")); !os.IsNotExist(err) {
		t.Fatalf("check wrote the output folder: %v", err)
	}
	run("first render", 0, "OMP CLAUDE PASS wrote=3 unchanged=0 deleted=0\n")
	run("second render", 0, "OMP CLAUDE PASS wrote=0 unchanged=3 deleted=0\n")
	run("check in step", 0, "OMP CLAUDE CHECK PASS\n", "--check")

	putOmp(t, filepath.Join(repo, "claude", "agents", "notes.md"), "Mine.\n")
	putOmp(t, filepath.Join(repo, "omp", "agents", "finder.md"), finder+"More.\n")
	if err := os.Remove(filepath.Join(repo, "omp", "agents", "finder-mini.md")); err != nil {
		t.Fatal(err)
	}
	run("check on a changed and a removed source", 1, "FAIL stale claude/agents/finder.md\nFAIL extra claude/agents/finder-mini.md\n", "--check")
	run("render of both", 0, "OMP CLAUDE PASS wrote=1 unchanged=1 deleted=1\n")
	if _, err := os.Lstat(filepath.Join(repo, "claude", "agents", "finder-mini.md")); !os.IsNotExist(err) {
		t.Errorf("the output of the removed source is still there: %v", err)
	}
	if mine, err := os.ReadFile(filepath.Join(repo, "claude", "agents", "notes.md")); err != nil || string(mine) != "Mine.\n" {
		t.Errorf("the unmarked file beside them = %q, %v", mine, err)
	}
}

// TestCommandLeavesWhatItDoesNotOwn: an unmarked file, a link or another
// source folder's output in the way stops the run before it writes anything.
func TestCommandLeavesWhatItDoesNotOwn(t *testing.T) {
	repo := ompRepo(t)
	theirs := filepath.Join(repo, "claude", "agents", "sub-finder.md")
	putOmp(t, theirs, "Mine.\n")
	code, out := runOmp(repo, "omp/agents", "claude/agents")
	wantRun(t, "unmarked", code, out, 1, "engine-sync omp claude: claude/agents/sub-finder.md is not a file this command generated from this source; move it away\n")
	if entries, err := os.ReadDir(filepath.Dir(theirs)); err != nil || len(entries) != 1 {
		t.Fatalf("output holds %d files, want the unmarked one alone (%v)", len(entries), err)
	}
	if text, err := os.ReadFile(theirs); err != nil || string(text) != "Mine.\n" {
		t.Fatalf("unmarked file = %q, %v", text, err)
	}
	code, out = runOmp(repo, "omp/agents", "claude/agents", "--check")
	wantRun(t, "unmarked check", code, out, 1, "FAIL missing claude/agents/finder-mini.md\nFAIL missing claude/agents/finder.md\nFAIL unmarked claude/agents/sub-finder.md\n")

	if err := os.Remove(theirs); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(repo, "omp", "agents", "sub-finder.md"), theirs); err != nil {
		t.Fatal(err)
	}
	if code, out = runOmp(repo, "omp/agents", "claude/agents"); code != 1 || !strings.Contains(out, "sub-finder.md is not a file") {
		t.Fatalf("link: exit %d %s", code, out)
	}
	if err := os.Remove(theirs); err != nil {
		t.Fatal(err)
	}

	// A second source folder renders beside the first; neither removes the other's.
	putOmp(t, filepath.Join(repo, "more", "agents", "keeper.md"), "---\nname: keeper\ndescription: Keeps.\n---\nKeep.\n")
	code, out = runOmp(repo, "omp/agents", "claude/agents")
	wantRun(t, "first source", code, out, 0, "OMP CLAUDE PASS wrote=3 unchanged=0 deleted=0\n")
	putOmp(t, filepath.Join(repo, "omp", "map.json"), `{"version":1,"plugin":"library"}`)
	code, out = runOmp(repo, "more/agents", "claude/agents")
	wantRun(t, "second source", code, out, 0, "OMP CLAUDE PASS wrote=1 unchanged=0 deleted=0\n")
}

func TestCommandRefusesBadFolders(t *testing.T) {
	repo := ompRepo(t)
	if err := os.MkdirAll(filepath.Join(repo, "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	if code, out := runOmp(repo, "omp/agents", "claude/agents"); code != 0 {
		t.Fatal(out)
	}
	for _, c := range []struct{ name, source, output, want string }{
		{"missing source", "gone", "claude/agents", "source: "},
		{"empty source", "empty", "claude/agents", "no agents (*.md) in it"},
		{"source as output", "omp/agents", "omp/agents", "is the source folder"},
		{"omp folder", "omp/agents", ".omp/agents", "engine-sync writes nothing for omp"},
		{"omp folder in another case", "omp/agents", "x/.OMP/agents", "engine-sync writes nothing for omp"},
	} {
		if code, out := runOmp(repo, c.source, c.output); code != 1 || !strings.Contains(out, c.want) {
			t.Errorf("%s: exit %d %q, want exit 1 with %q", c.name, code, out, c.want)
		}
	}
	if code, out := runOmp(repo, "omp/agents", "claude/agents", "--check"); code != 0 {
		t.Errorf("a refused run touched the output: %s", out)
	}
}

func TestCommandUsage(t *testing.T) {
	for _, c := range []struct {
		args []string
		want int
	}{{nil, 2}, {[]string{"codex"}, 2}, {[]string{"claude"}, 2}, {[]string{"claude", "--source", "a", "--output", "b"}, 2}, {[]string{"claude", "--source", "a", "--output", "b", "--map", "c", "d"}, 2}, {[]string{"--help"}, 0}} {
		var out bytes.Buffer
		code := Command(c.args, &out, &out, func(string, bool, func() int) (int, error) { t.Errorf("%q ran", c.args); return 0, nil })
		if code != c.want || !strings.Contains(out.String(), Usage) {
			t.Errorf("%q: exit %d %q, want %d and the usage", c.args, code, out.String(), c.want)
		}
	}
}
