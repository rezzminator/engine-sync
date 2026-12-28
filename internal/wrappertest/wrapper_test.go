package wrappertest

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/rezzminator/engine-sync/internal/testjail"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

const version = "0.1.0"

const fakeBinary = "#!/bin/sh\nprintf 'ran %s args=%s\\n' \"$FAKE_NAME\" \"$*\"\n"

// liftedLimits are the wrapper's own time limits and what a rig's copy puts in their place, so no slow machine
// outruns one: no child deadline, no download time limit, a day of download backoff.
var liftedLimits = []struct {
	shipped, lifted string
	count           int
}{
	{"(sleep 15; kill -TERM", "(exit 0; kill -TERM", 2},
	{"--connect-timeout 3 --max-time 15", "--connect-timeout 0 --max-time 0", 1},
	{"$((now+60))", "$((now+86400))", 1},
}

type rig struct {
	shipped string // the wrapper as released, its limits in place
	wrapper string
	home    string
	env     []string
}

func newRig(t *testing.T, sums string) rig {
	t.Helper()
	base := testjail.Scratch(t)
	plugin := filepath.Join(base, "plugin")
	src, err := os.ReadFile(filepath.Join("..", "..", "plugins", "engine-sync", "libexec", "engine-sync"))
	if err != nil {
		t.Fatalf("read the wrapper: %v", err)
	}
	wrapper := filepath.Join(plugin, "libexec", "engine-sync")
	lifted := string(src)
	for _, limit := range liftedLimits {
		if got := strings.Count(lifted, limit.shipped); got != limit.count {
			t.Fatalf("the wrapper holds %q %d times, want %d", limit.shipped, got, limit.count)
		}
		lifted = strings.ReplaceAll(lifted, limit.shipped, limit.lifted)
	}
	writeFile(t, wrapper, lifted, 0o755)
	doctor, err := os.ReadFile(filepath.Join("..", "..", "plugins", "engine-sync", "libexec", "doctor"))
	if err != nil {
		t.Fatalf("read the doctor: %v", err)
	}
	writeFile(t, filepath.Join(plugin, "libexec", "doctor"), string(doctor), 0o755)
	writeFile(t, filepath.Join(plugin, "libexec", "SHA256SUMS"), sums, 0o644)
	writeFile(t, filepath.Join(plugin, ".claude-plugin", "plugin.json"),
		`{"name": "engine-sync", "version": "`+version+`"}`+"\n", 0o644)
	home := filepath.Join(base, "es-home")
	return rig{shipped: string(src), wrapper: wrapper, home: home, env: []string{
		"PATH=/usr/bin:/bin", "HOME=" + filepath.Join(base, "home"), "ENGINE_SYNC_HOME=" + home,
		"ENGINE_SYNC_RELEASE_BASE=http://127.0.0.1:1/unreachable",
	}}
}

func writeFile(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

// cache installs a fake binary as version v's cached copy.
func (r rig) cache(t *testing.T, v string) {
	writeFile(t, filepath.Join(r.home, "versions", v, "engine-sync"), fakeBinary, 0o755)
	sum := sha256.Sum256([]byte(fakeBinary))
	writeFile(t, filepath.Join(filepath.Dir(r.wrapper), "SHA256SUMS"), hex.EncodeToString(sum[:])+"  "+assetName()+"\n", 0644)
}

func (r rig) run(t *testing.T, stdin string, extra []string, args ...string) (string, string, int) {
	t.Helper()
	cmd := exec.Command(r.wrapper, args...)
	cmd.Env = append(append([]string{}, r.env...), extra...)
	cmd.Stdin = strings.NewReader(stdin)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	code := 0
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		code = exitErr.ExitCode()
	} else if err != nil {
		t.Fatalf("run the wrapper: %v", err)
	}
	return stdout.String(), stderr.String(), code
}

func (r rig) linkTarget(t *testing.T) string {
	t.Helper()
	target, err := os.Readlink(filepath.Join(r.home, "bin", "engine-sync"))
	if errors.Is(err, os.ErrNotExist) {
		return ""
	}
	if err != nil {
		t.Fatal(err)
	}
	return target
}

func assetName() string {
	return fmt.Sprintf("engine-sync_%s_%s_%s", version, runtime.GOOS, runtime.GOARCH)
}

