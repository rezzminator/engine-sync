package codex

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
	"github.com/rezzminator/engine-sync/internal/artifact"
	"github.com/rezzminator/engine-sync/internal/testjail"
)

const testConfigPath = "/project/.codex/config.toml"

func TestPlaceDocFallback(t *testing.T) {
	block := artifact.DocFallbackBegin + "\n" + `project_doc_fallback_filenames = ["CLAUDE.md"]` + "\n" + artifact.DocFallbackEnd + "\n"
	hand := "model = \"x\"\n\n[profiles.a]\nmodel = \"y\"\n\n" + artifact.MCPBegin + "\n[mcp_servers.s]\ncommand = \"app\"\n" + artifact.MCPEnd + "\n"
	conflict := `CONFLICT /project/.codex/config.toml — project_doc_fallback_filenames is hand-set without "CLAUDE.md", so Codex reads no CLAUDE.md here; add "CLAUDE.md" to it, or set "orientation": "compiled"`
	unpaired := "CONFLICT /project/.codex/config.toml: an unpaired project_doc_fallback_filenames fence — hand-fix or remove its BEGIN and END lines"
	for _, tc := range []struct {
		name, current string
		native        bool
		want          string
		problems      []string
	}{
		{"absent file gets the region alone", "", true, block, nil},
		{"region goes first, every hand byte after it", hand, true, block + "\n" + hand, nil},
		{"region in place is kept as it is", block + "\n" + hand, true, block + "\n" + hand, nil},
		{"region moved below a table returns to the top", hand + block, true, block + "\n" + hand, nil},
		{"altered region is rewritten", artifact.DocFallbackBegin + "\nproject_doc_fallback_filenames = [\"GUIDE.md\"]\n" + artifact.DocFallbackEnd + "\n\n" + hand, true, block + "\n" + hand, nil},
		{"hand key listing CLAUDE.md needs no region", "project_doc_fallback_filenames = [\"AGENTS.md\", \"CLAUDE.md\"]\n" + hand, true, "project_doc_fallback_filenames = [\"AGENTS.md\", \"CLAUDE.md\"]\n" + hand, nil},
		{"hand key listing CLAUDE.md drops an owned region", block + "\nproject_doc_fallback_filenames = [\"CLAUDE.md\"]\n", true, "project_doc_fallback_filenames = [\"CLAUDE.md\"]\n", nil},
		{"hand key without CLAUDE.md is a conflict", "project_doc_fallback_filenames = [\"GUIDE.md\"]\n" + hand, true, "project_doc_fallback_filenames = [\"GUIDE.md\"]\n" + hand, []string{conflict}},
		{"key inside a table is not top level", "[profiles.a]\nproject_doc_fallback_filenames = [\"GUIDE.md\"]\n", true, block + "\n[profiles.a]\nproject_doc_fallback_filenames = [\"GUIDE.md\"]\n", nil},
		{"unpaired BEGIN is a conflict", artifact.DocFallbackBegin + "\n" + hand, true, artifact.DocFallbackBegin + "\n" + hand, []string{unpaired}},
		{"lone END is a conflict", hand + artifact.DocFallbackEnd + "\n", false, hand + artifact.DocFallbackEnd + "\n", []string{unpaired}},
		{"unparseable file is named", "broken = [\n", true, "broken = [\n", []string{"UNPARSEABLE /project/.codex/config.toml: toml: line 1 (last key \"broken\"): unexpected EOF; expected value"}},
		{"compiled removes the region", block + "\n" + hand, false, hand, nil},
		{"compiled leaves a file without a region byte for byte", hand, false, hand, nil},
		{"compiled leaves a region-only file empty", block, false, "", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, problems := placeDocFallback(tc.current, testConfigPath, tc.native)
			if got != tc.want || !reflect.DeepEqual(problems, tc.problems) {
				t.Fatalf("placeDocFallback(%q, native=%v)\n got %q, %q\nwant %q, %q", tc.current, tc.native, got, problems, tc.want, tc.problems)
			}
			if tc.problems != nil || !tc.native {
				return
			}
			var document struct {
				Files []string `toml:"project_doc_fallback_filenames"`
			}
			if _, err := toml.Decode(got, &document); err != nil || !slices.Contains(document.Files, "CLAUDE.md") {
				t.Fatalf("top-level project_doc_fallback_filenames = %q, %v; want it to list CLAUDE.md", document.Files, err)
			}
		})
	}
}

