package harness

import (
	"context"
	"fmt"
	"github.com/iodesystems/dun/proto"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/llm"
)

// gateRunner answers each request "ok" once a token is sent on release
// (one token, one request), or at once with free set.
type gateRunner struct {
	release chan struct{}
	calls   atomic.Int32
}

func newGate() *gateRunner { return &gateRunner{release: make(chan struct{}, 64)} }

func (g *gateRunner) ChatStream(ctx context.Context, _ []llm.Message, _ []llm.ToolDef, _ *llm.ChatOpts) (<-chan llm.StreamChunk, error) {
	g.calls.Add(1)
	out := make(chan llm.StreamChunk)
	go func() {
		defer close(out)
		select {
		case <-g.release:
		case <-ctx.Done():
			return
		}
		out <- llm.StreamChunk{Content: "ok"}
		out <- llm.StreamChunk{Done: true, Usage: &llm.Usage{}}
	}()
	return out, nil
}

func (g *gateRunner) open(n int) {
	for range n {
		g.release <- struct{}{}
	}
}

// pinAgentsMax sets agents.max for h's session (/limits), for a test of
// the in-process queue that reads one number (the default is 4).
func pinAgentsMax(t *testing.T, h *Harness, n int) {
	t.Helper()
	if _, err := h.LimitsCmd(fmt.Sprintf("agents %d", n)); err != nil {
		t.Fatal(err)
	}
}

func addSteps(t *testing.T, h *Harness, titles ...string) {
	t.Helper()
	for _, s := range titles {
		if _, msg := planDo(t, h, "plan.add", map[string]any{"title": s, "effort": "low", "agent": "sub", "done_when": "it is"}); msg != "" {
			t.Fatal(msg)
		}
	}
}

// /limits: a session value, default reverts; the sources say so.
func TestLimits_SessionSetAndDefault(t *testing.T) {
	h, _ := harness(t, func(c *Config) { c.NoPlanAdvance = true })
	if out, _ := h.LimitsCmd(""); !strings.Contains(out, "agents  4 (default)") || !strings.Contains(out, "jobs    8 (default)") ||
		!strings.Contains(out, "notice  4000 (default)") {
		t.Errorf("/limits:\n%s", out)
	}
	if out, err := h.LimitsCmd("agents 5"); err != nil || !strings.Contains(out, "agents  5 (session)") || h.agentsMax() != 5 {
		t.Fatalf("set: %q %v", out, err)
	}
	if _, err := h.LimitsCmd("agents 0"); err == nil {
		t.Error("agents 0 taken")
	}
	t.Setenv("DUN_AGENTS_MAX", "6")
	if out, _ := h.LimitsCmd("agents default"); !strings.Contains(out, "back to 6 (env)") {
		t.Errorf("default: %q", out)
	}
	t.Setenv("DUN_AGENTS_MAX", "")
	if h.agentsMax() != 4 {
		t.Errorf("max %d", h.agentsMax())
	}
	if _, err := h.LimitsCmd("bogus 3"); err == nil {
		t.Error("bogus taken")
	}
}

// conduct.max is clamped to agents.max.
func TestConductMax_ClampedToAgentsMax(t *testing.T) {
	h, _ := harness(t, func(c *Config) { c.ConductMax = 5 })
	if n := h.conductMax(); n != 4 {
		t.Errorf("conduct max %d, want 4", n)
	}
	t.Setenv("DUN_AGENTS_MAX", "3")
	if n := h.conductMax(); n != 3 {
		t.Errorf("conduct max %d, want 3", n)
	}
	if _, err := ConductSettings(3, ""); err != nil {
		t.Errorf("conduct max 3 shared refused: %v", err)
	}
}

// agents.budget: once the steps' children's reports reach it, a spawn is
// refused.
func TestAgentsBudget_RefusesNewSpawns(t *testing.T) {
	t.Setenv("DUN_AGENTS_BUDGET", "500")
	h, _, _ := stepHarness(t, func(c *Config) { c.NoPlanAdvance = true })
	addSteps(t, h, "a", "b")
	if _, msg := ctlCall(t, h, h.control.token, "agent.run", map[string]any{"step": "1"}); msg != "" {
		t.Fatal(msg)
	}
	reportStep(t, h, "1", "done", &proto.StepRun{TokensIn: 500, TokensOut: 100, Rounds: 1})
	_, msg := ctlCall(t, h, h.control.token, "agent.run", map[string]any{"step": "2"})
	if !strings.Contains(msg, "agents.budget") || !strings.Contains(msg, "running ones go on") {
		t.Errorf("over budget: %q", msg)
	}
}

