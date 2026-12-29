package harness

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/agentkit/taskgraph"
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

// agents.max: the third run is queued, not refused; it starts when one ends,
// and the start is a notice. A queued step is out of the ready list, listed
// by agent ls, and agent stop takes it out.
func TestAgentsMax_Queues(t *testing.T) {
	parallel(t)
	g := newGate()
	h, _ := harness(t, func(c *Config) { c.Client = g; c.NoPlanAdvance = true })
	pinAgentsMax(t, h, 2) // the queue at 2 (the default is 4)
	addSteps(t, h, "a", "b", "c", "d")
	for _, id := range []string{"1", "2"} {
		if out, msg := ctlCall(t, h, h.control.token, "agent.run", map[string]any{"step": id}); msg != "" || !strings.Contains(out, "Started child") {
			t.Fatalf("run %s: %q %q", id, out, msg)
		}
	}
	out, msg := ctlCall(t, h, h.control.token, "agent.run", map[string]any{"step": "3"})
	if msg != "" || !strings.Contains(out, "queued: 2 running (limit 2); it starts when one finishes") {
		t.Fatalf("third: %q %q", out, msg)
	}
	if _, msg := ctlCall(t, h, h.control.token, "agent.run", map[string]any{"step": "3"}); !strings.Contains(msg, "queued already") {
		t.Errorf("queued twice: %q", msg)
	}
	if out, _ := ctlCall(t, h, h.control.token, "agent.run", map[string]any{"step": "4"}); !strings.Contains(out, "2nd in the queue") {
		t.Errorf("fourth: %q", out)
	}
	if s := h.currentPlan().Get("3"); s.Status != taskgraph.Doing || !h.stepHasChild("3") {
		t.Errorf("queued step: %+v", s)
	}
	if ls, _ := ctlCall(t, h, h.control.token, "agent.ls", nil); !strings.Contains(ls, "sub-agent on step 3 · queued (1st)") ||
		!strings.Contains(ls, "running 2 of 2 at once") {
		t.Errorf("ls:\n%s", ls)
	}
	if out, _ := ctlCall(t, h, h.control.token, "agent.stop", map[string]any{"step": "4"}); !strings.Contains(out, "queued sub-agent will not start") {
		t.Errorf("stop queued: %q", out)
	}
	if n := len(h.agentList()); n != 2 {
		t.Fatalf("%d children, want 2", n)
	}
	g.open(1) // one child ends: step 3's starts
	waitUntil(t, "the queued start", func() bool { return strings.Contains(queuedText(h), "[agents] the queued sub-agent on step 3 started") })
	if n := len(h.agentList()); n != 3 {
		t.Errorf("%d children, want 3", n)
	}
	if h.agentsLive() > 2 {
		t.Errorf("live %d over the limit", h.agentsLive())
	}
	if h.spawnQueuedFor("4") {
		t.Error("the stopped step started anyway")
	}
}

