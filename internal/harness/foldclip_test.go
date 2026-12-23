package harness

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/llm"
)

// countFolds answers a fold with a good summary and counts the calls.
type countFolds struct{ calls atomic.Int32 }

func (r *countFolds) ChatStream(context.Context, []llm.Message, []llm.ToolDef, *llm.ChatOpts) (<-chan llm.StreamChunk, error) {
	r.calls.Add(1)
	return replay(foldGoodSummary(repoAsk), ""), nil
}

// clipSession is an ask, small rounds, then the shapes from Terminal-Bench
// 2026-12-07 (aw4 i_1m93t2q2g1kd5dwvqrav6b ask 3): a heredoc call writing a
// whole file, a write call's content, a long assistant message, and a newest
// round with a large result.
func clipSession(t *testing.T, h *Harness, newest string) {
	t.Helper()
	ctx := context.Background()
	at := int64(1)
	add := func(e agent.Entry) {
		t.Helper()
		e.CreatedAt = at
		at++
		if err := h.store.Append(ctx, "dun", e); err != nil {
			t.Fatal(err)
		}
	}
	add(agent.Entry{ID: "ask", Kind: agent.KindUser, Content: repoAsk})
	for i := 0; i < 20; i++ {
		id := "s" + itoa(i)
		add(agent.Entry{ID: id + "c", Kind: agent.KindToolCall, ToolName: "bash", ToolCallID: id, Content: `{"command":"ls"}`})
		add(agent.Entry{ID: id + "r", Kind: agent.KindToolResult, ToolName: "bash", ToolCallID: id, Content: strings.Repeat("a.go\n", 100)})
	}
	heredoc := "cat > enc.c <<'EOF'\n" + strings.Repeat("int x = 1; /* a <b> & c */\n", 2500) + "EOF"
	add(agent.Entry{ID: "hc", Kind: agent.KindToolCall, ToolName: "bash", ToolCallID: "h", Content: string(mustJSON(map[string]string{"command": heredoc}))})
	add(agent.Entry{ID: "hr", Kind: agent.KindToolResult, ToolName: "bash", ToolCallID: "h", Content: "[exit: status 0]"})
	add(agent.Entry{ID: "say", Kind: agent.KindAssistant, Content: strings.Repeat("The encoder mirrors the decoder. ", 1500)})
	add(agent.Entry{ID: "wc", Kind: agent.KindToolCall, ToolName: "write", ToolCallID: "w",
		Content: string(mustJSON(map[string]string{"path": "/app/dec.c", "content": strings.Repeat("long y = 2;\n", 4000)}))})
	add(agent.Entry{ID: "wr", Kind: agent.KindToolResult, ToolName: "write", ToolCallID: "w", Content: "wrote dec.c"})
	add(agent.Entry{ID: "nc", Kind: agent.KindToolCall, ToolName: "bash", ToolCallID: "n", Content: `{"command":"cat decomp.c"}`})
	add(agent.Entry{ID: "nr", Kind: agent.KindToolResult, ToolName: "bash", ToolCallID: "n", Content: newest})
}

func clipHarness(t *testing.T, budget int) (*Harness, *countFolds, agent.ContextBuilder) {
	h := newNoteHarness(t)
	h.window.Store(131_072)
	runner := &countFolds{}
	policy := shaperPolicy(131_072, false)
	policy.BudgetTokens = budget
	sh := &agent.Shaper{Store: h.store, Runner: runner, Estimate: &h.meter, Policy: policy,
		ToolLOD: toolLOD(), Rehead: h.rehead, Pause: h.foldPause}
	h.foldWire(sh)
	h.shaper = sh
	h.Session = &agent.Session{SessionID: "dun", Store: h.store, ChatOpts: &llm.ChatOpts{}, Estimate: &h.meter}
	build := func(ctx context.Context, sessionID, system string) ([]llm.Message, error) {
		h.foldMu.Lock()
		defer h.foldMu.Unlock()
		return h.shapedBuild(ctx, sh, sessionID, system)
	}
	return h, runner, build
}

func entryByID(t *testing.T, h *Harness, id string) agent.Entry {
	t.Helper()
	es, _ := h.store.Context(context.Background(), "dun")
	for _, e := range es {
		if e.ID == id {
			return e
		}
	}
	t.Fatalf("no entry %s", id)
	return agent.Entry{}
}

