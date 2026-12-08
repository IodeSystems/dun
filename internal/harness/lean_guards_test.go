package harness

import (
	"os"
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/leanplan"
)

// The plan guards (docs/lean.md): start and agent run need every need done;
// a hand edit (write, or bash around it) is held to the same moves as
// dunctl plan; a step a dropped need holds is named, and plan needs
// re-points it.
func TestLean_PlanGuards(t *testing.T) {
	h, _ := leanHarness(t, func(c *Config) { c.NoPlanAdvance = true })
	tok := h.lean.token
	call := func(method string, p map[string]any) (string, string) {
		t.Helper()
		return ctlCall(t, h, tok, method, p)
	}
	for _, s := range []map[string]any{
		{"title": "a", "done_when": "ok"},
		{"title": "b", "needs": []string{"1"}, "agent": "sub", "done_when": "ok"},
	} {
		if _, msg := call("plan.add", s); msg != "" {
			t.Fatal(msg)
		}
	}
	if _, msg := call("plan.start", map[string]any{"id": "2"}); !strings.Contains(msg, "step 2 cannot start: needs 1 (todo)") {
		t.Errorf("start, need open: %q", msg)
	}
	if _, msg := call("agent.run", map[string]any{"step": "2"}); !strings.Contains(msg, "cannot start") {
		t.Errorf("agent run, need open: %q", msg)
	}
	if s := h.leanPlanNow().Get("2"); s.Status != taskgraph.Todo || s.Owner != "" {
		t.Errorf("step 2 after refusals: %+v", s)
	}

	// GAP a: write and bash cannot do what the CLI refuses.
	rel := h.leanPlanPath()
	before, _ := os.ReadFile(rel)
	if out := fileCall(t, h, "write", map[string]any{"path": rel, "section": "2", "content": "## 2 [>] b\nneeds: 1\ndone when: ok\n"}); !strings.Contains(out, "step 2 cannot start: needs 1 (todo)") {
		t.Errorf("write [>] with a need open: %s", out)
	}
	if out := fileCall(t, h, "write", map[string]any{"path": rel, "section": "2", "content": "## 2 [x] b\nneeds: 1\ndone when: ok\naccount: done\n"}); !strings.Contains(out, "step 2 cannot start") {
		t.Errorf("write [x] with a need open: %s", out)
	}
	if after, _ := os.ReadFile(rel); string(after) != string(before) {
		t.Error("a refused write changed the file")
	}
	edited := strings.Replace(string(before), "## 2 [ ] b", "## 2 [>] b", 1)
	if err := os.WriteFile(rel, []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
	if note := h.leanPlanCheck(); !strings.Contains(note, "put back") || !strings.Contains(note, "step 2 cannot start") {
		t.Errorf("bash edit: %q", note)
	}
	if s := h.leanPlanNow().Get("2"); s.Status != taskgraph.Todo {
		t.Errorf("step 2 after the bash edit: %s", s.Status)
	}

	// GAP b: drop 1, and 2 can never be ready; the notice says so.
	h.liftQueued("")
	if _, msg := call("plan.drop", map[string]any{"id": "1", "reason": "not needed"}); msg != "" {
		t.Fatal(msg)
	}
	want := "[plan] step 2 waits on dropped step 1: change its needs (dunctl plan needs 2 --set …) or drop it."
	if note := h.liftQueued(""); !strings.Contains(note, want) {
		t.Errorf("stuck notice: %q", note)
	}
	if _, msg := call("plan.needs", map[string]any{"id": "2", "set": []string{"2"}}); !strings.Contains(msg, "cannot need itself") {
		t.Errorf("needs itself: %q", msg)
	}
	if out, msg := call("plan.needs", map[string]any{"id": "2", "set": []string{"none"}}); msg != "" || !strings.Contains(out, "Step 2 needs: none.") || !strings.Contains(out, "Ready: 2") {
		t.Errorf("needs none: %q %q", out, msg)
	}
	if s := h.leanPlanNow().Get("2"); len(s.Needs) != 0 {
		t.Errorf("step 2 needs: %v", s.Needs)
	}
}

// Auto-advance with nothing ready names the stuck steps.
func TestLean_NothingReadyNamesStuck(t *testing.T) {
	h, _ := leanHarness(t)
	tok := h.lean.token
	for _, s := range []map[string]any{
		{"title": "a", "done_when": "ok"},
		{"title": "b", "needs": []string{"1"}, "done_when": "ok"},
	} {
		if _, msg := ctlCall(t, h, tok, "plan.add", s); msg != "" {
			t.Fatal(msg)
		}
	}
	h.liftQueued("")
	// 1 is the parent's (auto-advance); it blocks it, and nothing is ready.
	if _, msg := ctlCall(t, h, tok, "plan.block", map[string]any{"id": "1", "reason": "waits on a key"}); msg != "" {
		t.Fatal(msg)
	}
	note := h.liftQueued("")
	if !strings.Contains(note, "[plan] nothing is ready.\n[plan] step 2 waits on blocked step 1") {
		t.Errorf("nothing ready: %q", note)
	}
}

// GAP c: taskgraph allows reopening a done step (done → todo). A [>] step
// that needs it is then running on a need that is not done; the parent is
// told.
func TestLean_ReopenedNeedNotice(t *testing.T) {
	h, _ := leanHarness(t, func(c *Config) { c.NoPlanAdvance = true })
	tok := h.lean.token
	for _, s := range []map[string]any{
		{"title": "a", "done_when": "ok"},
		{"title": "b", "needs": []string{"1"}, "done_when": "ok"},
	} {
		if _, msg := ctlCall(t, h, tok, "plan.add", s); msg != "" {
			t.Fatal(msg)
		}
	}
	if _, msg := ctlCall(t, h, tok, "plan.close", map[string]any{"id": "1", "account": "did it"}); msg != "" {
		t.Fatal(msg)
	}
	if _, msg := ctlCall(t, h, tok, "plan.start", map[string]any{"id": "2"}); msg != "" {
		t.Fatal(msg)
	}
	h.liftQueued("")
	// Reopen 1 under step 2: a file edit may not (it is dunctl plan reopen's);
	// the store is changed directly.
	rel := h.leanPlanPath()
	b, _ := os.ReadFile(rel)
	text := strings.Replace(string(b), "## 1 [x] a", "## 1 [ ] a", 1)
	text = strings.Replace(text, "account: did it\n", "", 1)
	if out := fileCall(t, h, "write", map[string]any{"path": rel, "content": text}); !strings.Contains(out, "dunctl plan reopen 1") {
		t.Fatalf("reopen by file: %s", out)
	}
	if err := h.leanPlanEdit(func(g *taskgraph.Graph) error { return leanplan.SetStatus(g, "1", taskgraph.Todo, "") }); err != nil {
		t.Fatal(err)
	}
	h.leanSettle()
	if s := h.leanPlanNow().Get("1"); s.Status != taskgraph.Todo {
		t.Fatalf("step 1: %s", s.Status)
	}
	if note := h.liftQueued(""); !strings.Contains(note, "[plan] step 2 is [>], but its need 1 was reopened (todo)") {
		t.Errorf("reopen notice: %q", note)
	}
}
