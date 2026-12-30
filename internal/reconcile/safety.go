package reconcile

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/rezzminator/engine-sync/internal/artifact"
	"github.com/rezzminator/engine-sync/internal/atomicfile"
	"github.com/rezzminator/engine-sync/internal/paths"
	"github.com/rezzminator/engine-sync/internal/pluginlog"
	"github.com/rezzminator/engine-sync/internal/runlog"
	"os"
	"path/filepath"
	"strings"
)

func inside(root, path string) bool {
	rel, e := filepath.Rel(root, path)
	return e == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
func scratchName(name string) bool {
	return strings.HasPrefix(name, ".") && (strings.Contains(name, ".tmp-") || strings.Contains(name, ".engine-sync-link-"))
}
func safeParents(path string, roots []artifact.Root) error {
	for _, root := range roots {
		if !inside(root.Path, path) {
			continue
		}
		boundary := root.Boundary
		if boundary == "" {
			boundary = filepath.Dir(root.Path)
		}
		for p := filepath.Dir(path); inside(boundary, p); p = filepath.Dir(p) {
			info, e := os.Lstat(p)
			if e != nil && !os.IsNotExist(e) {
				return fmt.Errorf("inspect output parent %s: %w", p, e)
			}
			if e == nil && info.Mode()&os.ModeSymlink != 0 {
				return fmt.Errorf("CONFLICT output parent %s is a symlink; preserved", p)
			}
			if p == boundary || p == filepath.Dir(p) {
				break
			}
		}
	}
	return nil
}
func receiptPath(path string) (string, error) { return receiptIn("links", path) }

// receiptIn is the state file proving what engine-sync recorded for path: the
// link target under "links", the content digest under "writes".
func receiptIn(kind, path string) (string, error) {
	home, e := paths.Home()
	if e != nil {
		return "", e
	}
	p, e := paths.PhysicalPath(filepath.Dir(path))
	if e != nil {
		return "", e
	}
	sum := sha256.Sum256([]byte(filepath.Join(p, filepath.Base(path))))
	return filepath.Join(paths.EngineSyncState(paths.Getenv, home), kind, hex.EncodeToString(sum[:])+".json"), nil
}
func recordLink(path, target string) error {
	p, e := receiptPath(path)
	if e != nil {
		return e
	}
	raw, e := json.Marshal(struct{ Path, Target string }{path, target})
	if e != nil {
		return e
	}
	return atomicfile.Write(p, raw, 0600)
}
func digest(content []byte) string {
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:])
}

// recordWrite remembers the digest of the content engine-sync last put at path.
func recordWrite(path string, content []byte) error {
	p, e := receiptIn("writes", path)
	if e != nil {
		return e
	}
	return atomicfile.Write(p, []byte(digest(content)), 0600)
}

// stillAsWritten reports whether path is a regular file, not a link to one,
// that still holds what engine-sync last wrote there. A file that cannot be
// read answers no, so it is preserved.
func stillAsWritten(path string) bool {
	info, e := os.Lstat(path)
	if e != nil || !info.Mode().IsRegular() {
		return false
	}
	raw, e := paths.ReadRegular(path)
	return e == nil && wroteContent(path, raw)
}

// wroteContent reports whether content is byte-for-byte what engine-sync last
// wrote at path. An absent, unreadable or unparsable receipt answers no.
func wroteContent(path string, content []byte) bool {
	p, e := receiptIn("writes", path)
	if e != nil {
		return false
	}
	raw, e := paths.ReadRegular(p)
	return e == nil && string(raw) == digest(content)
}

// ownedLink claims a link by its receipt; with none, or one that does not
// parse (warned in the plugin log), by the file it links to.
func ownedLink(path, target string) (bool, error) {
	p, e := receiptPath(path)
	if e != nil {
		return false, e
	}
	raw, e := paths.ReadRegular(p)
	if os.IsNotExist(e) {
		return linksGeneratedFile(path, target)
	}
	if e != nil {
		return false, e
	}
	var record struct{ Path, Target string }
	if e = json.Unmarshal(raw, &record); e != nil {
		runlog.Record(nil, os.Stderr, pluginlog.Row{Level: "warning", Event: "link-receipt-unparseable", Msg: fmt.Sprintf("parse link receipt %s of %s: %v; claimed as a link with no receipt", p, path, e), Where: "internal/reconcile/safety.go#ownedLink"})
		return linksGeneratedFile(path, target)
	}
	return record.Target == target, nil
}

