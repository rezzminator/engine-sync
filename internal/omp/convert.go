package omp

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/rezzminator/engine-sync/internal/artifact"
	"github.com/rezzminator/engine-sync/internal/paths"
	"github.com/rezzminator/engine-sync/internal/source"
)

// What engine-sync knows about omp: its built-in tools, thinking levels and
// models, each with what Claude Code calls it.
var (
	claudeTools = map[string]string{
		"read": "Read", "write": "Write", "edit": "Edit", "grep": "Grep", "glob": "Glob",
		"bash": "Bash", "web_search": "WebSearch", "task": "Agent",
	}
	claudeEfforts = map[string]string{
		"minimal": "low", "low": "low", "medium": "medium", "high": "high", "xhigh": "xhigh", "max": "max",
	}
	claudeModels = []string{"sonnet", "opus", "haiku"}
	agentKeys    = []string{"name", "description", "tools", "spawns", "model", "thinking-level", "hidden"}
)

// spawnField finds the agent field of a spawn, `agent: "name"`.
var spawnField = regexp.MustCompile("(^|[^A-Za-z0-9_-])agent([\"']?\\s*[:=]\\s*[\"'`])([A-Za-z0-9][A-Za-z0-9_:-]*)([\"'`])")

// agent is one omp agent file, its tools, model and effort already Claude's.
type agent struct {
	name, description, body, model, effort string
	// tools is nil when the file lists none: omp and Claude Code then give all.
	tools, spawns []string
	hidden        bool
}

// claudeHeader is the frontmatter written, in this key order.
type claudeHeader struct {
	Name        string      `yaml:"name"`
	Description string      `yaml:"description"`
	Visibility  *visibility `yaml:"visibility,omitempty"`
	Tools       string      `yaml:"tools,omitempty"`
	Model       string      `yaml:"model,omitempty"`
	Effort      string      `yaml:"effort,omitempty"`
}

type visibility struct {
	VisibleTo struct {
		Include []string `yaml:"include"`
	} `yaml:"visible-to"`
}

// loadAgents reads the *.md files directly in dir, README.md aside, in name
// order. Every file that cannot be converted is named in the one error.
func loadAgents(dir string) ([]*agent, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("source: %w", err)
	}
	var agents []*agent
	var problems []error
	for _, entry := range entries {
		if filepath.Ext(entry.Name()) != ".md" || entry.Name() == "README.md" {
			continue
		}
		a, err := loadAgent(filepath.Join(dir, entry.Name()))
		if err != nil {
			problems = append(problems, err)
			continue
		}
		agents = append(agents, a)
	}
	if len(problems) > 0 {
		return nil, errors.Join(problems...)
	}
	if len(agents) == 0 {
		return nil, fmt.Errorf("source %s: no agents (*.md) in it", dir)
	}
	return agents, nil
}

func loadAgent(file string) (*agent, error) {
	raw, err := paths.ReadRegular(file)
	if err != nil {
		return nil, err
	}
	front, body, err := source.Parse(string(raw))
	if err != nil {
		return nil, errors.New(source.DescribeParseError(file, err))
	}
	a := &agent{body: body}
	if err := a.readKeys(front, strings.TrimSuffix(filepath.Base(file), ".md")); err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	return a, nil
}

func (a *agent) readKeys(front source.Frontmatter, base string) error {
	if front.Node == nil {
		return errors.New("no frontmatter")
	}
	seen := map[string]bool{}
	for i := 0; i+1 < len(front.Node.Content); i += 2 {
		key := front.Node.Content[i].Value
		if !slices.Contains(agentKeys, key) {
			return fmt.Errorf("unknown key %q (known: %s)", key, strings.Join(agentKeys, ", "))
		}
		if seen[key] {
			return fmt.Errorf("duplicate key %q", key)
		}
		seen[key] = true
		if _, ok := front.Fields[key]; !ok {
			return fmt.Errorf("%s must be a text or a list", key)
		}
	}
	a.name, a.description = front.Fields["name"], front.Fields["description"]
	if a.name != base || !kebabName.MatchString(base) {
		return fmt.Errorf("name must be the kebab-case file name %q, got %q", base, a.name)
	}
	if strings.TrimSpace(a.description) == "" {
		return errors.New("description is missing")
	}
	a.spawns = commaList(front.Fields["spawns"])
	if seen["tools"] {
		for _, tool := range commaList(front.Fields["tools"]) {
			mapped, ok := claudeTools[tool]
			if !ok {
				return fmt.Errorf("unknown tool %q", tool)
			}
			a.tools = append(a.tools, mapped)
		}
		if a.tools == nil {
			return errors.New("tools is empty; leave it out for every tool")
		}
	}
	if seen["model"] {
		if a.model = front.Fields["model"]; !slices.Contains(claudeModels, a.model) {
			return fmt.Errorf("unknown model %q (known: %s)", a.model, strings.Join(claudeModels, ", "))
		}
	}
	if seen["thinking-level"] {
		level := front.Fields["thinking-level"]
		if a.effort = claudeEfforts[level]; a.effort == "" {
			return fmt.Errorf("unknown thinking-level %q", level)
		}
	}
	if hidden := source.MapValue(front.Node, "hidden"); hidden != nil {
		if err := hidden.Decode(&a.hidden); err != nil || hidden.Tag != "!!bool" {
			return fmt.Errorf("hidden must be true or false, got %q", hidden.Value)
		}
	}
	return nil
}

