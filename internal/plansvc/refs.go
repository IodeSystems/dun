package plansvc

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/planfile"
)

// Needs on other plans' steps (planfile/xneeds.go; docs/sessions.md "Plans
// that need other plans"). A step's need may be "<plan>#<step>". Only a
// host that knows other plans can check one: its Refs (plansvc.XNeeds)
// makes the handle the plan's id, refuses an unknown plan or step and a
// cycle through the plans, and says each need's state now. A host with no
// Refs refuses a need on another plan.

// Refs resolves a plan's needs on other plans' steps.
type Refs interface {
	// ResolveNeeds checks next, plan's graph as it is to be kept: each
	// need on another plan names a step the host knows (the handle is
	// made that plan's id), no cycle runs through the plans, and each
	// need's state now is set (planfile.SetXState; met: its note). An
	// error refuses the change, and says why.
	ResolveNeeds(ctx context.Context, plan string, next *taskgraph.Graph) error
}

// ErrNoRefs refuses a need on another plan where nothing knows other plans.
var ErrNoRefs = errors.New("a need on another plan's step needs a host that knows the other plans (dund, or the ACP gateway's task service), and this one has none: " +
	"block the step instead (dunctl plan block N --reason \"…\" --blocked-by \"<what it waits on>\")")

// CheckRefs is a change from stored to next as refs sees it: when a need
// changed, or one on another plan is not resolved yet, refs resolves next
// (a change of the plan's own needs may close a cycle through another
// plan). With no refs, a need on another plan not resolved yet is refused
// (ErrNoRefs), and a change of the plan's own needs passes.
func CheckRefs(ctx context.Context, refs Refs, plan string, stored, next *taskgraph.Graph) error {
	unresolved := planfile.Unresolved(next)
	if len(unresolved) == 0 && !planfile.NeedsChanged(stored, next) {
		return nil
	}
	if refs == nil {
		if len(unresolved) > 0 {
			return fmt.Errorf("step %s: %w", strings.Join(unresolved, ", step "), ErrNoRefs)
		}
		return nil
	}
	if !planfile.HasXNeeds(next) {
		return nil // no edge out of this plan: no cycle through another runs through it
	}
	return refs.ResolveNeeds(ctx, plan, next)
}

// NeedsOn adds needs on other plans' steps to step id ("<plan>#<step>"
// each; its own needs stay): `dunctl plan needs N --on <plan>#<step>`.
func (v Verbs) NeedsOn(ctx context.Context, id string, on []string) (string, error) {
	err := v.Plan.Edit(ctx, func(pl *taskgraph.Graph) error {
		return planfile.AddXNeeds(pl, id, on)
	})
	if err != nil {
		return "", err
	}
	v.host().Settled()
	n := v.Plan.Stored().Get(id)
	return fmt.Sprintf("Step %s needs: %s.", id, needsWords(n)) + v.ReadyLine(), nil
}

// needsWords is step n's needs as an answer says them.
func needsWords(n *taskgraph.Node) string {
	if n == nil {
		return "none"
	}
	parts := []string{}
	if len(n.Needs) > 0 {
		parts = append(parts, strings.Join(n.Needs, ","))
	}
	st := planfile.XStates(n)
	for _, r := range planfile.XNeeds(n) {
		s := st[r]
		w := s.State
		if w == "" {
			w = "not resolved"
		}
		parts = append(parts, fmt.Sprintf("%s (%s, %s)", r, planfile.XLabel(r, s), w))
	}
	if len(parts) == 0 {
		return "none"
	}
	return strings.Join(parts, ", ")
}