func TestTheCacheRunsAndTheLinkOnlyMovesForward(t *testing.T) {
	for _, tc := range []struct {
		name, linked, want string
	}{
		{name: "absent", want: "../versions/0.1.0/engine-sync"},
		{name: "older", linked: "0.0.9", want: "../versions/0.1.0/engine-sync"},
		{name: "older pre-release core", linked: "0.1.0-alpha", want: "../versions/0.1.0/engine-sync"},
		{name: "newer", linked: "0.2.0", want: "../versions/0.2.0/engine-sync"},
		{name: "dangling", linked: "missing", want: "../versions/0.1.0/engine-sync"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t, "")
			r.cache(t, version)
			if tc.linked != "" {
				if tc.linked != "missing" {
					r.cache(t, tc.linked)
				}
				if err := os.MkdirAll(filepath.Join(r.home, "bin"), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink("../versions/"+tc.linked+"/engine-sync", filepath.Join(r.home, "bin", "engine-sync")); err != nil {
					t.Fatal(err)
				}
			}
			out, stderr, code := r.run(t, "", []string{"FAKE_NAME=cached"}, "version")
			if code != 0 || out != "ran cached args=version\n" {
				t.Fatalf("code %d, stdout %q, stderr %q: the cached copy runs", code, out, stderr)
			}
			if got := r.linkTarget(t); got != tc.want {
				t.Fatalf("stable link = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestTheDownloadIsVerifiedInstalledAndLinked(t *testing.T) {
	for _, tc := range []struct {
		name     string
		summed   string
		wantCode int
		wantOut  string
		wantErr  string
	}{
		{name: "verified", summed: fakeBinary, wantOut: "ran downloaded args=build .\n"},
		{name: "mismatch", summed: "other bytes", wantCode: 1, wantErr: "engine-sync: binary unavailable: checksum mismatch"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				if req.URL.Path != "/v"+version+"/"+assetName() {
					http.NotFound(w, req)
					return
				}
				if _, err := w.Write([]byte(fakeBinary)); err != nil {
					t.Errorf("serve the asset: %v", err)
				}
			}))
			defer server.Close()
			sum := sha256.Sum256([]byte(tc.summed))
			r := newRig(t, hex.EncodeToString(sum[:])+"  "+assetName()+"\n")
			out, stderr, code := r.run(t, "", []string{"ENGINE_SYNC_RELEASE_BASE=" + server.URL, "FAKE_NAME=downloaded"}, "build", ".")
			if code != tc.wantCode || out != tc.wantOut || !strings.Contains(stderr, tc.wantErr) {
				t.Fatalf("code %d, stdout %q, stderr %q; want %d, %q, %q", code, out, stderr, tc.wantCode, tc.wantOut, tc.wantErr)
			}
			_, statErr := os.Stat(filepath.Join(r.home, "versions", version, "engine-sync"))
			if installed := statErr == nil; installed != (tc.wantCode == 0) {
				t.Fatalf("installed = %v after %s", installed, tc.name)
			}
			wantLink := ""
			if tc.wantCode == 0 {
				wantLink = "../versions/0.1.0/engine-sync"
			}
			if got := r.linkTarget(t); got != wantLink {
				t.Fatalf("stable link = %q, want %q", got, wantLink)
			}
		})
	}
}

// TestAnUnavailableBinaryUnderAHook ports scripts/test-codex-sync.sh's missing
// compiler case: a Stop with no binary exits 0 and answers a systemMessage
// naming the unavailability and the next recovery opportunity; every other hook
// exits 0 silently on stdout; a plain command exits 1.
func TestAnUnavailableBinaryUnderAHook(t *testing.T) {
	r := newRig(t, "")
	out, stderr, code := r.run(t, `{"stop_hook_active":false}`, nil, "hook", "claude", "stop")
	if code != 0 {
		t.Fatalf("a Stop hook must never exit nonzero; got %d, stderr %q", code, stderr)
	}
	var answer map[string]string
	if err := json.Unmarshal([]byte(out), &answer); err != nil {
		t.Fatalf("no JSON systemMessage — the failed lookup was silent: %v, stdout %q", err, out)
	}
	for _, part := range []string{"binary unavailable", "mirrors refresh at the next SessionStart with an available binary", "no checksum for " + assetName()} {
		if !strings.Contains(answer["systemMessage"], part) {
			t.Fatalf("systemMessage %q does not name %q", answer["systemMessage"], part)
		}
	}
	if out, _, code := r.run(t, `{}`, nil, "hook", "claude", "mark"); code != 0 || out != "" {
		t.Fatalf("mark: code %d, stdout %q: a hook exits 0 and keeps stdout clean", code, out)
	}
	if _, stderr, code := r.run(t, "", nil, "check", "."); code != 1 || !strings.Contains(stderr, "engine-sync: binary unavailable: no checksum") {
		t.Fatalf("check: code %d, stderr %q: a plain command fails naming the cause", code, stderr)
	}
}

