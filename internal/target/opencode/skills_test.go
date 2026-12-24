package opencode

import (
	"github.com/rezzminator/engine-sync/internal/artifact"
	enginesyncconfig "github.com/rezzminator/engine-sync/internal/config"
	"github.com/rezzminator/engine-sync/internal/diag"
	"github.com/rezzminator/engine-sync/internal/reconcile"
	claudesource "github.com/rezzminator/engine-sync/internal/source"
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

// Every skill a user can invoke gets a thin command twin, in both scopes; a
// command or a user's own command file holding the name wins.
func TestSkillTwins(t *testing.T) {
	root := testjail.Scratch(t)
	home := filepath.Join(root, "home")
	skill := func(base, dir, header string) {
		t.Helper()
		writeOpenCodeFixture(t, filepath.Join(base, ".claude", "skills", filepath.FromSlash(dir), "SKILL.md"), "---\n"+header+"---\nSECRET BODY\n")
	}
	for _, base := range []string{root, home} {
		prefix := "p-"
		if base == home {
			prefix = "m-"
		}
		skill(base, prefix+"dir", "name: "+prefix+"ult\ndescription: Ult.\n")
		skill(base, prefix+"typed", "name: "+prefix+"typed\ndescription: Typed.\ndisable-model-invocation: true\n")
		skill(base, prefix+"hidden", "name: "+prefix+"hidden\ndescription: H.\nuser-invocable: False\n")
		skill(base, prefix+"off", "name: "+prefix+"off\ndescription: O.\nengines:\n  opencode: false\n")
		skill(base, prefix+"cmd", "name: "+prefix+"cmd\ndescription: Skill.\n")
		skill(base, prefix+"own", "name: "+prefix+"own\ndescription: Skill.\n")
		skill(base, prefix+"broken", "- a list\n")
		skill(base, "synced", "name: "+prefix+"synced\ndescription: S.\n")
		skill(base, ".trash", "name: "+prefix+"trash\ndescription: T.\n")
		skill(base, prefix+"outer/inner", "name: "+prefix+"inner\ndescription: I.\n")
		skill(base, prefix+"spaced", "name: "+prefix+"two words\ndescription: W.\n")
		skill(base, prefix+"block", "name: "+prefix+"block\ndescription: |\n  Say \"a: b\".\n  Then stop.\n")
		// A command wins a name that differs from it only in case.
		skill(base, prefix+"case", "name: "+strings.ToUpper(prefix)+"cmd\ndescription: C.\n")
		writeOpenCodeFixture(t, filepath.Join(base, ".claude", "commands", prefix+"cmd.md"), "---\ndescription: Command.\n---\nCommand.\n")
	}
	writeOpenCodeFixture(t, filepath.Join(root, ".opencode", "commands", "p-own.md"), "mine\n")
	writeOpenCodeFixture(t, filepath.Join(home, ".config", openCodeName(), "commands", "m-own.md"), "mine\n")
	// A project skill named like a global command leaves the name to it.
	skill(root, "p-shadow", "name: m-cmd\ndescription: Skill.\n")
	// A linked skill directory is a skill too.
	vendor := filepath.Join(root, "vendor", "linked")
	writeOpenCodeFixture(t, filepath.Join(vendor, "SKILL.md"), "---\nname: m-vendored\ndescription: L.\n---\n")
	if err := os.Symlink(vendor, filepath.Join(home, ".claude", "skills", "m-linked")); err != nil {
		t.Fatal(err)
	}

	compile := func(mode Mode) Result {
		t.Helper()
		result, err := Compile(Options{Root: root, Home: home, Mode: mode})
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	built := compile(ModeBuild)
	if !built.OK {
		t.Fatalf("build=%#v", built)
	}
	project := filepath.Join(root, ".opencode", "command")
	machine := filepath.Join(home, ".config", openCodeName(), "command")
	names := func(dir string) string {
		t.Helper()
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, e := range entries {
			out = append(out, e.Name())
		}
		return strings.Join(out, " ")
	}
	if got, want := names(project), "p-block.md p-cmd.md p-typed.md p-ult.md"; got != want {
		t.Fatalf("project twins = %q, want %q", got, want)
	}
	if got, want := names(machine), "m-block.md m-cmd.md m-typed.md m-ult.md m-vendored.md"; got != want {
		t.Fatalf("machine twins = %q, want %q", got, want)
	}
	for path, want := range map[string]string{
		filepath.Join(project, "p-ult.md"):   "---\n# Generated by engine-sync from .claude/skills/p-dir/SKILL.md — edit the source, then run: engine-sync build\ndescription: \"Ult.\"\n---\nLoad the skill `p-ult` with the skill tool and follow it.\n\nRequest: $ARGUMENTS\n",
		filepath.Join(machine, "m-ult.md"):   "---\n# Generated by engine-sync from $HOME/.claude/skills/m-dir/SKILL.md — edit the source, then run: engine-sync build\ndescription: \"Ult.\"\n---\nLoad the skill `m-ult` with the skill tool and follow it.\n\nRequest: $ARGUMENTS\n",
		filepath.Join(project, "p-block.md"): "---\n# Generated by engine-sync from .claude/skills/p-block/SKILL.md — edit the source, then run: engine-sync build\ndescription: \"Say \\\"a: b\\\".\\nThen stop.\"\n---\nLoad the skill `p-block` with the skill tool and follow it.\n\nRequest: $ARGUMENTS\n",
	} {
		if got, err := os.ReadFile(path); err != nil || string(got) != want {
			t.Fatalf("%s = %q err=%v, want %q", path, got, err, want)
		}
	}
	for _, warning := range built.Warnings {
		if strings.Contains(warning, "p-outer") {
			t.Fatalf("a directory with no SKILL.md is no skill: %q", warning)
		}
	}
	for _, want := range []string{"\"p-two words\" cannot be a command name", "skill M-cmd: a command holds that name", "skill m-cmd: a command holds that name", "skill m-cmd: a command holds that name; no twin for " + filepath.Join(root, ".claude", "skills", "p-shadow", "SKILL.md"), "skill p-own: ", "skill m-own: ", "m-broken"} {
		if !containsProblem(built.Warnings, want) {
			t.Fatalf("warnings = %q, want %q", built.Warnings, want)
		}
	}
	for _, mode := range []Mode{ModeCheck, ModeDoctor} {
		if result := compile(mode); !result.OK {
			t.Fatalf("mode %d = %#v", mode, result)
		}
	}

	// A twin whose skill cannot be read now stays, though named apart from its folder.
	skill(root, "p-dir", "- a list\n")
	if err := os.Rename(vendor, vendor+".gone"); err != nil {
		t.Fatal(err)
	}
	if result := compile(ModeBuild); !result.OK {
		t.Fatalf("build over unreadable skills=%#v", result)
	}
	if got, want := names(project)+" | "+names(machine), "p-block.md p-cmd.md p-typed.md p-ult.md | m-block.md m-cmd.md m-typed.md m-ult.md m-vendored.md"; got != want {
		t.Fatalf("twins of unreadable skills = %q, want %q", got, want)
	}
	if err := os.Rename(vendor+".gone", vendor); err != nil {
		t.Fatal(err)
	}
	skill(root, "p-dir", "name: p-ult\ndescription: Ult.\n")
	// A command added under a twin's name replaces the twin.
	writeOpenCodeFixture(t, filepath.Join(home, ".claude", "commands", "m-block.md"), "---\ndescription: Command now.\n---\nCommand.\n")
	if result := compile(ModeBuild); !result.OK {
		t.Fatalf("command over twin=%#v", result)
	}
	if got, err := os.ReadFile(filepath.Join(machine, "m-block.md")); err != nil || !strings.Contains(string(got), "from $HOME/.claude/commands/m-block ") && !strings.Contains(string(got), "from $HOME/.claude/commands/m-block.md ") {
		t.Fatalf("command over twin = %q err=%v", got, err)
	}

	// Gone, renamed, switched off: each twin is retired, and check names it first.
	if err := os.RemoveAll(filepath.Join(home, ".claude", "skills", "m-typed")); err != nil {
		t.Fatal(err)
	}
	skill(home, "m-dir", "name: m-renamed\ndescription: Ult.\n")
	skill(root, "p-typed", "name: p-typed\ndescription: Typed.\nuser-invocable: false\n")
	checked := compile(ModeCheck)
	for _, path := range []string{filepath.Join(machine, "m-typed.md"), filepath.Join(machine, "m-ult.md"), filepath.Join(machine, "m-renamed.md"), filepath.Join(project, "p-typed.md")} {
		if checked.OK || !containsProblem(checked.Problems, path) {
			t.Fatalf("check problems = %q, want %s", checked.Problems, path)
		}
	}
	if result := compile(ModeBuild); !result.OK {
		t.Fatalf("rebuild=%#v", result)
	}
	if got, want := names(project)+" | "+names(machine), "p-block.md p-cmd.md p-ult.md | m-block.md m-cmd.md m-renamed.md m-vendored.md"; got != want {
		t.Fatalf("twins after rebuild = %q, want %q", got, want)
	}

	// A foreign file at the twin's own path is a conflict and stays.
	foreign := filepath.Join(machine, "m-new.md")
	writeOpenCodeFixture(t, foreign, "hand authored\n")
	skill(home, "m-new", "name: m-new\ndescription: N.\n")
	result := compile(ModeBuild)
	got, err := os.ReadFile(foreign)
	if result.OK || !containsProblem(result.Problems, "CONFLICT "+foreign) || err != nil || string(got) != "hand authored\n" {
		t.Fatalf("foreign twin path: result=%#v body=%q err=%v", result, got, err)
	}
}

// A skill in a Claude config dir OpenCode does not read names its file, and a
// skill with no name or description takes its directory's.
func TestSkillTwinNamesTheFileOpenCodeDoesNotRead(t *testing.T) {
	root := testjail.Scratch(t)
	home := filepath.Join(root, "home")
	config := filepath.Join(home, "seat")
	t.Setenv("CLAUDE_CONFIG_DIR", config)
	writeOpenCodeFixture(t, filepath.Join(config, "skills", "bare", "SKILL.md"), "Body.\n")
	if result, err := Compile(Options{Root: root, Home: home, Mode: ModeBuild}); err != nil || !result.OK {
		t.Fatalf("build=%#v err=%v", result, err)
	}
	// One skill linked into two config dirs is one twin, credited to the dir
	// OpenCode reads; a named skill outside it names its file too.
	read := filepath.Join(home, ".claude")
	writeOpenCodeFixture(t, filepath.Join(read, "skills", "shared", "SKILL.md"), "---\nname: shared\ndescription: S.\n---\n")
	if err := os.Symlink(filepath.Join(read, "skills", "shared"), filepath.Join(config, "skills", "shared")); err != nil {
		t.Fatal(err)
	}
	writeOpenCodeFixture(t, filepath.Join(config, "skills", "seated", "SKILL.md"), "---\nname: seat-only\ndescription: N.\n---\n")
	cfg := enginesyncconfig.Default()
	artifacts, diagnostics := renderOpenCodeMachine(claudesource.LoadMachineCommands(home, home, false, []string{config, read}, cfg), cfg)
	bodies := map[string]string{}
	for _, a := range artifacts {
		if _, twice := bodies[filepath.Base(a.Path)]; twice {
			t.Fatalf("two twins at %s", a.Path)
		}
		bodies[filepath.Base(a.Path)] = string(a.Content)
	}
	for name, credit := range map[string]string{"shared.md": "from $HOME/.claude/skills/shared/SKILL.md ", "seat-only.md": "read `" + filepath.Join(config, "skills", "seated", "SKILL.md") + "`"} {
		if !strings.Contains(bodies[name], credit) {
			t.Fatalf("%s = %q, want %q (diagnostics %#v)", name, bodies[name], credit, diagnostics)
		}
	}
	// A dangling link is named once, a plugin that could not be read keeps its
	// installed command's name, and a skills folder that cannot be listed is an
	// error, never an empty folder.
	gone := filepath.Join(config, "skills", "gone")
	if err := os.Symlink(filepath.Join(root, "missing"), gone); err != nil {
		t.Fatal(err)
	}
	writeOpenCodeFixture(t, filepath.Join(config, "skills", "plug-do", "SKILL.md"), "Body.\n")
	writeOpenCodeFixture(t, filepath.Join(home, ".config", openCodeName(), "command", "plug-do.md"), "installed\n")
	unlisted := filepath.Join(home, "flat")
	writeOpenCodeFixture(t, filepath.Join(unlisted, "skills"), "a file\n")
	machine := claudesource.LoadMachineCommands(home, home, false, []string{config, unlisted}, cfg)
	machine.PluginFailures = append(machine.PluginFailures, claudesource.PluginFailure{Plugin: "plug"})
	artifacts, diagnostics = renderOpenCodeMachine(machine, cfg)
	for _, a := range artifacts {
		if filepath.Base(a.Path) == "plug-do.md" && a.Kept == nil {
			t.Fatalf("a skill twin took a failed plugin's command: %q", a.Content)
		}
	}
	dangling, listing := 0, 0
	for _, d := range diagnostics {
		if d.Path == gone {
			dangling++
		}
		if d.Severity == diag.Error && strings.HasPrefix(d.Message, "read "+filepath.Join(unlisted, "skills")+": ") {
			listing++
		}
	}
	if dangling != 1 || listing != 1 {
		t.Fatalf("dangling=%d listing errors=%d, want 1 and 1: %#v", dangling, listing, diagnostics)
	}
	if err := os.Remove(gone); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(config, "skills", "plug-do")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(home, ".config", openCodeName(), "command", "plug-do.md")); err != nil {
		t.Fatal(err)
	}
	want := "---\n# Generated by engine-sync from $HOME/seat/skills/bare/SKILL.md — edit the source, then run: engine-sync build\ndescription: \"Run the bare skill.\"\n---\nLoad the skill `bare` with the skill tool and follow it. If the skill tool does not list it, read `" + filepath.Join(config, "skills", "bare", "SKILL.md") + "` and follow that file.\n\nRequest: $ARGUMENTS\n"
	got, err := os.ReadFile(filepath.Join(home, ".config", openCodeName(), "command", "bare.md"))
	if err != nil || string(got) != want {
		t.Fatalf("twin = %q err=%v, want %q", got, err, want)
	}
}

// With global commands off, the installed global folder still says which names
// a command or plugin mirror holds; a global skill twin is overridden.
func TestSkillTwinLeavesInstalledGlobalCommandNames(t *testing.T) {
	root := testjail.Scratch(t)
	home := filepath.Join(root, "home")
	writeOpenCodeFixture(t, filepath.Join(root, ".claude", "engine-sync.json"), `{"version":1,"codex":{"globalCommands":false}}`)
	global := filepath.Join(home, ".config", openCodeName(), "command")
	for name, credit := range map[string]string{"plug-do": "plugin:plug/commands/do.md", "glob": "$HOME/.claude/commands/glob.md", "skilled": "$HOME/.claude/skills/skilled/SKILL.md"} {
		writeOpenCodeFixture(t, filepath.Join(global, name+".md"), "---\n"+artifact.Marker(artifact.YAMLFront, credit)+"\n---\n")
		writeOpenCodeFixture(t, filepath.Join(root, ".claude", "skills", name, "SKILL.md"), "Body.\n")
	}
	result, err := Compile(Options{Root: root, Home: home, Mode: ModeBuild})
	if err != nil || !result.OK {
		t.Fatalf("build=%#v err=%v", result, err)
	}
	entries, err := os.ReadDir(filepath.Join(root, ".opencode", "command"))
	if err != nil || len(entries) != 1 || entries[0].Name() != "skilled.md" {
		t.Fatalf("project twins = %v err=%v, want skilled.md alone", entries, err)
	}
}
