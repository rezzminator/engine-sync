package opencode

import (
	"errors"
	"fmt"
	"github.com/rezzminator/engine-sync/internal/artifact"
	"github.com/rezzminator/engine-sync/internal/config"
	"github.com/rezzminator/engine-sync/internal/paths"
	"github.com/rezzminator/engine-sync/internal/rewrite"
	claudesource "github.com/rezzminator/engine-sync/internal/source"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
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

// skillRoot is one skills folder: Label credits it in a twin's marker, and
// Unread marks a folder OpenCode does not load skills from by itself.
type skillRoot struct {
	Dir, Label string
	Unread     bool
}

// machineSkillRoots labels the served config dirs' skills folders, the one
// OpenCode reads itself first, so that it wins a name two of them carry.
func machineSkillRoots(home string, dirs []string) []skillRoot {
	read := filepath.Join(home, ".claude", "skills")
	var roots []skillRoot
	for _, dir := range dirs {
		label := filepath.ToSlash(dir)
		if rel, err := filepath.Rel(home, dir); err == nil && filepath.IsLocal(rel) {
			label = "$HOME/" + filepath.ToSlash(rel)
		}
		root := skillRoot{Dir: dir, Label: label, Unread: dir != read}
		if root.Unread {
			roots = append(roots, root)
		} else {
			roots = slices.Insert(roots, 0, root)
		}
	}
	return roots
}

// skillTwins is what one scope's twins are written with. Taken holds the folded
// names commands already have; OwnDirs are command folders whose unmarked files
// are the user's and hold their names. SharedDir is the global twin folder a
// project scope overrides: its command and plugin mirrors hold their names.
type skillTwins struct {
	Output, ManagedBy string
	Taken             map[string]bool
	OwnDirs           []string
	SharedDir         string
	Roster            map[string]string
	Rewrites          []config.Rewrite
	Model             *claudesource.Project
	Add               func(artifact.Artifact)
	Problem, Warn     func(string, ...any)
	Dangling          func(string, error)
}

// commandTwinNames is the names the artifacts written into dir hold.
func commandTwinNames(outputs []artifact.Artifact, dir string) map[string]bool {
	names := map[string]bool{}
	for _, a := range outputs {
		if filepath.Dir(a.Path) == dir {
			names[paths.FoldName(strings.TrimSuffix(filepath.Base(a.Path), ".md"))] = true
		}
	}
	return names
}

// compile writes one thin command per user-invocable skill: OpenCode's slash
// menu lists commands, never skills. The body names the skill and copies
// nothing of it, so it cannot drift and relative files still resolve.
func (s skillTwins) compile(roots []skillRoot) {
	// An unlisted root is an error: its twins must not read as retired skills.
	report := openCodeReporter(s.Problem, s.Dangling)
	written := map[string]string{}
	for _, root := range roots {
		for _, entry := range s.Model.SkillsIn(root.Dir, report) {
			// synced/ and dot folders (.trash/) are Claude's own trees.
			if entry.Rel == "synced" || strings.HasPrefix(entry.Rel, ".") {
				continue
			}
			if entry.Target != "" {
				s.keep(root, entry, artifact.SourceLink{Path: entry.Path, Target: entry.Target})
				continue
			}
			s.twin(root, entry, written)
		}
	}
}

// skillSource is what a twin's marker credits.
func skillSource(root skillRoot, entry claudesource.Entry) string {
	return root.Label + "/" + entry.Rel + "/SKILL.md"
}

// keep reserves the installed twins of a skill that cannot be read now. They are
// found by their marker: a twin is named by `name:`, not by the skill's folder.
func (s skillTwins) keep(root skillRoot, entry claudesource.Entry, link artifact.SourceLink) {
	items, err := os.ReadDir(s.Output)
	if errors.Is(err, fs.ErrNotExist) {
		return
	}
	if err != nil {
		s.Problem("read %s: %v", s.Output, err)
		return
	}
	marker := artifact.Marker(artifact.YAMLFront, skillSource(root, entry))
	for _, item := range items {
		if item.IsDir() || filepath.Ext(item.Name()) != ".md" {
			continue
		}
		path := filepath.Join(s.Output, item.Name())
		header, err := paths.ReadHeader(path)
		if err != nil {
			s.Warn("skill %s: cannot read %s: %v", entry.Rel, path, err)
			continue
		}
		if strings.Contains(string(header), marker+"\n") {
			s.Add(artifact.Artifact{Path: path, Kept: &link})
		}
	}
}

// holder is the file that already has name, and why it wins; empty when free.
func (s skillTwins) holder(name string) (string, error) {
	for _, dir := range s.OwnDirs {
		own := filepath.Join(dir, name+".md")
		header, err := paths.ReadHeader(own)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", fmt.Errorf("cannot read %s: %w", own, err)
		}
		if !artifact.Claims(string(header)) {
			return "your command file " + own, nil
		}
	}
	if s.SharedDir == "" {
		return "", nil
	}
	shared := filepath.Join(s.SharedDir, name+".md")
	header, err := paths.ReadHeader(shared)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("cannot read %s: %w", shared, err)
	}
	for _, credit := range []string{"plugin:", "$HOME/.claude/commands/"} {
		if strings.Contains(string(header), artifact.Prefix+credit) {
			return "the global command " + shared, nil
		}
	}
	return "", nil
}

