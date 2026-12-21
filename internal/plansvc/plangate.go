package plansvc

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/iodesystems/agentkit/taskgraph"
)

// The plan gate (docs/notes/plan-gate-eval.md; the asks plan's phase 2):
// a complex or risky plan starts with step 0, "Approve the plan", which
// proposes the plan's text (an ordinary proposal: protected, answered in
// the desk), and every other step needs it; a small, safe plan has none
// and goes ahead. Who judges "complex or risky" is a prompt rule,
// PlanGateRule, under evaluation (tools/plangate). Off by default:
// DUN_PLAN_GATE=on adds the rule, always forces step 0 on every plan (the
// per-context "always ask me first").
const (
	PlanGateOff    = "off"
	PlanGateOn     = "on"
	PlanGateAlways = "always"
)

// ParsePlanGate reads a plan-gate mode: off (also "", false, no, 0), on
// (true, yes, 1, rule) or always; case and space ignored.
func ParsePlanGate(v string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "", "off", "false", "no", "0":
		return PlanGateOff, nil
	case "on", "true", "yes", "1", "rule":
		return PlanGateOn, nil
	case "always":
		return PlanGateAlways, nil
	}
	return "", fmt.Errorf("plan gate %q: off, on or always", v)
}

// PlanGateRule is the judgement, as a strategies paragraph: when a plan
// needs the person's approval before it is worked.
const PlanGateRule = "A plan needs the person's approval first when any of these holds:\n" +
	"- it takes an action that cannot be undone or that others see: a push, a publish, a release, a tag or a signature, a message or comment sent, money spent, deleting what git cannot bring back (unpushed work, untracked files, data);\n" +
	"- it changes another repository, or shared or production configuration: CI, deploys, a shared machine, credentials;\n" +
	"- it is large: 6 or more steps, or several sub-agents;\n" +
	"- the ask was ambiguous and you reinterpreted it: the plan rests on your reading of it.\n" +
	"Otherwise go, with no approval step: a question, research, a report, a draft, a small reversible change in this repository."

// planGateOutbox is the outbox's part of the rule: what it proposes
// anyway is approved there, not twice.
const planGateOutbox = " With the outbox on, a message, comment, push or PR that it proposes needs no plan approval for itself: its proposal is the approval."

// PlanGateHow is how step 0 is made: with exec, `dunctl propose` with the
// plan's text (the proposal step, dun's; its id is dun's too); without
// (dun --no-exec, the eval's runs), by hand as an ask step with id 0.
func PlanGateHow(exec bool) string {
	if exec {
		return "The approval is step 0, \"Approve the plan\": write the plan in $DUN_PLAN, then propose its text, " +
			"`dunctl propose --name plan.md --use \"carry out this plan\" --why \"<what of the above holds>\" --tldr \"<the plan in two lines>\" --risks \"<what could go wrong>\" < \"$DUN_PLAN\"`; " +
			"it makes the step and prints its id. Give every other step needs: <that id>, and work none of them until it is approved."
	}
	return "The approval is step 0, written by you as the plan's first step (no command runs here): " +
		"`## 0 [!] Approve the plan` with reason: the person approves the plan, blocked by: you, ask: Approve this plan?, why: <what of the above holds>, done when: the person approved the plan. " +
		"Give every other step needs: 0, and work none of them until it is approved."
}

// PlanGateSection is the system prompt's plan-gate section for mode
// (ParsePlanGate's): "" off; the rule and how (on); every plan gated
// (always). exec: the session runs commands; outbox: the outbox is on.
func PlanGateSection(mode string, exec, outbox bool) string {
	switch mode {
	case PlanGateOn:
		s := "\n\nPlan approval. " + PlanGateRule
		if outbox {
			s += planGateOutbox
		}
		return s + "\n" + PlanGateHow(exec)
	case PlanGateAlways:
		return "\n\nPlan approval. The person approves every plan before it is worked: any plan you write needs their approval first (a question you answer needs no plan). " +
			PlanGateHow(exec)
	}
	return ""
}

// approvePlanTitle matches step 0's title.
var approvePlanTitle = regexp.MustCompile(`(?i)\bapprov\w*\b.*\bplan\b`)

// GateStep is g's approval step: the one titled "Approve the plan" (or a
// proposal of plan.md), "" when g has none. missing are the other open
// steps that do not reach it through needs: a valid gated plan has none.
func GateStep(g *taskgraph.Graph) (id string, missing []string) {
	if g == nil {
		return "", nil
	}
	for _, n := range g.Nodes {
		if approvePlanTitle.MatchString(n.Title) {
			id = n.ID
			break
		}
	}
	if id == "" {
		return "", nil
	}
	reach := map[string]bool{}
	var reaches func(string, map[string]bool) bool
	reaches = func(at string, seen map[string]bool) bool {
		if at == id {
			return true
		}
		if v, ok := reach[at]; ok {
			return v
		}
		if seen[at] {
			return false
		}
		seen[at] = true
		n := g.Get(at)
		ok := false
		if n != nil {
			for _, d := range n.Needs {
				if reaches(d, seen) {
					ok = true
					break
				}
			}
		}
		reach[at] = ok
		return ok
	}
	for _, n := range g.Nodes {
		if n.ID == id || n.Status == taskgraph.Dropped {
			continue
		}
		if !reaches(n.ID, map[string]bool{}) {
			missing = append(missing, n.ID)
		}
	}
	return id, missing
}
