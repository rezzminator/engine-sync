package pluginhealth

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/rezzminator/engine-sync/internal/guard"
	"github.com/rezzminator/engine-sync/internal/paths"
)

// pluginHealthStale is the age past which a held lock reads stale.
const pluginHealthStale = 60 * time.Second

// pluginHealthLocks checks every lock engine-sync takes: the binary's per-root
// flock files under {engine-sync state}/locks, and the wrapper's download
// locks ({engine-sync home}/versions/.lock-{version}, a directory holding its
// owner pid) and its link lock ({engine-sync home}/bin/.link-lock).
func pluginHealthLocks(get paths.Env, home string, now time.Time) []string {
	var lines []string
	state := paths.EngineSyncState(get, home)
	holders, err := guard.Holders(state)
	for _, fault := range pluginHealthFaults(err) {
		lines = append(lines, pluginHealthLine("WARN", "lock", "could not read the locks under "+state+": "+fault.Error(), ""))
	}
	checked := len(holders)
	for _, h := range holders {
		if !h.Held {
			continue
		}
		pid := pluginHealthOwnerPID(h.Owner)
		age := now.Sub(h.Since).Round(time.Second)
		switch {
		case pid > 0 && !pluginHealthAlive(pid):
			// flock frees a dead process's lock: a child that inherited the descriptor holds it.
			lines = append(lines, pluginHealthLine("WARN", "lock", fmt.Sprintf("%s held, its owner pid %d dead (%s)", h.Path, pid, h.Owner),
				"end the process holding it, found by fuser "+h.Path+"; never rm a held lock file"))
		case age > pluginHealthStale:
			// An owner line without a pid names no process: "kill 0" would signal the operator's own group.
			fix := "if the process holding it, found by fuser " + h.Path + ", is stuck, end it; never rm a held lock file"
			if pid > 0 {
				fix = fmt.Sprintf("if pid %d is stuck, kill %d; never rm a held lock file", pid, pid)
			}
			lines = append(lines, pluginHealthLine("WARN", "lock", fmt.Sprintf("%s held %s by %s", h.Path, age, h.Owner), fix))
		}
	}
	esHome := paths.EngineSyncHome(get, home)
	downloads, err := filepath.Glob(filepath.Join(esHome, "versions", ".lock-*"))
	if err != nil {
		lines = append(lines, pluginHealthLine("WARN", "lock", "could not list the download locks: "+err.Error(), ""))
	}
	for _, dir := range downloads {
		checked++
		info, err := os.Stat(dir)
		if err != nil {
			lines = append(lines, pluginHealthLine("WARN", "lock", "could not read "+dir+": "+err.Error(), ""))
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, "owner"))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			lines = append(lines, pluginHealthLine("WARN", "lock", "could not read the owner of "+dir+": "+err.Error(), ""))
			continue
		}
		pid, _ := strconv.Atoi(strings.TrimSpace(string(raw)))
		age := now.Sub(info.ModTime()).Round(time.Second)
		alive := pid > 0 && pluginHealthAlive(pid)
		if (pid > 0 && !alive) || age > pluginHealthStale {
			fix := "rm -f " + filepath.Join(dir, "owner") + " && rmdir " + dir
			if alive {
				// A live owner may still be downloading: it goes first, never its lock under it.
				fix = fmt.Sprintf("if pid %d is stuck, kill %d, then %s", pid, pid, fix)
			}
			lines = append(lines, pluginHealthLine("WARN", "lock", fmt.Sprintf("download lock %s owner pid %d, alive %t, taken %s ago", dir, pid, alive, age), fix))
		}
	}
	link := filepath.Join(esHome, "bin", ".link-lock")
	if info, err := os.Stat(link); err == nil {
		checked++
		if age := now.Sub(info.ModTime()).Round(time.Second); age > pluginHealthStale {
			lines = append(lines, pluginHealthLine("WARN", "lock", fmt.Sprintf("link lock %s taken %s ago", link, age), "rmdir "+link))
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		lines = append(lines, pluginHealthLine("WARN", "lock", "could not read "+link+": "+err.Error(), ""))
	}
	if len(lines) == 0 {
		lines = append(lines, pluginHealthLine("ok", "lock", fmt.Sprintf("no stale lock among %d", checked), ""))
	}
	return lines
}

// pluginHealthOwnerPID reads the pid of a guard lock's "pid=N root=R" line; 0 when absent.
func pluginHealthOwnerPID(owner string) int {
	field, _, _ := strings.Cut(owner, " ")
	pid, err := strconv.Atoi(strings.TrimPrefix(field, "pid="))
	if err != nil || !strings.HasPrefix(field, "pid=") {
		return 0
	}
	return pid
}

// pluginHealthAlive reports whether pid names a live process: signal 0
// probes without delivering; EPERM is a live process of another user.
func pluginHealthAlive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}