// Past agents.notice_chars a turn's sub-agent notices fold into one line,
// in place, in order; other notices are untouched; the next turn starts over.
func TestNoticeBudget_Folds(t *testing.T) {
	t.Setenv("DUN_AGENTS_NOTICE_CHARS", "100")
	h, _ := harness(t)
	long := strings.Repeat("x", 60)
	h.notifyChildEnded(3, "child 3 "+long)
	h.Notify("a job ended")
	h.notifyChildEnded(4, "child 4 "+long)
	h.notifyChildEnded(5, "child 5 "+long)
	out := h.liftQueued("result")
	if !strings.Contains(out, "child 3 ") || strings.Contains(out, "child 4 ") || strings.Contains(out, "child 5 ") ||
		!strings.Contains(out, "a job ended") || !strings.Contains(out, "2 more sub-agents finished: dunctl agent ls (children #4, #5") {
		t.Fatalf("lifted:\n%s", out)
	}
	if strings.Index(out, "a job ended") > strings.Index(out, "2 more sub-agents") {
		t.Errorf("order:\n%s", out)
	}
	h.notifyChildEnded(6, "child 6 "+long)
	if out := h.liftQueued("r"); strings.Contains(out, "child 6 ") || !strings.Contains(out, "1 more sub-agents finished") {
		t.Errorf("same turn: %s", out)
	}
	h.prepareTurn(context.Background())
	h.notifyChildEnded(7, "child 7 "+long)
	if out := h.liftQueued("r"); !strings.Contains(out, "child 7 ") {
		t.Errorf("next turn: %s", out)
	}
}

// jobs.max: a command past its wait at the limit stays in the foreground
// and its result says why.
func TestJobsMax_HoldsInForeground(t *testing.T) {
	parallel(t)
	h, ws := harness(t, withEnv(map[string]string{"DUN_JOBS_MAX": "1"}))
	out := fileCall(t, h, "bash", map[string]any{"command": "sleep 30", "timeout": 0})
	if !strings.Contains(out, "background job 1") {
		t.Fatalf("first: %s", out)
	}
	start := time.Now()
	out = fileCall(t, h, "bash", map[string]any{"command": "sleep 1; echo held-here > " + filepath.Join(ws, "o"), "timeout": 0})
	if !strings.Contains(out, "[jobs] it stayed in the foreground") || !strings.Contains(out, "limit 1, jobs.max") || !strings.Contains(out, "it ended there") {
		t.Errorf("second: %s", out)
	}
	if b, _ := os.ReadFile(filepath.Join(ws, "o")); !strings.Contains(string(b), "held-here") || time.Since(start) < time.Second {
		t.Errorf("not run in the foreground: %q", b)
	}
	h.KillAllJobs("test")
}

func TestScopesOverlap(t *testing.T) {
	parallel(t)
	for _, c := range []struct {
		a, b []string
		want bool
	}{
		{[]string{"api/"}, []string{"client/"}, false},
		{[]string{"api/"}, []string{"api/x.go"}, true},
		{[]string{"api/**"}, []string{"api/sub/y.go"}, true},
		{[]string{"api/a.go"}, []string{"api/b.go"}, false},
		{[]string{"./api"}, []string{"api"}, true},
		{nil, []string{"client/"}, true},
		{[]string{"*.go"}, []string{"client/"}, true},
		{[]string{"api/*.go"}, []string{"client/x.go"}, false},
		{[]string{"api/*.go"}, []string{"api/x.go"}, true},
		{[]string{"apix/"}, []string{"api/"}, false},
	} {
		if got := scopesOverlap(c.a, c.b); got != c.want {
			t.Errorf("%v vs %v: %v", c.a, c.b, got)
		}
	}
}

const twoModules = `# Plan: api and client

## 1 [ ] the api
effort: low · agent: sub · needs:
done when: it is
files: api/

## 2 [ ] the client
effort: low · agent: sub · needs:
done when: it is
files: client/
`

// A manual run whose files overlap a busy step's is warned, not refused.
func TestAgentRun_OverlapWarns(t *testing.T) {
	parallel(t)
	h, _, _ := stepHarness(t, func(c *Config) { c.NoPlanAdvance = true })
	if _, err := h.PlanImport(strings.Replace(twoModules, "files: client/", "files: api/x.go", 1), filepath.Join(t.TempDir(), "p.md"), false); err != nil {
		t.Fatal(err)
	}
	ctlCall(t, h, h.control.token, "agent.run", map[string]any{"step": "1"})
	out, msg := ctlCall(t, h, h.control.token, "agent.run", map[string]any{"step": "2"})
	if msg != "" || !strings.Contains(out, "Started child") || !strings.Contains(out, "overlap step 1's") {
		t.Errorf("overlap: %q %q", out, msg)
	}
}

// A sub-agent start's engine log line names it and times each phase (Carl 2026-12-28: a discussion's start was
// slow and no log said where the time went).
func TestStartLine_Phases(t *testing.T) {
	parallel(t)
	t0 := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	now := t0
	clock := func() time.Time { return now }
	e := &queuedSpawn{what: "discussion of your ask ya1"}
	st := &spawnStart{e: e, at: now}
	st.clk = startClock(now, "checking it can start", clock)
	now = now.Add(100 * time.Millisecond)
	st.clk.Begin("starting its session (child 1)")
	now = now.Add(1200 * time.Millisecond)
	st.clk.End()
	got := startLine(st, nil)
	want := "dun: sub-agent start, discussion of your ask ya1: 1.30s (checking it can start 0.10, starting its session (child 1) 1.20)"
	if got != want {
		t.Fatalf("the line:\n got %s\nwant %s", got, want)
	}
	e2 := &queuedSpawn{what: "artifact chat"}
	st2 := &spawnStart{e: e2, at: t0}
	now = t0
	st2.clk = startClock(t0, "choosing its model", clock)
	now = t0.Add(2 * time.Second)
	st2.clk.End()
	if got := startLine(st2, &startFailure{"the session is ending"}); !strings.Contains(got, "artifact chat: 2.00s (choosing its model 2.00) (failed: the session is ending)") {
		t.Fatalf("failed: %s", got)
	}
}
