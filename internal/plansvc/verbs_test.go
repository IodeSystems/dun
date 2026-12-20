package plansvc

import (
	"context"
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/planfile"
)

// A blocked step closes in one Verbs.SetStatus act: the done-when check
// runs, the step ends done with its account, and the block (reason and
// blocker fields) is resolved by that same act — no separate unblock.
// A close with no account is refused and the step stays blocked.
func TestVerbs_SetStatus_ClosesABlockedStepInOneAct(t *testing.T) {
	s := &Service{Store: DirStore(t.TempDir()), Runner: shRunner}
	mustCall(t, s, "p", "plan_add", map[string]any{"title": "a", "done_when": "`true` exits 0"})
	mustCall(t, s, "p", "plan_add", map[string]any{"title": "b", "done_when": "`true` exits 0"})
	mustCall(t, s, "p", "plan_block", map[string]any{"id": "1", "reason": "waiting on a key", "blocked_by": "ci", "ready_when": "ci passes"})
	mustCall(t, s, "p", "plan_block", map[string]any{"id": "2", "reason": "waiting on a key", "blocked_by": "ci", "ready_when": "ci passes"})

	v := s.Verbs("p", "agent", "plan_close")
	out, err := v.SetStatus(context.Background(), StatusArgs{ID: "1", To: taskgraph.Done, Why: "true passed"})
	if err != nil {
		t.Fatalf("close a blocked step in one act: %v", err)
	}
	if !strings.Contains(out, "Step 1 is [x] done.") {
		t.Errorf("close answer: %q", out)
	}
	n := s.Plan("p", "").Stored().Get("1")
	if n.Status != taskgraph.Done || n.Account != "true passed" || n.Why != "" {
		t.Errorf("closed step: status %s account %q why %q", n.Status, n.Account, n.Why)
	}
	if by, rw := planfile.BlockedBy(n), planfile.ReadyWhen(n); by != "" || rw != "" {
		t.Errorf("block not resolved: blocked by %q ready when %q", by, rw)
	}
	if sec := mustCall(t, s, "p", "plan_show", map[string]any{"id": "1"}); strings.Contains(sec, "blocked by:") || strings.Contains(sec, "ready when:") {
		t.Errorf("closed section keeps the block: %q", sec)
	}

	if _, err := v.SetStatus(context.Background(), StatusArgs{ID: "2", To: taskgraph.Done, Why: ""}); err == nil {
		t.Fatal("closed a blocked step with no account")
	}
	n = s.Plan("p", "").Stored().Get("2")
	if n.Status != taskgraph.Blocked || n.Why != "waiting on a key" ||
		planfile.BlockedBy(n) != "ci" || planfile.ReadyWhen(n) != "ci passes" {
		t.Errorf("refused close resolved the block: status %s why %q blocked by %q ready when %q",
			n.Status, n.Why, planfile.BlockedBy(n), planfile.ReadyWhen(n))
	}
}