func TestReviewWrapperSafety(t *testing.T) {
	t.Run("child failure", func(t *testing.T) {
		r := newRig(t, "")
		binary := filepath.Join(r.home, "broken")
		writeFile(t, binary, "#!/bin/sh\nexit 7\n", 0755)
		out, errOut, rc := r.run(t, `{}`, []string{"ENGINE_SYNC_BIN=" + binary}, "hook", "claude", "stop")
		if rc != 0 || !strings.Contains(errOut, "7") {
			t.Errorf("hook failed rc=%d %s%s", rc, out, errOut)
		}
	})
	t.Run("tampered cache", func(t *testing.T) {
		r := newRig(t, "")
		r.cache(t, version)
		writeFile(t, filepath.Join(r.home, "versions", version, "engine-sync"), "#!/bin/sh\necho unverified\n", 0755)
		out, _, rc := r.run(t, "", nil, "hook", "claude", "mark")
		if rc != 0 || strings.Contains(out, "unverified") {
			t.Errorf("unverified binary ran rc=%d %s", rc, out)
		}
	})
	t.Run("unavailable JSON", func(t *testing.T) {
		r := newRig(t, "")
		r.env = append(r.env, "ENGINE_SYNC_HOME="+r.home+`"quoted`)
		out, _, rc := r.run(t, `{}`, nil, "hook", "claude", "stop")
		var value map[string]string
		if rc != 0 || json.Unmarshal([]byte(out), &value) != nil || strings.Contains(out, "dirty flag retained") {
			t.Errorf("false or invalid message: %d %s", rc, out)
		}
	})
	t.Run("backoff", func(t *testing.T) {
		calls := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			calls++
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
		}))
		defer server.Close()
		sum := sha256.Sum256([]byte(fakeBinary))
		r := newRig(t, hex.EncodeToString(sum[:])+"  "+assetName()+"\n")
		extra := []string{"ENGINE_SYNC_RELEASE_BASE=" + server.URL}
		for i := 0; i < 2; i++ {
			_, _, rc := r.run(t, `{}`, extra, "hook", "claude", "mark")
			if rc != 0 {
				t.Errorf("hook failed %d", rc)
			}
		}
		if calls != 1 {
			t.Errorf("download repeated %d", calls)
		}
	})
}

func TestReviewWrapperPreservesStdin(t *testing.T) {
	for _, args := range [][]string{{"hook", "claude", "mark"}, {"version"}} {
		t.Run(strings.Join(args, "-"), func(t *testing.T) {
			r := newRig(t, "")
			binary := filepath.Join(r.home, "echo-input")
			writeFile(t, binary, "#!/bin/sh\ncat\n", 0755)
			out, errOut, rc := r.run(t, "source payload", []string{"ENGINE_SYNC_BIN=" + binary}, args...)
			if rc != 0 || out != "source payload" {
				t.Fatalf("stdin lost: %d %q %s", rc, out, errOut)
			}
		})
	}
}

func TestTheOverrideRunsAndIsNeverLinked(t *testing.T) {
	r := newRig(t, "")
	r.cache(t, version)
	override := filepath.Join(testjail.Scratch(t), "dev-engine-sync")
	writeFile(t, override, fakeBinary, 0o755)
	out, stderr, code := r.run(t, "", []string{"ENGINE_SYNC_BIN=" + override, "FAKE_NAME=override"}, "codex", "check", ".")
	if code != 0 || out != "ran override args=codex check .\n" {
		t.Fatalf("code %d, stdout %q, stderr %q: $ENGINE_SYNC_BIN runs first", code, out, stderr)
	}
	if got := r.linkTarget(t); got != "" {
		t.Fatalf("the stable link names %q: an override is never linked", got)
	}
}

