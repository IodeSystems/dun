package acp

import (
	"strings"
	"testing"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/iodesystems/dun/proto"
)

func TestSlashText(t *testing.T) {
	table := "server   state  tools\nfiles    on     12\ngit      off    3\n"
	for _, c := range []struct {
		in    string
		fence bool
	}{
		{"no jobs", false},
		{"effort: high\nmodel: x", false},
		{table, true},
		{"jobs:\n  1 running\n  2 done", true},
		{"one  gap only", false},
		{"┌─┐\n└─┘", true},
		{"see:\n```\na  b\nc  d\n```", false},
	} {
		got := slashText(c.in)
		if fenced := strings.HasPrefix(got, "```"); fenced != c.fence {
			t.Errorf("%q: fenced %v, want %v: %q", c.in, fenced, c.fence, got)
		}
		if c.fence && !strings.Contains(got, strings.TrimRight(c.in, "\n")) {
			t.Errorf("%q: text changed: %q", c.in, got)
		}
	}
}

// A command's reply in columns reaches the editor in a code block.
func TestSlashReplyTable(t *testing.T) {
	r := newRig(t)
	r.d.state = []any{&proto.Commands{Items: []proto.CommandSpec{{Name: "mcp", Description: "mcp"}}}}
	sid := r.newSession()
	ch := r.prompt(sid, "/mcp")
	r.d.next()
	r.d.emit(&proto.ControlEvent{ID: "mcp", Message: "id     state\nfiles  on\ngit    off"})
	if res := waitPrompt(t, ch); res.stop != sdk.StopReasonEndTurn {
		t.Fatalf("prompt: %+v", res)
	}
	said := r.ed.waitSaid(t, "files  on")
	if !strings.HasPrefix(said, "```\nid     state\n") || !strings.HasSuffix(said, "```\n") {
		t.Errorf("said %q", said)
	}
}
