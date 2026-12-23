package pluginhealth

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"syscall"
	"testing"
	"time"

	"github.com/rezzminator/engine-sync/internal/guard"
	"github.com/rezzminator/engine-sync/internal/testjail"
)

// A held flock past the stale age warns with a kill fix; a free one and a
// fresh one stay quiet; the wrapper's download lock with a dead owner and its
// old link lock warn with their removal fix.
func TestPluginHealthLocks(t *testing.T) {
	home := testjail.Scratch(t)
	get := func(k string) string {
		if k == "HOME" {
			return home
		}
		return ""
	}
	now := time.Now()
	if got := pluginHealthLocks(get, home, now); !reflect.DeepEqual(got, []string{"ok lock: no stale lock among 0"}) {
		t.Fatalf("no locks: %q", got)
	}
	state := filepath.Join(home, ".local", "state", "engine-sync")
	release, err := guard.Lock(state, "global:/held")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := release(); err != nil {
			t.Error(err)
		}
	}()
	freed, err := guard.Lock(state, "global:/freed")
	if err != nil {
		t.Fatal(err)
	}
	if err := freed(); err != nil {
		t.Fatal(err)
	}
	if got := pluginHealthLocks(get, home, now.Add(pluginHealthStale)); !reflect.DeepEqual(got, []string{"ok lock: no stale lock among 2"}) {
		t.Fatalf("a held lock at the stale age: %q", got)
	}
	versions := filepath.Join(home, ".local", "share", "engine-sync", "versions")
	download := filepath.Join(versions, ".lock-0.1.0")
	pluginHealthTestWrite(t, filepath.Join(download, "owner"), "999999999\n")
	link := filepath.Join(home, ".local", "share", "engine-sync", "bin", ".link-lock")
	if err := os.MkdirAll(link, 0o700); err != nil {
		t.Fatal(err)
	}
	old := now.Add(-2 * time.Minute)
	for _, path := range []string{download, link} {
		if err := os.Chtimes(path, old, old); err != nil {
			t.Fatal(err)
		}
	}
	held, err := guard.Holders(state)
	if err != nil {
		t.Fatal(err)
	}
	heldPath := ""
	for _, h := range held {
		if h.Held {
			heldPath = h.Path
		}
	}
	// The held lock was taken at now, so its age below is exact however long the steps above took.
	if err := os.Chtimes(heldPath, now, now); err != nil {
		t.Fatal(err)
	}
	// A held lock whose owner line names no pid: its fix never says "kill 0".
	anonymous := filepath.Join(state, "locks", "zzzz.lock")
	pluginHealthTestWrite(t, anonymous, "written by hand\n")
	anonymousFile, err := os.Open(anonymous)
	if err != nil {
		t.Fatal(err)
	}
	defer anonymousFile.Close()
	if err := syscall.Flock(int(anonymousFile.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(anonymous, now, now); err != nil {
		t.Fatal(err)
	}
	// A live owner still downloading goes first, never its lock under it.
	running := filepath.Join(versions, ".lock-0.2.0")
	pid := os.Getpid()
	pluginHealthTestWrite(t, filepath.Join(running, "owner"), fmt.Sprintf("%d\n", pid))
	if err := os.Chtimes(running, old, old); err != nil {
		t.Fatal(err)
	}
	later := now.Add(pluginHealthStale + 2*time.Second)
	want := []string{
		fmt.Sprintf("WARN lock: %s held 1m2s by pid=%d root=global:/held — fix: if pid %d is stuck, kill %d; never rm a held lock file", heldPath, pid, pid, pid),
		"WARN lock: " + anonymous + " held 1m2s by written by hand — fix: if the process holding it, found by fuser " + anonymous + ", is stuck, end it; never rm a held lock file",
		"WARN lock: download lock " + download + " owner pid 999999999, alive false, taken 3m2s ago — fix: rm -f " + filepath.Join(download, "owner") + " && rmdir " + download,
		fmt.Sprintf("WARN lock: download lock %s owner pid %d, alive true, taken 3m2s ago — fix: if pid %d is stuck, kill %d, then rm -f %s && rmdir %s", running, pid, pid, pid, filepath.Join(running, "owner"), running),
		"WARN lock: link lock " + link + " taken 3m2s ago — fix: rmdir " + link,
	}
	got := pluginHealthLocks(get, home, later)
	if heldPath == "" || !reflect.DeepEqual(got, want) {
		t.Fatalf("stale locks under %s:\ngot  %q\nwant %q", home, got, want)
	}
}
