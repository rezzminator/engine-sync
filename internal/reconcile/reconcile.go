package reconcile

import (
	"errors"
	"fmt"
	"github.com/rezzminator/engine-sync/internal/artifact"
	"github.com/rezzminator/engine-sync/internal/atomicfile"
	"github.com/rezzminator/engine-sync/internal/paths"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

const (
	actionWrite  = "write"
	actionLink   = "link"
	actionDelete = "delete"
	actionChmod  = "chmod"
)

// ActionLink is the Action kind of a planned symlink, for a caller that
// plans one itself.
const ActionLink = actionLink

func Run(outputs []artifact.Artifact, mode Mode, roots []artifact.Root, ownership ...func(string) (bool, error)) Result {
	prepared, warnings, problems := Prepare(outputs, roots)
	// Validate every managed surface even when rendering produced no outputs.
	// GC must retain the caller's full boundary, not only the root's parent.
	unsafeRoot := false
	for _, root := range roots {
		if root.ValidateOnly {
			continue
		}
		if err := safeParents(scanPath(root.Path, root.File), []artifact.Root{root}); err != nil {
			problems = append(problems, err.Error())
			unsafeRoot = true
		}
	}
	result := Result{Warnings: warnings, Problems: problems}
	outputs = prepared
	// Prepare refused each output it found a problem with; the rest are written.
	if unsafeRoot {
		return result
	}
	managed := make([]string, 0, len(roots))
	for _, root := range roots {
		if !root.ValidateOnly {
			managed = append(managed, root.Path)
		}
	}
	owns := ownsFunc(roots)
	if len(ownership) > 0 {
		owns = ownership[0]
	}
	wanted := map[string]bool{}
	real := map[string]bool{}
	for _, output := range outputs {
		if output.Kept == nil {
			real[ManagedEntry(output.Path, managed)] = true
		}
	}
	for _, output := range outputs {
		entry := ManagedEntry(output.Path, managed)
		if output.Kept != nil && real[entry] {
			continue
		}
		wanted[entry] = true
		wanted[output.Path] = true
		if output.Kept != nil {
			warning, problem := KeepArtifact(output.Path, output.Kept.Path, output.Kept.Target)
			if warning != "" && output.Kept.Reason != "" {
				warning = output.Kept.Reason + "; output kept: " + output.Path
			}
			if warning != "" {
				result.Warnings = append(result.Warnings, warning)
			}
			if problem != "" {
				result.Problems = append(result.Problems, problem)
			}
			continue
		}
		if output.Kind == artifact.Link {
			LinkArtifact(&result, output, mode, owns)
		} else {
			FileArtifact(&result, output, mode, owns)
		}
	}
	for _, root := range roots {
		if root.ValidateOnly {
			continue
		}
		Orphans(&result, root.Path, root.File, wanted, mode, owns)
	}
	return result
}

// scanPath is the path whose parents must be real directories before a
// managed root is scanned: the root's own entries for a directory, the root
// itself for a one-file root, which may be a link it never writes through.
func scanPath(root string, file bool) string {
	if file {
		return root
	}
	return filepath.Join(root, ".scan")
}

// ownsFunc is Run's default ownership test over the managed roots.
func ownsFunc(roots []artifact.Root) func(string) (bool, error) {
	return func(path string) (bool, error) {
		for _, r := range roots {
			if r.Suffix != "" && inside(r.Path, path) && !strings.HasSuffix(path, r.Suffix) {
				info, err := os.Lstat(path)
				if err != nil {
					return false, err
				}
				if !info.IsDir() {
					return false, nil
				}
			}
		}
		return Claimable(path, roots)
	}
}

func ManagedEntry(path string, managed []string) string {
	for _, root := range managed {
		rel, err := filepath.Rel(root, path)
		if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			continue
		}
		return filepath.Join(root, strings.Split(rel, string(filepath.Separator))[0])
	}
	return path
}

