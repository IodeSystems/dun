package acpgw

// The queue's items (docs/asks.md "Waiting on you: a list and a queue",
// "Stale asks"; docs/dun-acp.md "The queue"). An ask an owner makes is an
// ask row as any (kept or live); /plans joins it to the ask step that
// handed the owner its question (the parent's plan and step: Owner), how
// much waits on it (Blocks: the parent's open steps that need the step,
// through other steps too) and the plan it belongs to (Plan), so the desk
// orders the queue: what blocks the most first, then the oldest, a plan's
// together.
//
// The owner is the step, not a process: an ask step whose owner has no
// ask open is listed too (askStepRow) when nothing will bring the ask
// back by itself:
//
//   - stopped: the owner's engine does not run (an idle stop, an update, a
//     restart). Opening the owner's chat starts it again (a session/load of
//     a dund session resumes it), and an open question replays with the
//     same ask id.
//   - ended: the owner's plan is no longer open and the step is not
//     decided (its session finished or was forgotten). The step's parent
//     takes it over: the desk sends it the owner's briefing and where its
//     transcript is.
//
// An owner still at work (running, no ask yet) is not listed: nothing
// waits on the person yet. An ask whose parent's plan or step is no
// longer open is Stale: its item says so and offers to reopen it with the
// parent session's agent, from the briefing.

import (
	"context"
	"strings"

	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/proto"
)

// The states of an ask step with no ask open.
const (
	askStepStopped = "stopped"
	askStepEnded   = "ended"
)

// askStepRow is an ask step whose owner has no ask open and will not
// open one by itself: stopped or ended.
type askStepRow struct {
	ID           string          `json:"id"` // "step:<session>#<step>"
	Plan         string          `json:"plan"`
	Parent       planSession     `json:"parent"`
	Step         string          `json:"step"`
	Title        string          `json:"title"`
	Question     string          `json:"question"`
	Owner        string          `json:"owner"`
	OwnerSession *planSession    `json:"ownerSession,omitempty"`
	State        string          `json:"state"`
	Brief        *proto.AskBrief `json:"brief,omitempty"`
	Blocks       int             `json:"blocks,omitempty"`
	At           string          `json:"at,omitempty"`
}

// askStepAt is one ask step: its plan and the step.
type askStepAt struct {
	plan proto.OpenPlan
	step proto.OpenPlanStep
}

// blocks is how many open steps of p need step id, directly or through
// other steps.
func blocks(p proto.OpenPlan, id string) int {
	needs := map[string][]string{} // step -> the steps that need it
	open := map[string]bool{}
	for _, st := range p.Steps {
		open[st.ID] = st.Status != "done" && st.Status != "dropped"
		for _, n := range st.Needs {
			needs[n] = append(needs[n], st.ID)
		}
	}
	seen := map[string]bool{}
	var walk func(string)
	walk = func(s string) {
		for _, by := range needs[s] {
			if !seen[by] {
				seen[by] = true
				walk(by)
			}
		}
	}
	walk(id)
	n := 0
	for s := range seen {
		if open[s] {
			n++
		}
	}
	return n
}

// ownerStatus says whether a dund session's engine runs: "running",
// "stopped" or "saved" (`dun sessions`); "" unknown (no dund, or not
// listed).
type ownerStatus func(id string) string