// TestWithDocFallbackKeepsHandBytesUnderAnOrphanFence pins the merge the
// build runs: an orphan BEGIN above a whole region is a conflict, and the
// hand-written lines between them stay, never stripped as one region.
func TestWithDocFallbackKeepsHandBytesUnderAnOrphanFence(t *testing.T) {
	block := artifact.DocFallbackBegin + "\n" + `project_doc_fallback_filenames = ["CLAUDE.md"]` + "\n" + artifact.DocFallbackEnd + "\n"
	current := artifact.DocFallbackBegin + "\nmodel = \"x\"\n\n[profiles.a]\nmodel = \"y\"\n\n" + block
	output := withDocFallback(artifact.Artifact{Path: testConfigPath, Merge: func(raw []byte) ([]byte, []string, []string) { return raw, nil, nil }}, true)
	got, _, problems := output.Merge([]byte(current))
	want := []string{"CONFLICT /project/.codex/config.toml: an unpaired project_doc_fallback_filenames fence — hand-fix or remove its BEGIN and END lines"}
	if string(got) != current || !reflect.DeepEqual(problems, want) {
		t.Fatalf("merge(%q)\n got %q, %q\nwant %q, %q", current, got, problems, current, want)
	}
}

// nativeFixture is a project under native orientation: a root and a nested
// project, a rule, an agent, an MCP server, a hand-written .codex/config.toml,
// an AGENTS.md a compiled build left at the root and, in app, a hand-made
// AGENTS.md link to a hand-written file.
func nativeFixture(t *testing.T) (root, home, hand string) {
	t.Helper()
	root, home = testjail.Scratch(t), testjail.Scratch(t)
	writeCodexFixture(t, filepath.Join(root, "CLAUDE.md"), "# Root fixture orientation\n")
	writeCodexFixture(t, filepath.Join(root, "app", "CLAUDE.md"), "# App\n")
	writeCodexFixture(t, filepath.Join(root, "app", "GUIDE.md"), "# Hand-written app orientation\n")
	if err := os.Symlink("GUIDE.md", filepath.Join(root, "app", "AGENTS.md")); err != nil {
		t.Fatal(err)
	}
	writeCodexFixture(t, filepath.Join(root, "AGENTS.md"), artifact.Marker(artifact.Markdown, "CLAUDE.md")+"\n# Root fixture orientation\n")
	writeCodexFixture(t, filepath.Join(root, ".claude", "rules", "always.md"), "Always.\n")
	writeCodexFixture(t, filepath.Join(root, ".claude", "agents", "clerk.md"), "---\ndescription: Clerk.\n---\nClerk.\n")
	writeCodexFixture(t, filepath.Join(root, ".mcp.json"), `{"mcpServers":{"fixture":{"command":"app","args":["mcp"]}}}`)
	writeCodexFixture(t, filepath.Join(root, ".claude", "engine-sync.json"), `{"version":1,"orientation":"native"}`)
	hand = "model = \"x\"\n\n[profiles.a]\nmodel = \"y\"\n"
	writeCodexFixture(t, filepath.Join(root, ".codex", "config.toml"), hand)
	return root, home, hand
}

