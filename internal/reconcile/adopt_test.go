package reconcile_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rezzminator/engine-sync/internal/artifact"
	"github.com/rezzminator/engine-sync/internal/reconcile"
	"github.com/rezzminator/engine-sync/internal/testjail"
)

func TestRunAdoptingMovesOnlyUnownedRegularFiles(t *testing.T) {
	for _, tc := range []struct {
		name  string
		kind  artifact.Kind
		merge bool
		plant func(t *testing.T, path string)
		moved bool
	}{
		{name: "regular file", plant: func(t *testing.T, p string) { adoptWrite(t, p, "hand\n") }, moved: true},
		{name: "directory", plant: func(t *testing.T, p string) { adoptWrite(t, filepath.Join(p, "child"), "x") }},
		{name: "link", plant: func(t *testing.T, p string) {
			adoptWrite(t, p+".real", "hand\n")
			if err := os.Symlink(p+".real", p); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "region", kind: artifact.Region, plant: func(t *testing.T, p string) { adoptWrite(t, p, "hand\n") }},
		// A merged output keeps the hand-written keys: moving the file would drop them.
		{name: "merged", merge: true, plant: func(t *testing.T, p string) { adoptWrite(t, p, "hand\n") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, adoptDir := testjail.Scratch(t), testjail.Scratch(t)
			path := filepath.Join(root, "out.md")
			tc.plant(t, path)
			content := artifact.Marker(artifact.Markdown, "source") + "\nnew\n"
			outputs := func() []artifact.Artifact {
				output := artifact.Artifact{Path: path, Kind: tc.kind, Content: []byte(content)}
				if tc.merge {
					output.Merge = func(raw []byte) ([]byte, []string, []string) { return append(raw, content...), nil, nil }
				}
				return []artifact.Artifact{output}
			}
			roots := []artifact.Root{{Path: root}}
			wantDest := filepath.Join(adoptDir, "out.md")

			// Plan: one adopt row, nothing moves, the write is planned.
			plan, err := reconcile.RunAdopting(outputs(), reconcile.Plan, roots, root, adoptDir)
			if err != nil {
				t.Fatal(err)
			}
			if tc.moved {
				if len(plan.Actions) != 2 || plan.Actions[1] != (reconcile.Action{Kind: "adopt", Path: path, Target: wantDest}) {
					t.Fatalf("plan actions = %#v", plan.Actions)
				}
				if len(plan.Problems) != 1 || plan.Problems[0] != "STALE "+path || len(plan.Rebuildable) != 1 {
					t.Fatalf("plan problems = %#v rebuildable = %#v", plan.Problems, plan.Rebuildable)
				}
				if got := adoptRead(t, path); got != "hand\n" {
					t.Fatalf("plan touched %s: %q", path, got)
				}
			} else if tc.kind == artifact.Region {
				// A region is written in place, never a conflict, never moved.
				if len(plan.Problems) != 1 || plan.Problems[0] != "STALE "+path || len(plan.Actions) != 1 || plan.Actions[0].Kind != "write" {
					t.Fatalf("region plan = %#v", plan)
				}
			} else if len(plan.Problems) != 1 || !strings.HasPrefix(plan.Problems[0], "CONFLICT ") || len(plan.Actions) != 0 {
				t.Fatalf("plan = %#v", plan)
			}

			// Build with the flag.
			built, err := reconcile.RunAdopting(outputs(), reconcile.Build, roots, root, adoptDir)
			if err != nil {
				t.Fatal(err)
			}
			if tc.moved {
				if len(built.Problems) != 0 || adoptRead(t, path) != content || adoptRead(t, wantDest) != "hand\n" ||
					built.Warnings[0] != "adopted "+path+" -> "+wantDest {
					t.Fatalf("build = %#v, written %q, moved %q", built, adoptRead(t, path), adoptRead(t, wantDest))
				}
				return
			}
			if tc.kind == artifact.Region {
				if len(built.Problems) != 0 || adoptRead(t, path) != content {
					t.Fatalf("region build = %#v, wrote %q", built, adoptRead(t, path))
				}
			} else if len(built.Problems) != 1 || !strings.HasPrefix(built.Problems[0], "CONFLICT ") {
				t.Fatalf("build problems = %#v", built.Problems)
			}
			if _, err := os.Lstat(wantDest); !os.IsNotExist(err) {
				t.Fatalf("something moved to %s: %v", wantDest, err)
			}
		})
	}
}

func TestRunWithoutAdoptKeepsTheConflict(t *testing.T) {
	root := testjail.Scratch(t)
	path := filepath.Join(root, "out.md")
	adoptWrite(t, path, "hand\n")
	got := reconcile.Run([]artifact.Artifact{{Path: path, Content: []byte(artifact.Marker(artifact.Markdown, "source"))}}, reconcile.Build, []artifact.Root{{Path: root}})
	if len(got.Problems) != 1 || got.Problems[0] != "CONFLICT "+path+" — exists without a generated marker; not touching it" || adoptRead(t, path) != "hand\n" {
		t.Fatalf("problems = %#v", got.Problems)
	}
}

func TestRunAdoptingTakesTheNextFreeDestination(t *testing.T) {
	root, adoptDir := testjail.Scratch(t), testjail.Scratch(t)
	path := filepath.Join(root, "out.md")
	adoptWrite(t, path, "hand\n")
	adoptWrite(t, filepath.Join(adoptDir, "out.md"), "earlier\n")
	if _, err := reconcile.RunAdopting([]artifact.Artifact{{Path: path, Content: []byte(artifact.Marker(artifact.Markdown, "source"))}}, reconcile.Build, []artifact.Root{{Path: root}}, root, adoptDir); err != nil {
		t.Fatal(err)
	}
	if adoptRead(t, filepath.Join(adoptDir, "out.md")) != "earlier\n" || adoptRead(t, filepath.Join(adoptDir, "out.1.md")) != "hand\n" {
		t.Fatal("adopted file replaced an earlier one or is not at out.1.md")
	}
}

func adoptWrite(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func adoptRead(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestRunAdoptingKeepsAFileTheMoveRefuses(t *testing.T) {
	root, adoptDir := testjail.Scratch(t), testjail.Scratch(t)
	path := filepath.Join(root, "out.md")
	adoptWrite(t, path, "hand\n")
	refusal := errors.New("move refused")
	restore := reconcile.SetMoveFile(func(string, string) error { return refusal })
	defer restore()
	got, err := reconcile.RunAdopting([]artifact.Artifact{{Path: path, Content: []byte(artifact.Marker(artifact.Markdown, "source"))}}, reconcile.Build, []artifact.Root{{Path: root}}, root, adoptDir)
	if err != nil {
		t.Fatal(err)
	}
	wantWarning := path + " not adopted: move to " + filepath.Join(adoptDir, "out.md") + ": move refused"
	wantProblem := "CONFLICT " + path + " — exists without a generated marker; not touching it"
	if len(got.Warnings) == 0 || got.Warnings[0] != wantWarning || len(got.Problems) != 1 || got.Problems[0] != wantProblem || adoptRead(t, path) != "hand\n" {
		t.Fatalf("warnings = %#v, want first %q; problems = %#v, want [%q]; %s = %q", got.Warnings, wantWarning, got.Problems, wantProblem, path, adoptRead(t, path))
	}
}

func TestWriteReceiptProvesOnlyARegularFileOutput(t *testing.T) {
	dir := testjail.Scratch(t)
	path := filepath.Join(dir, "copy")
	seed := artifact.Artifact{Path: path, Content: []byte("written\n"), Source: filepath.Join(dir, "source")}
	built := reconcile.Run([]artifact.Artifact{seed}, reconcile.Build, []artifact.Root{{Path: path, ValidateOnly: true}})
	if len(built.Problems) != 0 || built.Wrote != 1 {
		t.Fatalf("seed problems=%q wrote=%d", built.Problems, built.Wrote)
	}
	owns := func(string) (bool, error) { return false, nil }
	file := artifact.Artifact{Path: path, Content: []byte("next\n"), Source: filepath.Join(dir, "source")}

	adoptions, err := reconcile.Adoptable([]artifact.Artifact{file}, owns, dir, filepath.Join(dir, "adopted"))
	if err != nil || len(adoptions) != 0 {
		t.Fatalf("a receipt-proven file was offered for adoption: %d err=%v", len(adoptions), err)
	}

	link := reconcile.Result{}
	reconcile.LinkArtifact(&link, artifact.Artifact{Path: path, Kind: artifact.Link, Target: filepath.Join(dir, "source")}, reconcile.Build, owns)
	want := "CONFLICT " + path + " — exists without a generated marker; not touching it"
	if len(link.Problems) != 1 || link.Problems[0] != want || link.Wrote != 0 {
		t.Fatalf("link over a written file: problems=%q wrote=%d, want %q", link.Problems, link.Wrote, want)
	}

	// A link standing at the path is not the file that was written, whatever it
	// points to.
	elsewhere := filepath.Join(dir, "elsewhere")
	if err := os.WriteFile(elsewhere, []byte("written\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, path); err != nil {
		t.Fatal(err)
	}
	over := reconcile.Result{}
	reconcile.FileArtifact(&over, file, reconcile.Build, owns)
	refusal := "CONFLICT " + path + " — differs from " + file.Source + " and engine-sync cannot prove it wrote it; preserved; move it aside before rebuilding"
	if len(over.Problems) != 1 || over.Problems[0] != refusal || over.Wrote != 0 {
		t.Fatalf("file over a link: problems=%q wrote=%d, want %q", over.Problems, over.Wrote, refusal)
	}
}