// joinAsks fills each ask's owner (its ask step's plan and step), how
// much it blocks, its plan and whether it is stale, and lists the ask
// steps with no ask open whose owner stopped or ended. plans are the
// merged open plans; open names a session as the desk opens it.
func joinAsks(plans []proto.OpenPlan, asks []askRow, open func(id, name, cwd string) planSession, status ownerStatus) ([]askRow, []askStepRow) {
	byOwner := map[string]askStepAt{}
	byPlan := map[string]proto.OpenPlan{}
	for _, p := range plans {
		byPlan[p.Session] = p
		for _, st := range p.Steps {
			if st.AskStep == "" || st.Status == "done" || st.Status == "dropped" || planfile.DelegateRequest(st.Delegate) || st.Delegate == "" {
				continue
			}
			byOwner[st.Delegate] = askStepAt{p, st}
		}
	}
	asked := map[string]bool{}
	for i := range asks {
		a := &asks[i]
		owner := a.Session
		if a.Owner != nil && a.Owner.Session != "" {
			owner = a.Owner.Session
		}
		a.Plan = a.Session
		if at, ok := byOwner[owner]; ok {
			asked[owner] = true
			if a.Owner == nil {
				a.Owner = &ownerRow{Session: owner}
			}
			a.Owner.Parent, a.Owner.ParentStep = at.plan.Session, at.step.ID
			a.Plan = at.plan.Session
			a.Blocks = blocks(at.plan, at.step.ID)
			if a.Owner.Step == "" {
				a.Owner.Step = "1"
			}
			continue
		}
		if a.Owner != nil && a.Owner.Parent == "" {
			// The engine names no parent: dund's registry does (SpawnedBy).
			if p, ok := byPlan[owner]; ok && p.SpawnedBy != "" && p.SpawnedBy != proto.PlanOwnerOf {
				a.Owner.Parent = p.SpawnedBy
			}
		}
		if a.Owner != nil && a.Owner.Parent != "" {
			// Its parent's plan or step is no longer open: nobody waits on it.
			a.Plan = a.Owner.Parent
			p, ok := byPlan[a.Owner.Parent]
			a.Stale = !ok || !stepOpen(p, a.Owner.ParentStep, owner)
		}
	}
	var steps []askStepRow
	for owner, at := range byOwner {
		if asked[owner] || xMet(at.step, owner) {
			continue
		}
		state := ""
		op, listed := byPlan[owner]
		switch {
		case !listed:
			state = askStepEnded
		case strings.HasPrefix(owner, ownerPrefix):
			// The gateway's owner: its agent runs it again on a prompt;
			// an open plan is at work.
		case status != nil:
			if st := status(owner); st == "stopped" || st == "saved" {
				state = askStepStopped
			}
		}
		if state == "" {
			continue // at work: nothing waits on the person yet
		}
		row := askStepRow{ID: "step:" + at.plan.Session + "#" + at.step.ID, Plan: at.plan.Session,
			Parent: open(at.plan.Session, at.plan.Name, at.plan.Workspace), Step: at.step.ID, Title: at.step.Title,
			Question: at.step.AskStep, Owner: owner, State: state, Blocks: blocks(at.plan, at.step.ID), At: at.plan.At}
		if listed {
			o := open(owner, op.Name, op.Workspace)
			row.OwnerSession, row.Brief = &o, op.Brief
			if op.Brief != nil && op.Brief.At != "" {
				row.At = op.Brief.At
			}
		} else {
			o := open(owner, "", at.plan.Workspace)
			row.OwnerSession = &o
		}
		steps = append(steps, row)
	}
	return asks, steps
}

// stepOpen reports whether plan p's step id is open and still delegated
// to owner ("" id: any open step delegated to owner).
func stepOpen(p proto.OpenPlan, id, owner string) bool {
	for _, st := range p.Steps {
		if (id == "" || st.ID == id) && (id != "" || st.Delegate == owner) {
			return st.Status != "done" && st.Status != "dropped"
		}
	}
	return false
}

// xMet: step st's need on its owner's root is met: decided, its delivery
// on the way.
func xMet(st proto.OpenPlanStep, owner string) bool {
	for _, x := range st.XNeeds {
		if x.Plan == owner && x.State == planfile.XMet {
			return true
		}
	}
	return false
}

// dundStatus is the status of dund's sessions by id, from `dun sessions`
// (cached: dundsessions.go); nil with no dun agent.
func (s *Server) dundStatus(ctx context.Context) ownerStatus {
	a := s.dunAgent(ctx)
	if a == nil {
		return nil
	}
	var l *dundListing
	return func(id string) string {
		if l == nil {
			l = s.listDund(ctx, a, dundListN)
		}
		if !l.up {
			return ""
		}
		for _, r := range l.rows {
			if r.ID == id {
				return r.Status
			}
		}
		return ""
	}
}
