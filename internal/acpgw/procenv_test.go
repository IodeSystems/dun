package acpgw

import (
	"encoding/json"
	"testing"
)

// slashPrompt: a prompt opens with a slash command when its first non-empty
// text block starts with "/"; anything else is conversation (procenv.go).
func TestSlashPrompt(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		blocks []json.RawMessage
		want   bool
	}{
		{"a command", []json.RawMessage{textBlock("/clear")}, true},
		{"a command with arguments", []json.RawMessage{textBlock("/model gpt")}, true},
		{"a command after an empty block", []json.RawMessage{textBlock(""), textBlock("/clear")}, true},
		{"a command after whitespace", []json.RawMessage{textBlock("  "), textBlock("/clear")}, true},
		{"words", []json.RawMessage{textBlock("hello")}, false},
		{"a slash inside words", []json.RawMessage{textBlock("a/b")}, false},
		{"empty", nil, false},
		{"only empty text", []json.RawMessage{textBlock(""), textBlock("  ")}, false},
		{"a block with no text", []json.RawMessage{json.RawMessage(`{"type":"image"}`), textBlock("/clear")}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := slashPrompt(c.blocks); got != c.want {
				t.Fatalf("slashPrompt(%+v) = %v, want %v", c.blocks, got, c.want)
			}
		})
	}
}
