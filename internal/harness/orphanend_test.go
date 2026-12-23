package harness

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/agent"

	"github.com/iodesystems/dun/internal/plansvc"
)

// orphanAsk is a lone dunctl ask, as a main agent's call is stored.
const orphanAsk = `{"command":"dunctl ask \"Merge proto#2283?\" --option yes --pros p --cons c --risks r --option no --pros p --cons c --risks r --recommend yes --tldr t --why w --link https://x/2283"}`

// A call the engine that heals it never ran (the last engine's, cut by a
// restart that did not ask it again) ends for the clients too: they saw
// it start, and before 2026-12-18 no end ever came, so the desk showed it
// running for good (Carl's ask_user "Asking approval to merge
// proto#2283", whose window said no question was open). A lone dunctl
// ask ends as the ask_user the clients were told; the result is the
// model's, failed.
func TestHeal_TellsClientsTheCallEnded(t *testing.T) {
	parallel(t)
	testHome(t)
	ws := t.TempDir()
	sf := testSessionFile(t, t.TempDir())
	h := startReplay(t, &replayRunner{}, ws, sf, answerAsk(new([]seenAsk), "yes"))
	defer h.Close()
	var mu sync.Mutex
	var ends []ToolEnd
	h.cfg.OnToolEnd = func(e ToolEnd) { mu.Lock(); ends = append(ends, e); mu.Unlock() }
	ctx := context.Background()
	_ = h.store.Append(ctx, "dun", agent.Entry{ID: "1", Kind: agent.KindUser, Content: "merge it"})
	_ = h.store.Append(ctx, "dun", agent.Entry{ID: "2", Kind: agent.KindToolCall, Content: orphanAsk,
		ToolCallID: "a1", ToolName: "exec", CreatedAt: time.Now().UnixNano()})
	_ = h.store.Append(ctx, "dun", agent.Entry{ID: "3", Kind: agent.KindToolCall, Content: `{"command":"go build"}`,
		ToolCallID: "x1", ToolName: "exec", CreatedAt: time.Now().UnixNano()})
	h.prepareTurn(ctx)
	mu.Lock()
	defer mu.Unlock()
	if len(ends) != 2 {
		t.Fatalf("ends %+v", ends)
	}
	if ends[0].CallID != "a1" || ends[0].Tool != "ask_user" || !ends[0].IsError || !strings.Contains(ends[0].Result, "cut off by a restart") {
		t.Errorf("the ask's end %+v", ends[0])
	}
	if ends[1].CallID != "x1" || ends[1].Tool != "exec" || !ends[1].IsError {
		t.Errorf("the command's end %+v", ends[1])
	}
	if got := resultFor(t, h, "a1"); len(got) != 1 || got[0].Content != ends[0].Result {
		t.Errorf("the model's result %+v, told %q", got, ends[0].Result)
	}
}

// End call ends an orphan (a call the conversation holds with no result,
// which this engine does not run) while no turn runs: the model's result
// is the person's reason, a question kept for a replay is dropped, the
// clients are told it ended, and the next turn heals nothing twice. While
// a turn runs it is refused: its round may yet dispatch the call.
func TestEndCall_Orphan(t *testing.T) {
	parallel(t)
	testHome(t)
	ws := t.TempDir()
	sf := testSessionFile(t, t.TempDir())
	h := startReplay(t, &replayRunner{}, ws, sf, answerAsk(new([]seenAsk), "yes"))
	defer h.Close()
	var mu sync.Mutex
	var ends []ToolEnd
	h.cfg.OnToolEnd = func(e ToolEnd) { mu.Lock(); ends = append(ends, e); mu.Unlock() }
	ctx := context.Background()
	_ = h.store.Append(ctx, "dun", agent.Entry{ID: "1", Kind: agent.KindUser, Content: "merge it"})
	_ = h.store.Append(ctx, "dun", agent.Entry{ID: "2", Kind: agent.KindToolCall, Content: orphanAsk,
		ToolCallID: "a1", ToolName: "exec", CreatedAt: time.Now().UnixNano()})
	h.pendingWrite(&PendingAsk{AskID: "q1", CallID: "a1", Tool: "bash", Args: orphanAsk, Question: "Merge proto#2283?"})

	h.gate.Begin()
	if err := h.EndCall("a1", "x"); !errors.Is(err, ErrNoCall) {
		t.Errorf("in a turn: %v", err)
	}
	h.gate.End()
	if err := h.EndCall("a1", "asked in the PR instead"); err != nil {
		t.Fatalf("orphan: %v", err)
	}
	want := EndedText("asked in the PR instead")
	if got := resultFor(t, h, "a1"); len(got) != 1 || got[0].Content != want {
		t.Fatalf("result %+v", got)
	}
	if h.pendingRead() != nil {
		t.Error("the kept question was not dropped")
	}
	mu.Lock()
	if len(ends) != 1 || ends[0].CallID != "a1" || ends[0].Tool != "ask_user" || ends[0].Result != want || !ends[0].IsError {
		t.Errorf("told %+v", ends)
	}
	mu.Unlock()
	if err := h.EndCall("a1", ""); !errors.Is(err, ErrNoCall) {
		t.Errorf("twice: %v", err)
	}
	h.prepareTurn(ctx)
	if got := resultFor(t, h, "a1"); len(got) != 1 {
		t.Errorf("healed again: %+v", got)
	}
}

// A main agent's ask refused before it reaches the person, by the
// briefing check, ends at once with the refusal as its result, and is
// told to the clients as the bash call it stays in history, never as an
// ask_user that would wait on no question; so is one that made its node
// (asknode_test.go), which asked no one in the chat.
func TestAsk_RefusedEndsAtOnce(t *testing.T) {
	parallel(t)
	var mu sync.Mutex
	var starts []ToolStart
	var ends []ToolEnd
	h, got := askHarness(t, "SQLite", func(c *Config) {
		c.NoPlanAdvance = true
		c.Peers = &proposeLink{asks: plansvc.OpenAsks(plansvc.DirState(t.TempDir()), "")}
		c.OnToolStart = func(s ToolStart) { mu.Lock(); starts = append(starts, s); mu.Unlock() }
		c.OnToolEnd = func(e ToolEnd) { mu.Lock(); ends = append(ends, e); mu.Unlock() }
	})
	fileCall(t, h, "bash", map[string]any{"command": `dunctl ask "Which?" --option a --option b --recommend a`}) // no briefing
	fileCall(t, h, "bash", map[string]any{"command": briefedAsk})                                                // made its node
	mu.Lock()
	defer mu.Unlock()
	if len(*got) != 0 {
		t.Fatalf("asked %+v", *got)
	}
	if len(starts) != 2 || len(ends) != 2 {
		t.Fatalf("starts %+v ends %+v", starts, ends)
	}
	for i, want := range []string{"needs a briefing", "Added as step 1 "} {
		if starts[i].Tool != "exec" || ends[i].Tool != "exec" || ends[i].CallID != starts[i].CallID || ends[i].IsError != (i == 0) || !strings.Contains(ends[i].Result, want) {
			t.Errorf("call %d: start %+v end %+v", i, starts[i], ends[i])
		}
	}
}
