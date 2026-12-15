package reconcile

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/rezzminator/engine-sync/internal/artifact"
	"github.com/rezzminator/engine-sync/internal/atomicfile"
	"github.com/rezzminator/engine-sync/internal/paths"
)

// moveFile is atomicfile.Move; a variable so a test can refuse a move.
var moveFile = atomicfile.Move

// Adoption is one unowned regular file at a planned whole-file artifact's
// path and where --adopt moves it.
type Adoption struct{ From, To string }

// FreeDestination is the first of to, {stem}.1{ext}, {stem}.2{ext}, … that
// neither exists nor is taken by an earlier adoption of this run, so an
// adoption never replaces a file adopted before it.
func FreeDestination(to string, taken map[string]bool) (string, error) {
	ext := filepath.Ext(to)
	stem := strings.TrimSuffix(to, ext)
	for n := 0; ; n++ {
		candidate := to
		if n > 0 {
			candidate = fmt.Sprintf("%s.%d%s", stem, n, ext)
		}
		if taken[candidate] {
			continue
		}
		_, err := os.Lstat(candidate)
		if errors.Is(err, fs.ErrNotExist) {
			return candidate, nil
		}
		if err != nil {
			return "", fmt.Errorf("inspect adopt destination %s: %w", candidate, err)
		}
	}
}

// MoveAside moves from to the first free destination at or after to, the door
// both scopes' --adopt use: a destination another writer created since the
// plan takes the next free suffix. err is a failure to choose or prepare the
// destination; moveErr is the move itself refused, from left in place.
func MoveAside(from, to string, move func(from, to string) error) (dest string, moveErr, err error) {
	for taken := map[string]bool{}; ; taken[dest] = true {
		if dest, err = FreeDestination(to, taken); err != nil {
			return "", nil, err
		}
		if err = os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			return "", nil, fmt.Errorf("adopt %s: %w", from, err)
		}
		if moveErr = move(from, dest); !errors.Is(moveErr, fs.ErrExist) {
			return dest, moveErr, nil
		}
	}
}

// Adoptable lists every unowned regular file at the path of a planned
// whole-file output: not a region, link, kept or merged output (a merge keeps
// the hand-written keys, so the file is not whole-file), not a directory or
// link on disk, not already right, not carrying engine-sync's marker. Its
// destination is adoptDir/{path relative to base}. owns is Run's ownership
// test.
func Adoptable(outputs []artifact.Artifact, owns func(string) (bool, error), base, adoptDir string) ([]Adoption, error) {
	var out []Adoption
	seen, taken := map[string]bool{}, map[string]bool{}
	for _, output := range outputs {
		if output.Kept != nil || output.Merge != nil || output.Kind == artifact.Region || output.Kind == artifact.Link || seen[output.Path] {
			continue
		}
		info, err := os.Lstat(output.Path)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		raw, err := paths.ReadRegular(output.Path)
		if err != nil {
			return nil, fmt.Errorf("read %s to adopt: %w", output.Path, err)
		}
		if string(raw) == string(output.Content) || artifact.Claims(string(raw)) {
			continue
		}
		if refusal := claimProblem(output, owns); refusal == "" {
			continue
		}
		seen[output.Path] = true
		rel, err := filepath.Rel(base, output.Path)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			rel = strings.TrimPrefix(filepath.Clean(output.Path), string(filepath.Separator))
		}
		to, err := FreeDestination(filepath.Join(adoptDir, rel), taken)
		if err != nil {
			return nil, err
		}
		taken[to] = true
		out = append(out, Adoption{From: output.Path, To: to})
	}
	return out, nil
}

// RunAdopting is Run with --adopt: under Plan each adoption is an `adopt`
// action and its path plans as the write it becomes; under Build each file
// moves aside first (a file gone, no longer regular, now marked, unreadable or
// refused stays, named by a warning, and conflicts as without the flag). err
// is a failure to list the adoptions; a build then writes nothing.
func RunAdopting(outputs []artifact.Artifact, mode Mode, roots []artifact.Root, base, adoptDir string) (Result, error) {
	prepared, _, _ := Prepare(append([]artifact.Artifact(nil), outputs...), roots)
	owns := ownsFunc(roots)
	adoptions, err := Adoptable(prepared, owns, base, adoptDir)
	if err != nil {
		return Result{}, err
	}
	if len(adoptions) == 0 || mode == Check {
		return Run(outputs, mode, roots), nil
	}
	if mode == Plan {
		planned := map[string]bool{}
		for _, a := range adoptions {
			planned[a.From] = true
		}
		result := Run(outputs, mode, roots, func(path string) (bool, error) {
			if planned[path] {
				return true, nil
			}
			return owns(path)
		})
		for _, a := range adoptions {
			result.Actions = append(result.Actions, Action{Kind: "adopt", Path: a.From, Target: a.To})
		}
		return result, nil
	}
	var notes []string
	var moved []Action
	for _, a := range adoptions {
		info, err := os.Lstat(a.From)
		if err != nil || !info.Mode().IsRegular() {
			notes = append(notes, a.From+" not adopted: it is gone or no longer a regular file")
			continue
		}
		raw, err := paths.ReadRegular(a.From)
		if err != nil {
			notes = append(notes, fmt.Sprintf("%s not adopted: read: %v", a.From, err))
			continue
		}
		if artifact.Claims(string(raw)) {
			notes = append(notes, a.From+" not adopted: it carries the engine-sync marker")
			continue
		}
		to, moveErr, err := MoveAside(a.From, a.To, moveFile)
		if err != nil {
			notes = append(notes, fmt.Sprintf("%s not adopted: %v", a.From, err))
			continue
		}
		if moveErr != nil {
			notes = append(notes, fmt.Sprintf("%s not adopted: move to %s: %v", a.From, to, moveErr))
			continue
		}
		notes = append(notes, "adopted "+a.From+" -> "+to)
		moved = append(moved, Action{Kind: "adopt", Path: a.From, Target: to})
	}
	result := Run(outputs, mode, roots)
	result.Warnings = append(notes, result.Warnings...)
	result.Actions = append(moved, result.Actions...)
	return result, nil
}
