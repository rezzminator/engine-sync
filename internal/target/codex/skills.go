package codex

import (
	"errors"
	"github.com/rezzminator/engine-sync/internal/artifact"
	"github.com/rezzminator/engine-sync/internal/paths"
	reconciler "github.com/rezzminator/engine-sync/internal/reconcile"
	claudesource "github.com/rezzminator/engine-sync/internal/source"
	"os"
	"path/filepath"
	"syscall"
)

// agentsSkillsTarget is the one link both engines read project skills through.
const agentsSkillsTarget = "../.claude/skills"

type skillLayout int

const (
	// skillsNone: no skills folder; nothing is written and an owned link retires.
	skillsNone skillLayout = iota
	// skillsLink: .agents/skills is one link to the skills folder.
	skillsLink
	// skillsDir: a skill is switched off for Codex, so .agents/skills is a real
	// directory holding one link per carried skill.
	skillsDir
	// skillsInPlace: the skills folder itself links to the real directory
	// .agents/skills; both already show the same skills, nothing is written.
	skillsInPlace
	// skillsUnreadable: the skills folder could not be inspected; what exists stays.
	skillsUnreadable
)

type skillPlan struct {
	layout  skillLayout
	carried []claudesource.Entry
	// link is the link text written for skillsLink: the existing one when it
	// already resolves to the skills folder, else agentsSkillsTarget.
	link string
}

var quietReporter = claudesource.Reporter{Problem: func(string) {}, Warning: func(string) {}, Dangling: func(string, string, error) {}}

// planAgentsSkills decides how the project's skills reach Codex. Problems and
// warnings go to rep; a skill whose header cannot be read is carried.
func planAgentsSkills(root string, p *claudesource.Project, rep claudesource.Reporter) skillPlan {
	src, dst := filepath.Join(root, ".claude", "skills"), filepath.Join(root, ".agents", "skills")
	if _, err := os.Stat(src); err != nil {
		if os.IsNotExist(err) {
			return skillPlan{layout: skillsNone}
		}
		rep.Problem("inspect " + src + ": " + err.Error())
		return skillPlan{layout: skillsUnreadable}
	}
	entries := p.SkillsIn(src, rep)
	if linkInfo, err := os.Lstat(src); err == nil && linkInfo.Mode()&os.ModeSymlink != 0 {
		if info, err := os.Lstat(dst); err == nil && info.IsDir() {
			if resolved, err := filepath.EvalSymlinks(src); err == nil && resolved == filepath.Clean(dst) {
				return skillPlan{layout: skillsInPlace, carried: entries}
			}
		}
	}
	plan := skillPlan{layout: skillsLink, link: agentsSkillsTarget}
	off := false
	for _, entry := range entries {
		if entry.SkillDir {
			engines, err := claudesource.SkillEngines(entry.Path)
			if err != nil {
				rep.Warning(err.Error() + "; skill carried to Codex")
			} else if engines.CodexOff() {
				off = true
				continue
			}
		}
		plan.carried = append(plan.carried, entry)
	}
	if off {
		plan.layout = skillsDir
		return plan
	}
	if raw, err := os.Readlink(dst); err == nil {
		have, haveErr := filepath.EvalSymlinks(reconciler.ResolveLink(dst, raw))
		want, wantErr := filepath.EvalSymlinks(src)
		if haveErr == nil && wantErr == nil && have == want {
			plan.link = raw
		}
	}
	return plan
}