func (s skillTwins) twin(root skillRoot, entry claudesource.Entry, written map[string]string) {
	file := filepath.Join(entry.Path, "SKILL.md")
	front, _, err := s.Model.Frontmatter(file)
	if errors.Is(err, fs.ErrNotExist) {
		return // a directory with no SKILL.md is no skill
	}
	if err != nil {
		s.Warn("skill %s: %s; its installed twin is kept", entry.Rel, claudesource.DescribeParseError(file, err))
		s.keep(root, entry, artifact.SourceLink{Path: file})
		return
	}
	if strings.EqualFold(front.Fields["user-invocable"], "false") || front.Engines.OpenCodeOff() {
		return
	}
	name, unnamed := strings.TrimSpace(front.Fields["name"]), false
	if name == "" {
		name, unnamed = entry.Rel, true
	}
	if err := paths.ValidateName(name); err != nil || strings.ContainsFunc(name, func(r rune) bool { return unicode.IsSpace(r) || r == '`' }) {
		s.Warn("%s: skill name %q cannot be a command name; no twin", file, name)
		return
	}
	key := paths.FoldName(name)
	if s.Taken[key] {
		s.Warn("skill %s: a command holds that name; no twin for %s", name, file)
		return
	}
	held, err := s.holder(name)
	if err != nil {
		s.Warn("skill %s: %v; no twin", name, err)
		return
	}
	if held != "" {
		s.Warn("skill %s: %s holds that name; no twin", name, held)
		return
	}
	// One skill reached through two config dirs is one skill.
	real, err := filepath.EvalSymlinks(file)
	if err != nil {
		s.Warn("resolve %s: %v", file, err)
		real = file
	}
	if prior, ok := written[key]; ok {
		if prior != real {
			s.Warn("skill %s: %s and %s carry that name; the twin is the first's", name, prior, real)
		}
		return
	}
	written[key] = real
	description := strings.TrimSpace(front.Fields["description"])
	if description == "" {
		description = "Run the " + name + " skill."
	}
	chain := append(rewrite.Builtins(), rewrite.Configured(s.Rewrites)...)
	description = chain.Apply(description, rewrite.Context{Engine: "opencode", Kind: "command", Source: file, Roster: s.Roster, Agents: s.Model.AgentRoster})
	load := "Load the skill `" + name + "` with the skill tool and follow it."
	if root.Unread || unnamed {
		load += " If the skill tool does not list it, read `" + file + "` and follow that file."
	}
	content := artifact.WithManagedBy("---\n"+artifact.Marker(artifact.YAMLFront, skillSource(root, entry))+
		"\ndescription: "+quoteOpenCodeYAML(description)+"\n---\n"+load+"\n\nRequest: $ARGUMENTS\n", s.ManagedBy)
	s.Add(artifact.Artifact{Path: filepath.Join(s.Output, name+".md"), Content: []byte(content), Source: file, Syntax: artifact.YAMLFront})
}
