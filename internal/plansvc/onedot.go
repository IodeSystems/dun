package plansvc

import (
	"fmt"
	"reflect"
	"strings"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/proto"
)

// The one-dot change rule (docs/notes/coordinators-and-asks.md "The
// governing rule: one dot"; Carl 2026-12-28: "you cannot modify your
// neighbors, but your parent can modify their children -- sibling
// modification goes through owner"). A node's owner is the agent whose
// plan it is in: the plan's id is the owner's address. An actor changes a
// plan's nodes when it is the person, the plan's owner, or the owner's
// parent (the session that launched it: one level, never a grandparent).
// Reading is never checked. A need is a change of the waiter's own node,
// so a need on any plan's step is the waiter's to add (CheckRefs reads
// the other plan, it changes nothing there).

// MayChange is nil when actor may change plan's nodes, else a
// *NotYoursError naming the owner. actor is Person, or a session's
// address; "" is plan's own host acting for its owner (a need's state, an
// answer delivered, a spawn's first plan). parent is the session that
// launched a plan's owner ("" none, or Person); nil: no one has a parent.
func MayChange(actor, plan string, parent func(plan string) string) error {
	if actor == "" || actor == Person || actor == plan {
		return nil
	}
	if parent != nil && parent(plan) == actor {
		return nil
	}
	return &NotYoursError{Actor: actor, Plan: plan}
}

// NotYoursError is a change MayChange refused: Plan's nodes are Plan's,
// and Steps (none: the plan as a whole) are the ones the change made.
type NotYoursError struct {
	Actor, Plan string
	Steps       []string
}

func (e *NotYoursError) Error() string {
	what := "plan " + e.Plan + "'s steps are"
	if len(e.Steps) > 0 {
		addrs := make([]string, len(e.Steps))
		for i, s := range e.Steps {
			addrs[i] = proto.StepAddress(e.Plan, s)
		}
		what = strings.Join(addrs, ", ") + " is"
		if len(e.Steps) > 1 {
			what = strings.Join(addrs, ", ") + " are"
		}
	}
	return fmt.Sprintf("%s %s's, not %s's: you change only your own plan and your direct children's. "+
		"Message %s with the change you need; your own step may wait on it (needs: %s)",
		what, e.Plan, e.Actor, e.Plan, proto.StepAddress(e.Plan, firstOr(e.Steps, "<step>")))
}

func firstOr(ss []string, def string) string {
	if len(ss) > 0 {
		return ss[0]
	}
	return def
}

// ChangedSteps is the ids of the steps that differ from stored to next
// (added or changed, in next's order; then removed).
func ChangedSteps(stored, next *taskgraph.Graph) []string {
	seen := map[string]bool{}
	var out []string
	for _, n := range next.Nodes {
		if s := stored.Get(n.ID); s == nil || !reflect.DeepEqual(s, n) {
			seen[n.ID] = true
			out = append(out, n.ID)
		}
	}
	for _, s := range stored.Nodes {
		if !seen[s.ID] && next.Get(s.ID) == nil {
			out = append(out, s.ID)
		}
	}
	return out
}
