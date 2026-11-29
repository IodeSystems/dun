package harness

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/mcpserver"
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

func addSteps(t *testing.T, h *Harness, titles ...string) {
	t.Helper()
	for _, s := range titles {
		if _, msg := ctlCall(t, h, h.lean.token, "plan.add", map[string]any{"title": s, "effort": "low", "done_when": "it is"}); msg != "" {
			t.Fatal(msg)
		}
	}
}

// agents.max: the third run is queued, not refused; it starts when one ends,
// and the start is a notice. A queued step is out of the ready list, listed
// by agent ls, and agent stop takes it out.
func TestAgentsMax_LeanQueues(t *testing.T) {
	g := newGate()
	h, _ := leanHarness(t, func(c *Config) { c.Client = g; c.NoPlanAdvance = true })
	addSteps(t, h, "a", "b", "c", "d")
	for _, id := range []string{"1", "2"} {
		if out, msg := ctlCall(t, h, h.lean.token, "agent.run", map[string]any{"step": id}); msg != "" || !strings.Contains(out, "Started child") {
			t.Fatalf("run %s: %q %q", id, out, msg)
		}
	}
	out, msg := ctlCall(t, h, h.lean.token, "agent.run", map[string]any{"step": "3"})
	if msg != "" || !strings.Contains(out, "queued: 2 running (limit 2); it starts when one finishes") {
		t.Fatalf("third: %q %q", out, msg)
	}
	if _, msg := ctlCall(t, h, h.lean.token, "agent.run", map[string]any{"step": "3"}); !strings.Contains(msg, "queued already") {
		t.Errorf("queued twice: %q", msg)
	}
	if out, _ := ctlCall(t, h, h.lean.token, "agent.run", map[string]any{"step": "4"}); !strings.Contains(out, "2nd in the queue") {
		t.Errorf("fourth: %q", out)
	}
	if s := h.leanPlanNow().Get("3"); s.Status != taskgraph.Doing || !h.leanStepHasChild("3") {
		t.Errorf("queued step: %+v", s)
	}
	if ls, _ := ctlCall(t, h, h.lean.token, "agent.ls", nil); !strings.Contains(ls, "sub-agent on step 3 · queued (1st)") ||
		!strings.Contains(ls, "running 2 of 2 at once") {
		t.Errorf("ls:\n%s", ls)
	}
	if out, _ := ctlCall(t, h, h.lean.token, "agent.stop", map[string]any{"step": "4"}); !strings.Contains(out, "queued sub-agent will not start") {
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
	if h.spawnQueuedFor("4", "") {
		t.Error("the stopped step started anyway")
	}
}

// A raised limit starts what waits; default reverts; the sources say so.
func TestLimits_SessionSetAndDefault(t *testing.T) {
	g := newGate()
	h, _ := leanHarness(t, func(c *Config) { c.Client = g; c.NoPlanAdvance = true })
	addSteps(t, h, "a", "b", "c")
	for _, id := range []string{"1", "2", "3"} {
		ctlCall(t, h, h.lean.token, "agent.run", map[string]any{"step": id})
	}
	if !h.spawnQueuedFor("3", "") {
		t.Fatal("step 3 not queued")
	}
	if out, _ := h.LimitsCmd(""); !strings.Contains(out, "agents  2 (default)") || !strings.Contains(out, "jobs    8 (default)") ||
		!strings.Contains(out, "notice  4000 (default)") || !strings.Contains(out, "1 queued") {
		t.Errorf("/limits:\n%s", out)
	}
	if out, err := h.LimitsCmd("agents 3"); err != nil || !strings.Contains(out, "agents  3 (session)") {
		t.Fatalf("set: %q %v", out, err)
	}
	waitUntil(t, "the queued start", func() bool { return len(h.agentList()) == 3 })
	if _, err := h.LimitsCmd("agents 0"); err == nil {
		t.Error("agents 0 taken")
	}
	t.Setenv("DUN_AGENTS_MAX", "5")
	if out, _ := h.LimitsCmd("agents default"); !strings.Contains(out, "back to 5 (env)") {
		t.Errorf("default: %q", out)
	}
	t.Setenv("DUN_AGENTS_MAX", "")
	if h.agentsMax() != 2 {
		t.Errorf("max %d", h.agentsMax())
	}
	if _, err := h.LimitsCmd("bogus 3"); err == nil {
		t.Error("bogus taken")
	}
}

// One level on every path: the socket (agent.run, plan.add), the lean run,
// spawnAgentFor and the legacy agent call, each with the reason and what to do.
func TestAgents_OneLevelOnEveryPath(t *testing.T) {
	g := newGate()
	h, _ := leanHarness(t, func(c *Config) { c.Client = g; c.NoPlanAdvance = true })
	addSteps(t, h, "a")
	ctlCall(t, h, h.lean.token, "agent.run", map[string]any{"step": "1"})
	sa := h.agentByID(1)
	sa.mu.Lock()
	child := sa.h
	sa.mu.Unlock()
	for _, m := range []string{"agent.run", "plan.add"} {
		_, msg := ctlCall(t, h, child.lean.token, m, map[string]any{"step": "1", "title": "x", "done_when": "y"})
		if !strings.Contains(msg, "sub-agents are one level") || !strings.Contains(msg, "dunctl plan add") || !strings.Contains(msg, "in your result") {
			t.Errorf("%s from a child: %q", m, msg)
		}
	}
	if _, err := child.leanAgentRunWith("1", stepDispatch{}); err == nil || !strings.Contains(err.Error(), "sub-agents are one level") {
		t.Errorf("lean run from a child: %v", err)
	}
	if _, err := child.spawnAgentFor(context.Background(), "x", "", "", "", "", "", "", ""); err == nil || !strings.Contains(err.Error(), "one level") {
		t.Errorf("spawnAgentFor from a child: %v", err)
	}
	if out, _ := spawnCall(context.Background(), child, "", "", "", "", "", "", "", "n1", false); !strings.HasPrefix(out, "ERROR: sub-agents are one level") {
		t.Errorf("legacy spawn from a child: %q", out)
	}
	if n := len(h.agentList()); n != 1 {
		t.Errorf("%d agents", n)
	}
}

// The legacy agent tool queues past agents.max too.
func TestAgentsMax_LegacyQueues(t *testing.T) {
	g := newGate()
	t.Setenv("DUN_HOME", t.TempDir())
	dir := t.TempDir()
	h, err := Start(context.Background(), Config{
		Workspace: dir, Servers: []mcpserver.Server{}, Client: &scriptRunner{},
		ClientFor:   func(string, string) (ChildClient, error) { return ChildClient{Runner: g}, nil },
		SessionFile: filepath.Join(dir, "s.jsonl"),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Close)
	for _, n := range []string{"a", "b", "c"} {
		planCall(t, h, "plan_add", `{"title":"`+n+`","done_when":"x"}`)
	}
	ids := planIDs(h)
	for i, n := range []string{"a", "b"} {
		if out := callTool(t, h, "agent", map[string]any{"node": ids[n], "model": n}); !strings.HasPrefix(out, "Started agent #") {
			t.Fatalf("%d: %q", i, out)
		}
	}
	out := callTool(t, h, "agent", map[string]any{"node": ids["c"], "model": "c"})
	if !strings.HasPrefix(out, "Not started yet: queued: 2 running (limit 2)") {
		t.Fatalf("third: %q", out)
	}
	if out := callTool(t, h, "agent", map[string]any{"node": ids["c"], "model": "c2"}); !strings.Contains(out, "already has a queued agent") {
		t.Errorf("queued twice: %q", out)
	}
	g.open(4) // a node child's run is its turn and a reminder of the publish it owes; which child takes which is not fixed
	deadline := time.Now().Add(10 * time.Second)
	for !strings.Contains(queuedText(h), "[agents] the queued agent on plan node "+ids["c"]+" started") {
		if time.Now().After(deadline) {
			t.Fatalf("no queued start; calls %d, live %d, agents %d; notices:\n%s", g.calls.Load(), h.agentsLive(), len(h.agentList()), queuedText(h))
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// conduct.max is clamped to agents.max.
func TestConductMax_ClampedToAgentsMax(t *testing.T) {
	h, _ := leanHarness(t, func(c *Config) { c.ConductMax = 5 })
	if n := h.leanConductMax(); n != 2 {
		t.Errorf("conduct max %d, want 2", n)
	}
	t.Setenv("DUN_AGENTS_MAX", "4")
	if n := h.leanConductMax(); n != 4 {
		t.Errorf("conduct max %d, want 4", n)
	}
	if _, err := ConductSettings(3, ""); err != nil {
		t.Errorf("conduct max 3 shared refused: %v", err)
	}
}

// agents.budget: at the budget a spawn is refused, the running child is not.
func TestAgentsBudget_RefusesNewSpawns(t *testing.T) {
	g := newGate()
	t.Setenv("DUN_AGENTS_BUDGET", "500")
	h, _ := leanHarness(t, func(c *Config) { c.Client = g; c.NoPlanAdvance = true })
	addSteps(t, h, "a", "b")
	ctlCall(t, h, h.lean.token, "agent.run", map[string]any{"step": "1"})
	h.agentByID(1).setTokens(600)
	_, msg := ctlCall(t, h, h.lean.token, "agent.run", map[string]any{"step": "2"})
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
	h, _ := leanHarness(t)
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
	t.Setenv("DUN_JOBS_MAX", "1")
	h, ws := leanHarness(t)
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
effort: low · needs:
done when: it is
files: api/

## 2 [ ] the client
effort: low · needs:
done when: it is
files: client/
`

// Shared tree, conduct.max 2: disjoint files run at once; overlapping ones
// one after the other; a step with no files: alone.
func TestConduct_SharedParallelByFiles(t *testing.T) {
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
			h, _ := leanHarness(t, func(cf *Config) { cf.Client = g; cf.Conduct = true; cf.ConductMax = 2 })
			if _, err := h.LeanPlanImport(c.plan, filepath.Join(t.TempDir(), "p.md"), false); err != nil {
				t.Fatal(err)
			}
			waitUntil(t, "a dispatch", func() bool { return g.calls.Load() >= 1 })
			time.Sleep(200 * time.Millisecond) // a second dispatch, if any
			if n := g.calls.Load(); n != c.want {
				t.Errorf("%d children at once, want %d", n, c.want)
			}
			if c.want == 1 {
				g.open(1) // the first ends; the second waits for its close
				waitUntil(t, "the join", func() bool { return h.LeanChildrenRunning() == 0 })
				if _, msg := ctlCall(t, h, h.lean.token, "plan.close", map[string]any{"id": "1", "account": "checked"}); msg != "" {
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
	g := newGate()
	h, _ := leanHarness(t, func(cf *Config) { cf.Client = g; cf.Conduct = true; cf.ConductMax = 2 })
	if _, err := h.LeanPlanImport(twoModules, filepath.Join(t.TempDir(), "p.md"), false); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "two children", func() bool { return g.calls.Load() == 2 })
	pl := h.leanPlanNow()
	jc := &joinCtx{r: h, step: "1", node: pl.Get("1"), run: &stepRun{FilesChanged: []string{"api/a.go", "client/c.go"}}}
	joinConform(jc)
	joined := strings.Join(jc.problems, "\n")
	if !strings.Contains(joined, "changed client/c.go, outside the step's files: api/") || !strings.Contains(joined, "in step 2's files") {
		t.Errorf("problems:\n%s", joined)
	}
	h.lean.mu.Lock()
	crossed := strings.Join(h.leanStat("2").crossed, "\n")
	h.lean.mu.Unlock()
	if !strings.Contains(crossed, "step 1's child changed client/c.go") {
		t.Errorf("step 2's record: %q", crossed)
	}
	// Step 2's child was told (a tell to a running child is queued for it).
	sa, err := h.leanAgentOn("2")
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
	g := newGate()
	h, _ := leanHarness(t, func(c *Config) { c.Client = g; c.NoPlanAdvance = true })
	if _, err := h.LeanPlanImport(strings.Replace(twoModules, "files: client/", "files: api/x.go", 1), filepath.Join(t.TempDir(), "p.md"), false); err != nil {
		t.Fatal(err)
	}
	ctlCall(t, h, h.lean.token, "agent.run", map[string]any{"step": "1"})
	out, msg := ctlCall(t, h, h.lean.token, "agent.run", map[string]any{"step": "2"})
	if msg != "" || !strings.Contains(out, "Started child") || !strings.Contains(out, "overlap step 1's") {
		t.Errorf("overlap: %q %q", out, msg)
	}
}
