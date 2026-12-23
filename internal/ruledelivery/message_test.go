package ruledelivery

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestPackHoldsTheLimit(t *testing.T) {
	line := strings.Repeat("x", 99) + "\n"
	sized := func(key string, bytes int) block {
		return block{Key: key, Path: "/r/" + key, Text: strings.Repeat(line, bytes/100+1)[:bytes-1] + "\n"}
	}
	room := outputLimit - len(preamble)
	for _, tc := range []struct {
		name   string
		limit  int
		blocks []block
		bytes  int
		rest   string
	}{
		{"nothing", outputLimit, nil, 0, ""},
		{"at the limit", outputLimit, []block{sized("a", room)}, outputLimit, ""},
		{"one past it is cut at a line", outputLimit, []block{sized("a", room+1)}, len(preamble) + room/100*100, "a"},
		{"a whole rule waits", outputLimit, []block{sized("a", 5000), sized("b", 5000), sized("c", 1000)}, len(preamble) + 6000, "b"},
		{"no limit", 0, []block{sized("a", 20000)}, len(preamble) + 20000, ""},
	} {
		out := message{limit: tc.limit, blocks: tc.blocks}
		text, rest := out.pack()
		keys := ""
		for _, b := range rest {
			keys += b.Key
		}
		if len(text) != tc.bytes || keys != tc.rest {
			t.Errorf("%s: %d bytes, %q left; want %d, %q", tc.name, len(text), keys, tc.bytes, tc.rest)
		}
		if tc.name == "one past it is cut at a line" && text[len(preamble):]+rest[0].Text != tc.blocks[0].Text {
			t.Errorf("%s: the two parts are not the rule", tc.name)
		}
	}
}

func TestPackNeverSplitsACharacter(t *testing.T) {
	text := "\xff" + strings.Repeat("é", outputLimit)
	out := message{limit: outputLimit, blocks: []block{{Key: "a", Path: "/r/a", Text: text}}}
	sent, rest := out.pack()
	if len(rest) != 1 || sent[len(preamble):]+rest[0].Text != text || !utf8.RuneStart(rest[0].Text[0]) {
		t.Fatalf("%d bytes sent, %d blocks left, or a character was split", len(sent), len(rest))
	}
}
