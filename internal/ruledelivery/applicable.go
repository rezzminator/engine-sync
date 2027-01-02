package ruledelivery

import (
	"errors"
	"fmt"
	"path/filepath"

	"github.com/rezzminator/engine-sync/internal/paths"
	"github.com/rezzminator/engine-sync/internal/source"
)

// match is one rule and the named files it covers.
type match struct {
	rule  source.Rule
	owner string // the directory holding the rule's .claude; "" for a machine-global rule
	files []string
}

// rulesDir is one rules directory and the directory its globs start from.
type rulesDir struct{ path, owner, base string }

// applicable is every path-scoped rule covering one of the files, project
// rules first; problems name what could not be read. For omp it is also every
// rule without `paths:` its system prompt lacks, and of the machine-global
// rules only those marked `omp: true`.
func applicable(files []string, r Request) (matches []match, problems []error) {
	type loaded struct {
		rules []source.Rule
		globs []globs
	}
	omp := r.Engine == "omp"
	var standing map[string]bool
	if omp {
		standing = standingRules(r)
	}
	read := map[string]loaded{}
	at := map[string]int{}
	for _, file := range files {
		// A path through a link is matched as written and where it lives.
		spellings := []string{file}
		if real := physical(file); real != file {
			spellings = append(spellings, real)
		}
		for _, spelling := range spellings {
			for _, dir := range rulesDirs(spelling, r) {
				set, ok := read[dir.path]
				if !ok {
					rules, err := source.Rules(dir.path, paths.ReadRegular)
					if err != nil {
						problems = append(problems, err)
					}
					for _, rule := range rules {
						if err := errors.Join(rule.ReadErr, rule.ParseErr); err != nil {
							problems = append(problems, fmt.Errorf("rule %s: %w", rule.Path, err))
						} else if omp && dir.owner == "" && !rule.OMP {
							continue
						} else if rule.Scope != nil || omp && dir.owner != "" && !standing[ruleKey(rule)] {
							set.rules = append(set.rules, rule)
							set.globs = append(set.globs, compileGlobs(rule.Scope))
						}
					}
					read[dir.path] = set
				}
				rel, err := filepath.Rel(dir.base, spelling)
				if err != nil {
					problems = append(problems, err)
					continue
				}
				for i, rule := range set.rules {
					if rule.Scope != nil && !set.globs[i].match(filepath.ToSlash(rel)) {
						continue
					}
					if seen, ok := at[rule.Path]; ok {
						matches[seen].files = append(matches[seen].files, spelling)
						continue
					}
					at[rule.Path] = len(matches)
					matches = append(matches, match{rule: rule, owner: dir.owner, files: []string{spelling}})
				}
			}
		}
	}
	return matches, problems
}

// standingRules are the keys of the rules without `paths:` the omp extension
// puts in every system prompt: those from the session's folder up to home. One
// that cannot be read is named when a file brings its directory up.
func standingRules(r Request) map[string]bool {
	keys := map[string]bool{}
	for dir := r.SessionRoot; dir != "" && !boundary(dir, r.Home); dir = filepath.Dir(dir) {
		rules, _ := source.Rules(filepath.Join(dir, ".claude", "rules"), paths.ReadRegular)
		for _, rule := range rules {
			if rule.Scope == nil {
				keys[ruleKey(rule)] = true
			}
		}
	}
	return keys
}

// rulesDirs are the rules directories that speak for file: its own project's,
// from its directory up to the project's root, when that project is the
// session's or a worktree of its repository, and always the machine-global
// one. Another repository's rules are text its author chose, so they never
// reach this session.
func rulesDirs(file string, r Request) []rulesDir {
	var dirs []rulesDir
	dir := filepath.Dir(file)
	own := gitRoot(dir, r.Home)
	top := projectTop(file, own, r)
	if top != "" {
		for ; !boundary(dir, r.Home); dir = filepath.Dir(dir) {
			dirs = append(dirs, rulesDir{filepath.Join(dir, ".claude", "rules"), dir, dir})
			if dir == top {
				break
			}
		}
	}
	base := own
	switch {
	case below(file, r.SessionRoot):
		base = r.SessionRoot
	case base == "":
		base = filepath.Dir(file)
	}
	return append(dirs, rulesDir{filepath.Join(r.ClaudeDir, "rules"), "", base})
}

// projectTop is the topmost directory whose rules speak for file: a checkout
// of the session's repository, or the session's project around it; "" when
// file belongs to neither.
func projectTop(file, own string, r Request) string {
	if r.SessionRoot == "" {
		return ""
	}
	session := gitRoot(r.SessionRoot, r.Home)
	if session == "" {
		session = r.SessionRoot
	}
	if own != "" && own != session {
		if repository := repositoryOf(session); repository != "" && repositoryOf(own) == repository {
			return own
		}
	}
	if below(file, session) {
		return session
	}
	return ""
}
