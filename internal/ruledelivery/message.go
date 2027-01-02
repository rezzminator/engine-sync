package ruledelivery

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"
)

// block is one rule's text as the model reads it.
type block struct {
	Key, Path, Owner, Text string
}

func newBlock(key string, m match, path, body string) block {
	named := ""
	if len(m.files) != 0 {
		named = fmt.Sprintf(" matched=%q", m.files[0])
	}
	return block{Key: key, Path: path, Owner: m.owner, Text: fmt.Sprintf("<rule path=%q%s>\n%s\n</rule>\n", path, named, strings.TrimSpace(body))}
}

// pointer names a rule whose text did not fit.
func (b block) pointer() string {
	return fmt.Sprintf("Read %s in full and follow it: its text did not fit here.\n", b.Path)
}

const preamble = "Rules for the files this call names. Follow them:\n"

// message collects blocks up to limit bytes; 0 is no limit.
type message struct {
	limit  int
	blocks []block
}

func (m *message) add(b block) { m.blocks = append(m.blocks, b) }

// pack is the text that fits, and the blocks left for the call's next hook:
// whole rules first, a rule longer than the limit cut at a line end (between characters when none fits).
func (m *message) pack() (string, []block) {
	if len(m.blocks) == 0 {
		return "", nil
	}
	out := preamble
	var rest []block
	for _, b := range m.blocks {
		room := m.limit - len(out)
		switch {
		case m.limit == 0 || len(b.Text) <= room:
			out += b.Text
		case len(b.Text) > m.limit-len(preamble) && out == preamble:
			cut := strings.LastIndexByte(b.Text[:room], '\n') + 1
			if cut == 0 {
				for cut = room; cut > 0 && !utf8.RuneStart(b.Text[cut]); cut-- {
				}
				if cut == 0 {
					cut = room // no rune starts in the window: not UTF-8
				}
			}
			out += b.Text[:cut]
			b.Text = b.Text[cut:]
			rest = append(rest, b)
		default:
			rest = append(rest, b)
		}
	}
	if out == preamble {
		out = ""
	}
	return out, rest
}

// hookAnswer adds text to the model's context and decides nothing else;
// folders are for the omp extension, which loads their context files.
func hookAnswer(event, text string, folders []string) string {
	answer := map[string]any{"hookSpecificOutput": map[string]string{"hookEventName": event, "additionalContext": text}}
	if len(folders) != 0 {
		answer["folders"] = folders
	}
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	// A map of strings always encodes.
	_ = encoder.Encode(answer)
	return out.String()
}
