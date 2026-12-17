package harness

import (
	"strconv"
	"strings"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/plansvc"
)

// A sub-agent hears a change of the step it works (docs/sessions.md "A changed
// step"): its brief is the step's section as it was when it started, so an
// edit of that step by anyone else (the main session's write, bash or
// dunctl plan, a join's note) or a need of it reopened would leave it
// working an old contract, and its report would be judged against the new
// one. Each save (save) puts the changes of a [>] step that a child owns
// in control.tells; they are sent through the child's tell once the root's
// control.mu is let go (sendTells).

// tell is a message for the child num.
type tell struct {
	num int
	msg string
}

// ownerNum is the child an owner line names ("child N").
func ownerNum(owner string) (int, bool) {
	n, ok := strings.CutPrefix(owner, "child ")
	if !ok {
		return 0, false
	}
	k, err := strconv.Atoi(n)
	return k, err == nil && k > 0
}

// queueTells puts in control.tells what changed, from stored to g, of each
// [>] step a child owns in both, but skip's (the step whose child made the
// change; plansvc.StepChanges). Caller holds the root's control.mu.
func (r *Harness) queueTells(stored, g *taskgraph.Graph, skip string) {
	for _, c := range plansvc.StepChanges(stored, g, skip) {
		if num, ok := ownerNum(c.Owner); ok {
			r.control.tells = append(r.control.tells, tell{num: num, msg: c.Message()})
		}
	}
}

// sendTells sends the queued tells to their children that are running
// (an idle child has reported: the main session reads its report against
// the step as it is). Called with the root's control.mu not held: a tell may
// wait for the child's turn to settle.
func (r *Harness) sendTells() {
	r = r.root()
	r.control.mu.Lock()
	ts := r.control.tells
	r.control.tells = nil
	r.control.mu.Unlock()
	for _, t := range ts {
		sa := r.agentByID(t.num)
		if sa == nil || sa.isDismissed() {
			continue
		}
		if st, _, _, _ := sa.snapshot(); st == agentRunning {
			sa.tell(t.msg)
		}
	}
}
