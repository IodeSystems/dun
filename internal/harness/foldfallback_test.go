package harness

import (
	"context"
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/llm"

	"github.com/iodesystems/dun/internal/foldfix"
)

// DUN_FOLD_DUMP writes the history a fold reads, with its numbers, as a
// fixture that loads back.
func TestFoldDump_WritesAFixture(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("DUN_FOLD_DUMP", dir)
	h := newNoteHarness(t)
	sh := &agent.Shaper{Store: h.store, Runner: &foldFake{replies: []string{foldGoodSummary(repoAsk)}}, Estimate: &h.meter,
		Policy: agent.ShaperPolicy{BudgetTokens: 3000, PreserveLastMessages: 6, PreserveLastToolCalls: 4}, Pause: h.foldPause}
	h.foldWire(sh)
	h.shaper = sh
	toolHeavyTurn(t, h, 12, 0)
	if _, err := h.shapedBuild(context.Background(), sh, "dun", "system"); err != nil {
		t.Fatal(err)
	}
	fs, err := foldfix.LoadGlob(dir + "/*.json.gz")
	if err != nil || len(fs) == 0 {
		t.Fatalf("no fixture written: %v", err)
	}
	f := fs[0]
	if f.Budget != 3000 || len(f.Entries) != 25 || f.Ask != repoAsk {
		t.Errorf("fixture: budget %d, %d entries, ask %q", f.Budget, len(f.Entries), f.Ask)
	}
}

// cutFake answers each call from its script: "cut" is a reply the provider
// cut at its length limit (thinking only), "fail" a stream error, anything
// else a whole reply. It records each call's options.
type cutFake struct {
	script []string
	opts   []llm.ChatOpts
	tools  []int // how many tools each call sent
}

// The TB2 mailman failure (2026-12-05): the fold, sent with the session's
// tools, came back as a tool call and no text; the section check rejected it
// twice, the blank first reply was kept, and agentkit failed the build with
// "model returned empty summary". Now a reply with no text is retried
// without tools, and asked for text.
func TestFoldRunner_ToolCallReplyRetriedWithoutTools(t *testing.T) {
	h := newNoteHarness(t)
	h.ask = foldAsk{id: "u", text: repoAsk, at: 1}
	f := &cutFake{script: []string{"tool", foldGoodSummary(repoAsk)}}
	tools := []llm.ToolDef{{Type: "function"}}
	text, errMsg, _, err := collectText(foldCtx(t), foldRunner{inner: f, h: h}, []llm.Message{
		{Role: "system", Content: "session system"}, {Role: "user", Content: "summarize"}}, tools,
		&llm.ChatOpts{MaxTokens: 1000, ToolChoice: "none", Effort: llm.EffortNone})
	if err != nil || errMsg != "" || text != foldGoodSummary(repoAsk) {
		t.Fatalf("got %q / %q / %v", text, errMsg, err)
	}
	if len(f.tools) != 2 || f.tools[0] != 1 || f.tools[1] != 0 {
		t.Errorf("tools per call = %v, want [1 0]", f.tools)
	}
	if f.opts[1].ToolChoice != "" {
		t.Errorf("retry tool_choice = %q, want none sent", f.opts[1].ToolChoice)
	}
}

// Every reply blank: the runner fails the call rather than hand agentkit a
// blank summary, and the build falls back to the records summary.
func TestShapedBuild_BlankRepliesFallBackToRecords(t *testing.T) {
	for _, kind := range []string{"tool", "blank"} {
		t.Run(kind, func(t *testing.T) {
			h := newNoteHarness(t)
			sh := &agent.Shaper{Store: h.store, Runner: &cutFake{script: []string{kind}}, Estimate: &h.meter,
				Policy: agent.ShaperPolicy{BudgetTokens: 3000, PreserveLastMessages: 6, PreserveLastToolCalls: 4}}
			h.foldWire(sh)
			toolHeavyTurn(t, h, 12, 0)
			h.noteAsk(context.Background())
			if _, err := h.shapedBuild(context.Background(), sh, "dun", "system"); err != nil {
				t.Fatalf("the build failed: %v", err)
			}
			es, _ := h.store.Context(context.Background(), "dun")
			found := false
			for _, e := range es {
				found = found || (e.Kind == agent.KindCompaction && strings.Contains(e.Content, "summary call failed"))
			}
			if !found {
				t.Error("no records-summary marker")
			}
		})
	}
}

