package codex

import (
	"github.com/rezzminator/engine-sync/internal/artifact"
	reconciler "github.com/rezzminator/engine-sync/internal/reconcile"
	"github.com/rezzminator/engine-sync/internal/testjail"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// TestDanglingRepoSkillLinkGatesCheckAndPopulatesDangling reaches the
// compileRepoSkills emitter (the fourth danglingSource call site): a broken
// symlink directly under .claude/skills, which os.ReadDir lists without
// following, so the dangling condition surfaces only on the subsequent
// os.Stat.
func TestDanglingRepoSkillLinkGatesCheckAndPopulatesDangling(t *testing.T) {
	root := testjail.Scratch(t)
	home := testjail.Scratch(t)
	writeCodexFixture(t, filepath.Join(root, "CLAUDE.md"), "# Fixture\n")
	skillsDir := filepath.Join(root, ".claude", "skills")
	if err := os.MkdirAll(skillsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(
		filepath.Join(root, "does-not-exist-skill-target"),
		filepath.Join(skillsDir, "broken-skill"),
	); err != nil {
		t.Fatal(err)
	}

	check, err := CheckProject(Options{Root: root, Home: home})
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	if check.OK {
		t.Fatalf("check.OK = true, want false for a dangling skill link: %#v", check)
	}
	if !containsFinding(check.Problems, "broken-skill") {
		t.Fatalf("check problems do not name the dangling skill link: %#v", check.Problems)
	}
	if !containsFinding(check.Problems, dangleRemedy) {
		t.Fatalf("check problem missing the engine-sync global remedy clause: %#v", check.Problems)
	}

	build, err := Build(Options{Root: root, Home: home})
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if !build.OK {
		t.Fatalf("build.OK = false, want true: a dangling skill link must not gate build: %#v", build)
	}
	if !containsFinding(build.Dangling, "broken-skill") {
		t.Fatalf("Result.Dangling was not populated for the compileRepoSkills emitter: %#v", build.Dangling)
	}
}

const offForCodex = "---\nengines:\n  codex: false\n---\nOff.\n"

// agentsSkillsState renders what sits at .agents/skills: the link text, the
// links of a real directory, or absent.
func agentsSkillsState(t *testing.T, root string) string {
	t.Helper()
	path := filepath.Join(root, ".agents", "skills")
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return "absent"
	}
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		raw, err := os.Readlink(path)
		if err != nil {
			t.Fatal(err)
		}
		return "link " + raw
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		t.Fatal(err)
	}
	state := "dir"
	for _, entry := range entries {
		raw, err := os.Readlink(filepath.Join(path, entry.Name()))
		if err != nil {
			raw = "(not a link)"
		}
		state += " " + entry.Name() + "=" + raw
	}
	return state
}

// seedOwnedSkillLink records a per-skill link under .codex/skills the way an
// earlier engine-sync build did, through the reconcile door.
func seedOwnedSkillLink(t *testing.T, root, name string) {
	t.Helper()
	dst := filepath.Join(root, ".codex", "skills", name)
	link := artifact.Artifact{Path: dst, Kind: artifact.Link, Target: relativeLink(dst, filepath.Join(root, ".claude", "skills", name))}
	sources := []string{filepath.Join(root, ".claude")}
	if result := reconciler.Run([]artifact.Artifact{link}, reconciler.Build, []artifact.Root{{Path: filepath.Dir(dst), SourceRoots: sources, Boundary: root}}); len(result.Problems) != 0 {
		t.Fatalf("seed %s: %v", dst, result.Problems)
	}
}

