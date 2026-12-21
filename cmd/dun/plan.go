package main

import (
	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/proto"
)

// planEvent is the session's task plan for a client's /plan screen
// (dun/plan.go), with the last /plan summary (dun/plansummary.go).
func planEvent(h *harness.Harness, msg string) *proto.Plan {
	// Release nodes owned by stopped, dismissed, or dead agents before
	// reading the plan, so the view shows them as ready for the main agent.
	h.ReleaseOnView()
	s := h.Plan()
	return planEventFrom(s, msg, h)
}

// planEventFrom renders a snapshot as a proto.Plan, with the session's
// last /plan summary when h is the session that owns it.
func planEventFrom(s harness.PlanSnapshot, msg string, h *harness.Harness) *proto.Plan {
	ev := &proto.Plan{Mode: s.Mode, Approved: s.Approved, Total: s.Total, Done: s.Done, Rows: []proto.PlanNode{}, Message: msg}
	for _, r := range s.Rows {
		ev.Rows = append(ev.Rows, proto.PlanNode{ID: r.ID, Title: r.Title, Details: r.Details, Status: r.Status, DoneWhen: r.DoneWhen,
			Needs: r.Needs, Owner: r.Owner, Replaces: r.Replaces, Why: r.Why, Account: r.Account, BlockedBy: r.BlockedBy, ReadyWhen: r.ReadyWhen,
			Waiting: r.Waiting, Ready: r.Ready, Depth: r.Depth, Repeat: r.Repeat, By: r.By})
	}
	if sum := h.PlanSummaryNow(); sum.Running || sum.Text != "" || sum.Err != "" {
		ev.Summary = &proto.PlanSummary{Text: sum.Text, Made: sum.Made(), Running: sum.Running, Error: sum.Err,
			Tokens: sum.Tokens, Cost: sum.Cost, Currency: sum.Currency}
		if !sum.At.IsZero() {
			ev.Summary.At = sum.At.Unix()
		}
	}
	return ev
}

// childPlanEvent renders child n's scoped snapshot (harness.ChildPlan)
// for its own session: no summary, which is its parent session's.
func childPlanEvent(s harness.PlanSnapshot, msg string) *proto.Plan {
	ev := &proto.Plan{Mode: s.Mode, Approved: s.Approved, Total: s.Total, Done: s.Done, Rows: []proto.PlanNode{}, Message: msg}
	for _, r := range s.Rows {
		ev.Rows = append(ev.Rows, proto.PlanNode{ID: r.ID, Title: r.Title, Details: r.Details, Status: r.Status, DoneWhen: r.DoneWhen,
			Needs: r.Needs, Owner: r.Owner, Replaces: r.Replaces, Why: r.Why, Account: r.Account, BlockedBy: r.BlockedBy, ReadyWhen: r.ReadyWhen,
			Waiting: r.Waiting, Ready: r.Ready, Depth: r.Depth, Repeat: r.Repeat, By: r.By})
	}
	return ev
}

// journalEvent is the session's /journal for a client's screen
// (dun/journal.go).
func journalEvent(h *harness.Harness) *proto.Journal {
	ev := &proto.Journal{Entries: []proto.JournalItem{}}
	for i, e := range h.Journal() {
		ev.Entries = append(ev.Entries, proto.JournalItem{N: i + 1, At: e.At.Unix(), Kind: e.Kind, Title: e.Title,
			Tokens: e.Tokens, Line: e.Line(i + 1), Text: e.Body(), Path: e.Path, Outcome: e.AskOutcome()})
	}
	return ev
}