func commaList(text string) []string {
	var items []string
	for _, item := range strings.Split(text, ",") {
		if item = strings.TrimSpace(item); item != "" {
			items = append(items, item)
		}
	}
	return items
}

// convertAgents renders each agent's Claude Code file by file name. sourceDir
// is the slash path from the repository root that the markers name.
func convertAgents(agents []*agent, m agentMap, sourceDir string) (map[string][]byte, error) {
	if err := m.replaceText(agents); err != nil {
		return nil, err
	}
	var names []source.AgentRename
	for _, a := range agents {
		names = append(names, source.AgentRename{From: a.name, To: m.Plugin + ":" + a.name})
	}
	files := map[string][]byte{}
	var problems []error
	for _, a := range agents {
		content, err := a.render(agents, m, names, path.Join(sourceDir, a.name+".md"))
		if err != nil {
			problems = append(problems, fmt.Errorf("%s.md: %w", a.name, err))
			continue
		}
		files[a.name+".md"] = content
	}
	return files, errors.Join(problems...)
}

// replaceText applies the map's text entries in order. An entry that names an
// agent the folder lacks, or that matches in none of its agents, no longer
// fits the source.
func (m agentMap) replaceText(agents []*agent) error {
	var problems []error
	for i, entry := range m.Text {
		for _, name := range entry.Agents {
			if !slices.ContainsFunc(agents, func(a *agent) bool { return a.name == name }) {
				problems = append(problems, fmt.Errorf("map text[%d]: no agent %q in the source", i, name))
			}
		}
		matched := false
		for _, a := range agents {
			if entry.Agents != nil && !slices.Contains(entry.Agents, a.name) {
				continue
			}
			matched = matched || strings.Contains(a.description, entry.From) || strings.Contains(a.body, entry.From)
			a.description = strings.ReplaceAll(a.description, entry.From, *entry.To)
			a.body = strings.ReplaceAll(a.body, entry.From, *entry.To)
		}
		if !matched {
			problems = append(problems, fmt.Errorf("map text[%d]: %q matches in none of its agents", i, entry.From))
		}
	}
	return errors.Join(problems...)
}

func (a *agent) render(agents []*agent, m agentMap, names []source.AgentRename, markerSource string) ([]byte, error) {
	header := claudeHeader{Name: a.name, Model: a.model, Effort: a.effort}
	var err error
	if header.Description, err = a.claudeText(a.description, names); err != nil {
		return nil, err
	}
	body, err := a.claudeText(a.body, names)
	if err != nil {
		return nil, err
	}
	if a.tools != nil {
		tools := slices.Clone(a.tools)
		if a.spawns != nil {
			tools = append(tools, claudeTools["task"])
		}
		var unique []string
		for _, tool := range append(tools, m.Tools...) {
			if !slices.Contains(unique, tool) {
				unique = append(unique, tool)
			}
		}
		header.Tools = strings.Join(unique, ", ")
	}
	if a.hidden {
		header.Visibility = &visibility{}
		include := &header.Visibility.VisibleTo.Include
		for _, other := range agents { // in name order
			if slices.Contains(other.spawns, a.name) {
				*include = append(*include, m.Plugin+":"+other.name)
			}
		}
		if *include == nil {
			return nil, errors.New("hidden, but no agent of the source names it in spawns")
		}
	}
	var front bytes.Buffer
	encoder := yaml.NewEncoder(&front)
	encoder.SetIndent(2)
	if err := errors.Join(encoder.Encode(header), encoder.Close()); err != nil {
		return nil, fmt.Errorf("render frontmatter: %w", err)
	}
	return []byte("---\n" + artifact.OmpClaudeMarker(markerSource) + "\n" + front.String() + "---\n" + body), nil
}

// claudeText writes a spawn's agent field as Claude Code's subagent_type and
// every name in names in full. A field left naming an agent a may spawn, but
// the folder lacks, would name nothing in Claude Code.
func (a *agent) claudeText(text string, names []source.AgentRename) (string, error) {
	var lost []string
	text = spawnField.ReplaceAllStringFunc(text, func(field string) string {
		part := spawnField.FindStringSubmatch(field)
		if slices.ContainsFunc(names, func(r source.AgentRename) bool { return r.From == part[3] || r.To == part[3] }) {
			return part[1] + "subagent_type" + part[2] + part[3] + part[4]
		}
		if slices.Contains(a.spawns, part[3]) || slices.Contains(a.spawns, "*") {
			lost = append(lost, part[3])
		}
		return field
	})
	if lost != nil {
		return "", fmt.Errorf("spawns %s, which the source does not hold; replace the text through the map", strings.Join(lost, ", "))
	}
	text, _ = source.RenameAgents(text, names)
	return text, nil
}
