package harness

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/taskgraph"

	"github.com/iodesystems/dun/internal/ctl"
	"github.com/iodesystems/dun/internal/testwait"
)

// A start that never returns, panics, or is stopped holds no slot for good
// (Carl 2026-12-23: two starts hung before their child was on record, and
// every later spawn queued behind them for days). Each start is bounded,
// said to the parent when it fails, listed while it runs, stoppable, and
// its step put back as it was.

// stepOfStart is the plan step a start's ctx is for, "" none.
func stepOfStart(ctx context.Context) string {
	ls, _ := ctx.Value(spawnKey{}).(stepSpawn)
	return ls.step
}

// runAsync is agent.run on step from another goroutine: its answer or
// its error on the channel.
func runAsync(h *Harness, step string) <-chan string {
	out := make(chan string, 1)
	go func() {
		raw, _ := json.Marshal(map[string]any{"step": step})
		rep, err := ctl.Call(context.Background(), h.control.sock, ctl.Request{Method: "agent.run", Token: h.control.token, Params: raw})
		switch {
		case err != nil:
			out <- "call: " + err.Error()
		case rep.Error != nil:
			out <- "error: " + rep.Error.Message
		default:
			var tx ctl.Text
			_ = json.Unmarshal(rep.Result, &tx)
			out <- tx.Text
		}
	}()
	return out
}

func stepStatus(h *Harness, id string) taskgraph.Status { return h.currentPlan().Get(id).Status }

func spawnCounts(h *Harness) (starting, inflight, waiting int) {
	h.spawnQ.mu.Lock()
	defer h.spawnQ.mu.Unlock()
	return h.spawnQ.starting, len(h.spawnQ.inflight), len(h.spawnQ.waiting)
}

// A start that never returns (it ignores its ctx) is given up at its
// deadline: the call answers with why, the parent gets the notice, the
// slot is free, the step is [ ] again, and the queued spawn behind it
// starts. The late start, when it does return, puts no child on record.
func TestSpawnStart_DeadlineFreesSlot(t *testing.T) {
	parallel(t)
	g := newGate()
	h, _ := harness(t, func(c *Config) { c.Client = g; c.NoPlanAdvance = true })
	addSteps(t, h, "a", "b")
	if _, err := h.LimitsCmd("agents 1"); err != nil {
		t.Fatal(err)
	}
	entered, release, late := make(chan struct{}, 1), make(chan struct{}), make(chan error, 1)
	t.Cleanup(func() { close(release) })
	h.spawnQ.mu.Lock()
	h.spawnQ.testTimeout = func(what string) time.Duration { // step 1's only: step 2's real start can take longer under load
		if what == "sub-agent on step 1" {
			return time.Second
		}
		return 0
	}
	h.spawnQ.testHook = func(ctx context.Context) {
		if stepOfStart(ctx) != "1" {
			return
		}
		entered <- struct{}{}
		<-release // never, in the test's time: it ignores ctx
		late <- ctx.Err()
	}
	h.spawnQ.mu.Unlock()
	first := runAsync(h, "1")
	testwait.Recv(t, "step 1's start", 10*time.Second, entered)
	if out, msg := ctlCall(t, h, h.control.token, "agent.run", map[string]any{"step": "2"}); msg != "" || !strings.Contains(out, "queued: 1 running (limit 1)") {
		t.Fatalf("step 2: %q %q", out, msg)
	}
	got := testwait.Recv(t, "step 1's answer", 30*time.Second, first)
	if !strings.Contains(got, "error: it did not start within 1s (it was starting its session (child 1))") {
		t.Fatalf("step 1's answer: %q", got)
	}
	if !strings.Contains(queuedText(h), "[agents] the sub-agent on step 1 did not start: it did not start within 1s") {
		t.Errorf("no notice:\n%s", queuedText(h))
	}
	waitUntil(t, "step 2 to start from the queue", func() bool {
		return strings.Contains(queuedText(h), "[agents] the queued sub-agent on step 2 started")
	})
	waitUntil(t, "step 1 back to [ ]", func() bool { return stepStatus(h, "1") == taskgraph.Todo })
	if st, n, _ := spawnCounts(h); st != 0 || n != 0 {
		t.Errorf("starting %d, in flight %d after the deadline", st, n)
	}
	for _, sa := range h.agentList() {
		if sa.step == "1" {
			t.Errorf("step 1 has child %d", sa.num)
		}
	}
	if h.agentsLive() != 1 {
		t.Errorf("live %d, want 1 (step 2's)", h.agentsLive())
	}
}