func (f *cutFake) ChatStream(_ context.Context, _ []llm.Message, tools []llm.ToolDef, o *llm.ChatOpts) (<-chan llm.StreamChunk, error) {
	var got llm.ChatOpts
	if o != nil {
		got = *o
	}
	f.opts = append(f.opts, got)
	r := f.script[min(len(f.opts)-1, len(f.script)-1)]
	ch := make(chan llm.StreamChunk, 1)
	f.tools = append(f.tools, len(tools))
	switch r {
	case "tool": // the model went on with the task: a tool call, no text
		ch <- llm.StreamChunk{ToolCall: &llm.ToolCall{ID: "t1"}, Done: true, FinishReason: "tool_calls"}
	case "blank":
		ch <- llm.StreamChunk{Content: "\n\n", Done: true, FinishReason: "stop"}
	case "cut":
		ch <- llm.StreamChunk{Done: true, FinishReason: "length"}
	case "fail":
		ch <- llm.StreamChunk{Error: "upstream said no", Done: true}
	default:
		ch <- llm.StreamChunk{Content: r, Done: true}
	}
	close(ch)
	return ch, nil
}

// The 2026-12-05 failure: the fold's reply was cut at its cap (thinking spent
// it). The runner asks once more, thinking off and with twice the room, and
// the second reply is the summary.
func TestFoldRunner_CutReplyRetriedThinkingOff(t *testing.T) {
	h := newNoteHarness(t)
	h.ask = foldAsk{id: "u", text: repoAsk, at: 1}
	f := &cutFake{script: []string{"cut", foldGoodSummary(repoAsk)}}
	opts := &llm.ChatOpts{MaxTokens: 1000, Effort: llm.EffortLow}
	text, errMsg, _, err := collectText(foldCtx(t), foldRunner{inner: f, h: h}, []llm.Message{
		{Role: "system", Content: agent.DefaultSummarySystem}, {Role: "user", Content: "events"}}, nil, opts)
	if err != nil || errMsg != "" || text != foldGoodSummary(repoAsk) {
		t.Fatalf("got %q / %q / %v", text, errMsg, err)
	}
	if len(f.opts) != 2 {
		t.Fatalf("calls = %d, want 2", len(f.opts))
	}
	// Thinking could not be off (low): the first call has room for it.
	if got, want := f.opts[0].MaxTokens, 1000+foldThinkMin; got != want {
		t.Errorf("first max_tokens = %d, want %d (the cap plus room to think)", got, want)
	}
	if f.opts[1].Effort != llm.EffortNone {
		t.Errorf("retry effort = %q, want none", f.opts[1].Effort)
	}
	if got, want := f.opts[1].MaxTokens, 2*(1000+foldThinkMin); got != want {
		t.Errorf("retry max_tokens = %d, want %d", got, want)
	}
	if opts.MaxTokens != 1000 || opts.Effort != llm.EffortLow {
		t.Errorf("the caller's options were changed: %+v", opts)
	}
}

// A fold with thinking off keeps its cap: there is nothing to make room for.
func TestFoldThinkingRoom_OffKeepsTheCap(t *testing.T) {
	h := newNoteHarness(t)
	o := &llm.ChatOpts{MaxTokens: 1000, Effort: llm.EffortNone}
	if got := h.foldThinkingRoom(o); got.MaxTokens != 1000 {
		t.Errorf("max_tokens = %d, want 1000", got.MaxTokens)
	}
	big := &llm.ChatOpts{MaxTokens: 30000, Effort: llm.EffortLow}
	if got := h.foldThinkingRoom(big); got.MaxTokens != maxOutputTokens() {
		t.Errorf("max_tokens = %d, want the response cap %d", got.MaxTokens, maxOutputTokens())
	}
}

