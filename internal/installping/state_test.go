package installping

import (
	"bytes"
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rezzminator/engine-sync/internal/testjail"
)

func TestManifestVersion(t *testing.T) {
	for _, tc := range []struct {
		name, manifest, want, wantErr string
	}{
		{name: "a release", manifest: `{"version":"0.9.1"}`, want: "0.9.1"},
		{name: "a v prefix", manifest: `{"version":"v1.2.3"}`, want: "v1.2.3"},
		{name: "a suffix", manifest: `{"version":"1.2.3-alpha.1"}`, want: "1.2.3-alpha.1"},
		{name: "no manifest", wantErr: "read the plugin manifest: open {path}: no such file or directory"},
		{name: "not json", manifest: `{`, wantErr: "decode the plugin manifest {path}: unexpected end of JSON input"},
		{name: "no version", manifest: `{"name":"engine-sync"}`, wantErr: `the plugin manifest {path} holds version "", want [v]MAJOR.MINOR.PATCH[-suffix]`},
		{name: "a build stamp", manifest: `{"version":"dev"}`, wantErr: `the plugin manifest {path} holds version "dev", want [v]MAJOR.MINOR.PATCH[-suffix]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(testjail.Scratch(t), "plugin.json")
			if tc.manifest != "" {
				writeState(t, path, tc.manifest)
			}
			got, err := manifestVersion(path)
			wantErr := strings.ReplaceAll(tc.wantErr, "{path}", path)
			if (err == nil) != (wantErr == "") || (err != nil && err.Error() != wantErr) || got != tc.want {
				t.Fatalf("manifestVersion = %q, %v; want %q, %q", got, err, tc.want, wantErr)
			}
		})
	}
}

func TestSendRacingFirstStartsShareOneID(t *testing.T) {
	server := serve(t, http.StatusNoContent)
	home := filepath.Join(testjail.Scratch(t), "state")
	root := plugin(t, "0.9.1")
	const starts = 8
	var wait sync.WaitGroup
	var stdout [starts]bytes.Buffer
	for i := range starts {
		wait.Add(1)
		go func() {
			defer wait.Done()
			if _, err := Send(context.Background(), Settings{PluginRoot: root, Getenv: env(map[string]string{"ENGINE_SYNC_STATE": home}), Now: at(time.Date(2026, 11, 17, 9, 0, 0, 0, time.UTC)), Stdout: &stdout[i]}); err != nil {
				t.Errorf("start %d: %v", i, err)
			}
		}()
	}
	wait.Wait()
	id := strings.TrimSpace(readFile(t, idPath(home)))
	if !idPattern.MatchString(id) {
		t.Fatalf("id file %s = %q, want a lowercase UUIDv4", idPath(home), id)
	}
	notices := 0
	for i := range starts {
		if stdout[i].Len() != 0 {
			notices++
		}
	}
	if notices != 1 {
		t.Fatalf("notices printed = %d, want 1", notices)
	}
	for _, seen := range server.seen() {
		if seen != request(id, "install") {
			t.Fatalf("request %q, want every ping to carry the one stored id %s", seen, id)
		}
	}
	entries, err := os.ReadDir(home)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	if strings.Join(names, " ") != "install-id install-ping-day" {
		t.Fatalf("state dir %s holds %q, want install-id install-ping-day and no scratch", home, names)
	}
}
