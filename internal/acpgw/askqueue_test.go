package acpgw

import (
	"testing"

	"github.com/iodesystems/dun/proto"
)

// The queue's join: an owner's ask gets its ask step (the parent's plan
// and step) and what it blocks; an ask step whose owner stopped or ended
// is listed for the person to wake or hand over; one at work is not; an
// ask whose parent's plan is gone is stale.
func TestJoinAsks_OwnersStepsAndStale(t *testing.T) {
	t.Parallel()
	askStep := func(id, owner string) proto.OpenPlanStep {
		return proto.OpenPlanStep{ID: id, Title: "decide " + id, Status: "blocked", Delegate: owner, AskStep: "which " + id + "?"}
	}
	main := proto.OpenPlan{Session: "m1", Name: "main", At: "2026-12-17T10:00:00Z", Steps: []proto.OpenPlanStep{
		askStep("1", "o1"), askStep("2", "o2"), askStep("3", "o3"), askStep("4", "o4"),
		{ID: "5", Title: "build", Status: "todo", Needs: []string{"1"}},
		{ID: "6", Title: "ship", Status: "todo", Needs: []string{"5"}},
		{ID: "7", Title: "done", Status: "done", Needs: []string{"1"}},
		{ID: "8", Title: "spawning", Status: "blocked", Delegate: "spawn", AskStep: "not yet"},
	}}
	o1 := proto.OpenPlan{Session: "o1", Steps: []proto.OpenPlanStep{{ID: "1", Status: "todo"}}}
	o3 := proto.OpenPlan{Session: "o3", Brief: &proto.AskBrief{Question: "which 3?", At: "2026-12-17T11:00:00Z"}, Steps: []proto.OpenPlanStep{{ID: "1", Status: "todo"}}}
	o4 := proto.OpenPlan{Session: "o4", Steps: []proto.OpenPlanStep{{ID: "1", Status: "todo"}}}
	asks := []askRow{
		{ID: "live:dun:7", Session: "gw-sid", Owner: &ownerRow{Session: "o1", Step: "1"}},
		{ID: "pag-x", Session: "o9", Owner: &ownerRow{Session: "o9", Parent: "gone", ParentStep: "2"}},
		{ID: "pag-y", Session: "lone"},
	}
	open := func(id, name, cwd string) planSession { return planSession{Agent: "dun", SessionID: id, Name: name} }
	status := func(id string) string {
		return map[string]string{"o3": "stopped", "o4": "running"}[id]
	}
	got, steps := joinAsks([]proto.OpenPlan{main, o1, o3, o4}, asks, open, status)
	if o := got[0].Owner; o == nil || o.Parent != "m1" || o.ParentStep != "1" || got[0].Plan != "m1" || got[0].Blocks != 2 || got[0].Stale {
		t.Fatalf("the owner's ask: %+v %+v", got[0], got[0].Owner)
	}
	if !got[1].Stale || got[1].Plan != "gone" {
		t.Fatalf("its parent's plan gone: %+v", got[1])
	}
	if got[2].Stale || got[2].Owner != nil || got[2].Plan != "lone" {
		t.Fatalf("an ask of no ask step: %+v", got[2])
	}
	byState := map[string]askStepRow{}
	for _, s := range steps {
		byState[s.Owner] = s
	}
	if len(steps) != 2 {
		t.Fatalf("steps: %+v", steps)
	}
	if s := byState["o2"]; s.State != askStepEnded || s.Step != "2" || s.Parent.SessionID != "m1" || s.Question != "which 2?" {
		t.Fatalf("ended: %+v", s)
	}
	if s := byState["o3"]; s.State != askStepStopped || s.OwnerSession == nil || s.OwnerSession.SessionID != "o3" || s.Brief == nil || s.At != "2026-12-17T11:00:00Z" {
		t.Fatalf("stopped: %+v", s)
	}
}
