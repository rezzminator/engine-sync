package omp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/rezzminator/engine-sync/internal/testjail"
)

func TestLoadAgentMapNamesWhatIsWrong(t *testing.T) {
	file := filepath.Join(testjail.Scratch(t), "map.json")
	for raw, want := range map[string]string{
		`{"version":1,"plugin":"library"}`:                                               "",
		`{"version":1,"plugin":"library","text":[{"from":"a","to":""}]}`:                 "",
		`{"plugin":"library"}`:                                                           "version must be 1, got 0",
		`{"version":1}`:                                                                  `plugin must be a kebab-case name, got ""`,
		`{"version":1,"plugin":"My Library"}`:                                            `got "My Library"`,
		`{"version":1,"plugin":"library","tool":["X"]}`:                                  `unknown field "tool"`,
		`{"version":1,"plugin":"library","plugin":"other"}`:                              "plugin",
		`{"version":1,"plugin":"library","tools":["Read, Write"]}`:                       `tools: "Read, Write" is not one tool name`,
		`{"version":1,"plugin":"library","text":[{"to":"b"}]}`:                           "text[0]: from is empty",
		`{"version":1,"plugin":"library","text":[{"from":"a"}]}`:                         "text[0]: to is missing",
		`{"version":1,"plugin":"library","text":[{"from":"a","to":"b","agents":[]}]}`:    "text[0]: agents is empty",
		`{"version":1,"plugin":"library","text":[{"from":"a","to":"b","agent":["rr"]}]}`: `unknown field "agent"`,
		`{"version":1,"plugin":`:                                                         "map.json: ",
	} {
		putOmp(t, file, raw)
		_, err := loadAgentMap(file)
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("%s: err = %v, want %q", raw, err, want)
		}
	}
}

// TestAgentMapSchemaMatchesTheLoader: docs/omp-map.schema.json publishes the
// keys, the plugin pattern and the required keys the loader holds a map to.
func TestAgentMapSchemaMatchesTheLoader(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "docs", "omp-map.schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	type object struct {
		AdditionalProperties *bool
		Required             []string
		Properties           map[string]struct {
			Pattern string
			Items   json.RawMessage
		}
	}
	var top, entry object
	if err := json.Unmarshal(raw, &top); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(top.Properties["text"].Items, &entry); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		schema   object
		value    any
		required []string
	}{{top, agentMap{}, []string{"version", "plugin"}}, {entry, mapText{}, []string{"from", "to"}}} {
		var keys, published []string
		kind := reflect.TypeOf(c.value)
		for i := range kind.NumField() {
			keys = append(keys, kind.Field(i).Tag.Get("json"))
		}
		for key := range c.schema.Properties {
			published = append(published, key)
		}
		slices.Sort(keys)
		slices.Sort(published)
		if !slices.Equal(keys, published) || !slices.Equal(c.schema.Required, c.required) {
			t.Errorf("%s: schema keys %q required %q, want %q and %q", kind.Name(), published, c.schema.Required, keys, c.required)
		}
		if c.schema.AdditionalProperties == nil || *c.schema.AdditionalProperties {
			t.Errorf("%s: the schema admits unknown keys", kind.Name())
		}
	}
	if got := top.Properties["plugin"].Pattern; got != kebabName.String() {
		t.Errorf("plugin pattern %q, want %q", got, kebabName)
	}
}