// A raised limit starts what waits; default reverts; the sources say so.
func TestLimits_SessionSetAndDefault(t *testing.T) {
	g := newGate()
	h, _ := harness(t, func(c *Config) { c.Client = g; c.NoPlanAdvance = true })
	addSteps(t, h, "a", "b", "c", "d", "e")
	for _, id := range []string{"1", "2", "3", "4", "5"} {
		ctlCall(t, h, h.control.token, "agent.run", map[string]any{"step": id})
	}
	if !h.spawnQueuedFor("5") {
		t.Fatal("step 5 not queued")
	}
	if out, _ := h.LimitsCmd(""); !strings.Contains(out, "agents  4 (default)") || !strings.Contains(out, "jobs    8 (default)") ||
		!strings.Contains(out, "notice  4000 (default)") || !strings.Contains(out, "1 queued") {
		t.Errorf("/limits:\n%s", out)
	}
	if out, err := h.LimitsCmd("agents 5"); err != nil || !strings.Contains(out, "agents  5 (session)") {
		t.Fatalf("set: %q %v", out, err)
	}
	waitUntil(t, "the queued start", func() bool { return len(h.agentList()) == 5 })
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

// agents.budget: at the budget a spawn is refused, the running child is not.
func TestAgentsBudget_RefusesNewSpawns(t *testing.T) {
	g := newGate()
	t.Setenv("DUN_AGENTS_BUDGET", "500")
	h, _ := harness(t, func(c *Config) { c.Client = g; c.NoPlanAdvance = true })
	addSteps(t, h, "a", "b")
	ctlCall(t, h, h.control.token, "agent.run", map[string]any{"step": "1"})
	h.agentByID(1).setTokens(600)
	_, msg := ctlCall(t, h, h.control.token, "agent.run", map[string]any{"step": "2"})
	if !strings.Contains(msg, "agents.budget") || !strings.Contains(msg, "running ones go on") {
		t.Errorf("over budget: %q", msg)
	}
	if st, _, _, _ := h.agentByID(1).snapshot(); st != agentRunning {
		t.Errorf("the running child is %s", st)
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

// Shared tree, conduct.max 2: disjoint files run at once; overlapping ones
// one after the other; a step with no files: alone.
func TestConduct_SharedParallelByFiles(t *testing.T) {
	parallel(t)
	for _, c := range []struct {
		name, plan string
		want       int32
	}{
		{"disjoint", twoModules, 2},
		{"overlap", strings.Replace(twoModules, "files: client/", "files: api/x.go", 1), 1},
		{"no files", strings.Replace(twoModules, "files: client/\n", "", 1), 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			g := newGate()
			h, _ := harness(t, func(cf *Config) { cf.Client = g; cf.Conduct = true; cf.ConductMax = 2 })
			if _, err := h.PlanImport(c.plan, filepath.Join(t.TempDir(), "p.md"), false); err != nil {
				t.Fatal(err)
			}
			// PlanImport settles the plan, and the conduct tick (with any
			// tick a dispatch asks for) runs inside it: every child it
			// dispatches exists when it returns. Each child is held in its
			// first round, so no more come until one is opened.
			if n := len(h.Agents()); n != int(c.want) {
				t.Errorf("%d children dispatched, want %d", n, c.want)
			}
			waitUntil(t, "the dispatches", func() bool { return g.calls.Load() >= c.want })
			if n := g.calls.Load(); n != c.want {
				t.Errorf("%d children at once, want %d", n, c.want)
			}
			if c.want == 1 {
				g.open(1) // the first ends; the second waits for its close
				waitUntil(t, "the join", func() bool { return h.ChildrenRunning() == 0 })
				if _, msg := planDo(t, h, "plan.close", map[string]any{"id": "1", "account": "checked"}); msg != "" {
					t.Fatal(msg)
				}
				waitUntil(t, "the second dispatch", func() bool { return g.calls.Load() == 2 })
			}
		})
	}
}

// A write outside the step's files into a running step's files is a
// deviation for both: the join says it, the other step's run records it,
// and its child is told.
func TestConduct_CrossWriteIsBothSteps(t *testing.T) {
	parallel(t)
	g := newGate()
	h, _ := harness(t, func(cf *Config) { cf.Client = g; cf.Conduct = true; cf.ConductMax = 2 })
	if _, err := h.PlanImport(twoModules, filepath.Join(t.TempDir(), "p.md"), false); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "two children", func() bool { return g.calls.Load() == 2 })
	pl := h.currentPlan()
	jc := &joinCtx{r: h, step: "1", node: pl.Get("1"), run: &stepRun{FilesChanged: []string{"api/a.go", "client/c.go"}}}
	joinConform(jc)
	joined := strings.Join(jc.problems, "\n")
	if !strings.Contains(joined, "changed client/c.go, outside the step's files: api/") || !strings.Contains(joined, "in step 2's files") {
		t.Errorf("problems:\n%s", joined)
	}
	h.control.mu.Lock()
	crossed := strings.Join(h.stat("2").crossed, "\n")
	h.control.mu.Unlock()
	if !strings.Contains(crossed, "step 1's child changed client/c.go") {
		t.Errorf("step 2's record: %q", crossed)
	}
	// Step 2's child was told (a tell to a running child is queued for it).
	sa, err := h.agentOn("2")
	if err != nil {
		t.Fatal(err)
	}
	sa.mu.Lock()
	child := sa.h
	sa.mu.Unlock()
	waitUntil(t, "the tell", func() bool { return strings.Contains(queuedText(child), "changed client/c.go") })
}

// A manual run whose files overlap a busy step's is warned, not refused.
func TestAgentRun_OverlapWarns(t *testing.T) {
	parallel(t)
	g := newGate()
	h, _ := harness(t, func(c *Config) { c.Client = g; c.NoPlanAdvance = true })
	if _, err := h.PlanImport(strings.Replace(twoModules, "files: client/", "files: api/x.go", 1), filepath.Join(t.TempDir(), "p.md"), false); err != nil {
		t.Fatal(err)
	}
	ctlCall(t, h, h.control.token, "agent.run", map[string]any{"step": "1"})
	out, msg := ctlCall(t, h, h.control.token, "agent.run", map[string]any{"step": "2"})
	if msg != "" || !strings.Contains(out, "Started child") || !strings.Contains(out, "overlap step 1's") {
		t.Errorf("overlap: %q %q", out, msg)
	}
}

// A session holds at most 2 × agents.max children: running, idle and
// queued. A spawn at it is refused, with the count and the way out; an idle
// child counts until its step is closed, which dismisses it.
func TestAgentsHeld_RefusedAtTwiceMax(t *testing.T) {
	parallel(t)
	g := newGate()
	h, _ := harness(t, func(c *Config) { c.Client = g; c.NoPlanAdvance = true })
	pinAgentsMax(t, h, 2) // the queue at 2 (the default is 4)
	addSteps(t, h, "a", "b", "c", "d", "e")
	for _, id := range []string{"1", "2", "3", "4"} {
		if _, msg := ctlCall(t, h, h.control.token, "agent.run", map[string]any{"step": id}); msg != "" {
			t.Fatalf("run %s: %q", id, msg)
		}
	}
	_, msg := ctlCall(t, h, h.control.token, "agent.run", map[string]any{"step": "5"})
	for _, want := range []string{"agents.max: this session holds 4 sub-agents (2 running, 0 idle, 2 queued or starting)",
		"(2 × agents.max 2)", "[x] with account:", "dunctl agent stop N", "/limits agents"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("fifth: want %q in %q", want, msg)
		}
	}
	if h.spawnQueuedFor("5") {
		t.Fatal("the refused spawn was queued")
	}
	// Steps 1 and 2 end (idle, held for review); 3 and 4 start. Wait for
	// the spawn accounting to settle, not just the resident counts: a
	// child's record becoming running and its reservation ending
	// (spawnStarted) are separate steps on separate goroutines, so
	// resident 2/2 can hold while spawnQ.starting is still 1 — the
	// refusal below reads heldLocked(), which counts starting and
	// waiting too, and would then report "1 queued or starting".
	g.open(2)
	waitUntil(t, "the queued starts to settle", func() bool {
		r, i := h.residentAgents()
		h.spawnQ.mu.Lock()
		settled := h.spawnQ.starting == 0 && len(h.spawnQ.waiting) == 0
		h.spawnQ.mu.Unlock()
		return r == 2 && i == 2 && settled
	})
	_, msg = ctlCall(t, h, h.control.token, "agent.run", map[string]any{"step": "5"})
	if !strings.Contains(msg, "holds 4 sub-agents (2 running, 2 idle, 0 queued or starting)") {
		t.Fatalf("idle children not counted: %q", msg)
	}
	// The gate's bound holds at spawnAgentFor too, whatever the path.
	if _, err := h.spawnAgentFor(context.Background(), "x", "", "", "", "", "", ""); err == nil || !strings.Contains(err.Error(), "holds 4 sub-agents") {
		t.Fatalf("spawnAgentFor past the gate: %v", err)
	}
	// Closing a finished step dismisses its child, and frees a place.
	var idle *subAgent
	for _, sa := range h.agentList() {
		if st, _, _, _ := sa.snapshot(); st == agentIdle && sa.step == "1" {
			idle = sa
		}
	}
	if idle == nil {
		t.Fatal("no idle child on step 1")
	}
	out, msg := planDo(t, h, "plan.close", map[string]any{"id": "1", "account": "checked"})
	if msg != "" || !strings.Contains(out, "Dismissed agent #") {
		t.Fatalf("close: %q %q", out, msg)
	}
	if !idle.isDismissed() {
		t.Fatal("the closed step's child is still resident")
	}
	if out, msg := ctlCall(t, h, h.control.token, "agent.run", map[string]any{"step": "5"}); msg != "" || !strings.Contains(out, "queued: 2 running") {
		t.Fatalf("after the close: %q %q", out, msg)
	}
}

