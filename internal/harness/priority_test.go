package harness

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/taskgraph"

	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/internal/testwait"
)

const lowOwnPlan = "# Plan: Pricing\n\n## 1 [ ] Add the Team tier\neffort: 1 · agent: sub\ndone when: `true`\n\n" +
	"## 2 [ ] Fix the date stamp\neffort: 1 · agent: sub\npriority: low\nwhy: day and month swapped\nfiles: site/stamp.sh\ndone when: `true`\n"

// A low-priority step is not started on its own: it is not ready, go and
// the turn-end list leave it, and the plan counts it apart. A new one gets
// the person's latest message as from:. A step of the plan that comes to
// need it raises it to normal priority and the agent is told ("raised from
// low: …"); another plan's need raises it through the control plan-raise.
func TestPriority_LowWaitsUntilANeedRaisesIt(t *testing.T) {
	parallel(t)
	h, _ := harness(t, func(c *Config) { c.NoPlanAdvance = true })
	ctx := context.Background()
	if err := h.store.Append(ctx, h.Session.SessionID, agent.Entry{ID: "m-41", Kind: agent.KindUser, Content: "add the Team tier", CreatedAt: time.Now().UnixNano()}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.PlanImport(lowOwnPlan, "", false); err != nil {
		t.Fatal(err)
	}
	g := h.currentPlan()
	if !planfile.IsLow(g.Get("2")) || planfile.Meta(g.Get("2"), planfile.MetaFrom) != "m-41" {
		t.Fatalf("its context: %v", g.Get("2").Meta)
	}
	if b, _ := os.ReadFile(h.planPath()); !strings.Contains(string(b), "from: m-41\n") {
		t.Fatalf("file:\n%s", b)
	}
	if r := planfile.Ready(g); !slices.Equal(r, []string{"1"}) {
		t.Fatalf("ready %v", r)
	}
	if el := h.goEligible(g, false); len(el) != 1 || el[0].ID != "1" {
		t.Fatalf("go takes %v", el)
	}
	if c := PlanCountsIn(*g); c.Steps != 1 || c.Low != 1 {
		t.Fatalf("counts %+v", c)
	}
	if l := h.idleOpenNodes(); strings.Contains(l, "date stamp") {
		t.Fatalf("turn-end list: %s", l)
	}
	h.liftQueued("")
	if _, msg := planDo(t, h, "plan.needs", map[string]any{"id": "1", "set": []string{"2"}}); msg != "" {
		t.Fatal(msg)
	}
	if planfile.IsLow(h.currentPlan().Get("2")) {
		t.Fatal("not raised")
	}
	if b, _ := os.ReadFile(h.planPath()); strings.Contains(string(b), "priority: low\n") {
		t.Fatalf("file still low:\n%s", b)
	}
	var said string
	testwait.Until(t, "the raise said", 0, func() bool {
		said += h.liftQueued("")
		return strings.Contains(said, `raised from low: step 2 ("Fix the date stamp") is normal priority now, since step 1 needs it`)
	})
	// Another plan's need: the control.
	if _, msg := planDo(t, h, "plan.add", map[string]any{"title": "Rename the flag", "done_when": "`true`"}); msg != "" {
		t.Fatal(msg)
	}
	if err := h.planEdit(func(g *taskgraph.Graph) error { planfile.SetMeta(g.Get("3"), planfile.MetaPriority, "low"); return nil }); err != nil {
		t.Fatal(err)
	}
	if out := h.PlanRaiseCmd(`{"step":"3","by":"20261217-160000#1"}`); !strings.Contains(out, "step 3 raised from low, needed by 20261217-160000#1") || planfile.IsLow(h.currentPlan().Get("3")) {
		t.Fatalf("%q", out)
	}
	if out := h.PlanRaiseCmd(`{"step":"3","by":"20261217-160000#1"}`); !strings.Contains(out, "not of low priority") {
		t.Fatalf("twice: %q", out)
	}
}
