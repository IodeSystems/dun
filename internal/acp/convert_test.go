package acp

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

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

// The ask node is never a plan entry (Carl 2026-12-11): a plan of only it
// sends entries: [], which clears the editor's plan; beside other steps it
// is left out of the entries and of /plan's text.
func TestPlanEntries_SkipsAskNode(t *testing.T) {
	ask := proto.PlanNode{ID: "1", Title: "Current ask: talk to me", Status: "doing", Details: "talk to me\n\n" + proto.AskTag}
	if e := planEntries(&proto.Plan{Rows: []proto.PlanNode{ask}}, nil, time.Now()); e == nil || len(e) != 0 {
		t.Fatalf("only the ask node: %#v, want an empty, non-nil list", e)
	}
	p := &proto.Plan{Total: 2, Rows: []proto.PlanNode{ask, {ID: "2", Title: "run the tests", Status: "todo"}}}
	e := planEntries(p, nil, time.Now())
	if len(e) != 1 || e[0].Content != "run the tests" {
		t.Fatalf("entries: %#v", e)
	}
	if got := planText(p); got != "plan: 0 of 1 done\n- run the tests (todo)" {
		t.Errorf("planText = %q", got)
	}
	if got := planText(&proto.Plan{Total: 1, Rows: []proto.PlanNode{ask}}); got != "plan: empty" {
		t.Errorf("planText of only the ask = %q", got)
	}
}

// Over the wire: a plan event of only the ask node reaches the editor as a
// plan with no entries, after a real plan, so the editor's is cleared.
func TestPlanSent_AskNodeClears(t *testing.T) {
	r := newRig(t)
	r.newSession()
	r.ed.take()
	r.d.emit(&proto.Plan{Rows: []proto.PlanNode{{ID: "2", Title: "edit", Status: "doing"}}})
	if plan, _ := planSent(t, r); plan == nil || len(plan.Entries) != 1 {
		t.Fatalf("first: %+v", plan)
	}
	r.d.emit(&proto.Plan{Rows: []proto.PlanNode{{ID: "1", Title: "Current ask: talk to me", Status: "doing", Details: proto.AskTag}}})
	plan, _ := planSent(t, r)
	if plan == nil || plan.Entries == nil || len(plan.Entries) != 0 {
		t.Fatalf("after the ask-only plan: %+v", plan)
	}
	b, err := json.Marshal(plan)
	if err != nil || !strings.Contains(string(b), `"entries":[]`) {
		t.Errorf("wire form %s (%v), want entries: []", b, err)
	}
}
