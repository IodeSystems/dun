package harness

import (
	"strings"

	"github.com/iodesystems/dun/internal/planfile"
)

// lint is the plan check's warnings for the plan as it is now: one line
// per problem of an open step (planfile.Lint), each said once (a step whose
// done when did not change is not warned about again). "" none. A warning,
// never a refusal.
func (r *Harness) lint() string {
	r = r.root()
	lines := planfile.Lint(r.currentPlan())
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
