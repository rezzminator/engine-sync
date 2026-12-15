package config

import "testing"

func TestOrientationFile(t *testing.T) {
	for _, row := range []struct {
		orientation, file string
		compiled          bool
	}{
		{Default().Orientation, "AGENTS.md", true},
		{OrientationNative, "CLAUDE.md", false},
		{OrientationCompiled, "AGENTS.md", true},
	} {
		cfg := Default()
		cfg.Orientation = row.orientation
		if got := cfg.OrientationFile(); got != row.file || cfg.CompiledOrientation() != row.compiled {
			t.Errorf("orientation %q: file %q compiled %v, want %q %v", row.orientation, got, cfg.CompiledOrientation(), row.file, row.compiled)
		}
	}
}
