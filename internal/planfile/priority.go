package planfile

import (
	"slices"
	"strings"

	"github.com/iodesystems/agentkit/taskgraph"
)

// Low priority (docs/product.md "Low priority, for what comes up on the
// way", Carl 2026-12-24). A side idea or fix met on the way to the main
// target, or one the person sets aside ("later: …", "icebox it"), is a
// step of the plan it came up in with `priority: low`, carrying its
// context: from: (the person's message it came from: its id, which dun
// fills in when the step has none), why:, files: or see:. It is not a
// state: the step is [ ] like any other, but
//   - it is counted apart from the plan's other open steps (plansvc
//     Listing: OpenPlan.Low), so it never keeps an ask from being done;
//   - dun does not start it on its own (Ready, the go and the loops skip
//     it): the person, a need, or an explicit start ("work the low ones":
//     take priority: low off, or start it) does;
//   - a step that needs it raises it to normal priority (Raise; another
//     plan's need through plansvc.XNeeds), and the agent is told "raised
//     from low: …".

// MetaPriority is a step's priority: "low", or "" (normal; "normal" and
// "high" read as written).
const MetaPriority = "priority"

// MetaFrom is the person's message a step came from: its id (dun's, the
// message the person typed), or their words quoted.
const MetaFrom = "from"

// PriorityLow is the low priority, and PriorityNormal what a raised step
// says (its context, why: among it, is kept: a step with a priority may
// say why).
const (
	PriorityLow    = "low"
	PriorityNormal = "normal"
)

// IsLow: n is of low priority.
func IsLow(n *taskgraph.Node) bool {
	return n != nil && strings.EqualFold(strings.TrimSpace(meta(n, MetaPriority)), PriorityLow)
}

// OpenLow: n is of low priority and not closed.
func OpenLow(n *taskgraph.Node) bool {
	return IsLow(n) && n.Status != taskgraph.Done && n.Status != taskgraph.Dropped
}

// Raised is a low-priority step a need raised: the step, and the step of
// the plan that needs it ("" another plan's, By says whose).
type Raised struct {
	Step, Title, By string
}

// Raise raises each open low-priority step of g that an open step of
// normal priority needs (its own needs: another plan's are plansvc's) to
// normal priority: what it raised, in plan order.
func Raise(g *taskgraph.Graph) []Raised {
	var out []Raised
	for _, n := range g.Nodes {
		if IsLow(n) || n.Status == taskgraph.Done || n.Status == taskgraph.Dropped {
			continue
		}
		own, _ := SplitNeeds(n.Needs)
		for _, id := range own {
			t := g.Get(id)
			if !OpenLow(t) || slices.ContainsFunc(out, func(r Raised) bool { return r.Step == t.ID }) {
				continue
			}
			SetMeta(t, MetaPriority, PriorityNormal)
			out = append(out, Raised{Step: t.ID, Title: t.Title, By: n.ID})
		}
	}
	return out
}

// RaiseStep raises step id of g to normal priority, needed by by (another
// plan's step, "<session>#<step>"): whether it was an open low one.
func RaiseStep(g *taskgraph.Graph, id string) bool {
	n := g.Get(id)
	if !OpenLow(n) {
		return false
	}
	SetMeta(n, MetaPriority, PriorityNormal)
	return true
}
