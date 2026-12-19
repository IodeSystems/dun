package acp

import (
	"testing"
	"time"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/iodesystems/dun/proto"
)

// A doing step a child owns says the child's state; other entries do not.
func TestPlanEntries_ChildState(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	p := &proto.Plan{Rows: []proto.PlanNode{
		{ID: "1", Title: "build", Status: "doing", Owner: "child 2"},
		{ID: "2", Title: "test", Status: "doing", Owner: "child 3"},
		{ID: "3", Title: "docs", Status: "doing", Owner: "agent:4"},
		{ID: "4", Title: "mine", Status: "doing", Owner: "parent"},
		{ID: "5", Title: "done", Status: "done", Owner: "child 2"},
		{ID: "6", Title: "gone", Status: "doing", Owner: "child 9"},
	}}
	agents := map[int]proto.AgentInfo{
		2: {ID: 2, State: "running"},
		3: {ID: 3, State: proto.AgentWaitingJob, WaitSince: now.Add(-12*time.Minute - 30*time.Second).Unix()},
		4: {ID: 4, State: "idle"},
	}
	want := []string{"build (child 2: working)", "test (child 3: waiting on job, 12m)", "docs (child 4: idle)",
		"mine", "done", "gone (child 9: unknown)"}
	got := planEntries(p, agents, now)
	for i, w := range want {
		if got[i].Content != w {
			t.Errorf("entry %d: %q, want %q", i, got[i].Content, w)
		}
	}
}

// An agents event that changes a child's state sends the plan again.
func TestPlanResentOnAgents(t *testing.T) {
	r := newRigCaps(t, sdk.ClientCapabilities{Plan: &sdk.PlanCapabilities{}})
	r.newSession()
	r.ed.take()
	r.d.emit(&proto.Agents{Agents: []proto.AgentInfo{{ID: 2, State: "running"}}},
		&proto.Plan{Rows: []proto.PlanNode{{ID: "1", Title: "build", Status: "doing", Owner: "child 2"}}})
	if _, upd := planSent(t, r); upd == nil || upd.Plan.Items.Entries[0].Content != "build (child 2: working)" {
		t.Fatalf("first: %+v", upd)
	}
	r.d.emit(&proto.Agents{Agents: []proto.AgentInfo{{ID: 2, State: "idle"}}})
	if _, upd := planSent(t, r); upd == nil || upd.Plan.Items.Entries[0].Content != "build (child 2: idle)" {
		t.Fatalf("after the agents event: %+v", upd)
	}
}

// A step a child owns names the child and the step's own title in _meta
// (dun.child, dun.title): the desk links the step to the child's window
// and says its state itself, without parsing the entry's text. Others
// have no dun meta, but a blocked one's.
func TestPlanEntries_ChildMeta(t *testing.T) {
	p := &proto.Plan{Rows: []proto.PlanNode{
		{ID: "1", Title: "build", Status: "doing", Owner: "child 2"},
		{ID: "2", Title: "docs", Status: "done", Owner: "agent:4"},
		{ID: "3", Title: "mine", Status: "doing", Owner: "parent"},
		{ID: "4", Title: "todo", Status: "todo"},
	}}
	got := planEntries(p, map[int]proto.AgentInfo{2: {ID: 2, State: "running"}}, time.Now())
	want := []string{`{"child":2,"title":"build"}`, `{"child":4,"title":"docs"}`, "", ""}
	for i, w := range want {
		if g := string(got[i].Meta["dun"]); g != w {
			t.Errorf("entry %d: dun meta %s, want %s", i, g, w)
		}
	}
}
