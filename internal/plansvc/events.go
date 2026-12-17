package plansvc

import (
	"fmt"
	"strings"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/planfile"
)

// Events: what a change of a plan tells, and to whom (docs/sessions.md "A
// changed step"). Whoever works a [>] step was briefed with the step as it
// was when it started, so an edit of that step by anyone else, or a need of
// it reopened, would leave it working an old contract, and its report would
// be judged against the new one. Each save says, per such step, what
// changed (StepChanges); the host delivers it to the owner (dun's engine:
// the child working the step; a gateway: the agent session that owns it).

// StepChange is a change of a [>] step for its owner: the step, who works
// it (its owner line), and what changed (diff lines and reopened needs).
type StepChange struct {
	Step, Owner string
	Lines       []string
}

// tellMax bounds a change's diff lines.
const tellMax = 20

// Message is the change as its owner is told it.
func (c StepChange) Message() string {
	return fmt.Sprintf("[plan] Step %s, which you work, changed in the plan while you work it (- before, + now):\n%s\n"+
		"Work to the step as it is now ($DUN_PLAN has it); your report is checked against it.", c.Step, strings.Join(c.Lines, "\n"))
}

// StepChanges is what changed, from stored to next, of each [>] step that
// has an owner and keeps it, but skip's (the step whose owner made the
// change: it is not told its own edit). Result, the report's path dun sets
// as a run ends, is left out.
func StepChanges(stored, next *taskgraph.Graph, skip string) []StepChange {
	var out []StepChange
	for _, n := range next.Nodes {
		s := stored.Get(n.ID)
		if n.Owner == "" || n.ID == skip || s == nil || n.Status != taskgraph.Doing || s.Status != taskgraph.Doing || s.Owner != n.Owner {
			continue
		}
		var lines []string
		a, b := *s, *n
		a.Result, b.Result = "", ""
		for _, d := range planfile.LineDiff(planfile.Section(&taskgraph.Graph{Nodes: []*taskgraph.Node{&a}}, n.ID),
			planfile.Section(&taskgraph.Graph{Nodes: []*taskgraph.Node{&b}}, n.ID)) {
			if len(lines) == tellMax {
				lines = append(lines, "…")
				break
			}
			lines = append(lines, d)
		}
		for _, id := range n.Needs {
			was, now := stored.Get(id), next.Get(id)
			if was != nil && now != nil && was.Status == taskgraph.Done && now.Status != taskgraph.Done {
				lines = append(lines, fmt.Sprintf("step %s, which your step needs, was reopened (it is %s now): what you build on it may change", id, now.Status))
			}
		}
		if len(lines) > 0 {
			out = append(out, StepChange{Step: n.ID, Owner: n.Owner, Lines: lines})
		}
	}
	return out
}

// StatusChange is one step's status moving.
type StatusChange struct {
	Step, Title, Owner string
	From, To           taskgraph.Status
	// Why: the account (done), the reason (blocked, dropped, reopened).
	Why string
	// BlockedBy and ReadyWhen: a blocked step's blocker fields.
	BlockedBy, ReadyWhen string
}

// StatusChanges is every step whose status differs from stored to next
// (a new step's from is "").
func StatusChanges(stored, next *taskgraph.Graph) []StatusChange {
	var out []StatusChange
	for _, n := range next.Nodes {
		var from taskgraph.Status
		if s := stored.Get(n.ID); s != nil {
			from = s.Status
		}
		if from == n.Status {
			continue
		}
		why := n.Why
		if n.Status == taskgraph.Done {
			why = n.Account
		}
		out = append(out, StatusChange{Step: n.ID, Title: n.Title, Owner: n.Owner, From: from, To: n.Status, Why: why,
			BlockedBy: planfile.BlockedBy(n), ReadyWhen: planfile.ReadyWhen(n)})
	}
	return out
}

// Event is one kept change of a plan: who made it, the steps whose status
// moved, and the changes each working owner is to be told.
type Event struct {
	Plan string
	// By is who made the change (the actor a verb was called for).
	By string
	// Verb is the verb that made it ("add", "close", …; "" a host's edit).
	Verb    string
	Status  []StatusChange
	Changes []StepChange
	// Reopen: the reason a reopen gave (Verb "reopen").
	Reopen string
}

// Sink receives a plan's events after each kept change. The host delivers
// them: a message to an owner, a word to a screen.
type Sink interface {
	PlanEvent(Event)
}

// SinkFunc is a func as a Sink.
type SinkFunc func(Event)

// PlanEvent calls f.
func (f SinkFunc) PlanEvent(e Event) { f(e) }