func LinkArtifact(result *Result, output artifact.Artifact, mode Mode, owns func(string) (bool, error)) {
	info, err := os.Lstat(output.Path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		result.Problems = append(result.Problems, unreadableProblem(output.Path, err))
		return
	}
	exists := err == nil
	if exists && info.Mode()&os.ModeSymlink != 0 {
		if link, readErr := os.Readlink(output.Path); readErr == nil && (link == output.Target || ResolveLink(output.Path, link) == filepath.Clean(output.Target)) {
			result.Unchanged++
			return
		}
	}
	if exists && output.Kind != artifact.Region {
		if refusal := claimProblem(output, owns); refusal != "" {
			result.Problems = append(result.Problems, refusal)
			return
		}
	}
	if mode != Build {
		problem := fmt.Sprintf("%s %s (want symlink → %s)", outputState(exists), output.Path, output.Target)
		result.Problems = append(result.Problems, problem)
		result.Rebuildable = append(result.Rebuildable, problem)
		result.Actions = append(result.Actions, Action{Kind: actionLink, Path: output.Path, Target: output.Target})
		return
	}
	if exists && info.IsDir() {
		removeOwned(result, output.Path, Build, owns)
		if _, e := os.Lstat(output.Path); e == nil {
			result.Problems = append(result.Problems, "CONFLICT "+output.Path+": foreign directory content preserved")
			return
		}
		if removeErr := os.Remove(output.Path); removeErr != nil && !os.IsNotExist(removeErr) {
			result.Problems = append(result.Problems, fmt.Sprintf("remove %s: %v", output.Path, removeErr))
			return
		}
	}
	if err := os.MkdirAll(filepath.Dir(output.Path), 0o755); err != nil {
		result.Problems = append(result.Problems, fmt.Sprintf("mkdir %s: %v", output.Path, err))
		return
	}
	if err := atomicfile.Symlink(output.Target, output.Path); err != nil {
		result.Problems = append(result.Problems, fmt.Sprintf("symlink %s: %v", output.Path, err))
		return
	}
	result.Actions = append(result.Actions, Action{Kind: actionLink, Path: output.Path, Target: output.Target})
	result.Wrote++
	if e := recordLink(output.Path, output.Target); e != nil {
		result.Problems = append(result.Problems, e.Error())
	}
}

// outputState names an output check would rewrite: only an absent path is
// MISSING; anything present (empty or not) is STALE.
func outputState(exists bool) string {
	if exists {
		return string(Stale)
	}
	return string(Missing)
}

func unreadableProblem(path string, err error) string {
	return fmt.Sprintf("inspect %s: %v", path, err)
}

// claimProblem is the problem that forbids touching an existing output, or
// "" when engine-sync provably owns it: by owns, or, for an output that is not
// a link, by the write receipt of the regular file there (a verbatim copy
// carries no marker).
func claimProblem(output artifact.Artifact, owns func(string) (bool, error)) string {
	claimable, err := owns(output.Path)
	if err != nil {
		return unreadableProblem(output.Path, err)
	}
	if claimable || (output.Kind != artifact.Link && stillAsWritten(output.Path)) {
		return ""
	}

	if output.Source != "" && !artifact.Claims(string(output.Content)) {
		return fmt.Sprintf("%s %s — differs from %s and engine-sync cannot prove it wrote it; preserved; move it aside before rebuilding", Conflict, output.Path, output.Source)
	}
	return fmt.Sprintf("CONFLICT %s — exists without a generated marker; not touching it", output.Path)
}

