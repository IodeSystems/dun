package harness

import (
	"strings"

	"github.com/iodesystems/dun/internal/leanplan"
)

// leanLint is the plan check's warnings for the plan as it is now: one line
// per problem of an open step (leanplan.Lint), each said once (a step whose
// done when did not change is not warned about again). "" none. A warning,
// never a refusal.
func (r *Harness) leanLint() string {
	r = r.leanRoot()
	if !r.cfg.Lean {
		return ""
	}
	lines := leanplan.Lint(r.leanPlanNow())
	r.lean.mu.Lock()
	defer r.lean.mu.Unlock()
	if r.lean.linted == nil {
		r.lean.linted = map[string]bool{}
	}
	var fresh []string
	for _, l := range lines {
		if !r.lean.linted[l] {
			r.lean.linted[l] = true
			fresh = append(fresh, "- "+l)
		}
	}
	if len(fresh) == 0 {
		return ""
	}
	return "\nPlan check (warnings; nothing is refused):\n" + strings.Join(fresh, "\n")
}
