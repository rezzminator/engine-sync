package ruledelivery

import (
	"slices"
	"testing"
)

// The expected column is what Claude Code 2.1 loaded for each pattern.
func TestGlobsMatchAsClaudeCodeDoes(t *testing.T) {
	for _, tc := range []struct {
		scope []string
		path  string
		want  bool
	}{
		{[]string{"a.go"}, "deep/down/a.go", true},
		{[]string{"A.GO"}, "a.go", true},
		{[]string{"sub"}, "sub/x/y.txt", true},
		{[]string{"x06/a.go"}, "y/x06/a.go", false},
		{[]string{"x02/*"}, "x02/deep/file.txt", true},
		{[]string{"x03/**"}, "x03/deep/file.txt", true},
		{[]string{"x03/**"}, "x03", false},
		{[]string{"x04/"}, "x04/file.txt", true},
		{[]string{"x04/"}, "x04", false},
		{[]string{"/x05/a.go"}, "x05/a.go", true},
		{[]string{"/a.go"}, "x05/a.go", false},
		{[]string{"**/x19/*"}, "one/two/x19/f", true},
		{[]string{"**/*.go"}, ".dot/a.go", true},
		{[]string{"a/**/b"}, "a/b", true},
		{[]string{"a/**/b"}, "a/x/y/b", true},
		{[]string{"?.go"}, "a.go", true},
		{[]string{"?.go"}, "ab.go", false},
		{[]string{"[ab].go"}, "b.go", true},
		{[]string{"[!ab].go"}, "b.go", false},
		{[]string{"*.{go,{ts,js}}"}, "a.js", true},
		{[]string{"f{1..3}"}, "f2", false},
		{[]string{"f{1..3}/{a,b}"}, "f{1..3}/b", true},
		{[]string{"x/*.go, y/*.{ts,js}"}, "y/a.ts", true},
		{[]string{"*.go", "!b.go"}, "b.go", false},
		{[]string{"*.go", "!b.go"}, "a.go", true},
		{[]string{"./a.go"}, "a.go", false},
		{[]string{"/work/a.go"}, "a.go", false},
		{[]string{"@(a|b).go"}, "a.go", false},
		{[]string{"a.go # note"}, "a.go", false},
		{[]string{"my file.go"}, "my file.go", true},
		{[]string{"[.go"}, "[.go", false},
		{[]string{"#x", "", "/"}, "x", false},
	} {
		if got := compileGlobs(tc.scope).match(tc.path); got != tc.want {
			t.Errorf("%q matches %q = %v, want %v", tc.scope, tc.path, got, tc.want)
		}
	}
}

func TestExpandBraces(t *testing.T) {
	for pattern, want := range map[string][]string{
		"a":         {"a"},
		"{a,b}/{c}": {"a/{c}", "b/{c}"},
		"x{a,b{c,d}}": {
			"xa", "xbc", "xbd",
		},
		"{a,b": {"{a,b"},
	} {
		if got := expandBraces(pattern); !slices.Equal(got, want) {
			t.Errorf("expandBraces(%q) = %q, want %q", pattern, got, want)
		}
	}
}
