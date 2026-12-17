package harness

import (
	"fmt"
	"strings"

	"github.com/iodesystems/agentkit/taskgraph"

	"github.com/iodesystems/dun/internal/planfile"
)

// lint is the plan check's warnings for the plan as it is now: one line
// per problem of an open step (planfile.Lint), each said once (a step whose
// done when did not change is not warned about again). "" none. A warning,
// never a refusal.
func (r *Harness) lint() string {
	r = r.root()
	pl := r.currentPlan()
	lines := planfile.Lint(pl)
	// A step's skills (planfile.MetaSkills) that its sub-agent could not
	// wear: a file edit is warned, and agent run refuses the step.
	for _, n := range pl.Nodes {
		if n.Status == taskgraph.Done || n.Status == taskgraph.Dropped {
			continue
		}
		for _, k := range planfile.Skills(n) {
			if _, err := r.wearable(k); err != nil {
				lines = append(lines, fmt.Sprintf("step %s: skills: %s: %v; a sub-agent is not started on it until that is fixed", n.ID, k, err))
			}
		}
	}
	r.control.mu.Lock()
	defer r.control.mu.Unlock()
	if r.control.linted == nil {
		r.control.linted = map[string]bool{}
	}
	var fresh []string
	for _, l := range lines {
		if !r.control.linted[l] {
			r.control.linted[l] = true
			fresh = append(fresh, "- "+l)
		}
	}
	if len(fresh) == 0 {
		return ""
	}
	return "\nPlan check (warnings; nothing is refused):\n" + strings.Join(fresh, "\n")
}