// Oversized entries the fold would keep are clipped before it, the whole
// text saved; the newest round stays whole; clipping alone gets the prompt
// under target, so no fold runs. Before: the fold ran, kept the big entries
// verbatim and left the prompt over target.
func TestClip_OversizedKeptEntriesAreClippedNotFolded(t *testing.T) {
	parallel(t)
	const budget = 40_000 // the meter's 4 chars/token: 160k chars
	h, runner, build := clipHarness(t, budget)
	newest := strings.Repeat("decomp.c line\n", 2000) // 28k chars: big, but the newest round
	clipSession(t, h, newest)
	before := map[string]string{}
	for _, id := range []string{"hc", "wc", "say"} {
		before[id] = entryByID(t, h, id).Content
	}
	msgs, err := build(context.Background(), "dun", "system")
	if err != nil {
		t.Fatal(err)
	}
	if n := runner.calls.Load(); n != 0 {
		t.Errorf("%d fold call(s); clipping alone fits the target", n)
	}
	tok := 0
	for _, m := range msgs {
		for _, s := range promptTexts(m) {
			tok += h.meter.Estimate(s)
		}
	}
	if tok > budget-10_000 {
		t.Errorf("prompt %d tokens after clipping, over the target %d", tok, budget-10_000)
	}
	if got := entryByID(t, h, "nr").Content; got != newest {
		t.Errorf("the newest round's result was changed (%d → %d chars)", len(newest), len(got))
	}
	for id, was := range before {
		e := entryByID(t, h, id)
		t.Logf("%s: %d → %d chars", id, len(was), len(e.Content))
		if len(e.Content) >= len(was)/4 {
			t.Errorf("%s not clipped: %d → %d chars", id, len(was), len(e.Content))
		}
		if !strings.Contains(e.Content, clipMark) {
			t.Errorf("%s: no note says it was clipped:\n%s", id, e.Content)
		}
		if e.Kind == agent.KindToolCall && !json.Valid([]byte(e.Content)) {
			t.Errorf("%s: clipped arguments are not JSON:\n%s", id, e.Content)
		}
		path := strings.TrimSpace(e.Content[strings.LastIndex(e.Content, " is in ")+len(" is in "):])
		path = path[:strings.IndexAny(path, "]\"")]
		if b, err := os.ReadFile(path); err != nil || string(b) != was {
			t.Errorf("%s: the whole text is not at %q (%v)", id, path, err)
		}
	}
	if c := entryByID(t, h, "wc").Content; !strings.Contains(c, "written to /app/dec.c") {
		t.Errorf("a write's clipped content does not say where it was written:\n%s", c)
	}
	if c := entryByID(t, h, "hc").Content; !strings.Contains(c, "<b> &") {
		t.Errorf("the heredoc's head was escaped or lost:\n%s", c)
	}
}

// A newest round over the whole budget is clipped too: no fold can make
// room beside it.
func TestClip_NewestRoundOverBudgetIsClipped(t *testing.T) {
	parallel(t)
	const budget = 40_000
	h, _, build := clipHarness(t, budget)
	newest := strings.Repeat("decomp.c line\n", 13000) // 182k chars, ~45k tokens
	clipSession(t, h, newest)
	if _, err := build(context.Background(), "dun", "system"); err != nil {
		t.Fatal(err)
	}
	if got := entryByID(t, h, "nr").Content; len(got) >= len(newest)/4 {
		t.Errorf("a newest round over the budget was kept: %d → %d chars", len(newest), len(got))
	}
}

func TestNewestRound(t *testing.T) {
	parallel(t)
	e := func(k agent.EntryKind) agent.Entry { return agent.Entry{Kind: k} }
	for _, c := range []struct {
		name string
		es   []agent.Entry
		want int
	}{
		{"calls and results", []agent.Entry{e(agent.KindUser), e(agent.KindToolCall), e(agent.KindToolResult), e(agent.KindAssistant), e(agent.KindToolCall), e(agent.KindToolCall), e(agent.KindToolResult), e(agent.KindToolResult)}, 3},
		{"a reply", []agent.Entry{e(agent.KindUser), e(agent.KindToolCall), e(agent.KindToolResult), e(agent.KindAssistant)}, 3},
		{"ends on the user", []agent.Entry{e(agent.KindAssistant), e(agent.KindUser)}, 2},
	} {
		if got := newestRound(c.es); got != c.want {
			t.Errorf("%s: newestRound = %d, want %d", c.name, got, c.want)
		}
	}
}