func TestNativeOrientationBuild(t *testing.T) {
	root, home, hand := nativeFixture(t)
	agents, appAgents, configPath := filepath.Join(root, "AGENTS.md"), filepath.Join(root, "app", "AGENTS.md"), filepath.Join(root, ".codex", "config.toml")
	block := artifact.DocFallbackBegin + "\n" + `project_doc_fallback_filenames = ["CLAUDE.md"]` + "\n" + artifact.DocFallbackEnd + "\n"
	mcp := "\n" + artifact.MCPBegin + "\n[mcp_servers.fixture]\ncommand = \"app\"\nargs = [\"mcp\"]\n" + artifact.MCPEnd + "\n"
	notes := []string{
		"ORIENTATION " + appAgents + " is hand-written: Codex and OpenCode read it in place of CLAUDE.md",
		`ORIENTATION native: 1 project rule file(s) reach no Codex or OpenCode session; "orientation": "compiled" carries them in AGENTS.md`,
	}

	// Check (doctor's mode) names the compiled AGENTS.md as a retirement and touches nothing.
	checked, err := RunProject(Options{Root: root, Home: home, Mode: ModeCheck})
	if err != nil || checked.OK || !slices.Contains(checked.Problems, "ORPHAN "+agents) || !reflect.DeepEqual(checked.Warnings, notes) {
		t.Fatalf("check before build: OK=%v problems=%q warnings=%q err=%v; want ORPHAN %s and warnings %q", checked.OK, checked.Problems, checked.Warnings, err, agents, notes)
	}
	if _, err := os.Stat(agents); err != nil {
		t.Fatalf("check removed %s: %v", agents, err)
	}

	built, err := RunProject(Options{Root: root, Home: home, Mode: ModeBuild})
	if err != nil || !built.OK || !reflect.DeepEqual(built.Warnings, notes) {
		t.Fatalf("build: OK=%v problems=%q warnings=%q err=%v; want warnings %q", built.OK, built.Problems, built.Warnings, err, notes)
	}
	if _, err := os.Lstat(agents); !os.IsNotExist(err) {
		t.Fatalf("%s: %v, want it retired", agents, err)
	}
	if link, err := os.Readlink(appAgents); err != nil || link != "GUIDE.md" || string(readCodexFixture(t, appAgents)) != "# Hand-written app orientation\n" {
		t.Fatalf("%s -> %q (%v), want the hand-made link to GUIDE.md untouched", appAgents, link, err)
	}
	want := block + "\n" + hand + mcp
	if got := string(readCodexFixture(t, configPath)); got != want {
		t.Fatalf("%s =\n%s\nwant\n%s", configPath, got, want)
	}
	var document struct {
		Files    []string `toml:"project_doc_fallback_filenames"`
		Model    string   `toml:"model"`
		Profiles map[string]struct {
			Model string `toml:"model"`
		} `toml:"profiles"`
		Servers map[string]struct {
			Command string `toml:"command"`
		} `toml:"mcp_servers"`
	}
	if _, err := toml.Decode(want, &document); err != nil || !reflect.DeepEqual(document.Files, []string{"CLAUDE.md"}) || document.Model != "x" || document.Profiles["a"].Model != "y" || document.Servers["fixture"].Command != "app" {
		t.Fatalf("%s parses as %+v, %v", configPath, document, err)
	}
	role := string(readCodexFixture(t, filepath.Join(root, ".codex", "agents", "clerk.toml")))
	if !strings.Contains(role, "Read the repository root CLAUDE.md before starting your task.") {
		t.Fatalf("clerk role does not point at CLAUDE.md:\n%s", role)
	}
	if checked, err := RunProject(Options{Root: root, Home: home, Mode: ModeCheck}); err != nil || !checked.OK || !reflect.DeepEqual(checked.Warnings, notes) {
		t.Fatalf("check after build: OK=%v problems=%q warnings=%q err=%v", checked.OK, checked.Problems, checked.Warnings, err)
	}

	// No .codex/config.toml: it is created with the region on top, and a
	// second build finds it in sync.
	if err := os.Remove(configPath); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []Mode{ModeBuild, ModeCheck} {
		if ran, err := RunProject(Options{Root: root, Home: home, Mode: mode}); err != nil || !ran.OK {
			t.Fatalf("mode %v over a fresh %s: OK=%v problems=%q err=%v", mode, configPath, ran.OK, ran.Problems, err)
		}
	}
	if got, want := string(readCodexFixture(t, configPath)), block+mcp; got != want {
		t.Fatalf("fresh %s =\n%s\nwant\n%s", configPath, got, want)
	}

	// A hand-set key without CLAUDE.md: CONFLICT, the file untouched, every other output written.
	handKey := "project_doc_fallback_filenames = [\"GUIDE.md\"]\n"
	writeCodexFixture(t, configPath, handKey)
	writeCodexFixture(t, filepath.Join(root, ".claude", "agents", "scribe.md"), "---\ndescription: Scribe.\n---\nScribe.\n")
	conflict := fmt.Sprintf(`CONFLICT %s — project_doc_fallback_filenames is hand-set without "CLAUDE.md", so Codex reads no CLAUDE.md here; add "CLAUDE.md" to it, or set "orientation": "compiled"`, configPath)
	built, err = RunProject(Options{Root: root, Home: home, Mode: ModeBuild})
	if err != nil || built.OK || !slices.Contains(built.Problems, conflict) {
		t.Fatalf("build over a hand key: OK=%v problems=%q err=%v; want %q", built.OK, built.Problems, err, conflict)
	}
	keptLine := `project_doc_fallback_filenames is hand-set without "CLAUDE.md"; output kept: ` + configPath
	if !slices.Contains(built.Warnings, keptLine) {
		t.Fatalf("build over a hand key: warnings %q, want %q", built.Warnings, keptLine)
	}
	for _, line := range append(slices.Clone(built.Warnings), built.Problems...) {
		if strings.Contains(line, ".mcp.json did not build") {
			t.Fatalf("build over a hand key blames .mcp.json: %q", line)
		}
	}
	if got := string(readCodexFixture(t, configPath)); got != handKey {
		t.Fatalf("%s = %q, want it untouched", configPath, got)
	}
	if _, err := os.Stat(filepath.Join(root, ".codex", "agents", "scribe.toml")); err != nil {
		t.Fatalf("the conflict cost another output: %v", err)
	}

	// Compiled: the region goes, AGENTS.md is compiled again.
	writeCodexFixture(t, configPath, block+"\n"+hand)
	if err := os.Remove(appAgents); err != nil {
		t.Fatal(err)
	}
	compiledOrientation(t, root)
	if built, err := RunProject(Options{Root: root, Home: home, Mode: ModeBuild}); err != nil || !built.OK {
		t.Fatalf("compiled build: OK=%v problems=%q err=%v", built.OK, built.Problems, err)
	}
	if got := string(readCodexFixture(t, configPath)); got != hand+mcp {
		t.Fatalf("compiled %s = %q, want %q", configPath, got, hand+mcp)
	}
	if got := string(readCodexFixture(t, agents)); !artifact.Claims(got) {
		t.Fatalf("compiled %s = %q, want a generated AGENTS.md", agents, got)
	}
}

