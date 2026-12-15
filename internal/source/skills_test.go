package source_test

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/rezzminator/engine-sync/internal/source"
	"github.com/rezzminator/engine-sync/internal/testjail"
)

// SkillEngines reads only the engines block: a skill without a SKILL.md or a
// header has none, `engines.{engine}: false` turns that engine off, and an
// unparseable header is an error, never "no block".
func TestSkillEngines(t *testing.T) {
	cases := []struct {
		name              string
		skill             *string
		fifo              bool
		codexOff, openOff bool
		wantErr           bool
	}{
		{name: "no SKILL.md"},
		{name: "no header", skill: ptr("# Skill\n\nbody\n")},
		{name: "codex off", skill: ptr("---\nname: s\nengines:\n  codex: false\n---\n\nbody\n"), codexOff: true},
		{name: "opencode off", skill: ptr("---\nname: s\nengines:\n  opencode: false\n---\n\nbody\n"), openOff: true},
		{name: "unparseable header", skill: ptr("---\nname: s\nbody without a closing fence\n"), wantErr: true},
		// A SKILL.md that is a FIFO is refused, never read until a writer comes.
		{name: "fifo", fifo: true, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := testjail.Scratch(t)
			if tc.fifo {
				if err := syscall.Mkfifo(filepath.Join(dir, "SKILL.md"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if tc.skill != nil {
				if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(*tc.skill), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			engines, err := source.SkillEngines(dir)
			if (err != nil) != tc.wantErr {
				t.Fatalf("SkillEngines(%s) error = %v, want error %v", dir, err, tc.wantErr)
			}
			if engines.CodexOff() != tc.codexOff || engines.OpenCodeOff() != tc.openOff {
				t.Fatalf("SkillEngines(%s) codexOff=%v openCodeOff=%v, want %v %v", dir, engines.CodexOff(), engines.OpenCodeOff(), tc.codexOff, tc.openOff)
			}
		})
	}
}

func ptr(s string) *string { return &s }