func TestReviewStopRejectsInvalidJSON(t *testing.T) {
	for _, body := range []string{"garbage", "{broken}", "{\"systemMessage\":\"x\"} trailing"} {
		r := newRig(t, "")
		binary := filepath.Join(r.home, "invalid-hook")
		writeFile(t, binary, "#!/bin/sh\nprintf '%s' '"+body+"'\n", 0755)
		out, stderr, rc := r.run(t, `{}`, []string{"ENGINE_SYNC_BIN=" + binary}, "hook", "claude", "stop")
		var value map[string]string
		if rc != 0 || json.Unmarshal([]byte(out), &value) != nil || !strings.Contains(stderr, "invalid Stop JSON") {
			t.Errorf("invalid child response was forwarded: rc=%d out=%q error=%q", rc, out, stderr)
		}
	}
}

func TestAuditDownloadLockRecovery(t *testing.T) {
	for _, form := range []string{"dead owner", "expired live owner", "live owner"} {
		t.Run(form, func(t *testing.T) {
			sum := sha256.Sum256([]byte(fakeBinary))
			r := newRig(t, hex.EncodeToString(sum[:])+"  "+assetName()+"\n")
			lock := filepath.Join(r.home, "versions", ".lock-"+version)
			owner := fmt.Sprint(os.Getpid())
			if form == "dead owner" {
				killed := exec.Command("/bin/sleep", "30")
				if err := killed.Start(); err != nil {
					t.Fatal(err)
				}
				owner = fmt.Sprint(killed.Process.Pid)
				if err := killed.Process.Kill(); err != nil {
					t.Fatal(err)
				}
				_ = killed.Wait()
			}
			writeFile(t, filepath.Join(lock, "owner"), owner+"\n", 0600)
			if form == "expired live owner" {
				old := time.Now().Add(-121 * time.Second)
				if err := os.Chtimes(lock, old, old); err != nil {
					t.Fatal(err)
				}
			}
			if form == "live owner" {
				// Dated ahead, so it never grows stale under a slow run.
				ahead := time.Now().Add(24 * time.Hour)
				if err := os.Chtimes(lock, ahead, ahead); err != nil {
					t.Fatal(err)
				}
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(fakeBinary)) }))
			defer server.Close()
			out, errout, rc := r.run(t, `{}`, []string{"ENGINE_SYNC_RELEASE_BASE=" + server.URL, "FAKE_NAME=recovered"}, "hook", "claude", "mark")
			if rc != 0 {
				t.Fatalf("hook failed rc=%d %s", rc, errout)
			}
			if form == "live owner" {
				if !strings.Contains(errout, "lock busy") || out != "" {
					t.Fatalf("live lock not honoured: %s %s", out, errout)
				}
			} else if !strings.Contains(out, "ran recovered") {
				t.Fatalf("orphan not recovered: %s %s", out, errout)
			}
		})
	}
}

func TestAuditUnavailableMarkResumesAtNextHook(t *testing.T) {
	// A project is known by its configuration, or by the file its last build
	// left: a compiled AGENTS.md, or native orientation's .codex/config.toml.
	for _, evidence := range []struct{ path, content string }{
		{".claude/engine-sync.json", `{"version":1}`},
		{".codex/config.toml", "project_doc_fallback_filenames = [\"CLAUDE.md\"]\n"},
	} {
		t.Run(evidence.path, func(t *testing.T) {
			r := newRig(t, "")
			project := filepath.Join(r.home, "project")
			writeFile(t, filepath.Join(project, filepath.FromSlash(evidence.path)), evidence.content, 0644)
			env := []string{"CLAUDE_PROJECT_DIR=" + project}
			if _, _, rc := r.run(t, `{"tool_input":{"file_path":"CLAUDE.md"}}`, env, "hook", "claude", "mark"); rc != 0 {
				t.Fatal(rc)
			}
			binary := filepath.Join(r.home, "equipped")
			writeFile(t, binary, "#!/bin/sh\nif [ \"$3\" = start ];then printf synced >\"$CLAUDE_PROJECT_DIR/synced\";fi\n", 0755)
			out, errout, rc := r.run(t, `{}`, append(env, "ENGINE_SYNC_BIN="+binary), "hook", "claude", "stop")
			if _, err := os.Stat(filepath.Join(project, "synced")); err != nil || rc != 0 {
				t.Fatalf("next equipped hook lost edits: %s %s rc=%d err=%v", out, errout, rc, err)
			}
		})
	}
}

