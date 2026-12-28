package harness

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/llm"

	"github.com/iodesystems/dun/proto"
)

// countingFinder returns a new note on each Find (same=false) or the same
// one (same=true), and counts the passes that reached it.
type countingFinder struct {
	mu   sync.Mutex
	n    int
	same bool
}

func (f *countingFinder) Find(context.Context, []string) ([]agent.DocHit, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.n++
	id := fmt.Sprintf("note-%d", f.n)
	if f.same {
		id = "note-1"
	}
	return []agent.DocHit{{DocID: id, Title: id, Score: 1, Line: "unrelated"}}, nil
}

func (f *countingFinder) finds() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.n
}

// withRecall puts a docs preparer over finder in front of the session's
// model calls, as rebuild does with the notes' finder.
func withRecall(h *Harness, finder agent.DocFinder) {
	h.Session.Preparer = h.withBudgetNotice(docsPreparer(h.store, finder, agent.FinderOpts{}, nil, nil, nil, nil, nil, nil, nil))
}

// countIn is how many times text occurs across request i's messages.
func (r *nudgeRunner) countIn(i int, text string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, m := range r.sent[i] {
		n += strings.Count(m.Content, text)
	}
	return n
}

// Session 20261218-070728 (aw4 i_1mayqs3bpeb30e9hwkjtke), replayed: recall
// would surface a new note before every model call, and the model answers
// each with signal_state waiting_on_other and a reworded note. The turn ends
// after the second request: recall does not run on a signal_state result,
// and the second same-state signal ends the turn.
func TestSignalStateLoopEndsTheTurn(t *testing.T) {
	parallel(t)
	r := &nudgeRunner{reply: func(i int, _ bool) *llm.ToolCall {
		return nudgeCall(fmt.Sprintf("s%d", i), proto.ToolSignalState,
			fmt.Sprintf(`{"state":"waiting_on_other","note":"still waiting, note %d checked"}`, i))
	}, with: func(i int) string { return fmt.Sprintf("That note %d is unrelated.", i) }}
	h := startRunner(t, r)
	f := &countingFinder{}
	withRecall(h, f)
	askOK(t, h)

	if got := r.calls(); got > 2 {
		t.Fatalf("%d model requests, want at most 2", got)
	}
	if got := f.finds(); got != 1 {
		t.Errorf("recall ran %d times, want 1 (the person's message only)", got)
	}
	if r.countIn(0, "id=note-1") != 1 {
		t.Errorf("request 0 does not carry note-1 once")
	}
	if r.calls() == 2 && (r.countIn(1, "id=note-1") != 1 || r.countIn(1, "id=note-2") != 0) {
		t.Errorf("request 1: note-1 %d times, note-2 %d times; want 1 and 0",
			r.countIn(1, "id=note-1"), r.countIn(1, "id=note-2"))
	}
	if h.Signaled() != proto.SignalWaitingOther {
		t.Errorf("signaled %q, want %s", h.Signaled(), proto.SignalWaitingOther)
	}
}

// A note the finder keeps returning surfaces once in the turn, though recall
// runs after each tool result.
func TestRecallNoteOncePerTurn(t *testing.T) {
	parallel(t)
	r := &nudgeRunner{reply: func(i int, _ bool) *llm.ToolCall {
		if i < 2 {
			return nudgeCall(fmt.Sprintf("b%d", i), "bash", fmt.Sprintf(`{"command":"echo %d"}`, i))
		}
		return nil
	}, with: func(i int) string { return fmt.Sprintf("checking step %d", i) }}
	h := startRunner(t, r)
	f := &countingFinder{same: true}
	withRecall(h, f)
	askOK(t, h)

	if got := r.calls(); got != 3 {
		t.Fatalf("%d model requests, want 3", got)
	}
	if got := f.finds(); got != 3 {
		t.Errorf("recall ran %d times, want 3 (the message, two bash results)", got)
	}
	if got := r.countIn(2, "id=note-1"); got != 1 {
		t.Errorf("the last request carries note-1 %d times, want 1", got)
	}
}

