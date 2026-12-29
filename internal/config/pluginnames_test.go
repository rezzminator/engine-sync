package config

import (
	"reflect"
	"testing"
)

func TestPluginNamesAreThePolicysPrefixKeys(t *testing.T) {
	cfg := Default()
	own := map[string]string{"law:x": "/law-x"}
	if got := cfg.WithPluginCommands(own, "/"); !reflect.DeepEqual(got, own) || len(cfg.PluginAgents()) != 0 {
		t.Fatalf("no plugin listed: %v and %v", got, cfg.PluginAgents())
	}
	cfg.Machine.Plugins = []string{"kit"}
	if got, want := cfg.PluginAgents(), map[string]string{"kit:": "kit-"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("agents %v, want %v", got, want)
	}
	if got, want := cfg.WithPluginCommands(own, "$"), map[string]string{"law:x": "/law-x", "kit:": "$kit-"}; !reflect.DeepEqual(got, want) || len(own) != 1 {
		t.Fatalf("commands %v, want %v; own %v", got, want, own)
	}
	if got, want := cfg.WithPluginCommands(nil, "$"), map[string]string{"kit:": "$kit-"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("nil roster gives %v, want %v", got, want)
	}
}