// A start that panics frees its slot and fails the call, not the
// process; the step goes back, and the next start runs.
func TestSpawnStart_PanicFreesSlot(t *testing.T) {
	parallel(t)
	g := newGate()
	h, _ := harness(t, func(c *Config) { c.Client = g; c.NoPlanAdvance = true })
	addSteps(t, h, "a", "b")
	h.spawnQ.mu.Lock()
	h.spawnQ.testHook = func(ctx context.Context) {
		if stepOfStart(ctx) == "1" {
			panic("a test's start")
		}
	}
	h.spawnQ.mu.Unlock()
	_, msg := ctlCall(t, h, h.control.token, "agent.run", map[string]any{"step": "1"})
	if !strings.Contains(msg, "its start failed (a panic: a test's start)") {
		t.Fatalf("step 1: %q", msg)
	}
	if !strings.Contains(queuedText(h), "[agents] the sub-agent on step 1 did not start: its start failed (a panic") {
		t.Errorf("no notice:\n%s", queuedText(h))
	}
	if st, n, _ := spawnCounts(h); st != 0 || n != 0 {
		t.Errorf("starting %d, in flight %d after the panic", st, n)
	}
	waitUntil(t, "step 1 back to [ ]", func() bool { return stepStatus(h, "1") == taskgraph.Todo })
	if out, msg := ctlCall(t, h, h.control.token, "agent.run", map[string]any{"step": "2"}); msg != "" || !strings.Contains(out, "Started child") {
		t.Fatalf("step 2: %q %q", out, msg)
	}
}

// A start under way is listed by agent ls, refuses a second run of its
// step, and agent stop cancels it: the slot is free at once, the call
// that asked for it answers, the step is [ ] again, and the queue moves.
func TestSpawnStart_StopCancelsStarting(t *testing.T) {
	parallel(t)
	g := newGate()
	h, _ := harness(t, func(c *Config) { c.Client = g; c.NoPlanAdvance = true })
	addSteps(t, h, "a", "b")
	if _, err := h.LimitsCmd("agents 1"); err != nil {
		t.Fatal(err)
	}
	entered := make(chan struct{}, 1)
	h.spawnQ.mu.Lock()
	h.spawnQ.testHook = func(ctx context.Context) {
		if stepOfStart(ctx) == "1" {
			entered <- struct{}{}
			<-ctx.Done() // until it is stopped
		}
	}
	h.spawnQ.mu.Unlock()
	first := runAsync(h, "1")
	testwait.Recv(t, "step 1's start", 10*time.Second, entered)
	ls, _ := ctlCall(t, h, h.control.token, "agent.ls", nil)
	if !strings.Contains(ls, "step 1: starting since ") || !strings.Contains(ls, "starting its session (child 1)") ||
		!strings.Contains(ls, "dunctl agent stop 1 cancels it") {
		t.Errorf("ls:\n%s", ls)
	}
	if stepStatus(h, "1") != taskgraph.Doing || !h.stepHasChild("1") {
		t.Errorf("starting step 1: %v, has child %v", stepStatus(h, "1"), h.stepHasChild("1"))
	}
	if _, msg := ctlCall(t, h, h.control.token, "agent.run", map[string]any{"step": "1"}); !strings.Contains(msg, "step 1's sub-agent is starting already") {
		t.Errorf("a second run: %q", msg)
	}
	if out, msg := ctlCall(t, h, h.control.token, "agent.run", map[string]any{"step": "2"}); msg != "" || !strings.Contains(out, "queued") {
		t.Fatalf("step 2: %q %q", out, msg)
	}
	out, msg := ctlCall(t, h, h.control.token, "agent.stop", map[string]any{"step": "1"})
	if msg != "" || !strings.Contains(out, "its start is stopped and its slot freed") {
		t.Fatalf("stop: %q %q", out, msg)
	}
	if got := testwait.Recv(t, "step 1's answer", 10*time.Second, first); !strings.Contains(got, "error: stopped while it started (dunctl agent stop 1)") {
		t.Errorf("step 1's answer: %q", got)
	}
	waitUntil(t, "step 2 to start from the queue", func() bool {
		return strings.Contains(queuedText(h), "[agents] the queued sub-agent on step 2 started")
	})
	waitUntil(t, "step 1 back to [ ]", func() bool { return stepStatus(h, "1") == taskgraph.Todo })
	if ls, _ := ctlCall(t, h, h.control.token, "agent.ls", nil); strings.Contains(ls, "step 1: starting") {
		t.Errorf("ls after the stop:\n%s", ls)
	}
	for _, sa := range h.agentList() {
		if sa.step == "1" {
			t.Errorf("step 1 has child %d", sa.num)
		}
	}
}
