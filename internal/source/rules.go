package source

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/rezzminator/engine-sync/internal/paths"
	"github.com/rezzminator/engine-sync/internal/rewrite"
	"go.yaml.in/yaml/v3"
)

// Rule is one Claude rule file, a global one or a project's.
type Rule struct {
	Path string // absolute
	Rel  string // below its rules directory, slash-separated
	// Scope is the rule's `paths:` globs; nil for an always-on rule.
	Scope []string
	// VisibleTo reports a `visible-to:` key: it narrows the
	// rule's loops on Claude Code only.
	VisibleTo bool
	// OMP is the `omp: true` by which a machine-global rule asks to reach omp.
	OMP bool
	// Label names the rule in the compiled text where its directory's label
	// and Rel do not; "" otherwise.
	Label string
	// Unhooked is a rule no rule hook reads: a path-scoped one stays a
	// pointer, naming ReadAt, on every engine.
	Unhooked bool
	ReadAt   string
	// Include and Exclude are the `visible-to:` loop names; both nil reach
	// every loop, as a value that is no such mapping does.
	Include, Exclude []string
	Body             string
	// ParseErr is a header that does not parse: the rule is reported, never
	// compiled.
	ParseErr error
	// ReadErr is a rule that cannot be read: reported and skipped like
	// ParseErr, its siblings still loaded.
	ReadErr error
}

// Rules reads every rule below dir through read, in sorted relative-path
// order. An absent dir holds no rules; a directory that cannot be read is an
// error, never an empty set; a rule that cannot be read carries its ReadErr.
func Rules(dir string, read func(string) ([]byte, error)) ([]Rule, error) {
	rels, err := ruleFiles(dir)
	if err != nil {
		return nil, err
	}
	rules := make([]Rule, 0, len(rels))
	for _, rel := range rels {
		rules = append(rules, loadRule(filepath.Join(dir, rel), filepath.ToSlash(rel), read))
	}
	return rules, nil
}

// PluginRules are the listed plugins' rules in the list's order, then by file
// name, each labelled "{plugin}/rules/{file}". A plugin no config dir
// resolves has none, as it has no twins; the agents step warns of it. One that
// could not be looked up and no dir resolves is an error, never "none". An
// absent rules folder holds no rules; one that is there and cannot be listed
// is an error, never an empty set.
func PluginRules(names, configDirs []string) ([]Rule, error) {
	resolved, failed, _ := ResolvePlugins(names, configDirs)
	for _, failure := range failed {
		if !slices.ContainsFunc(resolved, func(p Plugin) bool { return p.Name == failure.Plugin }) {
			return nil, errors.New(failure.Problem)
		}
	}
	var rules []Rule
	for _, plugin := range resolved {
		dir := filepath.Join(plugin.Root, "rules")
		if _, err := os.Lstat(dir); errors.Is(err, fs.ErrNotExist) {
			continue
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			return nil, fmt.Errorf("plugin %s: read rules %s: %w", plugin.Name, dir, err)
		}
		for _, entry := range entries {
			if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".md") {
				rule := loadRule(filepath.Join(dir, entry.Name()), entry.Name(), paths.ReadRegular)
				rule.Label = plugin.Name + "/rules/" + rule.Rel
				rule.Body = rewrite.PluginRootIn(rule.Body, plugin.Root)
				rules = append(rules, rule)
			}
		}
	}
	return rules, nil
}

// ReadRule reads the one rule file at path; one that cannot be read or parsed
// is an error.
func ReadRule(path string) (Rule, error) {
	rule := loadRule(path, filepath.Base(path), paths.ReadRegular)
	return rule, errors.Join(rule.ReadErr, rule.ParseErr)
}

