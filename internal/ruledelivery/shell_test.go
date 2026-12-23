package ruledelivery

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rezzminator/engine-sync/internal/testjail"
)

func TestMain(m *testing.M) { os.Exit(testjail.RunTests(m)) }

// ruleTree writes files, each path below a new directory holding its own name.
func ruleTree(t *testing.T, files map[string]string) string {
	t.Helper()
	root := testjail.Scratch(t)
	plant(t, root, files)
	return root
}

func plant(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestShellFiles(t *testing.T) {
	root := ruleTree(t, map[string]string{
		"sub/a.txt": "", "sub/b.txt": "", "sub/my file.txt": "", "top.go": "", "other/a.txt": "", "home/note.md": "", ".git/HEAD": "",
	})
	for _, tc := range []struct{ command, want string }{
		{"cd sub && cat a.txt | head", "sub/a.txt"},
		{"cd sub; wc -l < b.txt", "sub/b.txt"},
		{"pushd sub; cat a.txt; popd; cat top.go", "sub/a.txt top.go"},
		{"make -Csub a.txt", "sub/a.txt"},
		{"(cd sub && cat a.txt); cat top.go", "sub/a.txt top.go"},
		{"cd sub | cat b.txt", "b.txt"},
		{"cat > sub/new.txt <<'EOF'\ncat top.go\nEOF", "sub/new.txt"},
		{"make 2>&1 | tee sub/out.log > /dev/null", "/dev/null sub/out.log"},
		{"sed -n 1,5p sub/a.txt", "sub/a.txt"},
		{"git diff -- sub/gone.txt", "sub/gone.txt"},
		{"git -C sub log -p a.txt", "sub/a.txt"},
		{"go -C sub vet a.txt", "sub/a.txt"},
		{"make --directory=sub a.txt", "sub/a.txt"},
		{"grep -C 3 x top.go", "top.go"},
		{"git show HEAD:sub/a.txt", "sub/a.txt"},
		{"head sub/*.txt", "sub/a.txt sub/b.txt sub/my file.txt"},
		{"ls sub/{a,b}.txt", "sub/a.txt sub/b.txt"},
		{`cat "sub/my file.txt"`, "sub/my file.txt"},
		{`cat sub/my\ file.txt`, "sub/my file.txt"},
		{"cat ~/note.md $HOME/note.md", "home/note.md"},
		{"F=sub/a.txt; cat $F", "sub/a.txt"},
		{"cat $UNSET/a.txt sub/$x", ""},
		{"for f in sub/a.txt; do cat top.go; done", "sub/a.txt top.go"},
		{`if [[ -f sub/a.txt ]]; then cat top.go; fi`, "sub/a.txt top.go"},
		{`bash -lc "cd sub && cat b.txt"`, "sub/b.txt"},
		{`x=$(cat sub/a.txt)`, "sub/a.txt"},
		{"diff <(cat sub/a.txt) sub/b.txt", "sub/a.txt sub/b.txt"},
		{"cd $WHERE && cat a.txt", ""},
		{"cd - && cat top.go", ""},
		{"cd && cat note.md", "home/note.md"},
		{"echo sub/a.txt", ""},
		{"go vet ./sub", ""},
		{"tool --config=sub/a.txt", "sub/a.txt"},
		{"dd of=sub/b.txt", "sub/b.txt"},
		{"grep -n x top.go:12", "top.go"},
		{"./run.sh top.go::selector", "run.sh top.go"},
		{"apply_patch <<'EOF'\n*** Begin Patch\n*** Update File: sub/a.txt\n*** Move to: sub/c.txt\nEOF", "sub/a.txt sub/c.txt"},
		{"cat sub/a.txt 'unclosed", "sub/a.txt"},
		{"sed -i s/top.go/x/ sub/a.txt", "sub/a.txt"},
		{"", ""},
	} {
		got := parseShell(tc.command).files(root, filepath.Join(root, "home"))
		for i, path := range got {
			got[i] = strings.TrimPrefix(path, root+"/")
		}
		slices.Sort(got)
		if have := strings.Join(slices.Compact(got), " "); have != tc.want {
			t.Errorf("%q names %q, want %q", tc.command, have, tc.want)
		}
	}
}
