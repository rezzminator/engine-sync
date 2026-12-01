package pluginhealth

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/rezzminator/engine-sync/internal/pluginlog"
	"github.com/rezzminator/engine-sync/internal/testjail"
)

func pluginHealthTestWrite(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// Rows before since are left out, the rotated file counts, each error event
// gets its table status, and an unlisted warning event is only summed.
func TestPluginHealthRows(t *testing.T) {
	dir := testjail.Scratch(t)
	since := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	pluginHealthTestWrite(t, filepath.Join(dir, "errors.jsonl.1"), `{"ts":"2026-11-30T11:59:59.999Z","event":"run-failed","msg":"before since"}
{"ts":"2026-11-30T12:00:00.000Z","event":"run-failed","msg":"first"}
`)
	pluginHealthTestWrite(t, filepath.Join(dir, "errors.jsonl"), `{"ts":"2026-11-30T13:00:00.000Z","event":"run-failed","msg":"second\ttab"}
{"ts":"2026-11-30T14:00:00.000Z","event":"plugin-log-rows-dropped","msg":"dropped 3"}
{"ts":"2026-11-30T14:00:00.000Z","event":"brand-new","msg":"`+strings.Repeat("é", 210)+`"}
not json
{"ts":"yesterday","event":"run-failed","msg":"bad time"}
`)
	pluginHealthTestWrite(t, filepath.Join(dir, "warnings.jsonl"), `{"ts":"2026-11-30T15:00:00.000Z","event":"log-capped","msg":"capped"}
{"ts":"2026-11-30T15:00:00.000Z","event":"unlisted","msg":"a"}
{"ts":"2026-11-30T15:00:01.000Z","event":"unlisted","msg":"b"}
`)
	got := append(pluginHealthRows(dir, "errors", since), pluginHealthRows(dir, "warnings", since)...)
	want := []string{
		"WARN errors: 2 rows that do not parse as log rows in " + dir + "/errors.jsonl — fix: inspect them; a writer outside the plugin's log module wrote them",
		"WARN errors: 1 brand-new rows since 2026-11-30T12:00:00Z, last 2026-11-30T14:00:00Z: " + strings.Repeat("é", 200) + " — fix: see errors.jsonl",
		"FAIL errors: 1 plugin-log-rows-dropped rows since 2026-11-30T12:00:00Z, last 2026-11-30T14:00:00Z: dropped 3 — fix: make the log folder writable; rows held past the limit are lost",
		"WARN errors: 2 run-failed rows since 2026-11-30T12:00:00Z, last 2026-11-30T13:00:00Z: second tab — fix: the row names the cause and its fix",
		"WARN warnings: 1 log-capped rows since 2026-11-30T12:00:00Z, last 2026-11-30T15:00:00Z: capped — fix: a row floods the log; find it with tail on the moved-aside .1 file",
		"ok warnings: 2 other warning rows since 2026-11-30T12:00:00Z",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("rows under %s:\ngot  %q\nwant %q", dir, got, want)
	}
	// An unreadable rotated file is a line of its own; the live file's FAIL event still shows.
	if err := os.Remove(filepath.Join(dir, "errors.jsonl.1")); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(dir, "errors.jsonl.1"), 0o600); err != nil {
		t.Fatal(err)
	}
	pluginHealthTestWrite(t, filepath.Join(dir, "errors.jsonl"), `{"ts":"2026-11-30T14:00:00.000Z","event":"plugin-log-rows-dropped","msg":"dropped 3"}
`)
	got = pluginHealthRows(dir, "errors", since)
	want = []string{
		"WARN errors: could not read " + filepath.Join(dir, "errors.jsonl.1") + ": not a regular file",
		"FAIL errors: 1 plugin-log-rows-dropped rows since 2026-11-30T12:00:00Z, last 2026-11-30T14:00:00Z: dropped 3 — fix: make the log folder writable; rows held past the limit are lost",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("unreadable rotated file under %s:\ngot  %q\nwant %q", dir, got, want)
	}
	empty := testjail.Scratch(t)
	got = append(pluginHealthRows(empty, "errors", since), pluginHealthRows(empty, "warnings", since)...)
	want = []string{"ok errors: no error rows since 2026-11-30T12:00:00Z", "ok warnings: 0 other warning rows since 2026-11-30T12:00:00Z"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("empty log %s:\ngot  %q\nwant %q", empty, got, want)
	}
}

func TestPluginHealthLogDirAndSize(t *testing.T) {
	root := testjail.Scratch(t)
	writable, file := filepath.Join(root, "logs"), filepath.Join(root, "file")
	pluginHealthTestWrite(t, filepath.Join(writable, "info.jsonl"), "")
	pluginHealthTestWrite(t, file, "")
	for _, tc := range []struct{ dir, want string }{
		{"", "WARN log-dir: logging is off: neither PLUGIN_LOG_DIR nor HOME resolves — fix: set HOME or PLUGIN_LOG_DIR"},
		{filepath.Join(root, "absent"), "ok log-dir: " + filepath.Join(root, "absent") + " absent: no rows yet"},
		{file, "FAIL log-dir: " + file + " is not a directory — fix: move " + file + " aside"},
		{writable, "ok log-dir: " + writable + " writable"},
	} {
		if got := pluginHealthLogDir(tc.dir); !reflect.DeepEqual(got, []string{tc.want}) {
			t.Errorf("log-dir %q: got %q, want %q", tc.dir, got, tc.want)
		}
	}
	// The bound: 80% of the cap is still fine, one byte past it warns.
	limit := int64(pluginlog.CapBytes) * 4 / 5
	for _, tc := range []struct {
		size int64
		want string
	}{
		{limit, "ok log-size: every level file under 80% of the 20 MiB cap"},
		{limit + 1, "WARN log-size: " + filepath.Join(writable, "info.jsonl") + " is 16777217 bytes, past 80% of the 20971520-byte cap — fix: it moves aside at the cap; find the row flooding it with tail " + filepath.Join(writable, "info.jsonl")},
	} {
		if err := os.Truncate(filepath.Join(writable, "info.jsonl"), tc.size); err != nil {
			t.Fatal(err)
		}
		if got := pluginHealthLogSize(writable); !reflect.DeepEqual(got, []string{tc.want}) {
			t.Errorf("size %d: got %q, want %q", tc.size, got, tc.want)
		}
		// debug.jsonl is a bounded ring: full, it is no finding beside info.jsonl's.
		debug := filepath.Join(writable, "debug.jsonl")
		pluginHealthTestWrite(t, debug, "")
		if err := os.Truncate(debug, pluginlog.CapBytes+1); err != nil {
			t.Fatal(err)
		}
		if got := pluginHealthLogSize(writable); !reflect.DeepEqual(got, []string{tc.want}) {
			t.Errorf("size %d with a full debug.jsonl: got %q, want %q", tc.size, got, tc.want)
		}
		if err := os.Remove(debug); err != nil {
			t.Fatal(err)
		}
	}
}
