package config

// Orientation values: compiled, the default, writes AGENTS.md from CLAUDE.md,
// its rules and codex.rootAdapter; native, the opt-in, has Codex read each
// project's CLAUDE.md through project_doc_fallback_filenames and writes no AGENTS.md.
const (
	OrientationNative   = "native"
	OrientationCompiled = "compiled"
)

// CompiledOrientation is the one test every door asks: true when the
// project's AGENTS.md is compiled, false when Codex reads CLAUDE.md natively.
func (c Config) CompiledOrientation() bool { return c.Orientation == OrientationCompiled }

// OrientationFile is the project file Codex and OpenCode read first: the
// name generated text points a role at.
func (c Config) OrientationFile() string {
	if c.CompiledOrientation() {
		return "AGENTS.md"
	}
	return "CLAUDE.md"
}
