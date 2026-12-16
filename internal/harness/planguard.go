package harness

import (
	"fmt"
	"strings"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/planfile"
)

// Who changes the plan file: the main session (root) or a sub-agent (child,
// with the one step it works).
type who struct {
	child bool
	step  string
}

// own is the step whose child w is ("" the root).
func (w who) own() string {
	if w.child {
		return w.step
	}
	return ""
}

// writer is who h's file edits are: a child's are its own step's only.
func (h *Harness) writer() who {
	if h.parent != nil {
		return who{child: true, step: h.cfg.Step}
	}
	return who{}
}

// fileGuard refuses the changes a plan file edit (the write tool, or a
// bash edit that the file check picks up) may not make: what only dun's own
// paths do. next is the edited text's plan merged into stored (planfile.Merge),
// pre its preamble, storedPre the stored one.
//
//   - A status change to [x] or [-], or a closed step reopened, goes through
//     dunctl plan close, drop and reopen: they run the done-when check and
//     keep the records (stepEnded, markStepClosed, the reopen record). The
//     whole edit is refused, not the one change: simpler, and the model makes
//     the edit again without it.
//   - Status and owner of a [>] step that a child owns are dun's (the
//     conductor, the join, dunctl agent), for every writer.
//   - Dun's fields (result, a done step's account) are not a file edit's to
//     change; left out they are kept (planfile.Keep).
//   - A [>] step's dispatch fields (agent, effort, isolation) are set for
//     the step's duration: a text that changes one is refused; end the step
//     to change them. Except agent on a step dun gave the parent (owner
//     parent, auto-advance): plan add started a new step there at once, and
//     the model could not hand it to a sub-agent without dropping it and
//     adding it again (i_1m9y3z8c1dj5yz4p9czg1g).
//   - A child changes the details of its own step and nothing else.
func fileGuard(stored, next *taskgraph.Graph, pre, storedPre string, w who) error {
	if stored == nil || next == nil {
		return nil
	}
	var msgs []string
	for _, n := range next.Nodes {
		s := stored.Get(n.ID)
		from, fromOwner := taskgraph.Todo, ""
		if s != nil {
			from, fromOwner = s.Status, s.Owner
		}
		if s != nil && from == taskgraph.Doing && strings.HasPrefix(fromOwner, "child ") &&
			(n.Status != from || n.Owner != fromOwner) {
			msgs = append(msgs, fmt.Sprintf("step %s is [>] and %s works it: its status and owner are dun's to change, "+
				"not a file edit's (dunctl agent stop %s ends the child's work)", n.ID, fromOwner, n.ID))
			continue
		}
		if strings.HasPrefix(n.Owner, "child ") && n.Owner != fromOwner {
			msgs = append(msgs, fmt.Sprintf("step %s: the owner line %q is dun's to set (dunctl agent run --step %s)", n.ID, n.Owner, n.ID))
			continue
		}
		// Dun's fields: a text that leaves them out keeps them (planfile.Keep);
		// one that changes them is refused.
		if s != nil && n.Result != s.Result {
			msgs = append(msgs, fmt.Sprintf("step %s: the result line is dun's (the path of the sub-agent's report): leave it as it is", n.ID))
			continue
		} else if s == nil && n.Result != "" {
			msgs = append(msgs, fmt.Sprintf("step %s: the result line is dun's (the path of the sub-agent's report): leave it out", n.ID))
			continue
		}
		if s != nil && from == taskgraph.Done && n.Status == taskgraph.Done && n.Account != s.Account {
			msgs = append(msgs, fmt.Sprintf("step %s: the account of a done step is dunctl plan close's: leave it as it is "+
				"(dunctl plan reopen %s --reason \"…\" sends the step back)", n.ID, n.ID))
			continue
		}
		// A doing step sets its dispatch: agent, effort and isolation are
		// the step's for its duration (left out, agent and isolation are
		// kept, as dun's fields are; a changed one is refused). Once the
		// step ends, the fields are changeable again.
		handBack := fromOwner == parentOwner && n.Status == taskgraph.Doing && n.Effort == s.Effort && planfile.Isolation(n) == planfile.Isolation(s) // only agent changes
		if s != nil && from == taskgraph.Doing && !handBack &&
			(n.Effort != s.Effort || planfile.Agent(n) != planfile.Agent(s) || planfile.Isolation(n) != planfile.Isolation(s)) {
			end := fmt.Sprintf("`dunctl plan close %s --account \"<how done when was met>\"` or `dunctl plan drop %s --reason \"<why>\"` ends it", n.ID, n.ID)
			if strings.HasPrefix(fromOwner, "child ") {
				end = fmt.Sprintf("`dunctl agent stop %s` ends the child's work", n.ID)
			}
			msgs = append(msgs, fmt.Sprintf("step %s is [>] doing: its agent, effort and isolation are set for the step's duration; %s, then change them", n.ID, end))
			continue
		}
		if n.Status == from {
			continue
		}
		switch {
		case n.Status == taskgraph.Done:
			msgs = append(msgs, fmt.Sprintf("step %s: use `dunctl plan close %s --account \"<how done when was met>\"`: it runs the done-when check", n.ID, n.ID))
		case n.Status == taskgraph.Dropped:
			msgs = append(msgs, fmt.Sprintf("step %s: use `dunctl plan drop %s --reason \"<why>\"`", n.ID, n.ID))
		case from == taskgraph.Done:
			msgs = append(msgs, fmt.Sprintf("step %s: use `dunctl plan reopen %s --reason \"<what is wrong>\"`: it sends the step back to a sub-agent", n.ID, n.ID))
		case from == taskgraph.Dropped:
			msgs = append(msgs, fmt.Sprintf("step %s is dropped and stays so: add a new step (dunctl plan add)", n.ID))
		}
	}
	if w.child {
		if err := childGuard(stored, next, pre, storedPre, w.step); err != nil {
			return err
		}
	}
	if len(msgs) > 0 {
		return fmt.Errorf("%s", strings.Join(msgs, "\n"))
	}
	return nil
}

