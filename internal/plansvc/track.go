package plansvc

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/iodesystems/agentkit/taskgraph"

	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/proto"
)

// Tracked steps (Carl 2026-12-17, docs/notes/modes-plan-response.md;
// docs/plan-format.md "Tracked steps"): a step with track: <title>, or a
// delegated one, is listed on its own in the overview, by whose move it is
// (proto.Move*), with who works it and the tracked step it nests under.
// Both hosts list them the same way: dund's plan_list and the gateway's
// listing call Tracked for each plan, and NestTracked over all of them.

// TrackOpts is what Tracked needs of the host: the plan's session id, the
// kinds of the open asks by step, and whether a worker session waits on
// something scheduled into it (a message or a loop) with nothing running
// (nil: never).
type TrackOpts struct {
	Plan      string
	Asks      map[string]string
	Scheduled func(worker string) bool
}

// stepOrChild is a blocker that is plan work, not someone: "step 3",
// "child 2".
var stepOrChild = regexp.MustCompile(`(?i)^\s*(step|child)\s+\S+\s*$`)

// childOwner is the engine child an owner line names ("child 2"; "" none).
func childOwner(owner string) string {
	if f := strings.Fields(owner); len(f) == 2 && strings.EqualFold(f[0], "child") {
		return "child " + f[1]
	}
	return ""
}

// StepMove is whose move step n is now (proto.Move*; "" closed): ask is
// the kind of the open ask on it ("" none), scheduled whether its worker
// waits on something scheduled into it.
//
//   - you: an ask is open on it, it is blocked on the person, or it is
//     blocked with no one named and no child works it (as the desk's marks
//     read it);
//   - checking: it has a watch: (dun runs the detector and wakes the
//     owner);
//   - someone: blocked by someone named, or (not delegated) waiting on
//     another plan's step;
//   - scheduled: open, and its worker waits on a scheduled message;
//   - agent: the rest: the plan's session, a child, or the owner it was
//     delegated to works it.
func StepMove(n *taskgraph.Node, ask string, scheduled bool) string {
	if n == nil || n.Status == taskgraph.Done || n.Status == taskgraph.Dropped {
		return ""
	}
	child := childOwner(n.Owner) != ""
	if ask != "" {
		return proto.MoveYou
	}
	if n.Status == taskgraph.Blocked {
		by := planfile.BlockedBy(n)
		switch {
		case planfile.OnPerson(by) || (by == "" && !child && planfile.Meta(n, planfile.MetaWatch) == ""):
			return proto.MoveYou
		case planfile.Meta(n, planfile.MetaWatch) != "":
			return proto.MoveChecking
		case by == "" || stepOrChild.MatchString(by):
			return proto.MoveAgent
		}
		return proto.MoveSomeone
	}
	if planfile.Meta(n, planfile.MetaWatch) != "" {
		return proto.MoveChecking
	}
	if d := planfile.Delegate(n); (d == "" || planfile.DelegateRequest(d)) && len(planfile.WaitingOnPlans(n)) > 0 {
		return proto.MoveSomeone
	}
	if scheduled && !child {
		return proto.MoveScheduled
	}
	return proto.MoveAgent
}

// Tracked is g's tracked steps, in its order (TrackedStep): each one's
// track title, status, move, worker (a delegated step's owner, else
// o.Plan, or <o.Plan>.<n> when its sub-agent n works it) and its parent in g (the
// nearest tracked step that needs it, through steps not tracked).
func Tracked(g *taskgraph.Graph, o TrackOpts) []proto.TrackedStep {
	if g == nil {
		return nil
	}
	tracked := map[string]bool{}
	for _, n := range g.Nodes {
		if planfile.TrackTitle(n) != "" {
			tracked[n.ID] = true
		}
	}
	if len(tracked) == 0 {
		return nil
	}
	dependents := map[string][]string{}
	for _, n := range g.Nodes {
		for _, d := range n.Needs {
			dependents[d] = append(dependents[d], n.ID)
		}
	}
	parent := func(id string) string {
		seen := map[string]bool{id: true}
		q := dependents[id]
		for len(q) > 0 {
			var next []string
			for _, x := range q {
				if seen[x] {
					continue
				}
				seen[x] = true
				if tracked[x] {
					return planfile.Ref(o.Plan, x)
				}
				next = append(next, dependents[x]...)
			}
			q = next
		}
		return ""
	}
	var out []proto.TrackedStep
	for _, n := range g.Nodes {
		if !tracked[n.ID] {
			continue
		}
		worker := o.Plan
		if d := planfile.Delegate(n); d != "" {
			worker = ""
			if !planfile.DelegateRequest(d) {
				worker = d
			}
		}
		sched := o.Scheduled != nil && worker != "" && o.Scheduled(worker)
		t := proto.TrackedStep{Step: n.ID, Title: planfile.TrackTitle(n), Status: StepStatus(n.Status),
			Move: StepMove(n, o.Asks[n.ID], sched), Worker: worker, Parent: parent(n.ID)}
		if worker == o.Plan && o.Plan != "" {
			// A sub-agent works it: its own session, <plan>.<n>.
			if c := childOwner(n.Owner); c != "" {
				if k, err := strconv.Atoi(strings.TrimPrefix(c, "child ")); err == nil && k > 0 {
					t.Worker = proto.ChildSession(o.Plan, k)
				}
			}
		}
		out = append(out, t)
	}
	return out
}

// NestTracked nests the top tracked steps of a delegated step's owner's
// plan under that delegated step: a tracked step with no parent in its own
// plan gets, as its parent, the tracked step whose worker its plan's
// session is (another plan's). plans is every plan the listing has.
func NestTracked(plans []proto.OpenPlan) {
	under := map[string]string{} // worker session -> the delegated step's ref
	for _, p := range plans {
		for _, t := range p.Tracked {
			if t.Worker != "" && t.Worker != p.Session {
				under[t.Worker] = planfile.Ref(p.Session, t.Step)
			}
		}
	}
	for i := range plans {
		ref, ok := under[plans[i].Session]
		if !ok {
			continue
		}
		for j := range plans[i].Tracked {
			if plans[i].Tracked[j].Parent == "" {
				plans[i].Tracked[j].Parent = ref
			}
		}
	}
}

// StepStatus is a step's status as the listings name it: todo, doing,
// done, blocked, dropped.
func StepStatus(st taskgraph.Status) string {
	switch st {
	case taskgraph.Doing:
		return "doing"
	case taskgraph.Done:
		return "done"
	case taskgraph.Blocked:
		return "blocked"
	case taskgraph.Dropped:
		return "dropped"
	}
	return "todo"
}
