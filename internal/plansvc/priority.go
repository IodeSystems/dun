package plansvc

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/proto"
)

// Low-priority steps raised by a need (planfile priority.go; docs/product.md
// "A plan that comes to need one raises it"). A step of the same plan that
// needs one raises it as the plan is kept (planfile.Raise, on every host's
// save); a step of another plan that needs one, `<session>#<step>`, raises it
// through its own plan's engine: XNeeds.Sync sends that engine the control
// plan-raise and wakes its session with RaisedNotice. Either way the agent
// is told, and says so in one line ("raised from low: …").

// RaisedWords is what the agent is told of a step raised from low
// priority: which, what needs it, and what to do.
func RaisedWords(step, title, by string) string {
	return fmt.Sprintf("raised from low: step %s (%q) is normal priority now, since %s needs it. "+
		"Say so in one line (\"raised from low: …\") and work it before what needs it.", step, title, by)
}

// RaisedNotice is the notice of step raised in plan, needed by by.
func RaisedNotice(plan, step, title, by string) Notice {
	return Notice{Plan: plan, Step: step, Event: "raised from low", By: "dun", Body: []string{RaisedWords(step, title, by)}, Wake: true}
}

// raiseKey is the delivery key of the raise of ref, needed by plan's step.
func raiseKey(principal, plan, step, ref string) string {
	return strings.Join([]string{principal, "raise", plan, step, ref}, "\x00")
}

// raises sends a raise to each plan whose open low-priority step an open
// step of normal priority of another plan needs, once while it is low;
// seen gets each key looked at. Called with x.sync held.
func (x *XNeeds) raises(principal string, plans []PlanNow, byID map[string]PlanNow, seen map[string]bool) (errs []error, changed bool) {
	for _, p := range plans {
		if p.Graph == nil {
			continue
		}
		for _, n := range p.Graph.Nodes {
			if planfile.IsLow(n) || n.Status == taskgraph.Done || n.Status == taskgraph.Dropped {
				continue
			}
			for _, ref := range planfile.XNeeds(n) {
				a, err := proto.ParseAddress(ref)
				pid, sid := a.PlanID(), a.Step
				t, known := byID[pid]
				if err != nil || !known || t.Graph == nil || !planfile.OpenLow(t.Graph.Get(sid)) {
					continue
				}
				key := raiseKey(principal, p.ID, n.ID, ref)
				seen[key] = true
				x.mu.Lock()
				sent := x.sent[key]
				x.mu.Unlock()
				if sent != "" {
					continue
				}
				if err := x.deliverRaise(principal, pid, sid, t.Graph.Get(sid).Title, p, n); err != nil {
					errs = append(errs, err)
					continue
				}
				x.mu.Lock()
				x.sent[key] = "raise"
				x.mu.Unlock()
				changed = true
			}
		}
	}
	return errs, changed
}

// deliverRaise tells plan's engine to raise step (title), needed by step n
// of plan by: the control, then the notice that wakes its session.
func (x *XNeeds) deliverRaise(principal, plan, step, title string, by PlanNow, n *taskgraph.Node) error {
	if x.Writer == nil {
		return fmt.Errorf("plan needs: no way to reach plan %s", plan)
	}
	ref := proto.StepAddress(by.ID, n.ID)
	b, _ := json.Marshal(proto.PlanRaiseCtl{Step: step, By: ref, ByTitle: by.Title() + ": " + n.Title})
	if err := x.Writer.WriteCommands(plan, proto.NewCommand("", &proto.ControlCmd{ID: "plan-raise", Action: string(b)})); err != nil {
		return fmt.Errorf("plan needs: raising plan %s step %s: %w", plan, step, err)
	}
	if x.Waker != nil {
		w := RaisedNotice(plan, step, title, fmt.Sprintf("step %s of %q (%s)", n.ID, by.Title(), ref))
		if err := x.Waker.Tell(principal, plan, by.ID, w); err != nil {
			return fmt.Errorf("plan needs: waking plan %s: %w", plan, err)
		}
	}
	return nil
}