func FileArtifact(result *Result, output artifact.Artifact, mode Mode, owns func(string) (bool, error)) {
	wantMode := output.Mode
	if wantMode == 0 {
		wantMode = 0o644
	}
	info, err := os.Lstat(output.Path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		result.Problems = append(result.Problems, unreadableProblem(output.Path, err))
		return
	}
	exists := err == nil
	if !exists && output.OptionalEmpty && len(output.Content) == 0 {
		return
	}
	regular := exists && info.Mode().IsRegular()
	current := ""
	haveMode := os.FileMode(0)
	if regular {
		haveMode = info.Mode().Perm()
		if output.Kind == artifact.Region && output.Mode == 0 {
			wantMode = haveMode
		}
		raw, readErr := paths.ReadRegular(output.Path)
		if readErr != nil {
			result.Problems = append(result.Problems, unreadableProblem(output.Path, readErr))
			return
		}
		current = string(raw)
	}
	// A generated file whose content is already right but whose mode drifted
	// (an operator's chmod, a restore from a permission-lossy archive) is not
	// "Unchanged" (L3-F14) — check names it distinctly from STALE/MISSING
	// content, and build fixes it with a chmod rather than rewriting content
	// that was already correct.
	modeOnlyDrift := current == string(output.Content) && regular && haveMode != wantMode
	if current == string(output.Content) && !modeOnlyDrift {
		result.Unchanged++
		// A build vouches for a marked file already right, so the next source
		// edit's regeneration is told apart from a hand edit. An unmarked one gets
		// no receipt here: a receipt makes it engine-sync's, and matching bytes do
		// not prove it wrote them. Check and plan stay read-only.
		if mode == Build && regular && output.Kind != artifact.Region && artifact.Claims(string(output.Content)) &&
			!wroteContent(output.Path, output.Content) {
			_ = recordWrite(output.Path, output.Content)
		}
		return
	}
	if exists && output.Kind != artifact.Region {
		if refusal := claimProblem(output, owns); refusal != "" {
			result.Problems = append(result.Problems, refusal)
			return
		}
	}
	if mode != Build {
		if modeOnlyDrift {
			problem := fmt.Sprintf("%s %s (mode want %04o, have %04o)", Stale, output.Path, wantMode, haveMode)
			result.Problems = append(result.Problems, problem)
			result.Rebuildable = append(result.Rebuildable, problem)
			result.Actions = append(
				result.Actions,
				Action{Kind: actionChmod, Path: output.Path, Target: fmt.Sprintf("%04o", wantMode)},
			)
			return
		}
		problem := fmt.Sprintf("%s %s", outputState(exists), output.Path)
		result.Problems = append(result.Problems, problem)
		result.Rebuildable = append(result.Rebuildable, problem)
		result.Actions = append(result.Actions, Action{Kind: actionWrite, Path: output.Path})
		return
	}
	if modeOnlyDrift {
		result.Actions = append(
			result.Actions,
			Action{Kind: actionChmod, Path: output.Path, Target: fmt.Sprintf("%04o", wantMode)},
		)
		if err := os.Chmod(output.Path, wantMode); err != nil {
			result.Problems = append(result.Problems, fmt.Sprintf("chmod %s: %v", output.Path, err))
			return
		}
		result.Wrote++
		return
	}
	// Content engine-sync wrote itself is replaced because its source changed;
	// only content it did not write can be someone's direct edit.
	if regular && output.Kind != artifact.Region && !wroteContent(output.Path, []byte(current)) {
		result.Warnings = append(result.Warnings, "replacing changed generated output "+output.Path+"; direct edits are discarded; edit its source")
	}
	if err := atomicfile.Write(output.Path, output.Content, wantMode); err != nil {
		result.Problems = append(result.Problems, fmt.Sprintf("write %s: %v", output.Path, err))
		return
	}
	if output.Kind != artifact.Region {
		// Advisory: a lost receipt costs one later warning, never a failed build.
		_ = recordWrite(output.Path, output.Content)
	}
	result.Actions = append(result.Actions, Action{Kind: actionWrite, Path: output.Path})
	result.Wrote++
}

func Orphans(result *Result, dir string, file bool, wanted map[string]bool, mode Mode, owns func(string) (bool, error)) {
	if e := safeParents(scanPath(dir, file), []artifact.Root{{Path: dir}}); e != nil {
		result.Problems = append(result.Problems, e.Error())
		return
	}
	retire := func(path string) {
		if wanted[path] {
			return
		}
		claimable, claimErr := owns(path)
		if claimErr != nil {
			result.Problems = append(
				result.Problems,
				fmt.Sprintf("unreadable %s — cannot tell whether engine-sync owns it; left in place: %v", path, claimErr),
			)
			return
		}
		if claimable {
			removeOwned(result, path, mode, owns)
		}
	}
	// A managed root declared one file is its own one entry;
	// a link to a directory is still scanned as the directory.
	if info, err := os.Lstat(dir); file && err == nil && !info.IsDir() {
		if target, statErr := os.Stat(dir); info.Mode()&os.ModeSymlink == 0 || statErr != nil || !target.IsDir() {
			retire(dir)
			return
		}
	}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return
	}
	if err != nil {
		result.Problems = append(result.Problems, fmt.Sprintf("read managed directory %s: %v", dir, err))
		return
	}
	for _, entry := range entries {
		if !scratchName(entry.Name()) {
			retire(filepath.Join(dir, entry.Name()))
		}
	}
}
