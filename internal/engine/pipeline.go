package engine

import (
	"github.com/rezzminator/engine-sync/internal/artifact"
	"github.com/rezzminator/engine-sync/internal/config"
	"github.com/rezzminator/engine-sync/internal/diag"
	"github.com/rezzminator/engine-sync/internal/reconcile"
	"github.com/rezzminator/engine-sync/internal/source"
	"path/filepath"
	"strings"
)

// Execute runs every target and scope through the same artifact and diagnostic stages.
func Execute(p source.Project, cfg config.Config, mode reconcile.Mode,
	render func(source.Project, config.Config) ([]artifact.Artifact, []diag.Diagnostic),
	roots func(source.Project, config.Config) []artifact.Root,
	validate func([]artifact.Artifact) []diag.Diagnostic) (reconcile.Result, bool) {
	return ExecuteAdopting(p, cfg, mode, "", render, roots, validate)
}

// ExecuteAdopting is Execute with the project's --adopt: a non-empty adoptDir
// moves an unowned regular file at a whole-file output's path there.
func ExecuteAdopting(p source.Project, cfg config.Config, mode reconcile.Mode, adoptDir string,
	render func(source.Project, config.Config) ([]artifact.Artifact, []diag.Diagnostic),
	roots func(source.Project, config.Config) []artifact.Root,
	validate func([]artifact.Artifact) []diag.Diagnostic) (reconcile.Result, bool) {
	artifacts, diagnostics := render(p, cfg)
	result := reconcile.Result{}
	diagnostics = append(diagnostics, validate(artifacts)...)
	rendered := map[string]bool{}
	for _, a := range artifacts {
		rendered[a.Path] = true
	}
	// A problem naming one output refuses that output, kept in place (one the
	// render already kept stays kept).
	// Any other problem may have spoiled outputs it does not name (a config
	// rendered without its MCP servers, a source whose twin now looks
	// orphaned), so it stops a build.
	refused, stop := map[string]bool{}, false
	named := map[string]bool{}
	for _, d := range diagnostics {
		// The source loader and the target reading the same file name one
		// problem in the same words: it is one line.
		if named[d.Message] {
			continue
		}
		named[d.Message] = true
		if d.State == reconcile.Dangling {
			result.Dangling = append(result.Dangling, d.Message)
		}
		if d.Severity == diag.Warning && (mode == reconcile.Build || d.State == "") {
			message := d.Message
			if d.State == reconcile.Invalid {
				message = "SKIP " + message
			}
			result.Warnings = append(result.Warnings, message)
		} else {
			message := d.Message
			if d.Remedy != "" {
				message += " — " + d.Remedy
			}
			result.Problems = append(result.Problems, message)
			if d.Severity != diag.Warning && rendered[d.Path] {
				refused[d.Path] = true
			} else {
				stop = true
			}
		}
	}
	if mode == reconcile.Build && stop {
		return result, false
	}
	for i, a := range artifacts {
		if refused[a.Path] && a.Kept == nil {
			artifacts[i].Kept = &artifact.SourceLink{Path: a.Source}
		}
	}
	managed := roots(p, cfg)
	for i := range managed {
		if managed[i].Boundary != "" {
			continue
		}
		managed[i].Boundary = p.Root
		if p.Scope == source.MachineScope || !pathWithin(p.Root, managed[i].Path) {
			managed[i].Boundary = p.Home
			for _, base := range append(append([]string{}, p.CodexHomes...), p.ClaudeConfigDirs...) {
				if pathWithin(base, managed[i].Path) {
					managed[i].Boundary = base
					break
				}
			}
		}
	}
	var reconciled reconcile.Result
	if adoptDir == "" {
		reconciled = reconcile.Run(artifacts, mode, managed)
	} else {
		var err error
		if reconciled, err = reconcile.RunAdopting(artifacts, mode, managed, p.Root, adoptDir); err != nil {
			result.Problems = append(result.Problems, err.Error())
			return result, false
		}
	}
	result.Warnings = append(result.Warnings, reconciled.Warnings...)
	result.Problems = append(result.Problems, reconciled.Problems...)
	result.Rebuildable = reconciled.Rebuildable
	result.Wrote, result.Unchanged, result.Deleted = reconciled.Wrote, reconciled.Unchanged, reconciled.Deleted
	result.Actions = reconciled.Actions
	if mode != reconcile.Build {
		existing, problems := reconcile.Inspect(managed, artifacts)
		result.Problems = append(result.Problems, problems...)
		for _, d := range validate(existing) {
			if d.Severity == diag.Warning {
				result.Warnings = append(result.Warnings, d.Message)
			} else {
				result.Problems = append(result.Problems, d.Message)
			}
		}
	}
	return result, len(result.Problems) == 0
}

func pathWithin(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
