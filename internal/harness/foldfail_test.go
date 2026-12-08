package harness

import (
	"context"
	"testing"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/llm"
)

// cutFoldRunner answers the session's rounds with "done" and every fold
// summary call with a reply cut at the length limit before any text, as a
// fold that thought at low effort on basalt did (i_1m93t2q2g1kd5dwvqrav6b,
// 2026-12-07): the thinking spent the summary's whole cap.
type cutFoldRunner struct{}

func (cutFoldRunner) ChatStream(ctx context.Context, _ []llm.Message, _ []llm.ToolDef, _ *llm.ChatOpts) (<-chan llm.StreamChunk, error) {
	ch := make(chan llm.StreamChunk, 1)
	defer close(ch)
	if !agent.IsFold(ctx) {
		ch <- llm.StreamChunk{Content: "done", Done: true, Usage: &llm.Usage{}, FinishReason: "stop"}
		return ch, nil
	}
	ch <- llm.StreamChunk{Reasoning: "thinking", Done: true, Usage: &llm.Usage{}, FinishReason: "length"}
	return ch, nil
}

func (cutFoldRunner) Capabilities() llm.Capabilities { return llm.Capabilities{} }

// The headless failure end to end, at the turn: a history over its window,
// every fold summary cut with no text, and the turn still ends on the
// model's reply, with the history folded. Before 4e3fd53c the Build's error
// was the turn's ("agent: build context: agent/shaper: summarize: …"), and a
// headless run ended with it.
func TestFoldFailure_CutSummaryDoesNotEndTheTurn(t *testing.T) {
	h, _ := startFolding(t, &modeRunner{mode: "ok"})
	r := cutFoldRunner{}
	h.client = r
	h.Session.Runner = r
	h.shaper.Runner = foldRunner{inner: r, h: h}
	res, err := h.Ask(context.Background(), "next")
	if err != nil {
		t.Fatalf("the turn ended on a failed fold: %v", err)
	}
	if res.Reply != "done" {
		t.Errorf("reply %q, want the model's", res.Reply)
	}
	es, err := h.store.Context(context.Background(), "dun")
	if err != nil {
		t.Fatal(err)
	}
	folded := false
	for _, e := range es {
		folded = folded || e.Kind == agent.KindCompaction
	}
	if !folded {
		t.Error("no compaction marker: the history was not folded")
	}
}
