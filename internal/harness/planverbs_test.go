package harness

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/plansvc"
)

// The engine is a host of plansvc's verbs: enginePlan's edits are the plan
// file's (planEdit), engineHost's close runs the check on the session's
// backend (execRunner) and records it with the step.
func TestPlanVerbs_EngineHostsPlansvc(t *testing.T) {
	parallel(t)
	h, _ := harness(t, func(c *Config) { c.NoPlanAdvance = true })
	var v plansvc.Verbs = h.planVerbs()
	if _, ok := v.Plan.(enginePlan); !ok {
		t.Fatalf("plan: %T", v.Plan)
	}
	if _, ok := v.Host.(*engineHost); !ok {
		t.Fatalf("host: %T", v.Host)
	}
	ctx := context.Background()
	if _, out, err := v.Add(ctx, plansvc.AddArgs{Title: "a", DoneWhen: "`false` exits 0"}); err != nil || !strings.Contains(out, "Added step 1") {
		t.Fatalf("add: %q %v", out, err)
	}
	if _, err := v.SetStatus(ctx, plansvc.StatusArgs{ID: "1", To: taskgraph.Done, Why: "ran it", CheckTimeout: time.Minute}); err == nil ||
		!strings.Contains(err.Error(), "stays open") {
		t.Fatalf("a failing check closed the step: %v", err)
	}
	h.control.mu.Lock()
	c := h.stat("1").check
	h.control.mu.Unlock()
	if c == nil || c.OK || c.Command != "false" {
		t.Errorf("the check's record: %+v", c)
	}
	if s := h.currentPlan().Get("1"); s.Status == taskgraph.Done {
		t.Error("closed")
	}
}

// execRunner is an ExecBackend as plansvc's Runner: the exit status and
// failure carry over.
func TestExecRunner_RunsOnTheBackend(t *testing.T) {
	parallel(t)
	var r plansvc.Runner = execRunner{HostExec{Dir: t.TempDir()}}
	if res := r.Run(context.Background(), "echo hi"); res.Failed || res.Code != 0 || !strings.Contains(res.Output, "hi") {
		t.Errorf("echo: %+v", res)
	}
	if res := r.Run(context.Background(), "exit 3"); !res.Failed || res.Code != 3 {
		t.Errorf("exit 3: %+v", res)
	}
}
