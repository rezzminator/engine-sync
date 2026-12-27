package config

import "maps"

// PluginAgents maps every id of a machine.plugins plugin ("{plugin}:…") to its
// twin's name, by the prefix key rewrite.AgentsIn takes: a project agent names
// a plugin's agent without the project reading that plugin's records.
func (cfg Config) PluginAgents() map[string]string {
	agents := make(map[string]string, len(cfg.Machine.Plugins))
	for _, plugin := range cfg.Machine.Plugins {
		agents[plugin+":"] = plugin + "-"
	}
	return agents
}

// WithPluginCommands is roster and, for every machine.plugins plugin, the
// prefix key of its commands ("/{plugin}:…"), sigil being how the engine calls
// a command.
func (cfg Config) WithPluginCommands(roster map[string]string, sigil string) map[string]string {
	all := maps.Clone(roster)
	if all == nil {
		all = map[string]string{}
	}
	for plugin, twin := range cfg.PluginAgents() {
		all[plugin] = sigil + twin
	}
	return all
}
