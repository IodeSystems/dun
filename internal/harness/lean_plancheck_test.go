package harness

import (
	"strings"
	"sync"
	"testing"

	"github.com/iodesystems/agentkit/taskgraph"
)

// S3: the check reads the file under the lock, so concurrent saves are not lost.
func TestLean_PlanCheckNoLostSave(t *testing.T) {
	h, _ := leanHarness(t)
	for _, ti := range []string{"one", "two"} {
		ctlCall(t, h, h.lean.token, "plan.add", map[string]any{"title": ti, "effort": "low", "done_when": "ok"})
	}
	var wg sync.WaitGroup
	const n = 30
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < n; i++ {
			_ = h.leanPlanEdit(func(g *taskgraph.Graph) error { g.Get("2").Details += "x"; return nil })
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < n*3; i++ {
			h.leanPlanCheckOnce(leanWho{})
		}
	}()
	wg.Wait()
	if d := h.leanPlanNow().Get("2").Details; strings.Count(d, "x") != n {
		t.Errorf("details %q: an edit was lost", d)
	}
}