// The signal_state rule keys on the state: a reworded note is the same
// signal, a changed state or another call between is not, and a new turn
// starts the run over.
func TestLoopGuard_SignalStateKeysOnTheState(t *testing.T) {
	h := newNoteHarness(t)
	inner := &counting{result: "Recorded."}
	d := withLoopGuard(inner.dispatch, h)
	sig := func(state, note string) error {
		_, err := d(context.Background(), call(proto.ToolSignalState, `{"state":"`+state+`","note":"`+note+`"}`))
		return err
	}
	if err := sig("waiting_on_other", "a"); err != nil {
		t.Fatalf("first signal: %v", err)
	}
	if err := sig("done", "b"); err != nil {
		t.Fatalf("a changed state ended the turn: %v", err)
	}
	if _, err := d(context.Background(), call("bash", `{"command":"true"}`)); err != nil {
		t.Fatal(err)
	}
	if err := sig("done", "c"); err != nil {
		t.Fatalf("a signal after another call ended the turn: %v", err)
	}
	if err := sig("done", "d"); err != agent.ErrSessionClosed {
		t.Fatalf("second same-state signal: err %v, want ErrSessionClosed", err)
	}
	if len(inner.calls) != 5 {
		t.Errorf("%d signal calls ran, want all 5 (the state is recorded each time)", len(inner.calls)-1)
	}
	h.loop.resetSignal() // turnBegin
	if err := sig("done", "e"); err != nil {
		t.Fatalf("a new turn's first signal ended the turn: %v", err)
	}
}

// The repeated signal ends the turn, not the session: the state stays the
// signalled one, and the person's next message runs a normal turn that ends
// on the model's reply.
func TestSignalStateLoopLeavesTheSessionOpen(t *testing.T) {
	parallel(t)
	var mu sync.Mutex
	loop := true
	r := &nudgeRunner{reply: func(i int, _ bool) *llm.ToolCall {
		mu.Lock()
		defer mu.Unlock()
		if !loop {
			return nil
		}
		return nudgeCall(fmt.Sprintf("s%d", i), proto.ToolSignalState,
			fmt.Sprintf(`{"state":"waiting_on_other","note":"note %d"}`, i))
	}, text: func(int) string { return "the second answer" }}
	h := startRunner(t, r)
	askOK(t, h)
	if got := r.calls(); got != 2 {
		t.Fatalf("first turn: %d model requests, want 2", got)
	}
	if h.Signaled() != proto.SignalWaitingOther {
		t.Fatalf("after the first turn: signaled %q, want %s", h.Signaled(), proto.SignalWaitingOther)
	}
	mu.Lock()
	loop = false
	mu.Unlock()
	res, err := h.Ask(context.Background(), "the answer is: current dev")
	if err != nil {
		t.Fatalf("the next message: %v", err)
	}
	if !strings.Contains(res.Reply, "the second answer") {
		t.Errorf("the next turn's reply %q, want the model's", res.Reply)
	}
	if got := r.calls(); got != 3 {
		t.Errorf("%d model requests in all, want 3", got)
	}
	if !r.sentHas(2, "the answer is: current dev") {
		t.Error("the next turn's request does not carry the person's message")
	}
}

// An identical call repeated across turns, nothing else between, is still
// refused at the third: only a signal_state run starts over at a turn.
func TestLoopGuard_RepeatAcrossTurnsIsCaught(t *testing.T) {
	parallel(t)
	r := &nudgeRunner{reply: func(i int, _ bool) *llm.ToolCall {
		if i%2 == 0 {
			return nudgeCall(fmt.Sprintf("b%d", i), "bash", `{"command":"echo same"}`)
		}
		return nil
	}}
	h := startRunner(t, r)
	for range defaultLoopRepeats {
		askOK(t, h)
	}
	last := 2*defaultLoopRepeats - 1 // the request after the last turn's call
	if !r.sentHas(last, "ERROR: this call was NOT run") {
		t.Errorf("the call repeated in %d turns was not refused", defaultLoopRepeats)
	}
	if r.sentHas(last-2, "ERROR: this call was NOT run") {
		t.Error("refused before the limit")
	}
}
