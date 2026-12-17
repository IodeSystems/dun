package plansvc

import (
	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/planfile"
)

// Events: what a change of a plan tells, and to whom (docs/sessions.md
// "Who is told"). Each kept change is an Event: the steps whose status
// moved, and the notices for whoever works a changed step (Route); the
// host delivers them.

// tellMax bounds a notice's diff lines.
const tellMax = 20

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
// moved, and the notices for those who work its changed steps (Route).
type Event struct {
	Plan string
	// By is who made the change (the actor a verb was called for).
	By string
	// Verb is the verb that made it ("add", "close", …; "" a host's edit).
	Verb    string
	Status  []StatusChange
	Notices []Notice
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
