package harness

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/std/testwait"
)

// testAgent is a child with no harness — enough to exercise the state machine,
// which is where every bug in this file has been. Spawning a real one needs an
// LLM; none of these questions do.
func testAgent(t *testing.T, num int, prompt string) (*Harness, *subAgent) {
	t.Helper()
	h := testHarness(t)
	sa := &subAgent{num: num, prompt: prompt, parent: h, hb: fastHeartbeat()}
	return h, sa
}

// E1, the regression that made a wedged child indistinguishable from a working
// one: tell() restarted a child without clearing `ended`, and snapshot measures
// to `ended` whenever it is set — so every later report gave the duration of the
// child's FIRST task. Live, three polls minutes apart all said "2m1s".
func TestSubAgent_EachRunHasItsOwnClock(t *testing.T) {
	parallel(t)
	_, sa := testAgent(t, 1, "count the lines")

	sa.mu.Lock()
	sa.startRunLocked()
	sa.started = sa.started.Add(-20 * time.Millisecond) // a run 20ms long
	sa.mu.Unlock()
	sa.settle(agentIdle)
	settled := time.Now()

	_, _, _, first := sa.snapshot()
	if first <= 0 {
		t.Fatalf("a finished run must have a duration, got %s", first)
	}
	// Once the clock has moved on, a duration still measured to now differs.
	testwait.Until(t, "the clock to move on", 0, func() bool { return time.Now().After(settled) })
	if _, _, _, again := sa.snapshot(); again != first {
		t.Errorf("a settled run's duration must not keep growing: %s then %s", first, again)
	}

	// A second task is a second run, measured from ITS start.
	sa.mu.Lock()
	sa.startRunLocked()
	sa.mu.Unlock()
	if _, _, _, second := sa.snapshot(); second >= first {
		t.Errorf("a new run must restart the clock: first %s, new run already %s", first, second)
	}
}

// agentkit reports Usage.Total as a RUNNING total, so += double-counted every
// earlier turn each time a run finished.
func TestSubAgent_TokensAreAssignedNotAccumulated(t *testing.T) {
	parallel(t)
	_, sa := testAgent(t, 2, "read the log")

	sa.setTokens(1000)
	sa.setTokens(2500)
	if got := sa.spent(); got != 2500 {
		t.Fatalf("tokens must track the cumulative total, got %d", got)
	}
}

// A child that answers is IDLE, not gone: it stays resident and re-askable, and
// only quit() ends it.
func TestSubAgent_IdleIsNotDismissed(t *testing.T) {
	parallel(t)
	_, sa := testAgent(t, 3, "check something")
	sa.mu.Lock()
	sa.startRunLocked()
	sa.mu.Unlock()
	sa.setFinal("42")
	sa.settle(agentIdle)

	state, _, final, _ := sa.snapshot()
	if state != agentIdle || final != "42" {
		t.Fatalf("want idle with an answer, got %s / %q", state, final)
	}
	if r := sa.report(); !strings.Contains(r, "42") || !strings.Contains(r, "still resident") {
		t.Errorf("the report must lead with the answer and say it is still there: %q", r)
	}
}

// clearGateRunner answers the parent's first turn at once, then blocks
// the child's first call on gate before answering with marker.
type clearGateRunner struct {
	mu      sync.Mutex
	n       int
	started chan struct{}
	gate    chan struct{}
	once    sync.Once
}

func (r *clearGateRunner) ChatStream(_ context.Context, _ []llm.Message, _ []llm.ToolDef, _ *llm.ChatOpts) (<-chan llm.StreamChunk, error) {
	r.mu.Lock()
	r.n++
	n := r.n
	r.mu.Unlock()
	out := make(chan llm.StreamChunk, 2)
	if n == 1 {
		out <- llm.StreamChunk{Content: "parent ok"}
		out <- llm.StreamChunk{Done: true, Usage: &llm.Usage{}}
		close(out)
		return out, nil
	}
	r.once.Do(func() { close(r.started) })
	<-r.gate
	out <- llm.StreamChunk{Content: "CHILD-ANSWER-MARKER"}
	out <- llm.StreamChunk{Done: true, Usage: &llm.Usage{}}
	close(out)
	return out, nil
}

// oneLine is what stops a child's 30k-line answer from becoming the parent's
// context window by accident.
func TestOneLine_FlattensAndClips(t *testing.T) {
	parallel(t)
	got := oneLine("first\n\n   second\tthird   ", 100)
	if got != "first second third" {
		t.Errorf("whitespace should collapse, got %q", got)
	}
	if got := oneLine(strings.Repeat("x", 50), 10); len([]rune(got)) != 11 || !strings.HasSuffix(got, "…") {
		t.Errorf("long text must be clipped and marked, got %q", got)
	}
}
