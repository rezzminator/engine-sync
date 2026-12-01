package guard

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/rezzminator/engine-sync/internal/testjail"
)

func TestMain(m *testing.M) { os.Exit(testjail.RunTests(m)) }

func TestNewerOrdersReleasesAndRefusesNothingItCannotParse(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"0.2.0", "0.1.9", true},
		{"1.0.0", "0.9.9", true},
		{"0.1.10", "0.1.9", true},
		{"0.1.0", "0.1.0", false},
		{"0.1.0", "0.1.0-alpha", true},
		{"0.1.0-alpha", "0.1.0", false},
		{"0.1.0-beta", "0.1.0-alpha", true},
		{"0.1.0", "0.2.0", false},
		{"dev", "0.1.0", false},
		{"0.1.0", "dev", false},
		{"v0.2.0", "0.1.0", true},
		{"0.2.0-alpha.10", "0.2.0-alpha.9", true},
		{"0.2.0-alpha.9", "0.2.0-alpha.10", false},
		{"0.2.0-alpha.1", "0.2.0-alpha", true},
		{"0.2.0-beta", "0.2.0-alpha.9", true},
	}
	for _, tc := range cases {
		if got := Newer(tc.a, tc.b); got != tc.want {
			t.Errorf("Newer(%q, %q) = %v, want %v", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestAnOlderWriterIsRefusedAndTheRecordOnlyMovesForward(t *testing.T) {
	state, root := testjail.Scratch(t), "/repo"
	if err := Check(state, root, "0.1.0"); err != nil {
		t.Fatalf("no record must admit the write: %v", err)
	}
	if err := Save(state, root, "0.2.0", "/bin/new"); err != nil {
		t.Fatal(err)
	}
	err := Check(state, root, "0.1.0")
	var newer *NewerWriterError
	if !errors.Is(err, ErrNewerWriter) || !errors.As(err, &newer) || !strings.HasPrefix(err.Error(), "NEWER-WRITER 0.2.0 ") {
		t.Fatalf("older writer: err=%v, want NEWER-WRITER 0.2.0", err)
	}
	if err := Check(state, root, "0.2.0"); err != nil {
		t.Fatalf("the same version must write: %v", err)
	}
	if err := Check(state, "/other", "0.1.0"); err != nil {
		t.Fatalf("another root's record must not refuse: %v", err)
	}
	if err := Save(state, root, "0.1.0", "/bin/old"); err != nil {
		t.Fatal(err)
	}
	if err := Check(state, root, "0.1.0"); !errors.Is(err, ErrNewerWriter) {
		t.Fatalf("after an older writer's save, its check = %v, want NEWER-WRITER: the record moved backward", err)
	}
}

// A record that does not parse is named by Check; the guard warns of it, runs
// the body as with no record, and the write replaces it.
func TestAnUnparseableRecordIsWarnedAndReplaced(t *testing.T) {
	state, root := testjail.Scratch(t), testjail.Scratch(t)
	if err := Save(state, root, "0.1.0", "/bin/x"); err != nil {
		t.Fatal(err)
	}
	canonical, err := CanonicalRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	path := state + "/writers/" + key(canonical) + ".json"
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	want := "unparseable writer record " + path + ": unexpected end of JSON input; read as no record, the next write replaces it"
	if err := Check(state, root, "0.1.0"); !errors.Is(err, ErrUnparseableRecord) || err.Error() != want {
		t.Fatalf("err=%v, want %q", err, want)
	}
	var warned []string
	ran := false
	code, err := WithWriterGuard(state, []string{root}, "0.1.0", func() string { return "/bin/x" }, true, time.Second, func(msg string) { warned = append(warned, msg) }, func() int { ran = true; return 0 })
	if code != 0 || err != nil || !ran || len(warned) != 1 || warned[0] != want {
		t.Fatalf("guard code=%d err=%v ran=%v warned=%q; want the body run and one warning %q", code, err, ran, warned, want)
	}
	if err := Check(state, root, "0.0.1"); !errors.Is(err, ErrNewerWriter) {
		t.Fatalf("the write did not replace the record: %v", err)
	}
}

func TestLockIsHeldUntilReleased(t *testing.T) {
	state := testjail.Scratch(t)
	release, err := Lock(state, "/repo")
	if err != nil {
		t.Fatal(err)
	}
	probe := func() error {
		file, err := os.OpenFile(state+"/locks/"+key("/repo")+".lock", os.O_RDWR, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		return syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	}
	if err := probe(); !errors.Is(err, syscall.EWOULDBLOCK) {
		t.Fatalf("while held, a second writer's try = %v, want EWOULDBLOCK", err)
	}
	if err := release(); err != nil {
		t.Fatal(err)
	}
	if err := probe(); err != nil {
		t.Fatalf("after release, a second writer's try = %v, want the lock", err)
	}
}

func TestReviewDirtyLockIgnoresWorkingDirectory(t *testing.T) {
	root, state, cwd := testjail.Scratch(t), testjail.Scratch(t), testjail.Scratch(t)
	// A literal namespace-like directory must not become part of path resolution.
	if err := os.Symlink(root, filepath.Join(cwd, "dirty:")); err != nil {
		t.Fatal(err)
	}
	t.Chdir(cwd)
	first, err := CanonicalRoot("dirty:" + root)
	if err != nil {
		t.Fatal(err)
	}
	release, err := Lock(state, "dirty:"+root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := release(); err != nil {
			t.Error(err)
		}
	}()
	t.Chdir(testjail.Scratch(t))
	second, err := CanonicalRoot("dirty:" + root)
	if err != nil {
		t.Fatal(err)
	}
	if first != second || second != "dirty:"+root {
		t.Errorf("dirty lock changed with cwd: %q / %q, want %q", first, second, "dirty:"+root)
	}
	other, err := Lock(state, "dirty:"+root, 20*time.Millisecond)
	if err == nil {
		if err := other(); err != nil {
			t.Error(err)
		}
		t.Fatal("second cwd bypassed held dirty lock")
	}
	if !errors.Is(err, ErrBusy) {
		t.Fatalf("second lock: %v, want ErrBusy", err)
	}
}

func TestReviewCanonicalWriterRoots(t *testing.T) {
	root, state := testjail.Scratch(t), testjail.Scratch(t)
	alias := filepath.Join(testjail.Scratch(t), "alias")
	if e := os.Symlink(root, alias); e != nil {
		t.Fatal(e)
	}
	if e := Save(state, alias, "0.2.0-alpha", "writer"); e != nil {
		t.Fatal(e)
	}
	if e := Check(state, root, "0.1.0"); !errors.Is(e, ErrNewerWriter) {
		t.Fatalf("alias bypassed guard: %v", e)
	}
}

func TestAuditLockAliasesAndUnicode(t *testing.T) {
	base, state := testjail.Scratch(t), testjail.Scratch(t)
	root := filepath.Join(base, "caf\u00e9")
	if err := os.Mkdir(root, 0755); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(base, "alias")
	if err := os.Symlink(root, alias); err != nil {
		t.Fatal(err)
	}
	release, err := Lock(state, root)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	for _, spelling := range []string{alias, filepath.Join(base, "cafe\u0301")} {
		unlock, err := Lock(state, spelling, 30*time.Millisecond)
		if unlock != nil {
			_ = unlock()
		}
		if !errors.Is(err, ErrBusy) {
			t.Errorf("lock spelling bypass %s %v", spelling, err)
		}
	}
	if err := Save(state, root, "0.2.0-alpha", "fixture"); err != nil {
		t.Fatal(err)
	}
	if err := Check(state, filepath.Join(base, "cafe\u0301"), "0.1.0"); !errors.Is(err, ErrNewerWriter) {
		t.Fatal(err)
	}
}

// Holders tells a held lock from a free one and reads its owner line; Refusals
// lists only the records a binary of the given version would refuse.
func TestGuardHoldersAndRefusals(t *testing.T) {
	state := testjail.Scratch(t)
	if holders, err := Holders(state); err != nil || holders != nil {
		t.Fatalf("no lock directory: holders %v err %v, want none", holders, err)
	}
	release, err := Lock(state, "global:/held")
	if err != nil {
		t.Fatal(err)
	}
	freed, err := Lock(state, "global:/freed")
	if err != nil {
		t.Fatal(err)
	}
	if err := freed(); err != nil {
		t.Fatal(err)
	}
	// A FIFO sorts first: it is a fault of its own, never a blocked open, and the scan goes on.
	fifo := filepath.Join(state, "locks", "0000.lock")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	holders, err := Holders(state)
	if releaseErr := release(); releaseErr != nil {
		t.Fatal(releaseErr)
	}
	if err == nil || err.Error() != "lock "+fifo+" is not a regular file" {
		t.Fatalf("FIFO lock under %s: err %v, want it named", state, err)
	}
	got := map[string]bool{}
	for _, h := range holders {
		got[h.Owner] = h.Held
	}
	want := map[string]bool{fmt.Sprintf("pid=%d root=global:/held", os.Getpid()): true, fmt.Sprintf("pid=%d root=global:/freed", os.Getpid()): false}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("holders under %s: got %v, want %v", state, got, want)
	}
	for _, version := range []string{"0.2.0", "0.1.0", "0.3.0-alpha"} {
		if err := Save(state, "/out-"+version, version, "/bin/writer-"+version); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(state, "writers", "broken.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	// An unreadable record sorts first: it joins the error and the newer record still refuses.
	unreadable := filepath.Join(state, "writers", "0000.json")
	if err := os.Mkdir(unreadable, 0o700); err != nil {
		t.Fatal(err)
	}
	refusals, err := Refusals(state, "0.2.0")
	if err == nil || err.Error() != "read writer record "+unreadable+": read "+unreadable+": not a regular file" || len(refusals) != 1 || refusals[0].Record != (Record{Version: "0.3.0-alpha", Root: "/out-0.3.0-alpha", Writer: "/bin/writer-0.3.0-alpha"}) {
		t.Fatalf("refusals for 0.2.0 under %s: %v %v, want the one 0.3.0-alpha record and the unreadable one named", state, refusals, err)
	}
}
