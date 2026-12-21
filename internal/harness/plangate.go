package harness

import "github.com/iodesystems/dun/internal/plansvc"

// The plan gate (plansvc plangate.go; docs/notes/plan-gate-eval.md): off
// by default, an evaluated draft. On, the root's system prompt has the
// rule for when a plan starts with step 0, "Approve the plan"; always,
// every plan does. Fixed for the session, as the outbox is, so the prompt
// keeps its cache. A sub-agent has none: it works a step of an approved
// plan.

// planGateSection is the system prompt's plan-gate part: "" while it is
// off and for a sub-agent.
func (h *Harness) planGateSection() string {
	if h.isChild() {
		return ""
	}
	mode, err := plansvc.ParsePlanGate(h.cfg.PlanGate)
	if err != nil {
		return ""
	}
	return plansvc.PlanGateSection(mode, h.cfg.Exec != nil && !h.cfg.NoExec, h.outboxOn())
}
