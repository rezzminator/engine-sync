package ruledelivery

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRepositoryIdentityCannotBeClaimed(t *testing.T) {
	base := ruleTree(t, map[string]string{
		"main/.git/config":                       "[core]\n\tbare = false\n",
		"main/.git/worktrees/side/commondir":     "../..\n",
		"main/.git/worktrees/side/gitdir":        "BASE/side/.git\n",
		"side/.git":                              "gitdir: BASE/main/.git/worktrees/side\n",
		"thief/.git":                             "gitdir: BASE/main/.git/worktrees/side\n",
		"bold/.git":                              "gitdir: BASE/main/.git\n",
		"forger/.git":                            "gitdir: BASE/forger/record\n",
		"forger/record/commondir":                "BASE/main/.git\n",
		"forger/record/gitdir":                   "BASE/forger/.git\n",
		"main/.git/modules/part/config":          "[core]\n\tworktree = ../../../part\n",
		"main/part/.git":                         "gitdir: ../.git/modules/part\n",
		"mimic/.git":                             "gitdir: BASE/main/.git/modules/part\n",
		"main/.git/worktrees/side/locked/ignore": "",
	})
	for _, name := range []string{"main/.git/worktrees/side/gitdir", "side/.git", "thief/.git", "bold/.git", "forger/.git", "forger/record/commondir", "forger/record/gitdir", "mimic/.git"} {
		fill(t, filepath.Join(base, name), base)
	}
	if err := os.MkdirAll(filepath.Join(base, "linked"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(base, "main", ".git"), filepath.Join(base, "linked", ".git")); err != nil {
		t.Fatal(err)
	}
	for root, want := range map[string]string{
		"main": base + "/main/.git", "side": base + "/main/.git", "main/part": base + "/main/.git/modules/part",
		"thief": "", "bold": "", "forger": "", "mimic": "", "linked": "", "absent": "",
	} {
		if got := repositoryOf(filepath.Join(base, root)); got != want {
			t.Errorf("repository of %s = %q, want %q", root, got, want)
		}
	}
}

// fill writes base for BASE in the file.
func fill(t *testing.T, path, base string) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(expandBase(string(raw), base)), 0o644); err != nil {
		t.Fatal(err)
	}
}