func TestAuditKilledDownloadRecoversThroughHook(t *testing.T) {
	sum := sha256.Sum256([]byte(fakeBinary))
	r := newRig(t, hex.EncodeToString(sum[:])+"  "+assetName()+"\n")
	started, release := make(chan struct{}), make(chan struct{})
	first := true
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if first {
			first = false
			close(started)
			<-release
		}
		_, _ = w.Write([]byte(fakeBinary))
	}))
	defer server.Close()
	cmd := exec.Command(r.wrapper, "hook", "claude", "mark")
	cmd.Env = append(r.env, "ENGINE_SYNC_RELEASE_BASE="+server.URL)
	cmd.Stdin = strings.NewReader(`{}`)
	// Every process the wrapper starts inherits alive's write end, so reading it to its end waits for them all.
	gone, alive, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer gone.Close()
	cmd.ExtraFiles = []*os.File{alive}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if err := alive.Close(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	select {
	case <-started:
	case err := <-exited:
		close(release)
		t.Fatalf("the wrapper exited before its download started: %v", err)
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	<-exited
	close(release)
	// The orphaned download writes into the rig's home: it is gone before the next run and the cleanup.
	if _, err := io.Copy(io.Discard, gone); err != nil {
		t.Fatal(err)
	}
	out, errout, rc := r.run(t, `{}`, []string{"ENGINE_SYNC_RELEASE_BASE=" + server.URL, "FAKE_NAME=recovered"}, "hook", "claude", "mark")
	if rc != 0 || !strings.Contains(out, "ran recovered") {
		t.Fatalf("killed download not recovered: %s %s rc=%d", out, errout, rc)
	}
}

func TestAuditHookCrashingAndEmptyChildren(t *testing.T) {
	for _, body := range []string{"#!/bin/sh\nkill -SEGV $$\n", ""} {
		t.Run(fmt.Sprintf("bytes-%d", len(body)), func(t *testing.T) {
			r := newRig(t, "")
			binary := filepath.Join(r.home, "child")
			writeFile(t, binary, body, 0755)
			out, errout, rc := r.run(t, `{}`, []string{"ENGINE_SYNC_BIN=" + binary}, "hook", "claude", "stop")
			if rc != 0 {
				t.Fatalf("hook leaked child status: %d %s", rc, errout)
			}
			{
				var obj map[string]string
				if err := json.Unmarshal([]byte(out), &obj); err != nil || obj["systemMessage"] == "" {
					t.Fatalf("crash not surfaced: %s %v", out, err)
				}
			}
		})
	}
}

// A child that ends at once races the watchdog's start: a stop signal lost
// there held the hook the watchdog's whole 15 seconds, one run in twenty on a
// busy host.
func TestAHookEndsWithItsChild(t *testing.T) {
	r := newRig(t, "")
	binary := filepath.Join(r.home, "child")
	writeFile(t, binary, "#!/bin/sh\nexit 0\n", 0755)
	var runs sync.WaitGroup
	for range 60 {
		runs.Go(func() {
			before := time.Now()
			_, errout, rc := r.run(t, `{}`, []string{"ENGINE_SYNC_BIN=" + binary}, "hook", "claude", "stop")
			if took := time.Since(before); rc != 0 || took > 14*time.Second {
				t.Errorf("a finished child's hook: rc=%d after %s: %s", rc, took, errout)
			}
		})
	}
	runs.Wait()
}

func TestAuditHookHangingChildDeadline(t *testing.T) {
	r := newRig(t, "")
	writeFile(t, r.wrapper, r.shipped, 0o755)
	binary := filepath.Join(r.home, "child")
	// The child outlives the run: only the wrapper's child deadline ends it, or
	// the test run's own end, so a killed run leaves no child behind.
	writeFile(t, binary, fmt.Sprintf("#!/bin/sh\nwhile [ -d '%s' ] && kill -0 %d 2>/dev/null; do sleep 1; done\n", r.home, os.Getpid()), 0755)
	out, errout, rc := r.run(t, `{}`, []string{"ENGINE_SYNC_BIN=" + binary}, "hook", "claude", "stop")
	want := `{"systemMessage":"engine-sync WARNING: hook child exited 143 (` + binary + `); mirrors were not checked"}` + "\n"
	if rc != 0 || out != want {
		t.Fatalf("hung child: rc=%d stdout %q, want %q; stderr %q", rc, out, want, errout)
	}
}

// The doctor runs the cached binary's plugin-health without stamping, linking
// or expiring anything, and with no cached copy prints one FAIL binary line
// and exits 0 without a download.
func TestTheDoctorRunsPluginHealthReadOnly(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { requests++; w.WriteHeader(http.StatusNotFound) }))
	defer server.Close()
	r := newRig(t, "")
	doctor := r
	doctor.wrapper = filepath.Join(filepath.Dir(r.wrapper), "doctor")
	r.cache(t, version)
	out, stderr, code := doctor.run(t, "", []string{"FAKE_NAME=cached"}, "--since", "2026-11-30T12:00:00Z")
	if code != 0 || out != "ran cached args=plugin-health --since 2026-11-30T12:00:00Z\n" || stderr != "" {
		t.Fatalf("cached: code %d, stdout %q, stderr %q", code, out, stderr)
	}
	for _, path := range []string{filepath.Join(r.home, "versions", version, ".last-use"), filepath.Join(r.home, "versions", version, ".verified-sha256"), filepath.Join(r.home, "bin")} {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("the doctor wrote %s: %v", path, err)
		}
	}
	if err := os.RemoveAll(filepath.Join(r.home, "versions")); err != nil {
		t.Fatal(err)
	}
	out, stderr, code = doctor.run(t, "", []string{"ENGINE_SYNC_RELEASE_BASE=" + server.URL}, "--since", "2026-11-30T12:00:00Z")
	target := filepath.Join(r.home, "versions", version, "engine-sync")
	want := "FAIL binary: no usable engine-sync binary: no verified copy of " + version + " at " + target + " — fix: run " + r.wrapper + " version to fetch the verified release, or point ENGINE_SYNC_BIN at a working engine-sync\n" +
		"WARN log-dir: not checked: no usable engine-sync binary runs the check\n" +
		"WARN errors: not checked: no usable engine-sync binary runs the check\n" +
		"WARN warnings: not checked: no usable engine-sync binary runs the check\n" +
		"WARN lock: not checked: no usable engine-sync binary runs the check\n" +
		"WARN log-size: not checked: no usable engine-sync binary runs the check\n"
	if code != 0 || out != want || stderr != "" || requests != 0 {
		t.Fatalf("no cache: code %d, requests %d, stderr %q\nstdout %q\nwant   %q", code, requests, stderr, out, want)
	}
	if _, err := os.Lstat(filepath.Join(r.home, "versions")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the doctor created the cache: %v", err)
	}
}