// Dropping a step whose spawn is queued takes the spawn out of the queue.
func TestAgentsHeld_DropUnqueues(t *testing.T) {
	parallel(t)
	g := newGate()
	h, _ := harness(t, func(c *Config) { c.Client = g; c.NoPlanAdvance = true })
	pinAgentsMax(t, h, 2) // the queue at 2 (the default is 4)
	addSteps(t, h, "a", "b", "c")
	for _, id := range []string{"1", "2", "3"} {
		ctlCall(t, h, h.control.token, "agent.run", map[string]any{"step": id})
	}
	if !h.spawnQueuedFor("3") {
		t.Fatal("step 3 not queued")
	}
	out, msg := planDo(t, h, "plan.drop", map[string]any{"id": "3", "reason": "not needed"})
	if msg != "" || !strings.Contains(out, "queued sub-agent will not start") {
		t.Fatalf("drop: %q %q", out, msg)
	}
	if h.spawnQueuedFor("3") {
		t.Error("the dropped step's spawn is still queued")
	}
}

// A sub-agent start's engine log line names it and times each phase, a
// wait behind agents.max first (Carl 2026-12-28: a discussion's start was
// slow and no log said where the time went).
func TestStartLine_Phases(t *testing.T) {
	parallel(t)
	t0 := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	now := t0
	clock := func() time.Time { return now }
	e := &queuedSpawn{what: "discussion of your ask ya1", at: t0}
	now = t0.Add(3 * time.Second) // it waited 3s for a slot
	st := &spawnStart{e: e, at: now}
	st.clk = startClock(e, now, "checking it can start", clock)
	now = now.Add(100 * time.Millisecond)
	st.clk.Begin("starting its session (child 1)")
	now = now.Add(1200 * time.Millisecond)
	st.clk.End()
	got := startLine(st, nil)
	want := "dun: sub-agent start, discussion of your ask ya1: 4.30s (queued behind agents.max 3.00, checking it can start 0.10, starting its session (child 1) 1.20)"
	if got != want {
		t.Fatalf("the line:\n got %s\nwant %s", got, want)
	}
	e2 := &queuedSpawn{what: "sub-agent on step 3"}
	st2 := &spawnStart{e: e2, at: t0}
	now = t0
	st2.clk = startClock(e2, t0, "choosing its model", clock)
	now = t0.Add(2 * time.Second)
	st2.clk.End()
	if got := startLine(st2, &startFailure{"the session is ending"}); !strings.Contains(got, "sub-agent on step 3: 2.00s (choosing its model 2.00) (failed: the session is ending)") || strings.Contains(got, "queued") {
		t.Fatalf("not queued, failed: %s", got)
	}
}