// childGuard: a sub-agent's edit of the plan file changes the details of
// step own and nothing else: not the goal, the preamble, the order or set of
// steps, any other step, nor own's status, owner, needs, title, done when,
// effort, report or result.
func childGuard(stored, next *taskgraph.Graph, pre, storedPre, own string) error {
	refuse := func(what string) error {
		return fmt.Errorf("a sub-agent changes only the details of its own step %s in the plan file (%s); "+
			"report in your final message, or ask with dunctl ask \"<question>\". Read the plan again and write only your step's section", own, what)
	}
	if own == "" || stored.Get(own) == nil {
		return refuse("it has no step")
	}
	if next.Goal != stored.Goal || strings.TrimSpace(pre) != strings.TrimSpace(storedPre) {
		return refuse("the goal or preamble changed")
	}
	if len(next.Nodes) != len(stored.Nodes) {
		return refuse("steps were added or removed")
	}
	for i, n := range next.Nodes {
		s := stored.Nodes[i]
		if n.ID != s.ID {
			return refuse("steps were reordered")
		}
		a, b := planfile.Section(stored, n.ID), planfile.Section(next, n.ID)
		if n.ID == own {
			sc, nc := *s, *n
			sc.Details, nc.Details = "", ""
			a = planfile.Section(&taskgraph.Graph{Nodes: []*taskgraph.Node{&sc}}, n.ID)
			b = planfile.Section(&taskgraph.Graph{Nodes: []*taskgraph.Node{&nc}}, n.ID)
		}
		if a != b {
			if n.ID == own {
				return refuse("it changed more than the step's details")
			}
			return refuse("step " + n.ID + " is not yours")
		}
	}
	return nil
}
