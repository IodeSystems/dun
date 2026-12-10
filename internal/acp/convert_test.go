package acp

import (
	"testing"

	"github.com/iodesystems/dun/proto"
)

// The ask node is bookkeeping: no "Left open" line for it (Carl 2026-12-09).
func TestOpenNote_SkipsAskNode(t *testing.T) {
	p := &proto.Plan{Rows: []proto.PlanNode{
		{ID: "1", Title: "Current ask: fix it", Status: "doing", Details: "fix it\n\n" + proto.AskTag},
	}}
	if got := openNote(p); got != "" {
		t.Errorf("openNote = %q, want empty", got)
	}
	p.Rows = append(p.Rows, proto.PlanNode{ID: "2", Title: "run the tests", Status: "todo"})
	if got := openNote(p); got != "Left open:\n- run the tests (todo)" {
		t.Errorf("openNote = %q", got)
	}
}
