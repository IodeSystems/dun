package harness

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/dun/internal/mcpserver"
)

// The guard counts reply deltas, and only in a round that has neither
// reasoned nor called a tool (2026-12-07: every long reply had no reasoning;
// a round that thought is answering, not deliberating).
func TestDeliberationGuard(t *testing.T) {
	parallel(t)
	text := llm.StreamChunk{Content: "x"}
	cases := []struct {
		name   string
		chunks []llm.StreamChunk
		trips  bool
	}{
		{"text only, to the limit", []llm.StreamChunk{text, text, text}, true},
		{"under the limit", []llm.StreamChunk{text, text}, false},
		{"reasoned first", []llm.StreamChunk{{Reasoning: "r"}, text, text, text, text}, false},
		{"a tool call", []llm.StreamChunk{text, {ToolCall: &llm.ToolCall{}}, text, text}, false},
		{"empty deltas do not count", []llm.StreamChunk{text, {}, {}, text}, false},
	}
	for _, c := range cases {
		g := &deliberationGuard{limit: 3}
		tripped := false
		for _, ch := range c.chunks {
			tripped = tripped || g.see(ch)
		}
		if tripped != c.trips {
			t.Errorf("%s: tripped %v, want %v", c.name, tripped, c.trips)
		}
	}
	var none *deliberationGuard
	if none.see(text) {
		t.Error("a nil guard (off) tripped")
	}
}

// endlessRunner streams reply text until its request is cancelled, as a
// model deliberating toward the cap does; then it reports the cancel. Later
// calls answer "done".
type endlessRunner struct {
	mu        sync.Mutex
	calls     int
	cancelled chan struct{}
	maxTokens []int
	msgs      [][]llm.Message
}

func (r *endlessRunner) ChatStream(ctx context.Context, msgs []llm.Message, _ []llm.ToolDef, opts *llm.ChatOpts) (<-chan llm.StreamChunk, error) {
	r.mu.Lock()
	r.calls++
	n := r.calls
	if opts != nil {
		r.maxTokens = append(r.maxTokens, opts.MaxTokens)
	}
	r.msgs = append(r.msgs, msgs)
	r.mu.Unlock()
	ch := make(chan llm.StreamChunk)
	go func() {
		defer close(ch)
		if n > 1 {
			for _, c := range []llm.StreamChunk{{Content: "done"}, {Done: true, FinishReason: "stop"}} {
				select {
				case ch <- c:
				case <-ctx.Done():
					return
				}
			}
			return
		}
		for {
			select {
			case ch <- llm.StreamChunk{Content: "so the split is "}:
			case <-ctx.Done():
				close(r.cancelled)
				return
			}
		}
	}()
	return ch, nil
}

// The tee stops the round at the limit: the request is cancelled (the
// server stops generating), the reader gets the text so far and a length
// cut marked "deliberation", and the hook hears the count and the cap.
func TestReasoningTee_StopsReplyDeliberation(t *testing.T) {
	parallel(t)
	inner := &endlessRunner{cancelled: make(chan struct{})}
	var gotTokens, gotCap int
	r := &reasoningTee{LLMRunner: inner,
		deliberation:   func(maxTokens int) int { return maxTokens / 2 },
		onDeliberation: func(n, c int) { gotTokens, gotCap = n, c }}
	ch, err := r.ChatStream(context.Background(), nil, nil, &llm.ChatOpts{MaxTokens: 20})
	if err != nil {
		t.Fatal(err)
	}
	var text int
	var last llm.StreamChunk
	for c := range ch {
		if c.Content != "" {
			text++
		}
		last = c
	}
	<-inner.cancelled // the request was cancelled, or this blocks
	if text != 10 {
		t.Errorf("%d text deltas reached the reader, want 10 (half the cap of 20)", text)
	}
	if !last.Done || last.StopReason != llm.StopReasonLength || last.FinishReason != finishDeliberation {
		t.Errorf("last chunk %+v, want a length cut with finish %q", last, finishDeliberation)
	}
	if gotTokens != 10 || gotCap != 20 {
		t.Errorf("hook heard %d tokens of a %d cap, want 10 of 20", gotTokens, gotCap)
	}
}

// With the guard off (limit 0) the tee forwards the round unchanged.
func TestReasoningTee_DeliberationOff(t *testing.T) {
	parallel(t)
	inner := &thinkRunner{chunks: []llm.StreamChunk{{Content: "a"}, {Content: "b"}, {Content: "c"}, {Done: true}}}
	r := &reasoningTee{LLMRunner: inner, deliberation: func(int) int { return 0 }}
	ch, _ := r.ChatStream(context.Background(), nil, nil, &llm.ChatOpts{MaxTokens: 2})
	var n int
	for c := range ch {
		if c.FinishReason == finishDeliberation {
			t.Fatal("stopped with the guard off")
		}
		n++
	}
	if n != 4 {
		t.Errorf("%d chunks, want 4", n)
	}
}

// End to end: the stopped round's text is kept as the reply, the hint
// follows it, no history is folded, and the round runs again and answers.
func TestHarness_ReplyDeliberationStoppedAndRetried(t *testing.T) {
	t.Setenv("DUN_REPLY_DELIBERATION_PCT", "1")
	dir := t.TempDir()
	runner := &endlessRunner{cancelled: make(chan struct{})}
	h, err := Start(context.Background(), Config{
		Workspace:   dir,
		Servers:     []mcpserver.Server{},
		Client:      runner,
		SessionFile: testSessionFile(t, dir),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	res, err := h.Ask(context.Background(), "compress the file")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Reply, "done") {
		t.Errorf("reply %q, want the second round's", res.Reply)
	}
	runner.mu.Lock()
	calls, caps, msgs := runner.calls, runner.maxTokens, runner.msgs
	runner.mu.Unlock()
	if calls != 2 {
		t.Fatalf("%d rounds, want 2 (the stopped one, then the retry)", calls)
	}
	limit := h.deliberationLimit(caps[0]) // 1% of the cap sent, or of the default when none was
	var sawText, sawHint bool
	for _, m := range msgs[1] {
		if m.Role == "assistant" && strings.Count(m.Content, "so the split is") == limit {
			sawText = true
		}
		if strings.Contains(m.Content, "dun stopped your last reply") {
			sawHint = true
		}
	}
	if !sawText {
		t.Errorf("the retry did not carry the stopped reply's %d deltas as the reply", limit)
	}
	if !sawHint {
		t.Error("the retry did not carry the hint")
	}
	var notes int
	for _, e := range mustEntries(t, h) {
		if e.Kind == agent.KindNotification && strings.Contains(e.Content, "dun stopped your last reply") {
			notes++
		}
	}
	if notes > 1 {
		t.Errorf("%d hints in history, want at most 1", notes)
	}
}

// The hint names the count and the cap, says the text stays and asks for
// the action, not for more of the same.
func TestDeliberationHint(t *testing.T) {
	parallel(t)
	s := deliberationHint(deliberationCut{tokens: 16384, maxTokens: 32768})
	for _, want := range []string{"16384", "32768", "stays in context", "do not repeat it", "make the tool call"} {
		if !strings.Contains(s, want) {
			t.Errorf("hint lacks %q:\n%s", want, s)
		}
	}
}
