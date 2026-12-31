package omp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/rezzminator/engine-sync/internal/config"
	"github.com/rezzminator/engine-sync/internal/paths"
)

// kebabName is the shape of a plugin name and of an agent name.
var kebabName = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// agentMap is the map file (docs/omp-map.schema.json): what the repository
// holding the agents knows and engine-sync does not.
type agentMap struct {
	Version int `json:"version"`
	// Plugin is the Claude plugin that ships the agents.
	Plugin string `json:"plugin"`
	// Tools are the Claude tools every agent gets beside its own list's.
	Tools []string  `json:"tools"`
	Text  []mapText `json:"text"`
}

// mapText is one literal replacement in the description and body of Agents,
// or of every agent when absent.
type mapText struct {
	From   string   `json:"from"`
	To     *string  `json:"to"`
	Agents []string `json:"agents"`
}

func loadAgentMap(path string) (agentMap, error) {
	var m agentMap
	raw, err := paths.ReadRegular(path)
	if err != nil {
		return m, fmt.Errorf("map: %w", err)
	}
	err = config.UniqueJSON(raw)
	if err == nil {
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.DisallowUnknownFields()
		err = decoder.Decode(&m)
	}
	if err == nil {
		err = m.validate()
	}
	if err != nil {
		return m, fmt.Errorf("map %s: %w", path, err)
	}
	return m, nil
}

func (m agentMap) validate() error {
	if m.Version != 1 {
		return fmt.Errorf("version must be 1, got %d", m.Version)
	}
	if !kebabName.MatchString(m.Plugin) {
		return fmt.Errorf("plugin must be a kebab-case name, got %q", m.Plugin)
	}
	for _, tool := range m.Tools {
		if tool == "" || strings.TrimSpace(tool) != tool || strings.Contains(tool, ",") {
			return fmt.Errorf("tools: %q is not one tool name", tool)
		}
	}
	for i, entry := range m.Text {
		switch {
		case entry.From == "":
			return fmt.Errorf("text[%d]: from is empty", i)
		case entry.To == nil:
			return fmt.Errorf("text[%d]: to is missing", i)
		case entry.Agents != nil && len(entry.Agents) == 0:
			return fmt.Errorf("text[%d]: agents is empty; leave it out for every agent", i)
		}
	}
	return nil
}
