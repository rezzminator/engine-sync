package source

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"

	"github.com/rezzminator/engine-sync/internal/paths"
)

// SkillEngines reads the engines block of the SKILL.md inside skillDir. A skill
// without a SKILL.md or without a header has none; a file that cannot be read
// or whose header does not parse is an error, never read as "no block".
func SkillEngines(skillDir string) (Engines, error) {
	path := filepath.Join(skillDir, "SKILL.md")
	// The bounded regular-file read every source file takes: a FIFO never blocks a build.
	raw, err := paths.ReadRegular(path)
	if errors.Is(err, fs.ErrNotExist) {
		return Engines{}, nil
	}
	if err != nil {
		return Engines{}, fmt.Errorf("read %s: %w", path, err)
	}
	front, _, err := Parse(string(raw))
	if err != nil {
		return Engines{}, fmt.Errorf("parse %s: %w", path, err)
	}
	return front.Engines, nil
}
