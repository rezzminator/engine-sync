package opencode

import (
	"github.com/rezzminator/engine-sync/internal/artifact"
	claudesource "github.com/rezzminator/engine-sync/internal/source"
	"path/filepath"
)

// compileOpenCodeSkills emits no per-skill link: OpenCode reads the project's
// skills folder itself, and the managed .opencode/skills root retires the links
// engine-sync owned there. A skill switched off for OpenCode cannot be
// withheld from that read, so each one is named in a row.
func compileOpenCodeSkills(
	root string,
	add func(artifact.Artifact),
	problem, skip func(string, ...any),
	dangling func(string, error),
	model *claudesource.Project,
) {
	dir := filepath.Join(root, ".claude", "skills")
	for _, entry := range model.SkillsIn(dir, openCodeReporter(problem, dangling)) {
		if !entry.SkillDir {
			continue
		}
		engines, err := claudesource.SkillEngines(entry.Path)
		if err != nil {
			skip("%v; skill read by OpenCode", err)
		} else if engines.OpenCodeOff() {
			skip("skill %s is switched off for OpenCode but OpenCode reads %s itself and cannot withhold it", entry.Rel, dir)
		}
	}
}