func loadRule(path, rel string, read func(string) ([]byte, error)) Rule {
	rule := Rule{Path: path, Rel: rel}
	raw, err := read(path)
	if err != nil {
		rule.ReadErr = err
		return rule
	}
	front, body, err := Parse(string(raw))
	if err != nil {
		rule.ParseErr = err
		return rule
	}
	rule.Body = body
	rule.Scope = scopeGlobs(MapValue(front.Node, "paths"))
	if omp := MapValue(front.Node, "omp"); omp != nil {
		rule.OMP = omp.Tag == "!!bool" && strings.EqualFold(omp.Value, "true")
	}
	if visibleTo := MapValue(front.Node, "visible-to"); visibleTo != nil && visibleTo.Tag != "!!null" {
		rule.VisibleTo = true
		rule.Include, rule.Exclude = loopNames(visibleTo)
	}
	return rule
}

// loopNames is a `visible-to:` mapping's two lists; a value of another shape
// narrows nothing.
func loopNames(value *yaml.Node) (include, exclude []string) {
	var names struct {
		Include []string `yaml:"include"`
		Exclude []string `yaml:"exclude"`
	}
	if value.Decode(&names) != nil {
		return nil, nil
	}
	return names.Include, names.Exclude
}

// Reaches reports whether `visible-to:` lets the rule reach loop, `main` or an
// agent type with `*` matching any run; an unnamed loop gets every rule.
// dashed is an engine whose agent names spell a plugin agent's `:` as `-`.
func (r Rule) Reaches(loop string, dashed bool) bool {
	if loop == "" {
		return true
	}
	named := func(pattern string) bool {
		if dashed {
			pattern, loop = strings.ReplaceAll(pattern, ":", "-"), strings.ReplaceAll(loop, ":", "-")
		}
		ok, err := path.Match(pattern, loop)
		return ok && err == nil
	}
	return (r.Include == nil || slices.ContainsFunc(r.Include, named)) && !slices.ContainsFunc(r.Exclude, named)
}

// scopeGlobs is a `paths:` value, a list or one scalar, as its globs; nil
// when it names no path.
func scopeGlobs(value *yaml.Node) []string {
	if value == nil || value.Tag == "!!null" || (len(value.Content) == 0 && strings.TrimSpace(value.Value) == "") {
		return nil
	}
	if value.Kind != yaml.SequenceNode {
		return []string{value.Value}
	}
	globs := make([]string, 0, len(value.Content))
	for _, item := range value.Content {
		globs = append(globs, item.Value)
	}
	return globs
}

// ruleFiles lists every .md below dir, following links, as sorted relative
// paths; an absent dir has none. A dangling link that is not a .md names no
// rule and is passed over; a .md that cannot be inspected is listed, for its
// read to name it; any other failure is an error.
func ruleFiles(dir string) ([]string, error) {
	if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, fmt.Errorf("inspect rules %s: %w", dir, err)
	}
	var rels []string
	visited := map[string]bool{}
	var walk func(current, relative string) error
	walk = func(current, relative string) error {
		resolved, err := filepath.EvalSymlinks(current)
		if err != nil {
			return fmt.Errorf("resolve rules %s: %w", current, err)
		}
		if visited[resolved] {
			return nil // a cycle: the directory is already being listed
		}
		visited[resolved] = true
		defer delete(visited, resolved)
		entries, err := os.ReadDir(current)
		if err != nil {
			return fmt.Errorf("read rules %s: %w", current, err)
		}
		for _, entry := range entries {
			path, rel := filepath.Join(current, entry.Name()), filepath.Join(relative, entry.Name())
			isRule := strings.HasSuffix(entry.Name(), ".md")
			if !isRule && !entry.IsDir() && entry.Type()&fs.ModeSymlink == 0 {
				continue
			}
			info, err := os.Stat(path)
			if !isRule && errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if isRule && err != nil {
				rels = append(rels, rel)
				continue
			}
			if err != nil {
				return fmt.Errorf("inspect rule %s: %w", path, err)
			}
			if info.IsDir() {
				if err := walk(path, rel); err != nil {
					return err
				}
			} else if isRule {
				rels = append(rels, rel)
			}
		}
		return nil
	}
	if err := walk(dir, ""); err != nil {
		return nil, err
	}
	sort.Slice(rels, func(i, j int) bool { return filepath.ToSlash(rels[i]) < filepath.ToSlash(rels[j]) })
	return rels, nil
}
