package ruleproof

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/rezzminator/engine-sync/internal/paths"
)

// Engines is the verdict on every Codex home and OpenCode of this machine
// together.
func (i Install) Engines(codexHomes []string) Verdict {
	for _, codexHome := range codexHomes {
		if verdict := i.Codex(codexHome); !verdict.Proven {
			return unproven("Codex %s: %s", codexHome, verdict.Reason)
		}
	}
	switch uses, err := i.UsesOpenCode(); {
	case err != nil:
		return unproven("OpenCode: %v", err)
	case uses:
		if verdict := i.OpenCode(); !verdict.Proven {
			return unproven("OpenCode: %s", verdict.Reason)
		}
	}
	return Verdict{Proven: true}
}

// Project is the verdict on root's compiled AGENTS.md files, which all those
// engines read: they must be proven, and the files must stay on this machine,
// since a tracked one reaches others whose hooks nobody checked.
func (i Install) Project(root string, codexHomes []string) Verdict {
	if verdict := i.Engines(codexHomes); !verdict.Proven {
		return verdict
	}
	tracked, err := trackedOrientation(root)
	if err != nil {
		return unproven("%v", err)
	}
	if tracked {
		return unproven("git tracks an AGENTS.md of this project, so it reaches machines without the hook")
	}
	return Verdict{Proven: true}
}

// trackedOrientation reports an AGENTS.md git tracks anywhere below root; a
// project outside git keeps none anywhere else.
func trackedOrientation(root string) (bool, error) {
	inGit := false
	for dir := root; ; dir = filepath.Dir(dir) {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			inGit = true
			break
		}
		if filepath.Dir(dir) == dir {
			break
		}
	}
	if !inGit {
		return false, nil
	}
	out, err := paths.Git("-C", root, "ls-files", "--", "AGENTS.md", "**/AGENTS.md")
	if err != nil {
		return false, fmt.Errorf("ask git whether it tracks AGENTS.md in %s: %w", root, err)
	}
	return strings.TrimSpace(string(out)) != "", nil
}