// A mark of a file no mirror compiles from and a stop with no edit waiting
// answer before the binary runs; every other one still reaches it.
func TestAnIdleHookEndsBeforeTheBinary(t *testing.T) {
	const ran = "{\"systemMessage\":\"the binary ran\"}"
	base := testjail.Scratch(t)
	project, other := filepath.Join(base, "project"), filepath.Join(base, "other")
	for _, dir := range []string{project, other} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	linked := filepath.Join(base, "linked")
	if err := os.Symlink(project, linked); err != nil {
		t.Fatal(err)
	}
	edit := func(path string) string { return `{"tool_input":{"file_path":"` + path + `","content":"x"}}` }
	for _, tc := range []struct {
		name, hook, payload string
		state               map[string]string // files under the engine-sync state directory
		env                 []string
		want                string
	}{
		{name: "a plain file", hook: "mark", payload: edit("/p/main.go")},
		{name: "a quoted key inside the content", hook: "mark", payload: `{"tool_input":{"file_path":"/p/a.go","content":"\"file_path\":\"/p/CLAUDE.md\""}}`},
		{name: "an agent file", hook: "mark", payload: edit("/p/.claude/agents/a.md"), want: ran},
		{name: "an orientation file", hook: "mark", payload: edit("/p/CLAUDE.md"), want: ran},
		{name: "an MCP file", hook: "mark", payload: edit("/p/.mcp.json"), want: ran},
		{name: "an escaped path", hook: "mark", payload: edit(`/p/\u002eclaude/a.md`), want: ran},
		{name: "no path", hook: "mark", payload: `{}`, want: ran},
		{name: "two paths", hook: "mark", payload: `{"a":{"file_path":"/p/a.go"},"tool_input":{"file_path":"/p/CLAUDE.md"}}`, want: ran},
		{name: "a plain file with a refresh waiting", hook: "mark", payload: edit("/p/main.go"), state: map[string]string{"deferred/1": "x"}, want: ran},
		{name: "no edit", hook: "stop", payload: `{}`},
		{name: "another project's edit", hook: "stop", payload: `{}`, state: map[string]string{"dirty/other-1": other + "\n"}},
		{name: "this project's edit", hook: "stop", payload: `{}`, state: map[string]string{"dirty/other-1": other + "\n", "dirty/project-1": project + "\n"}, want: ran},
		{name: "this project's edit, started through a link", hook: "stop", payload: `{}`, env: []string{"CLAUDE_PROJECT_DIR=" + linked}, state: map[string]string{"dirty/project-1": project + "\n"}, want: ran},
		{name: "an empty flag", hook: "stop", payload: `{}`, state: map[string]string{"dirty/other-1": ""}, want: ran},
		{name: "a refresh waiting", hook: "stop", payload: `{}`, state: map[string]string{"deferred/1": "x"}, want: ran},
		{name: "no project named", hook: "stop", payload: `{}`, env: []string{"CLAUDE_PROJECT_DIR="}, want: ran},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t, "")
			state := filepath.Join(r.home, "state")
			for name, content := range tc.state {
				writeFile(t, filepath.Join(state, name), content, 0o600)
			}
			binary := filepath.Join(r.home, "child")
			writeFile(t, binary, "#!/bin/sh\n[ \"$3\" = start ] && exit 0\n"+
				"[ \"$3\" = mark ] && [ -z \"$(cat)\" ] && exit 0\nprintf '%s' '"+ran+"'\n", 0o755)
			env := append([]string{"ENGINE_SYNC_BIN=" + binary, "ENGINE_SYNC_STATE=" + state, "CLAUDE_PROJECT_DIR=" + project}, tc.env...)
			out, stderr, code := r.run(t, tc.payload, env, "hook", "claude", tc.hook)
			if out != tc.want || code != 0 {
				t.Fatalf("%s = %d %q %q, want stdout %q", tc.hook, code, out, stderr, tc.want)
			}
		})
	}
}