// linksGeneratedFile claims a link with no receipt when it points at a regular
// file carrying a complete engine-sync marker: a link written before receipts
// existed, or by an installer that predates them, into a store engine-sync owns.
func linksGeneratedFile(path, target string) (bool, error) {
	resolved := target
	if !filepath.IsAbs(resolved) {
		resolved = filepath.Join(filepath.Dir(path), resolved)
	}
	info, e := os.Lstat(resolved)
	if os.IsNotExist(e) {
		return false, nil
	}
	if e != nil {
		return false, fmt.Errorf("inspect link target %s of %s: %w", resolved, path, e)
	}
	if !info.Mode().IsRegular() {
		return false, nil
	}
	raw, e := paths.ReadHeader(resolved)
	if e != nil {
		return false, fmt.Errorf("read link target %s of %s: %w", resolved, path, e)
	}
	return artifact.Claims(string(raw)), nil
}

// Claimable requires a complete marker, a receipt for this exact link, or a
// link to a file carrying a complete marker.
func Claimable(path string, roots []artifact.Root) (bool, error) {
	info, e := os.Lstat(path)
	if os.IsNotExist(e) {
		return false, nil
	}
	if e != nil {
		return false, e
	}
	if info.Mode()&os.ModeSymlink != 0 {
		target, e := os.Readlink(path)
		if e != nil {
			return false, e
		}
		return ownedLink(path, target)
	}
	if info.IsDir() {
		path = filepath.Join(path, "SKILL.md")
		info, e = os.Lstat(path)
		if os.IsNotExist(e) {
			return false, nil
		}
		if e != nil {
			return false, e
		}
		if !info.Mode().IsRegular() {
			return false, fmt.Errorf("inspect %s: not a regular marker file", path)
		}
	}
	if !info.Mode().IsRegular() {
		return false, nil
	}
	raw, e := paths.ReadHeader(path)
	return artifact.Claims(string(raw)), e
}
func removeOwned(result *Result, path string, mode Mode, owns func(string) (bool, error)) {
	info, e := os.Lstat(path)
	if os.IsNotExist(e) {
		return
	}
	if e != nil {
		result.Problems = append(result.Problems, "inspect "+path+": "+e.Error())
		return
	}
	if info.IsDir() {
		entries, e := os.ReadDir(path)
		if e != nil {
			result.Problems = append(result.Problems, "read "+path+": "+e.Error())
			return
		}
		foreign := []string{}
		for _, entry := range entries {
			child := filepath.Join(path, entry.Name())
			info, err := os.Lstat(child)
			if err != nil {
				result.Problems = append(result.Problems, "inspect "+child+": "+err.Error())
				continue
			}
			owned, err := owns(child)
			if err != nil {
				result.Problems = append(result.Problems, "inspect ownership "+child+": "+err.Error())
			} else if !owned && !info.IsDir() {
				foreign = append(foreign, entry.Name())
			}
			if !scratchName(entry.Name()) {
				removeOwned(result, filepath.Join(path, entry.Name()), mode, owns)
			}
		}
		if mode != Build && len(foreign) > 0 {
			result.Problems = append(result.Problems, "CONFLICT "+path+": foreign entries preserved: "+strings.Join(foreign, ", "))
		}
		if mode == Build {
			entries, e = os.ReadDir(path)
			if e != nil {
				result.Problems = append(result.Problems, "read "+path+": "+e.Error())
				return
			}
			if len(entries) == 0 {
				if e := os.Remove(path); e != nil {
					result.Problems = append(result.Problems, "remove "+path+": "+e.Error())
				}
			} else {
				names := []string{}
				for _, entry := range entries {
					names = append(names, entry.Name())
				}
				result.Problems = append(result.Problems, "CONFLICT "+path+": foreign entries preserved: "+strings.Join(names, ", "))
			}
		}
		return
	}
	owned, e := owns(path)
	if e != nil {
		result.Problems = append(result.Problems, "inspect ownership "+path+": "+e.Error())
		return
	}
	if !owned {
		return
	}
	if mode != Build {
		message := string(Orphan) + " " + path
		result.Problems = append(result.Problems, message)
		result.Rebuildable = append(result.Rebuildable, message)
		result.Actions = append(result.Actions, Action{Kind: actionDelete, Path: path})
		return
	}
	if e := os.Remove(path); e != nil {
		result.Problems = append(result.Problems, "remove "+path+": "+e.Error())
		return
	}
	result.Deleted++
	result.Actions = append(result.Actions, Action{Kind: actionDelete, Path: path})
}

// RetireOwned clears only marker-owned files and recorded links, preserving foreign entries.
func RetireOwned(path string, mode Mode, boundary ...string) Result {
	result := Result{}
	root := artifact.Root{Path: path}
	if len(boundary) > 0 {
		root.Boundary = boundary[0]
	}
	if e := safeParents(path, []artifact.Root{root}); e != nil {
		result.Problems = append(result.Problems, e.Error())
		return result
	}
	removeOwned(&result, path, mode, func(p string) (bool, error) { return Claimable(p, nil) })
	return result
}
