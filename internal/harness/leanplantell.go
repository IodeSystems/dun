package harness

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/leanplan"
)

// A sub-agent hears a change of the step it works (docs/lean.md "A changed
// step"): its brief is the step's section as it was when it started, so an
// edit of that step by anyone else (the main session's write, bash or
// dunctl plan, a join's note) or a need of it reopened would leave it
// working an old contract, and its report would be judged against the new
// one. Each save (leanSave) puts the changes of a [>] step that a child owns
// in lean.tells; they are sent through the child's tell once the root's
// lean.mu is let go (leanSendTells).

// leanTell is a message for the child num.
type leanTell struct {
	num int
	msg string
}

// leanOwnerNum is the child an owner line names ("child N").
func leanOwnerNum(owner string) (int, bool) {
	n, ok := strings.CutPrefix(owner, "child ")
	if !ok {
		return 0, false
	}
	k, err := strconv.Atoi(n)
	return k, err == nil && k > 0
}

// leanTellMax bounds a tell's diff lines.
const leanTellMax = 20

// leanQueueTells puts in lean.tells what changed, from stored to g, of each
// [>] step a child owns in both, but skip's (the step whose child made the
// change). Caller holds the root's lean.mu.
func (r *Harness) leanQueueTells(stored, g *taskgraph.Graph, skip string) {
	for _, n := range g.Nodes {
		num, ok := leanOwnerNum(n.Owner)
		s := stored.Get(n.ID)
		if !ok || n.ID == skip || s == nil || n.Status != taskgraph.Doing || s.Status != taskgraph.Doing || s.Owner != n.Owner {
			continue
		}
		var lines []string
		a, b := *s, *n
		a.Result, b.Result = "", "" // the report's path: dun's, set as the run ends
		for _, d := range leanplan.LineDiff(leanplan.Section(&taskgraph.Graph{Nodes: []*taskgraph.Node{&a}}, n.ID),
			leanplan.Section(&taskgraph.Graph{Nodes: []*taskgraph.Node{&b}}, n.ID)) {
			if len(lines) == leanTellMax {
				lines = append(lines, "…")
				break
			}
			lines = append(lines, d)
		}
		for _, id := range n.Needs {
			was, now := stored.Get(id), g.Get(id)
			if was != nil && now != nil && was.Status == taskgraph.Done && now.Status != taskgraph.Done {
				lines = append(lines, fmt.Sprintf("step %s, which your step needs, was reopened (it is %s now): what you build on it may change", id, now.Status))
			}
		}
		if len(lines) == 0 {
			continue
		}
		r.lean.tells = append(r.lean.tells, leanTell{num: num, msg: fmt.Sprintf(
			"[plan] Step %s, which you work, changed in the plan while you work it (- before, + now):\n%s\n"+
				"Work to the step as it is now ($DUN_PLAN has it); your report is checked against it.", n.ID, strings.Join(lines, "\n"))})
	}
}

// leanSendTells sends the queued tells to their children that are running
// (an idle child has reported: the main session reads its report against
// the step as it is). Called with the root's lean.mu not held: a tell may
// wait for the child's turn to settle.
func (r *Harness) leanSendTells() {
	r = r.leanRoot()
	r.lean.mu.Lock()
	ts := r.lean.tells
	r.lean.tells = nil
	r.lean.mu.Unlock()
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