// The rules hook runs at every tool call: the wrapper starts a binary it
// already verified, only while something waits for an "after" run, and exits 0
// whatever the binary did.
func TestTheRulesHookFastPath(t *testing.T) {
	const blocking = "#!/bin/sh\nprintf 'got %s args=%s' \"$(cat)\" \"$*\"\nexit 2\n"
	for _, tc := range []struct {
		name                     string
		verified, waits, overrid bool
		args                     []string
		want, wantErr            string
	}{
		{name: "verified", verified: true, want: "got in args=hook claude rules"},
		{name: "not verified yet", wantErr: "engine-sync: path-scoped rules not delivered: no verified binary of version " + version + " yet\n"},
		{name: "override", overrid: true, want: "got in args=hook claude rules"},
		{name: "after, nothing waits", verified: true, args: []string{"after"}},
		{name: "after, something waits", verified: true, waits: true, args: []string{"after"}, want: "got in args=hook claude rules after"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t, "")
			cached := filepath.Join(r.home, "versions", version)
			writeFile(t, filepath.Join(cached, "engine-sync"), blocking, 0o755)
			if tc.verified {
				writeFile(t, filepath.Join(cached, ".verified-sha256"), "x\n", 0o644)
			}
			state := filepath.Join(r.home, "state")
			extra := []string{"XDG_STATE_HOME=" + state}
			if tc.waits {
				writeFile(t, filepath.Join(state, "engine-sync", "rules", "waiting", "call"), "", 0o600)
			}
			if tc.overrid {
				binary := filepath.Join(r.home, "override")
				writeFile(t, binary, blocking, 0o755)
				extra = append(extra, "ENGINE_SYNC_BIN="+binary)
			}
			out, errOut, code := r.run(t, "in", extra, append([]string{"hook", "claude", "rules"}, tc.args...)...)
			if out != tc.want || errOut != tc.wantErr || code != 0 {
				t.Fatalf("stdout %q stderr %q exit %d; want %q %q 0", out, errOut, code, tc.want, tc.wantErr)
			}
		})
	}
}
