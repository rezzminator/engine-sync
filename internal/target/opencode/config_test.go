package opencode

import (
	"encoding/json"
	"github.com/rezzminator/engine-sync/internal/config"
	"github.com/rezzminator/engine-sync/internal/testjail"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestSerializeConfigKeepsUnownedKey(t *testing.T) {
	raw := json.RawMessage(`"fixture"`)
	got := serializeOpenCodeConfig(map[string]json.RawMessage{"model": raw}, nil, false)
	if !strings.Contains(got, `"model": "fixture"`) {
		t.Fatalf("config dropped unowned key: %s", got)
	}
}

// TestSerializeConfigDeniesGitWritesInAFixedOrderAfterAllow reads the emitted
// bash rules the way OpenCode does — each pattern a whole-command glob, the
// last match winning — and asks real commands: every Git write verb, bare or
// behind `git -C <dir>`, is denied; a read-only command whose words merely
// start with or contain a verb (`git merge-base`, a path `src/reset.go`)
// still runs.
func TestSerializeConfigDeniesGitWritesInAFixedOrderAfterAllow(t *testing.T) {
	policy := config.OpenCode{}
	if err := json.Unmarshal([]byte(`{"permission":{"bash":{"*":"allow","git commit":"deny","git commit *":"deny","git -* commit":"deny","git -* commit *":"deny","git push":"deny","git push *":"deny","git -* push":"deny","git -* push *":"deny","git tag":"deny","git tag *":"deny","git -* tag":"deny","git -* tag *":"deny","git merge":"deny","git merge *":"deny","git -* merge":"deny","git -* merge *":"deny","git rebase":"deny","git rebase *":"deny","git -* rebase":"deny","git -* rebase *":"deny","git reset":"deny","git reset *":"deny","git -* reset":"deny","git -* reset *":"deny","git cherry-pick":"deny","git cherry-pick *":"deny","git -* cherry-pick":"deny","git -* cherry-pick *":"deny","git revert":"deny","git revert *":"deny","git -* revert":"deny","git -* revert *":"deny","git am":"deny","git am *":"deny","git -* am":"deny","git -* am *":"deny","gh release*":"deny"}}}`), &policy); err != nil {
		t.Fatal(err)
	}
	got := serializeOpenCodeConfig(nil, nil, false, policy)
	var config struct {
		Permission struct {
			Bash json.RawMessage `json:"bash"`
		} `json:"permission"`
	}
	if err := json.Unmarshal(parseOpenCodeJSONC([]byte(got)), &config); err != nil {
		t.Fatalf("decode %s: %v", got, err)
	}
	decoder := json.NewDecoder(strings.NewReader(string(config.Permission.Bash)))
	if _, err := decoder.Token(); err != nil {
		t.Fatalf("bash rules %s: %v", config.Permission.Bash, err)
	}
	var patterns, actions []string
	for decoder.More() {
		key, keyErr := decoder.Token()
		value, valueErr := decoder.Token()
		if keyErr != nil || valueErr != nil {
			t.Fatalf("bash rules %s: %v %v", config.Permission.Bash, keyErr, valueErr)
		}
		patterns = append(patterns, key.(string))
		actions = append(actions, value.(string))
	}
	if len(patterns) == 0 || patterns[0] != "*" || actions[0] != "allow" {
		t.Fatalf("bash rules must open with \"*\": allow so every deny after it wins: %s", config.Permission.Bash)
	}
	decide := func(command string) string {
		action := ""
		for index, pattern := range patterns {
			glob := "^" + strings.ReplaceAll(regexp.QuoteMeta(pattern), `\*`, ".*") + "$"
			if regexp.MustCompile(glob).MatchString(command) {
				action = actions[index]
			}
		}
		return action
	}
	for command, want := range map[string]string{
		"git commit -m fix":                   opencodeDeny,
		"git commit":                          opencodeDeny,
		"git push origin develop":             opencodeDeny,
		"git tag v1.2.3":                      opencodeDeny,
		"git merge feature":                   opencodeDeny,
		"git rebase -i HEAD~2":                opencodeDeny,
		"git reset --hard":                    opencodeDeny,
		"git cherry-pick abc123":              opencodeDeny,
		"git revert abc123":                   opencodeDeny,
		"git am < patch.mbox":                 opencodeDeny,
		"git -C repo commit -m fix":           opencodeDeny,
		"git -C /work/repo push":              opencodeDeny,
		"git -C repo am":                      opencodeDeny,
		"gh release create v1.2.3":            opencodeDeny,
		"git status":                          "allow",
		"git merge-base --is-ancestor a b":    "allow",
		"git -C repo merge-base a b":          "allow",
		"git -C repo diff -- src/reset.go":    "allow",
		"git -C repo log -- ambient.go":       "allow",
		"git -C repo show HEAD:amend/file.go": "allow",
		"go test ./...":                       "allow",
	} {
		if got := decide(command); got != want {
			t.Errorf("OpenCode would %s %q, want %s", got, command, want)
		}
	}
}

func TestReviewJSONCForms(t *testing.T) {
	raw := []byte("{/* comment */ \"theme\": \"sample\", \"url\": \"https://example.invalid/x/*y\",}")
	var object map[string]json.RawMessage
	if e := json.Unmarshal(parseOpenCodeJSONC(raw), &object); e != nil || string(object["theme"]) != `"sample"` {
		t.Fatalf("valid JSONC rejected: %s %v", parseOpenCodeJSONC(raw), e)
	}
}

// A server the config's mcp block holds that no source serves any more (a
// plugin's server renamed away) is gone after the next build; an unowned key stays.
func TestOpenCodeBuildDropsAServerNoSourceServes(t *testing.T) {
	root := testjail.Scratch(t)
	home := filepath.Join(root, "home")
	config := filepath.Join(root, ".opencode", "opencode.jsonc")
	writeOpenCodeFixture(t, filepath.Join(root, ".mcp.json"), `{"mcpServers":{"local":{"command":"app"}}}`)
	if result, err := Compile(Options{Root: root, Home: home, Mode: ModeBuild}); err != nil || !result.OK {
		t.Fatalf("first build result=%#v err=%v", result, err)
	}
	built, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}
	stale := strings.Replace(string(built), `"mcp": {`,
		`"model": "mine",`+"\n  "+`"mcp": {`+"\n    "+`"forward-compaction": {"type": "local", "command": ["old"]},`, 1)
	if stale == string(built) {
		t.Fatalf("no mcp block to seed in %s:\n%s", config, built)
	}
	writeOpenCodeFixture(t, config, stale)
	if result, err := Compile(Options{Root: root, Home: home, Mode: ModeBuild}); err != nil || !result.OK {
		t.Fatalf("rebuild result=%#v err=%v", result, err)
	}
	rebuilt, _ := os.ReadFile(config)
	var got struct {
		Model string                     `json:"model"`
		MCP   map[string]json.RawMessage `json:"mcp"`
	}
	if err := json.Unmarshal(parseOpenCodeJSONC(rebuilt), &got); err != nil {
		t.Fatalf("parse %s: %v", config, err)
	}
	servers := slices.Sorted(maps.Keys(got.MCP))
	if got.Model != "mine" || !slices.Equal(servers, []string{"local"}) {
		t.Fatalf("%s: model %q servers %v, want mine and [local]:\n%s", config, got.Model, servers, rebuilt)
	}
}