// Native orientation measures what Codex reads: each project's CLAUDE.md and
// the CLAUDE.md of each project above it, against the same limit.
func TestNativeBudgetMeasuresCLAUDE(t *testing.T) {
	root, home := testjail.Scratch(t), testjail.Scratch(t)
	writeCodexFixture(t, filepath.Join(root, "CLAUDE.md"), "# Root fixture orientation\n")
	writeCodexFixture(t, filepath.Join(root, "app", "CLAUDE.md"), "# App\n")
	writeCodexFixture(t, filepath.Join(root, ".claude", "engine-sync.json"), `{"version":1,"orientation":"native"}`)
	for _, tc := range []struct {
		limit int
		want  []string
	}{
		{32, []string{"AGENTS-BUDGET " + filepath.Join(root, "app", "CLAUDE.md") + ": its Codex chain is 33 > 32 bytes (CLAUDE.md 27 + app/CLAUDE.md 6); Codex reads none past the limit"}},
		{33, nil},
	} {
		writeCodexFixture(t, filepath.Join(root, ".codex", "config.toml"), fmt.Sprintf("project_doc_max_bytes = %d\n", tc.limit))
		built, err := RunProject(Options{Root: root, Home: home, Mode: ModeBuild})
		if err != nil || !built.OK || !reflect.DeepEqual(built.Warnings, tc.want) {
			t.Fatalf("limit %d: OK=%v problems=%q warnings=%q err=%v; want warnings %q", tc.limit, built.OK, built.Problems, built.Warnings, err, tc.want)
		}
	}
}
