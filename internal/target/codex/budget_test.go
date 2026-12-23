package codex

import (
	"fmt"
	"path/filepath"
	"slices"
	"testing"
)

// The AGENTS.md chain Codex reads is held to project_doc_max_bytes: the
// child's chain counts the root's AGENTS.md too; over it is a build warning
// and a check failure, never a cut file.
func TestAGENTSChainBudget(t *testing.T) {
	rootSize, appSize := len(wantRootAGENTS), len(wantAppAGENTS)
	overRow := func(root string, limit int) string {
		app := filepath.Join(root, "app", "AGENTS.md")
		return fmt.Sprintf("AGENTS-BUDGET %s: its Codex chain is %d > %d bytes (AGENTS.md %d + app/AGENTS.md %d); Codex reads none past the limit", app, rootSize+appSize, limit, rootSize, appSize)
	}
	const remedy = " — shorten CLAUDE.md or an always-on project rule, give a rule `paths:`, or raise project_doc_max_bytes in .codex/config.toml"
	for _, tc := range []struct {
		name  string
		limit int
		over  bool
	}{
		{"one byte under the chain", rootSize + appSize - 1, true},
		{"at the chain", rootSize + appSize, false},
		{"one byte over the chain", rootSize + appSize + 1, false},
		{"zero turns project docs off", 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, home := projectRulesFixture(t)
			writeCodexFixture(t, filepath.Join(root, ".codex", "config.toml"), fmt.Sprintf("project_doc_max_bytes = %d\n", tc.limit))
			built, err := Build(Options{Root: root, Home: home})
			if err != nil || !built.OK {
				t.Fatalf("build: result=%#v err=%v", built, err)
			}
			if got := string(readCodexFixture(t, filepath.Join(root, "app", "AGENTS.md"))); got != wantAppAGENTS {
				t.Fatalf("app/AGENTS.md was not written whole:\n%s", got)
			}
			checked, err := CheckProject(Options{Root: root, Home: home})
			if err != nil {
				t.Fatalf("check: %v", err)
			}
			wantWarnings, wantProblems := []string{pointersRow(home)}, []string(nil)
			if tc.over {
				wantWarnings, wantProblems = append([]string{overRow(root, tc.limit)}, wantWarnings...), []string{overRow(root, tc.limit) + remedy}
			}
			if !sameRows(built.Warnings, wantWarnings) {
				t.Fatalf("build warnings = %q, want %q", built.Warnings, wantWarnings)
			}
			if checked.OK != !tc.over || !sameRows(checked.Problems, wantProblems) {
				t.Fatalf("check: OK=%v problems=%q, want %q", checked.OK, checked.Problems, wantProblems)
			}
		})
	}

	// With no project limit, Codex applies its home's: the budget follows it.
	t.Run("the Codex home's limit applies when the project sets none", func(t *testing.T) {
		root, home := projectRulesFixture(t)
		limit := rootSize + appSize - 1
		writeCodexFixture(t, filepath.Join(home, ".codex", "config.toml"), fmt.Sprintf("project_doc_max_bytes = %d\n", limit))
		if built, err := Build(Options{Root: root, Home: home}); err != nil || !built.OK {
			t.Fatalf("build: result=%#v err=%v", built, err)
		}
		checked, err := CheckProject(Options{Root: root, Home: home})
		if err != nil {
			t.Fatalf("check: %v", err)
		}
		if want := []string{overRow(root, limit) + remedy}; checked.OK || !sameRows(checked.Problems, want) {
			t.Fatalf("check: OK=%v problems=%q, want %q", checked.OK, checked.Problems, want)
		}
	})

	// A kept AGENTS.md is not this build's bytes: no chain through it is
	// measured, while the problem that kept it fails the run.
	t.Run("a chain through a kept AGENTS.md is not measured", func(t *testing.T) {
		root, home := projectRulesFixture(t)
		writeCodexFixture(t, filepath.Join(root, ".claude", "engine-sync.json"), `{"version":1,"orientation":"compiled","codex":{"globalCommands":false,"modelMap":{"sonnet":"gpt-5"},"rootAdapter":"{{if .Engine}}{{.Bogus}}{{end}}"}}`)
		writeCodexFixture(t, filepath.Join(root, ".codex", "config.toml"), "project_doc_max_bytes = 1\n")
		built, err := Build(Options{Root: root, Home: home})
		if err != nil {
			t.Fatalf("build: %v", err)
		}
		if built.OK || !containsPrefix(built.Problems, "render codex.rootAdapter for ") || !sameRows(built.Warnings, []string{pointersRow(home)}) {
			t.Fatalf("build: OK=%v problems=%q warnings=%q, want a rootAdapter problem and no budget warning", built.OK, built.Problems, built.Warnings)
		}
	})

	// A limit that cannot be read leaves the budget unchecked, named: the
	// build writes every AGENTS.md whole and warns, the check fails.
	for _, tc := range []struct{ name, value, want string }{
		{"an unparseable limit is unchecked", "\"big\"", "AGENTS-BUDGET read project_doc_max_bytes from %s: toml: line 1 (last key \"project_doc_max_bytes\"): incompatible types: TOML value has type string; destination has type integer"},
		{"a limit below zero is unchecked", "-1", "AGENTS-BUDGET project_doc_max_bytes in %s is -1: it must be 0 or more"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, home := projectRulesFixture(t)
			config := filepath.Join(root, ".codex", "config.toml")
			writeCodexFixture(t, config, "project_doc_max_bytes = "+tc.value+"\n")
			want := []string{fmt.Sprintf(tc.want, config)}
			built, err := Build(Options{Root: root, Home: home})
			if err != nil || !built.OK || !sameRows(built.Warnings, append(slices.Clone(want), pointersRow(home))) {
				t.Fatalf("build: OK=%v warnings=%q problems=%q err=%v, want OK with warnings %q", built.OK, built.Warnings, built.Problems, err, want)
			}
			if got := string(readCodexFixture(t, filepath.Join(root, "AGENTS.md"))); got != wantRootAGENTS {
				t.Fatalf("AGENTS.md beside an unread limit:\n%s\nwant:\n%s", got, wantRootAGENTS)
			}
			checked, err := CheckProject(Options{Root: root, Home: home})
			if err != nil || checked.OK || !sameRows(checked.Problems, want) {
				t.Fatalf("check: OK=%v problems=%q err=%v, want problems %q", checked.OK, checked.Problems, err, want)
			}
		})
	}
}

// pointersRow is the row of projectRulesFixture's path-scoped rule on a
// machine without the rule hook.
func pointersRow(home string) string {
	return "ORIENTATION 1 path-scoped project rule(s) reach Codex and OpenCode as AGENTS.md pointers, not by the rule hook: Codex " + filepath.Join(home, ".codex") + ": the hook is not installed; run engine-sync global"
}
