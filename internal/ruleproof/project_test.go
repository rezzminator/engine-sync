package ruleproof

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestProjectNeedsEveryEngineThatReadsIt(t *testing.T) {
	i, codexHome := installed(t)
	root := filepath.Join(i.Home, "project")
	putProofFile(t, filepath.Join(root, "AGENTS.md"), "", 0o644)
	expect := func(step, want string) {
		t.Helper()
		if got := i.Project(root, []string{codexHome}); got.Reason != want || got.Proven != (want == "") {
			t.Fatalf("%s: proven %v, %q; want %q", step, got.Proven, got.Reason, want)
		}
	}
	expect("nothing", "Codex "+codexHome+": the hook is not installed; run engine-sync global")
	wire(t, i, codexHome)
	trust(t, codexHome, "", "")
	must(t, i.RecordCodex(codexHome))
	expect("codex alone on this machine", "")
	must(t, os.MkdirAll(filepath.Join(i.Home, ".local", "share", "opencode"), 0o700))
	expect("OpenCode has run", "OpenCode: the hook is not installed; run engine-sync global")
	plugin, err := i.OpenCodePlugin()
	must(t, err)
	putProofFile(t, OpenCodeFile(i.Home), string(plugin), 0o600)
	must(t, i.RecordOpenCode(openCodeDigest(plugin)))
	expect("both", "")
	git := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("git", append([]string{"-C", root}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	git("init", "-q")
	expect("untracked", "")
	git("add", "AGENTS.md")
	expect("tracked", "git tracks an AGENTS.md of this project, so it reaches machines without the hook")
	must(t, os.RemoveAll(filepath.Join(root, ".git")))
	putProofFile(t, filepath.Join(root, ".git"), "gitdir: /nowhere\n", 0o644)
	if got := i.Project(root, []string{codexHome}); got.Proven || !strings.HasPrefix(got.Reason, "ask git whether it tracks AGENTS.md in "+root+": ") {
		t.Fatalf("git fails: %+v", got)
	}
	must(t, os.RemoveAll(filepath.Join(root, ".git")))
	must(t, os.RemoveAll(filepath.Join(i.Home, ".config")))
	must(t, os.RemoveAll(filepath.Join(i.Home, ".local", "share", "opencode")))
	expect("no OpenCode on this machine", "")
	bin := filepath.Join(i.Home, "tools")
	putProofFile(t, filepath.Join(bin, "opencode"), "", 0o755)
	get := i.Get
	i.Get = func(name string) string {
		if name == "PATH" {
			return bin
		}
		return get(name)
	}
	expect("OpenCode installed, never run", "OpenCode: the hook is not installed; run engine-sync global")
}
