package config

import (
	"fmt"
	"github.com/rezzminator/engine-sync/internal/paths"
	"github.com/rezzminator/engine-sync/internal/pluginlog"
	"github.com/rezzminator/engine-sync/internal/runlog"
	"io"
	"path/filepath"
)

type CachedResult struct {
	Config *Config
	Err    error
}

// ResolveCached resolves one policy once per run; level is its notice rows'
// level ("" = warning): a hook firing every turn logs its notices at debug.
func ResolveCached(root, home string, get paths.Env, policies map[string]CachedResult, notices map[string]bool, level string, stderr io.Writer) (*Config, error) {
	if level == "" {
		level = "warning"
	}
	if notices == nil {
		notices = map[string]bool{}
	}
	key := home + "\x00" + root
	if result, found := policies[key]; found {
		return result.Config, result.Err
	}
	cfg, err := Resolve(root, home, get)
	if policies != nil {
		policies[key] = CachedResult{Config: &cfg, Err: err}
	}
	if err != nil {
		return nil, err
	}
	for _, notice := range cfg.Warnings {
		if !notices[notice] {
			runlog.Record(get, stderr, pluginlog.Row{Level: level, Event: "config-warning", Msg: notice, Where: "internal/config/cached.go#ResolveCached"})
			fmt.Fprintln(stderr, "engine-sync: "+notice)
			notices[notice] = true
		}
	}
	if cfg.Legacy && !notices[cfg.Source] {
		runlog.Record(get, stderr, pluginlog.Row{Level: level, Event: "config-deprecated", Msg: fmt.Sprintf("%s is deprecated; use %s", cfg.Source, filepath.Join(root, RelPath)), Where: "internal/config/cached.go#ResolveCached"})
		fmt.Fprintf(stderr, "engine-sync: %s is deprecated; use %s\n", cfg.Source, filepath.Join(root, RelPath))
		if notices != nil {
			notices[cfg.Source] = true
		}
	}
	if policies != nil {
		policies[key] = CachedResult{Config: &cfg}
	}
	return &cfg, nil
}
