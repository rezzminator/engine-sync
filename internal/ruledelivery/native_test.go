package ruledelivery

import (
	"strings"
	"testing"
)

// The expected column is what Claude Code 2.1 loaded for each shape.
func TestNativeLoads(t *testing.T) {
	root := ruleTree(t, map[string]string{"sub/a.go": "", "sub/b.go": ""})
	for _, tc := range []struct{ command, want string }{
		{"cat sub/a.go", waitNative},
		{"cat -n sub/a.go", waitNative},
		{"head -3 sub/a.go && tail -2 sub/b.go", waitNative},
		{"head -n 3 sub/a.go", waitNative},
		{"nl sub/a.go", waitNative},
		{"echo x; sed -n '1,2p' sub/a.go", waitNative},
		{"cd ROOT && cat sub/a.go", waitNative},
		{"grep -n x sub/a.go", waitOutput},
		{"grep x sub/a.go && true", ""},
		{"cd ROOT; cat sub/a.go", ""},
		{"cd sub && cat a.go", ""},
		{"cat sub/a.go | head", ""},
		{"cat sub/a.go sub/b.go", ""},
		{"cat sub/a.go > /dev/null", ""},
		{"cat sub/*.go", ""},
		{"cat -A sub/a.go", ""},
		{"tail -n +5 sub/a.go", ""},
		{"head -c 5 sub/a.go", ""},
		{"sed -n '1,$p' sub/a.go", ""},
		{"wc sub/a.go", ""},
		{"cat sub/gone.go", ""},
		{"cat sub/a.go; ls", ""},
		{"cat $F", ""},
	} {
		command := strings.ReplaceAll(tc.command, "ROOT", root)
		if got := parseShell(command).nativeLoads(root, root)[root+"/sub/a.go"]; got != tc.want {
			t.Errorf("%q waits %q, want %q", tc.command, got, tc.want)
		}
	}
	if got := parseShell("cat sub/a.go").nativeLoads(root, root+"/other"); len(got) != 0 {
		t.Errorf("a file outside the session's project waits %v, want none", got)
	}
}