func TestAgentsSkillsLayout(t *testing.T) {
	skill := func(t *testing.T, root, name, text string) {
		writeCodexFixture(t, filepath.Join(root, ".claude", "skills", name, "SKILL.md"), text)
	}
	rows := []struct {
		name    string
		setup   func(t *testing.T, root string)
		want    string
		problem string // prefix of the one problem, "" for a clean build
		agents  bool   // .agents exists afterwards
		keep    []string
	}{
		{name: "one link for all skills", setup: func(t *testing.T, root string) {
			skill(t, root, "a", "A.\n")
			skill(t, root, "b", "B.\n")
		}, want: "link ../.claude/skills", agents: true},
		{name: "a skill switched off gives a directory of links", setup: func(t *testing.T, root string) {
			skill(t, root, "a", "A.\n")
			skill(t, root, "b", offForCodex)
		}, want: "dir a=../../.claude/skills/a", agents: true},
		{name: "an absolute link to the skills folder is in sync", setup: func(t *testing.T, root string) {
			skill(t, root, "a", "A.\n")
			mustMkdir(t, filepath.Join(root, ".agents"))
			if err := os.Symlink(filepath.Join(root, ".claude", "skills"), filepath.Join(root, ".agents", "skills")); err != nil {
				t.Fatal(err)
			}
		}, want: "link ROOT/.claude/skills", agents: true},
		{name: "a link elsewhere is a conflict", setup: func(t *testing.T, root string) {
			skill(t, root, "a", "A.\n")
			mustMkdir(t, filepath.Join(root, ".agents"))
			if err := os.Symlink("../elsewhere", filepath.Join(root, ".agents", "skills")); err != nil {
				t.Fatal(err)
			}
		}, want: "link ../elsewhere", problem: "CONFLICT ROOT/.agents/skills", agents: true},
		{name: "a real directory of someone else is a conflict", setup: func(t *testing.T, root string) {
			skill(t, root, "a", "A.\n")
			writeCodexFixture(t, filepath.Join(root, ".agents", "skills", "mine", "SKILL.md"), "Mine.\n")
		}, want: "dir mine=(not a link)", problem: "CONFLICT ROOT/.agents/skills", agents: true},
		{name: "the real directory the skills folder links to is in sync", setup: func(t *testing.T, root string) {
			writeCodexFixture(t, filepath.Join(root, ".agents", "skills", "a", "SKILL.md"), "A.\n")
			if err := os.Symlink("../.agents/skills", filepath.Join(root, ".claude", "skills")); err != nil {
				mustMkdir(t, filepath.Join(root, ".claude"))
				if err := os.Symlink("../.agents/skills", filepath.Join(root, ".claude", "skills")); err != nil {
					t.Fatal(err)
				}
			}
		}, want: "dir a=(not a link)", agents: true},
		{name: "no skills folder writes nothing", setup: func(t *testing.T, root string) {}, want: "absent"},
		{name: "no skills folder retires the owned link and the emptied .agents", setup: func(t *testing.T, root string) {
			skill(t, root, "a", "A.\n")
			buildCodexFixture(t, root)
			if err := os.RemoveAll(filepath.Join(root, ".claude", "skills")); err != nil {
				t.Fatal(err)
			}
		}, want: "absent"},
		{name: "retirement keeps a foreign file in .agents", setup: func(t *testing.T, root string) {
			skill(t, root, "a", "A.\n")
			buildCodexFixture(t, root)
			writeCodexFixture(t, filepath.Join(root, ".agents", "foreign.txt"), "Mine.\n")
			if err := os.RemoveAll(filepath.Join(root, ".claude", "skills")); err != nil {
				t.Fatal(err)
			}
		}, want: "absent", agents: true},
		{name: "switching a skill off turns the link into a directory of links", setup: func(t *testing.T, root string) {
			skill(t, root, "a", "A.\n")
			skill(t, root, "b", "B.\n")
			buildCodexFixture(t, root)
			skill(t, root, "b", offForCodex)
		}, want: "dir a=../../.claude/skills/a", agents: true},
		{name: "switching the last skill back on turns the directory into a link", setup: func(t *testing.T, root string) {
			skill(t, root, "a", "A.\n")
			skill(t, root, "b", offForCodex)
			buildCodexFixture(t, root)
			skill(t, root, "b", "B.\n")
		}, want: "link ../.claude/skills", agents: true},
		{name: "per-skill links an earlier build owned are retired, command skills stay", setup: func(t *testing.T, root string) {
			skill(t, root, "a", "A.\n")
			writeCodexFixture(t, filepath.Join(root, ".claude", "commands", "tools-go.md"), "---\ndescription: Go.\n---\nGo.\n")
			seedOwnedSkillLink(t, root, "a")
		}, want: "link ../.claude/skills", agents: true, keep: []string{".codex/skills/tools-go/SKILL.md"}},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			root, home := testjail.Scratch(t), testjail.Scratch(t)
			writeCodexFixture(t, filepath.Join(root, "CLAUDE.md"), "# Fixture\n")
			row.setup(t, root)
			result, err := Build(Options{Root: root, Home: home})
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.ReplaceAll(agentsSkillsState(t, root), root, "ROOT"); got != row.want {
				t.Fatalf(".agents/skills = %q, want %q (problems %q)", got, row.want, result.Problems)
			}
			wantProblem := strings.ReplaceAll(row.problem, "ROOT", root)
			if wantProblem == "" && (!result.OK || len(result.Problems) != 0) {
				t.Fatalf("build problems = %q, want none", result.Problems)
			}
			if wantProblem != "" && (result.OK || len(result.Problems) != 1 || !strings.HasPrefix(result.Problems[0], wantProblem)) {
				t.Fatalf("build problems = %q, want one starting %q", result.Problems, wantProblem)
			}
			if _, err := os.Lstat(filepath.Join(root, ".agents")); (err == nil) != row.agents {
				t.Fatalf(".agents exists = %v, want %v", err == nil, row.agents)
			}
			if _, err := os.Lstat(filepath.Join(root, ".codex", "skills", "a")); !os.IsNotExist(err) {
				t.Fatalf("per-skill link .codex/skills/a remains: %v", err)
			}
			for _, rel := range row.keep {
				if _, err := os.Stat(filepath.Join(root, rel)); err != nil {
					t.Fatalf("missing %s: %v", rel, err)
				}
			}
			if row.problem == "" {
				again, err := Build(Options{Root: root, Home: home})
				if err != nil || !again.OK || again.Wrote != 0 || again.Deleted != 0 {
					t.Fatalf("second build wrote=%d deleted=%d ok=%v problems=%q err=%v, want a no-op", again.Wrote, again.Deleted, again.OK, again.Problems, err)
				}
			}
		})
	}
	// check and plan meet an owned .agents/skills of the other shape as a
	// build does: the retirement and the planned links, no CONFLICT; a foreign
	// one stays a CONFLICT.
	stale := []struct {
		name    string
		setup   func(t *testing.T, root string)
		orphan  string // path suffix of the one ORPHAN row
		planned []reconciler.Action
		foreign bool
	}{
		{name: "an owned link where a directory of links is wanted", setup: func(t *testing.T, root string) {
			skill(t, root, "a", "A.\n")
			skill(t, root, "b", "B.\n")
			buildCodexFixture(t, root)
			skill(t, root, "b", offForCodex)
		}, orphan: ".agents/skills", planned: []reconciler.Action{{Kind: "link", Path: ".agents/skills/a", Target: "../../.claude/skills/a"}}},
		{name: "an owned directory of links where one link is wanted", setup: func(t *testing.T, root string) {
			skill(t, root, "a", "A.\n")
			skill(t, root, "b", offForCodex)
			buildCodexFixture(t, root)
			skill(t, root, "b", "B.\n")
		}, orphan: ".agents/skills/a", planned: []reconciler.Action{{Kind: "link", Path: ".agents/skills", Target: "../.claude/skills"}}},
		{name: "a foreign link stays a conflict", setup: func(t *testing.T, root string) {
			skill(t, root, "a", "A.\n")
			skill(t, root, "b", offForCodex)
			mustMkdir(t, filepath.Join(root, ".agents"))
			if err := os.Symlink("../elsewhere", filepath.Join(root, ".agents", "skills")); err != nil {
				t.Fatal(err)
			}
		}, foreign: true},
	}
	for _, row := range stale {
		t.Run("check "+row.name, func(t *testing.T) {
			root, home := testjail.Scratch(t), testjail.Scratch(t)
			writeCodexFixture(t, filepath.Join(root, "CLAUDE.md"), "# Fixture\n")
			row.setup(t, root)
			before := agentsSkillsState(t, root)
			result, err := RunProject(Options{Root: root, Home: home, Mode: ModeCheck})
			if err != nil || result.OK {
				t.Fatalf("check OK=%v err=%v problems=%q, want a stale state", result.OK, err, result.Problems)
			}
			if after := agentsSkillsState(t, root); after != before {
				t.Fatalf("check changed .agents/skills: %q -> %q", before, after)
			}
			var conflicts, orphans []string
			for _, problem := range result.Problems {
				switch {
				case strings.HasPrefix(problem, "CONFLICT "):
					conflicts = append(conflicts, problem)
				case strings.HasPrefix(problem, "ORPHAN "):
					orphans = append(orphans, problem)
				}
			}
			if row.foreign {
				want := "CONFLICT output parent " + filepath.Join(root, ".agents", "skills")
				if len(conflicts) != 1 || !strings.HasPrefix(conflicts[0], want) {
					t.Fatalf("conflicts = %q, want one starting %q", conflicts, want)
				}
				return
			}
			if len(conflicts) != 0 || !reflect.DeepEqual(orphans, []string{"ORPHAN " + filepath.Join(root, row.orphan)}) {
				t.Fatalf("problems = %q, want the one ORPHAN %s and no CONFLICT", result.Problems, filepath.Join(root, row.orphan))
			}
			var links []reconciler.Action
			for _, action := range result.Actions {
				if action.Kind == "link" && strings.Contains(action.Path, ".agents") {
					action.Path = strings.TrimPrefix(action.Path, root+"/")
					links = append(links, action)
				}
			}
			if !reflect.DeepEqual(links, row.planned) {
				t.Fatalf("planned links = %+v, want %+v", links, row.planned)
			}
		})
	}
}

func mustMkdir(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
}

func buildCodexFixture(t *testing.T, root string) {
	t.Helper()
	if result, err := Build(Options{Root: root, Home: testjail.Scratch(t)}); err != nil || !result.OK {
		t.Fatalf("seed build: %#v, %v", result, err)
	}
}