// A summarizer that fails every call must not fail the build (which ends the
// Turn, and a headless run with it): the fold is written from dun's records,
// the ask verbatim, and the prompt comes back under budget.
func TestShapedBuild_FailedFoldFallsBackToRecords(t *testing.T) {
	h := newNoteHarness(t)
	f := &cutFake{script: []string{"cut"}}
	sh := &agent.Shaper{Store: h.store, Runner: f, Estimate: &h.meter,
		Policy: agent.ShaperPolicy{BudgetTokens: 3000, PreserveLastMessages: 6, PreserveLastToolCalls: 4}}
	h.foldWire(sh)
	h.addPlanNode(t, "wire the rename")
	toolHeavyTurn(t, h, 12, 0)
	h.noteAsk(context.Background())

	if _, err := sh.Build(context.Background(), "dun", "system"); err == nil {
		t.Fatal("the bare Build did not fail: this is not the repro")
	}
	msgs, err := h.shapedBuild(context.Background(), sh, "dun", "system")
	if err != nil {
		t.Fatalf("shapedBuild failed: %v", err)
	}
	var marker string
	entries, _ := h.store.Context(context.Background(), "dun")
	for _, e := range entries {
		if e.Kind == agent.KindCompaction {
			marker = e.Content
		}
	}
	if marker == "" {
		t.Fatalf("no fold marker; %d messages", len(msgs))
	}
	for _, want := range []string{"## Ask\n" + repoAsk, "## Done", "## Learned", "summary call failed", "## Next", "wire the rename"} {
		if !strings.Contains(marker, want) {
			t.Errorf("records summary lacks %q:\n%s", want, marker)
		}
	}
	if _, on := h.foldNoModelWhy(); on {
		t.Error("the records mode was left on")
	}
}

// A cancelled build is not a fold failure: no fallback runs.
func TestShapedBuild_CancelledIsReturned(t *testing.T) {
	h := newNoteHarness(t)
	f := &cutFake{script: []string{"cut"}}
	sh := &agent.Shaper{Store: h.store, Runner: f, Estimate: &h.meter,
		Policy: agent.ShaperPolicy{BudgetTokens: 3000, PreserveLastMessages: 6, PreserveLastToolCalls: 4}}
	h.foldWire(sh)
	toolHeavyTurn(t, h, 12, 0)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := h.shapedBuild(ctx, sh, "dun", "system"); err == nil {
		t.Fatal("a cancelled build succeeded")
	}
	entries, _ := h.store.Context(context.Background(), "dun")
	for _, e := range entries {
		if e.Kind == agent.KindCompaction {
			t.Fatal("a cancelled build folded")
		}
	}
}

// The rescue fold, too: a summary that fails twice is replaced by the records
// summary, and the rescue goes on.
func TestFoldHistory_FailedSummaryFallsBack(t *testing.T) {
	h := newNoteHarness(t)
	f := &cutFake{script: []string{"fail"}}
	h.client = f
	seedHistory(t, h, 8)
	n, err := h.foldHistory(context.Background(), foldByOverflow)
	if err != nil || n == 0 {
		t.Fatalf("rescue: n=%d err=%v", n, err)
	}
	entries, _ := h.store.Context(context.Background(), "dun")
	found := false
	for _, e := range entries {
		found = found || (e.Kind == agent.KindCompaction && strings.Contains(e.Content, "upstream said no"))
	}
	if !found {
		t.Error("no records-summary marker naming the failure")
	}
}

// Two shaper folds many rounds apart in one turn are a long turn, not
// thrashing; two in a row are.
func TestThrash_RoundsApart(t *testing.T) {
	h := newNoteHarness(t)
	h.noteCompaction(agent.CompactionInfo{SubsumedCount: 5})
	h.turnRounds.n.Store(40)
	h.noteCompaction(agent.CompactionInfo{SubsumedCount: 5})
	if h.compactThrashSaid {
		t.Error("folds 40 rounds apart were called thrashing")
	}
	h.turnRounds.n.Store(41)
	h.noteCompaction(agent.CompactionInfo{SubsumedCount: 5})
	if !h.compactThrashSaid {
		t.Error("folds one round apart were not called thrashing")
	}
}