// compileRepoSkills emits .agents/skills; per-skill links under .codex/skills
// are no longer emitted, so the managed root retires the ones engine-sync owns.
func compileRepoSkills(root string, add func(artifact.Artifact), problem func(string), result *Result) {
	plan := planAgentsSkills(root, result.Source, codexReporter(result))
	agents := filepath.Join(root, ".agents", "skills")
	switch plan.layout {
	case skillsLink:
		for _, entry := range plan.carried {
			if err := paths.ValidateName(entry.Rel); err != nil {
				problem(entry.Path + ": " + err.Error())
			}
		}
		add(artifact.Artifact{Path: agents, Target: plan.link})
	case skillsDir:
		for _, entry := range plan.carried {
			if err := paths.ValidateName(entry.Rel); err != nil {
				problem(entry.Path + ": " + err.Error())
				continue
			}
			dst := filepath.Join(agents, entry.Rel)
			if entry.Target != "" {
				add(keptArtifact(dst, claudesource.Entry{Path: entry.Path, Rel: entry.Rel, Target: entry.Target}))
				continue
			}
			add(artifact.Artifact{Path: dst, Target: relativeLink(dst, entry.Path)})
		}
	case skillsUnreadable:
		add(artifact.Artifact{Path: agents, Kept: &artifact.SourceLink{Path: filepath.Join(root, ".claude", "skills")}})
	}
}

// agentsSkillsRoots are the managed roots for .agents: the directory, so an
// owned link retires when no skills remain, and .agents/skills while it is a
// real directory of per-skill links.
func agentsSkillsRoots(p *claudesource.Project, sources []string) []artifact.Root {
	roots := []artifact.Root{{Path: filepath.Join(p.Root, ".agents"), SourceRoots: sources}}
	dst := filepath.Join(p.Root, ".agents", "skills")
	if planAgentsSkills(p.Root, p, quietReporter).layout == skillsDir {
		if info, err := os.Lstat(dst); err == nil && info.IsDir() {
			roots = append(roots, artifact.Root{Path: dst, SourceRoots: sources})
		}
	}
	return roots
}

// retireStaleAgentsSkills clears the owned .agents/skills of the other shape
// before the build: a link where a directory of links is wanted, or the
// reverse. Foreign content stays and is reported.
func retireStaleAgentsSkills(p *claudesource.Project, mode reconciler.Mode) reconciler.Result {
	dst := filepath.Join(p.Root, ".agents", "skills")
	info, err := os.Lstat(dst)
	if err != nil {
		return reconciler.Result{}
	}
	isLink := info.Mode()&os.ModeSymlink != 0
	switch planAgentsSkills(p.Root, p, quietReporter).layout {
	case skillsDir:
		if !isLink {
			return reconciler.Result{}
		}
	case skillsLink:
		if isLink || !info.IsDir() || !onlyOwnedLinks(dst) {
			return reconciler.Result{}
		}
	default:
		return reconciler.Result{}
	}
	return reconciler.RetireOwned(dst, mode, p.Root)
}

// plannedAgentsSkillsLinks are the links a build writes once retireStaleAgentsSkills
// has cleared the other shape: check and plan print them beside the
// retirement, because the plan cannot be run against the state it replaces.
func plannedAgentsSkillsLinks(p *claudesource.Project) []reconciler.Action {
	dst := filepath.Join(p.Root, ".agents", "skills")
	plan := planAgentsSkills(p.Root, p, quietReporter)
	switch plan.layout {
	case skillsLink:
		return []reconciler.Action{{Kind: reconciler.ActionLink, Path: dst, Target: plan.link}}
	case skillsDir:
		var actions []reconciler.Action
		for _, entry := range plan.carried {
			if entry.Target == "" && paths.ValidateName(entry.Rel) == nil {
				link := filepath.Join(dst, entry.Rel)
				actions = append(actions, reconciler.Action{Kind: reconciler.ActionLink, Path: link, Target: relativeLink(link, entry.Path)})
			}
		}
		return actions
	}
	return nil
}

func relativeLink(dst, source string) string {
	rel, err := filepath.Rel(filepath.Dir(dst), source)
	if err != nil {
		return source
	}
	return rel
}

func isNotEmpty(err error) bool { return errors.Is(err, syscall.ENOTEMPTY) }

// onlyOwnedLinks reports whether dir holds links engine-sync owns and nothing
// else: the shape of a directory an earlier build wrote and a foreign one lacks.
func onlyOwnedLinks(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) == 0 {
		return false
	}
	for _, entry := range entries {
		if entry.Type()&os.ModeSymlink == 0 {
			return false
		}
		if owned, err := reconciler.Claimable(filepath.Join(dir, entry.Name()), nil); err != nil || !owned {
			return false
		}
	}
	return true
}
