package ruledelivery

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/rezzminator/engine-sync/internal/paths"
)

// gitRoot is the nearest directory at or above dir holding a `.git`; "" when
// none does below home.
func gitRoot(dir, home string) string {
	for ; !boundary(dir, home); dir = filepath.Dir(dir) {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			return dir
		}
	}
	return ""
}

// boundary stops a walk up at the home directory, any directory above it and
// the filesystem root: a `.claude` there is the machine's, not a project's.
func boundary(dir, home string) bool {
	return below(home, dir) || filepath.Dir(dir) == dir
}

// repositoryOf names the repository a git root belongs to, one name for the
// main checkout and each linked worktree; "" when that cannot be proven. A
// `.git` file says only what its author wrote, so git's own record must point
// back at it: another project cannot claim this one's repository.
func repositoryOf(root string) string {
	dotGit := filepath.Join(root, ".git")
	info, err := os.Lstat(dotGit)
	if err != nil {
		return ""
	}
	if info.IsDir() {
		return physical(dotGit)
	}
	record, ok := strings.CutPrefix(readLine(dotGit), "gitdir: ")
	if !info.Mode().IsRegular() || !ok {
		return ""
	}
	record = physical(absolute(record, root))
	if common := readLine(filepath.Join(record, "commondir")); common != "" {
		common = physical(absolute(common, record))
		back := physical(readLine(filepath.Join(record, "gitdir")))
		if filepath.Dir(record) == filepath.Join(common, "worktrees") && back == physical(dotGit) {
			return common
		}
		return ""
	}
	// A submodule's record names its checkout in its own config.
	raw, err := paths.ReadRegular(filepath.Join(record, "config"))
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(raw), "\n") {
		key, value, _ := strings.Cut(strings.TrimSpace(line), "=")
		if strings.TrimSpace(key) == "worktree" && physical(absolute(strings.TrimSpace(value), record)) == physical(root) {
			return record
		}
	}
	return ""
}

// readLine is a small git record's text; "" when it cannot be read, which
// proves nothing about its repository.
func readLine(path string) string {
	raw, err := paths.ReadHeader(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(raw))
}

// physical is path with its links resolved, or path when that fails.
func physical(path string) string {
	if resolved, err := paths.PhysicalPath(path); err == nil {
		return resolved
	}
	return path
}
