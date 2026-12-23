package harness

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/dun/internal/testwait"
)

// spawnAgent starts a child with a free prompt and no plan node: the engine
// path under spawnTool, for tests about the child itself. The model has no
// such path (USER 2026-11-10: sub-agents only via plan nodes).
func (h *Harness) spawnAgent(ctx context.Context, prompt, provider, model, effort, mode string) (*subAgent, error) {
	return h.spawnAgentFor(ctx, prompt, "", provider, model, effort, mode, "")
}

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
	testwait.Until(t, "the clock to move on", time.Second, func() bool { return time.Now().After(settled) })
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

// The reminder covers an IDLE child too. One resident child nobody dismissed
// holds its harness forever, and "idle for 40 minutes" is the shape of a leak.
func TestSubAgent_HeartbeatRemindsAboutAnIdleChild(t *testing.T) {
	parallel(t)
	h, sa := testAgent(t, 4, "summarize the build log")
	sa.mu.Lock()
	sa.startRunLocked()
	sa.mu.Unlock()
	sa.settle(agentIdle)

	go sa.heartbeat()
	defer sa.settle(agentDismissed)

	var seen string
	waitFor(t, 3*time.Second, func() bool {
		for _, n := range h.notes() {
			if strings.Contains(n, "#4") && strings.Contains(n, "idle") {
				seen = n
				return true
			}
		}
		return false
	})
	if !strings.Contains(seen, "dunctl agent stop --child 4") || !strings.Contains(seen, "dunctl agent tell --child 4") {
		t.Errorf("a reminder about an idle child must say how to tell and stop it by --child: %q", seen)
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

// A sub-agent spawned in a conversation that is then cleared reports to
// that conversation, not to its successor: the report is held under
// s.c1 (and appended to s.c1's cleared transcript), s.c2 holds none of
// it, and nothing is queued for the successor to read.
func TestClearedConversationsSubAgentReportsToItsOwnConversation(t *testing.T) {
	testHome(t)
	ws := t.TempDir()
	run := &clearGateRunner{started: make(chan struct{}), gate: make(chan struct{})}
	h, err := Start(context.Background(), Config{Workspace: ws, Client: run, SessionFile: testSessionFile(t, ws)})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	if got := h.ConversationID(); got != "s.c1" {
		t.Fatalf("before the clear, ConversationID() = %q, want s.c1", got)
	}
	if _, err := h.Ask(context.Background(), "the old task"); err != nil {
		t.Fatal(err)
	}
	sa, err := h.spawnAgent(context.Background(), "do the child work", "", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-run.started:
	case <-time.After(10 * time.Second):
		t.Fatal("the child never called the model")
	}
	if got := h.Reset(); got != "s.c2" {
		t.Fatalf("Reset() = %q, want s.c2", got)
	}
	close(run.gate)
	waitIdle(t, sa)

	held := h.ReportsForConversation("s.c1")
	if len(held) != 1 || !strings.Contains(held[0], "CHILD-ANSWER-MARKER") || !strings.Contains(held[0], "agent #1") {
		t.Fatalf("the spawning conversation holds %+v, want one report with its answer", held)
	}
	if got := h.ReportsForConversation("s.c2"); len(got) != 0 {
		t.Errorf("the successor holds reports: %+v", got)
	}
	if h.Pending() != 0 {
		t.Errorf("Pending() = %d after the diverted report, want 0 queued for the successor", h.Pending())
	}
	for _, it := range h.History() {
		if strings.Contains(it.Content, "CHILD-ANSWER-MARKER") {
			t.Errorf("the successor's history carries the report: %+v", it)
		}
	}
	// The cleared transcript itself carries the report, under s.c1's file.
	entries, err := filepath.Glob(filepath.Join(ws, "s.cleared.*.jsonl"))
	if err != nil || len(entries) != 1 {
		t.Fatalf("cleared transcripts = %v, err %v", entries, err)
	}
	b, err := os.ReadFile(entries[0])
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "CHILD-ANSWER-MARKER") {
		t.Errorf("the cleared transcript does not carry the report:\n%s", b)
	}
}

// A dismissed child stops being reminded about — otherwise every agent a
// session ever spawned would keep talking for the life of the session.
func TestSubAgent_HeartbeatStopsWhenDismissed(t *testing.T) {
	parallel(t)
	h, sa := testAgent(t, 7, "done with this")
	stopped := make(chan struct{})
	go func() { sa.heartbeat(); close(stopped) }()

	waitFor(t, 3*time.Second, func() bool { return len(h.notes()) > 0 })
	sa.settle(agentDismissed)

	testwait.Until(t, "the heartbeat to stop", 3*time.Second, func() bool { return isClosed(stopped) })
	h.notes() // drain whatever was in flight as it stopped
	if n := h.notes(); len(n) != 0 {
		t.Errorf("a dismissed child must stop reminding: %q", n)
	}
}

// A child's transcript lives beside its parent's, and the id has to survive the
// round trip — restoreAgents recovers a resumed session's children from it.
func TestChildSessionFile_RoundTrips(t *testing.T) {
	base := filepath.Join(t.TempDir(), "20260801-120000.jsonl")
	path := childSessionFile(base, 3)
	if !strings.HasSuffix(path, ".sub3.jsonl") {
		t.Fatalf("unexpected child path: %q", path)
	}
	n, ok := subNumFromPath(base, path)
	if !ok || n != 3 {
		t.Fatalf("id did not survive the round trip: %d %v", n, ok)
	}
	if _, ok := subNumFromPath(base, base); ok {
		t.Error("the parent's own transcript must not read as a child's")
	}
	// An in-memory session gets in-memory children, not a surprise file.
	if p := childSessionFile("", 1); p != "" {
		t.Errorf("an in-memory parent must not invent a path: %q", p)
	}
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

// Found on a live run: the dismissal notice said "Its transcript is at ."
// while the file sat on disk perfectly well. quit() dropped the harness before
// asking it where the transcript was — and the transcript is precisely what is
// left of a child once it has been dismissed.
func TestSubAgent_QuitKeepsTheTranscriptPath(t *testing.T) {
	parallel(t)
	h, sa := testAgent(t, 8, "count the lines")
	path := childSessionFile(h.cfg.SessionFile, 8)
	sa.h = &Harness{cfg: Config{SessionFile: path}}

	out := sa.quit()
	if !strings.Contains(out, path) {
		t.Fatalf("the dismissal must name the transcript that outlives the child: %q", out)
	}
	if got := sa.transcript(); got != path {
		t.Errorf("the path must survive dismissal, got %q", got)
	}
	// A child that never had a transcript says nothing rather than "at .".
	_, bare := testAgent(t, 9, "no session file")
	if out := bare.quit(); strings.Contains(out, "transcript is at .") {
		t.Errorf("an in-memory child must not claim an empty path: %q", out)
	}
}

// A quiet step child's reminder says its last action and status, not only
// that it is quiet (i_1m9y3znfjasz3m2se7fcck): a long test and a stuck
// child read the same without them.
func TestSubAgent_QuietStepChildSaysItsLastAction(t *testing.T) {
	parallel(t)
	h, sa := testAgent(t, 5, "run the pipeline tests")
	sa.step = "24"
	sa.mu.Lock()
	sa.startRunLocked()
	sa.status = "running the package tests"
	sa.mu.Unlock()
	sa.noteTool("bash", map[string]any{"command": "go test ./internal/pipeline/...\nmore"})
	go sa.heartbeat()
	defer sa.settle(agentDismissed)

	var seen string
	waitFor(t, 3*time.Second, func() bool {
		for _, n := range h.notes() {
			if strings.Contains(n, "step 24: child 5") {
				seen = n
				return true
			}
		}
		return false
	})
	for _, want := range []string{"Its last action: bash: go test ./internal/pipeline/... more,", "ago.", "Its last status: running the package tests.", `dunctl agent tell 24 "what are you doing?"`} {
		if !strings.Contains(seen, want) {
			t.Errorf("the reminder lacks %q: %q", want, seen)
		}
	}
}
