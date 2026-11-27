package harness

import (
	"fmt"
	"strings"

	"github.com/iodesystems/agentkit/taskgraph"
)

// Lean plan auto-advance (docs/lean.md "Auto-advance", Carl 2026-11-27):
// when the plan first has a ready step, and whenever the parent's own [>]
// step is closed, blocked, dropped or handed off, dun gives the parent the
// next ready step (leanplan.Next) and says so once, with the next tool
// result. Effort follows the assignment: the parent's level is saved on
// assign and restored on hand-off or end. DUN_PLAN_ADVANCE=0 turns it off.
//
// TODO(nudges): when the nudge registry (internal/harness/nudges.go, branch
// nudges) lands, register "plan-advance" there (on in the lean preset,
// DUN_PLAN_ADVANCE its env) and fire its nudge event beside plan_advance.

// EffortNote is a lean effort change (proto.Effort).
type EffortNote struct {
	Level, Source, Step string
}

// PlanAdvanceNote is an auto-advance (proto.PlanAdvance).
type PlanAdvanceNote struct {
	Step, Recommend, Text string
}

// The effort sources an EffortNote names.
const (
	effortFromStep    = "step"
	effortFromRestore = "restore"
	effortFromStepUp  = "stepup"
	effortFromUser    = "user"
)

// The recommendations a PlanAdvanceNote names.
const (
	recommendHandoff = "handoff"
	recommendHere    = "here"
)

// PlanAdvanceOff reads DUN_PLAN_ADVANCE: 0, false, off or no turn
// auto-advance off; anything else (unset too) leaves it on.
func PlanAdvanceOff(env string) bool {
	switch strings.ToLower(strings.TrimSpace(env)) {
	case "0", "false", "off", "no":
		return true
	}
	return false
}

// leanAdvanceNotice is the notice for step n, now the parent's, and what it
// recommends: a low or medium step with a done when is one to hand off;
// otherwise the parent works on it.
func leanAdvanceNotice(n *taskgraph.Node) (text, recommend string) {
	var b strings.Builder
	fmt.Fprintf(&b, "[plan] step %s is now yours: %s", n.ID, n.Title)
	if n.Effort != "" {
		b.WriteString(" · effort: " + n.Effort)
	}
	if n.DoneWhen != "" {
		b.WriteString("\ndone when: " + n.DoneWhen)
	}
	if (n.Effort == "low" || n.Effort == "medium") && n.DoneWhen != "" {
		fmt.Fprintf(&b, "\nSelf-contained (clear done when, few files)? Hand it off: dun agent run --step %s. Otherwise work on it here.", n.ID)
		return b.String(), recommendHandoff
	}
	b.WriteString("\nWork on it here; hand off sub-steps if they are self-contained.")
	return b.String(), recommendHere
}

// leanWaitingNotice is the notice when nothing is ready for the parent and
// children work: "[plan] waiting on step 2 (child 1); nothing else is
// ready." busy maps a step to its child's number.
func leanWaitingNotice(busy [][2]string) string {
	parts := make([]string, len(busy))
	for i, b := range busy {
		parts[i] = fmt.Sprintf("%s (child %s)", b[0], b[1])
	}
	word := "step"
	if len(parts) > 1 {
		word = "steps"
	}
	return fmt.Sprintf("[plan] waiting on %s %s; nothing else is ready.", word, strings.Join(parts, ", "))
}
