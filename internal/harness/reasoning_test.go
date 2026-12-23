package harness

import (
	"context"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/dun/internal/mcpserver"
	"github.com/iodesystems/dun/internal/testwait"
)

// thinkRunner streams a fixed round: some reasoning, then the reply, then
// the done chunk. It counts calls so a test can tell which runner was used.
type thinkRunner struct {
	mu     sync.Mutex
	calls  int
	chunks []llm.StreamChunk
}

func (r *thinkRunner) ChatStream(context.Context, []llm.Message, []llm.ToolDef, *llm.ChatOpts) (<-chan llm.StreamChunk, error) {
	r.mu.Lock()
	r.calls++
	r.mu.Unlock()
	ch := make(chan llm.StreamChunk, len(r.chunks))
	for _, c := range r.chunks {
		ch <- c
	}
	close(ch)
	return ch, nil
}

func thinkingRound() []llm.StreamChunk {
	return []llm.StreamChunk{
		{Reasoning: "the user "},
		{Reasoning: "wants a greeting"},
		{Content: "hello"},
		{Done: true, Usage: &llm.Usage{PromptTokens: 5, CompletionTokens: 3}},
	}
}

// The tee reports every reasoning delta, in order, and forwards every chunk
// exactly as it came — a consumer behind it sees what it saw before.
func TestReasoningTee_ReportsDeltasForwardsChunks(t *testing.T) {
	parallel(t)
	inner := &thinkRunner{chunks: thinkingRound()}
	var got []string
	r := &reasoningTee{LLMRunner: inner, on: func(s string) { got = append(got, s) }}
	ch, err := r.ChatStream(context.Background(), nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	var out []llm.StreamChunk
	for c := range ch {
		out = append(out, c)
	}
	if !reflect.DeepEqual(out, inner.chunks) {
		t.Errorf("chunks changed in transit:\n got %+v\nwant %+v", out, inner.chunks)
	}
	if want := []string{"the user ", "wants a greeting"}; !reflect.DeepEqual(got, want) {
		t.Errorf("deltas %q, want %q", got, want)
	}
	if untee(r) != inner {
		t.Error("untee does not give back the runner underneath")
	}
}

// A reader that walks away (its context cancelled) does not strand the tee's
// goroutine or the producer under it: the output channel still closes.
func TestReasoningTee_CancelledReaderDrains(t *testing.T) {
	parallel(t)
	src := make(chan llm.StreamChunk)
	ctx, cancel := context.WithCancel(context.Background())
	r := &reasoningTee{LLMRunner: chanRunner(src), on: func(string) {}}
	out, _ := r.ChatStream(ctx, nil, nil, nil)
	src <- llm.StreamChunk{Reasoning: "a"} // taken by the tee, now blocked on out
	cancel()
	src <- llm.StreamChunk{Content: "b"} // must still be drained
	close(src)
	for range out {
	}
}

type chanRunner chan llm.StreamChunk

func (c chanRunner) ChatStream(context.Context, []llm.Message, []llm.ToolDef, *llm.ChatOpts) (<-chan llm.StreamChunk, error) {
	return c, nil
}

// End to end through a harness: a turn's reasoning reaches OnReasoning live
// and comes back in history as a "reasoning" item ahead of the reply it
// belongs to. A side call on the same session (rephrase) does not report.
func TestHarness_StreamsAndReplaysReasoning(t *testing.T) {
	parallel(t)
	dir := t.TempDir()
	runner := &thinkRunner{chunks: thinkingRound()}
	var mu sync.Mutex
	var live strings.Builder
	h, err := Start(context.Background(), Config{
		Workspace:   dir,
		Servers:     []mcpserver.Server{},
		Client:      runner,
		SessionFile: testSessionFile(t, dir),
		OnReasoning: func(s string) { mu.Lock(); live.WriteString(s); mu.Unlock() },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	if _, err := h.Ask(context.Background(), "say hi"); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	got := live.String()
	mu.Unlock()
	if got != "the user wants a greeting" {
		t.Errorf("live reasoning %q", got)
	}

	var kinds []string
	for _, it := range h.History() {
		kinds = append(kinds, it.Kind)
		if it.Kind == "reasoning" && it.Content != "the user wants a greeting" {
			t.Errorf("history reasoning %q", it.Content)
		}
	}
	if want := []string{"user", "reasoning", "assistant"}; !reflect.DeepEqual(kinds, want) {
		t.Errorf("history kinds %v, want %v", kinds, want)
	}

	mu.Lock()
	live.Reset()
	mu.Unlock()
	if _, err := h.Rephrase(context.Background(), "please do the thing for me now"); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if live.Len() != 0 {
		t.Errorf("a side call's reasoning reached the turn's stream: %q", live.String())
	}
}

// The final chunk of a round reaches the reader only after the client's
// usage hook ran (it runs when the stream ends, after that chunk). A reader
// that closes the turn at Done must find the round already priced.
func TestReasoningTee_DoneWaitsForUsageHook(t *testing.T) {
	parallel(t)
	src := make(chan llm.StreamChunk)
	var priced, sawDone atomic.Bool
	r := &reasoningTee{LLMRunner: chanRunner(src), on: func(string) {}}
	out, err := r.ChatStream(context.Background(), nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		src <- llm.StreamChunk{Content: "hi"}
		src <- llm.StreamChunk{Done: true, Usage: &llm.Usage{PromptTokens: 1}}
		// The hook runs after the Done chunk, the stream still open: a tee
		// that passed Done on now has the reader see it in this window
		// (nothing can say the tee is holding it, so it is a short one).
		testwait.Within(50*time.Millisecond, sawDone.Load)
		priced.Store(true)
		close(src)
	}()
	for c := range out {
		if c.Done {
			sawDone.Store(true)
		}
		if c.Done && !priced.Load() {
			t.Fatal("Done reached the reader before the round was priced")
		}
	}
}

// The round is priced before the reader can see Done, not merely before
// the stream closes: a reader that stops at Done ends the turn and
// snapshots the run's cost (conduct.go), which races the tee's own pricing
// note for track.mu. The hook holds itself open until the test releases
// it, so a Done chunk that reaches the reader while the hook has not run
// — the ordering at fault — fails the test deterministically, and so does
// a second call to the hook (the pricing must happen once).
func TestReasoningTee_CostPricedBeforeDone(t *testing.T) {
	parallel(t)
	src := make(chan llm.StreamChunk)
	started := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	var calls int32
	var got llm.Usage
	r := &reasoningTee{
		LLMRunner: chanRunner(src),
		on:        func(string) {},
		usage: func(u llm.Usage) {
			atomic.AddInt32(&calls, 1)
			once.Do(func() { close(started) })
			got = u
			<-release
		},
	}
	out, err := r.ChatStream(context.Background(), nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		src <- llm.StreamChunk{Done: true, Usage: &llm.Usage{PromptTokens: 5, CompletionTokens: 3,
			Cost: llm.Cost{Amount: 0.0123, Currency: llm.CurrencyUSD, Reported: true}}}
		close(src) // the stream closes right after the Done chunk
	}()
	select {
	case <-started:
		// Priced before the flush: let the hook finish, then Done follows.
		close(release)
	case c := <-out:
		close(release) // let the tee's goroutine finish before failing
		t.Fatalf("the reader saw %+v before the round was priced", c)
	}
	var outChunks []llm.StreamChunk
	for c := range out {
		outChunks = append(outChunks, c)
	}
	want := []llm.StreamChunk{
		{Done: true, Usage: &llm.Usage{PromptTokens: 5, CompletionTokens: 3,
			Cost: llm.Cost{Amount: 0.0123, Currency: llm.CurrencyUSD, Reported: true}}},
	}
	if !reflect.DeepEqual(outChunks, want) {
		t.Errorf("chunks changed in transit:\n got %+v\nwant %+v", outChunks, want)
	}
	if n := atomic.LoadInt32(&calls); n != 1 {
		t.Errorf("the usage hook ran %d times, want once", n)
	}
	if got.PromptTokens != 5 || got.CompletionTokens != 3 || !got.Cost.Reported || got.Cost.Amount != 0.0123 {
		t.Errorf("priced %+v, want the round's reported usage", got)
	}
}

// A stream that ends twice (the finish chunk with the usage, then [DONE])
// reaches the reader whole: holding only the last Done dropped the round's
// usage, and agentkit's tally read 0 (e2e, 2026-11-14).
func TestReasoningTee_TwoDonesKeepTheUsage(t *testing.T) {
	parallel(t)
	inner := &thinkRunner{chunks: []llm.StreamChunk{
		{Content: "hi"},
		{Done: true, Usage: &llm.Usage{PromptTokens: 5, CompletionTokens: 3}},
		{Done: true},
	}}
	r := &reasoningTee{LLMRunner: inner, on: func(string) {}}
	ch, err := r.ChatStream(context.Background(), nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	var out []llm.StreamChunk
	for c := range ch {
		out = append(out, c)
	}
	if !reflect.DeepEqual(out, inner.chunks) {
		t.Errorf("chunks changed in transit:\n got %+v\nwant %+v", out, inner.chunks)
	}
}
