package opencode

import (
	"github.com/rezzminator/engine-sync/internal/artifact"
	"github.com/rezzminator/engine-sync/internal/reconcile"
	"github.com/rezzminator/engine-sync/internal/testjail"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSymlinkedGlobalCommandsAndCycle(t *testing.T) {
	root := testjail.Scratch(t)
	home := filepath.Join(root, "home")
	commands := filepath.Join(home, ".claude", "commands")
	source := filepath.Join(root, "sources", "tools")
	writeOpenCodeFixture(
		t,
		filepath.Join(source, "refine.md"),
		"---\ndescription: Refine.\n---\nRead then execute /tools:review.\n",
	)
	writeOpenCodeFixture(t, filepath.Join(source, "review.md"), "---\ndescription: Review.\n---\nCheck.\n")
	if err := os.MkdirAll(commands, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(source, filepath.Join(commands, "tools")); err != nil {
		t.Fatal(err)
	}
	writeOpenCodeFixture(t, filepath.Join(commands, "context-meter", "SKILL.md"), "---\ndescription: Audit.\n---\nCount.\n")

	built, err := Compile(Options{Root: root, Home: home, Mode: ModeBuild})
	if err != nil || !built.OK {
		t.Fatalf("symlinked command build result=%#v err=%v", built, err)
	}
	for _, path := range []string{
		filepath.Join(home, ".config", openCodeName(), "command", "tools-refine.md"),
		filepath.Join(home, ".config", openCodeName(), "command", "tools-review.md"),
		filepath.Join(home, ".config", openCodeName(), "command", "context-meter.md"),
	} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("missing global projection %s: %v", path, err)
		}
	}
	refine, _ := os.ReadFile(filepath.Join(home, ".config", openCodeName(), "command", "tools-refine.md"))
	if !strings.Contains(string(refine), "/tools-review") {
		t.Fatalf("global symlinked command was not flattened: %s", refine)
	}
	doctor, err := Compile(Options{Root: root, Home: home, Mode: ModeDoctor})
	if err != nil || !doctor.OK {
		t.Fatalf("doctor result=%#v err=%v", doctor, err)
	}

	if err := os.Symlink(
		filepath.Join("..", "..", "home", ".claude", "commands"),
		filepath.Join(source, "cycle"),
	); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []Mode{ModeBuild, ModeCheck, ModeDoctor} {
		cyclic, err := Compile(Options{Root: root, Home: home, Mode: mode})
		if err != nil || cyclic.OK || !containsProblem(cyclic.Problems, "symlink cycle") {
			t.Fatalf("mode %d: cyclic global source was not named as a failure: result=%#v err=%v", mode, cyclic, err)
		}
	}
}

func TestSkillsReachOpenCodeThroughItsOwnRead(t *testing.T) {
	const offForOpenCode = "---\nengines:\n  opencode: false\n---\nOff.\n"
	rows := []struct {
		name     string
		skills   map[string]string
		dangling bool
		warnings []string
	}{
		{name: "carried skills get no link", skills: map[string]string{"sample": "---\ndescription: Sample.\n---\nSample.\n"}},
		{name: "a dangling source retires its old mirror", skills: map[string]string{"sample": "---\ndescription: Sample.\n---\nSample.\n"}, dangling: true},
		{name: "a switched-off skill is named, not withheld", skills: map[string]string{"sample": offForOpenCode}, warnings: []string{"skill sample is switched off for OpenCode but OpenCode reads ROOT/.claude/skills itself and cannot withhold it"}},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			root, home := testjail.Scratch(t), testjail.Scratch(t)
			for name, text := range row.skills {
				writeOpenCodeFixture(t, filepath.Join(root, ".claude", "skills", name, "SKILL.md"), text)
			}
			// An earlier build left an owned link per skill; seed it through the reconcile door.
			mirror := filepath.Join(root, ".opencode", "skills", "sample")
			link := artifact.Artifact{Path: mirror, Kind: artifact.Link, Target: "../../.claude/skills/sample"}
			seed := reconcile.Run([]artifact.Artifact{link}, reconcile.Build, []artifact.Root{{Path: filepath.Dir(mirror), Boundary: root}})
			if len(seed.Problems) != 0 {
				t.Fatalf("seed: %v", seed.Problems)
			}
			if row.dangling {
				skill := filepath.Join(root, ".claude", "skills", "sample")
				if err := os.RemoveAll(skill); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink("../../missing-skill", skill); err != nil {
					t.Fatal(err)
				}
			}
			result, err := Compile(Options{Root: root, Home: home, Mode: ModeBuild})
			if err != nil || !result.OK {
				t.Fatalf("build result=%#v err=%v", result, err)
			}
			if _, err := os.Lstat(mirror); !os.IsNotExist(err) {
				t.Fatalf("per-skill link %s remains: %v", mirror, err)
			}
			for _, want := range row.warnings {
				want = strings.ReplaceAll(want, "ROOT", root)
				if !containsProblem(result.Warnings, want) {
					t.Fatalf("warnings = %q, want %q", result.Warnings, want)
				}
			}
		})
	}
}
