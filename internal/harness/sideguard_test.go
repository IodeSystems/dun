package harness

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/llm"
)

// cutRunner answers every request one way: "length" (a partial reply the
// provider cut at its ceiling), "empty" (a finish and nothing else) or "ok".
// It keeps what the last request sent.
type cutRunner struct {
	mode string
	mu   sync.Mutex
	seen []llm.Message
}

func (r *cutRunner) ChatStream(_ context.Context, msgs []llm.Message, _ []llm.ToolDef, _ *llm.ChatOpts) (<-chan llm.StreamChunk, error) {
	r.mu.Lock()
	r.seen = append([]llm.Message(nil), msgs...)
	r.mu.Unlock()
	ch := make(chan llm.StreamChunk, 4)
	switch r.mode {
	case "length":
		ch <- llm.StreamChunk{Content: "## Task\nhalf a summ"}
		ch <- llm.StreamChunk{Done: true, StopReason: llm.StopReasonLength, FinishReason: "length"}
		ch <- llm.StreamChunk{Usage: &llm.Usage{CompletionTokens: 10}}
	case "empty":
		ch <- llm.StreamChunk{Done: true, FinishReason: "stop"}
	default:
		ch <- llm.StreamChunk{Content: "fine"}
		ch <- llm.StreamChunk{Done: true, FinishReason: "stop"}
	}
	close(ch)
	return ch, nil
}

func (r *cutRunner) last() []llm.Message {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.seen
}

// Every side call, given a reply cut at the length limit or an empty one,
// fails as a call and does not panic or take the partial text.
func TestSideGuard_LengthAndEmptyFailEveryCall(t *testing.T) {
	parallel(t)
	for _, mode := range []string{"length", "empty"} {
		t.Run(mode, func(t *testing.T) {
			r := &cutRunner{mode: mode}
			h := rephraseHarness(t, r)
			var told []string
			h.cfg.OnNotify = func(s string) { told = append(told, s) }
			ctx := context.Background()

			const task = "please add the thing to the other thing"
			if out, _ := h.Rephrase(ctx, task); out != task {
				t.Errorf("rephrase: got %q, want the original", out)
			}
			for _, kind := range []string{"journal", "plan_summary"} {
				if _, _, err := h.askOnce(ctx, kind, "write it"); err == nil {
					t.Errorf("askOnce %s: no error", kind)
				}
			}
			set := rulesSet{Imports: []rulesDoc{{Name: "a.md", Text: "rule one"}}}
			if _, err := h.summarizeRules(ctx, set); err == nil {
				t.Error("rules: no error")
			}
			for _, kind := range []string{"suggest", "remember", "commit", "repaint"} {
				_, errMsg, _, err := collectText(ctx, h.sideRunner(kind, r), []llm.Message{{Role: "user", Content: "x"}}, nil, nil)
				if err == nil && errMsg == "" {
					t.Errorf("%s: no failure", kind)
				}
			}
			// fold and rescue keep a cut reply (below); an empty one fails
			// them, and is a notice (the calls that lose history).
			if mode == "empty" {
				fr := foldRunner{inner: r, h: h}
				if _, _, errMsg, err := fr.call(ctx, []llm.Message{{Role: "user", Content: "fold this"}}, nil, nil); err == nil && errMsg == "" {
					t.Error("fold: an empty reply was taken as a summary")
				}
				if _, errMsg, _, err := collectText(ctx, h.sideRunner("rescue", r), []llm.Message{{Role: "user", Content: "x"}}, nil, nil); err == nil && errMsg == "" {
					t.Error("rescue: no failure")
				}
				if len(told) != 2 || !strings.Contains(told[0], "fold failed") {
					t.Errorf("notices: %q, want the fold's and the rescue's", told)
				}
			}
		})
	}
}

// A fold reply that the model returned whole still passes the guard.
func TestSideGuard_OKPasses(t *testing.T) {
	parallel(t)
	r := &cutRunner{mode: "ok"}
	h := rephraseHarness(t, r)
	text, errMsg, _, err := collectText(context.Background(), h.sideRunner("fold", r), []llm.Message{{Role: "user", Content: "x"}}, nil, nil)
	if err != nil || errMsg != "" || text != "fine" {
		t.Fatalf("got %q %q %v", text, errMsg, err)
	}
}

// An input over the window is clipped before it is sent, with a marker, and
// the caller's messages are not changed.
func TestSideGuard_OversizeInputIsCapped(t *testing.T) {
	parallel(t)
	r := &cutRunner{mode: "ok"}
	h := rephraseHarness(t, r)
	h.window.Store(4000)
	huge := strings.Repeat("all work and no play ", 20000) // ~420k chars, ~105k tokens
	task := "rewrite this " + huge
	if _, err := h.Rephrase(context.Background(), task); err != nil {
		t.Fatal(err)
	}
	sent := r.last()
	if len(sent) != 1 {
		t.Fatalf("sent %d messages", len(sent))
	}
	got := sent[0].Content
	if n := estimateTokens(got); n > 4000 {
		t.Errorf("sent ~%d tokens into a 4000-token window", n)
	}
	if !strings.Contains(got, "cut to fit the window") {
		t.Error("no clip marker")
	}
	if !strings.HasPrefix(got, rephraseInstruction) {
		t.Error("the head (the instruction) was not kept")
	}

	// Unknown window: the fallback cap applies.
	h.window.Store(0)
	msgs := []llm.Message{{Role: "system", Content: "sys"}, {Role: "user", Content: huge}}
	out := capSideInput(h.sideInputLimit(nil), msgs, nil, nil)
	if n := inputTokens(out, nil, nil); n > sideCapUnknown {
		t.Errorf("unknown window: ~%d tokens sent", n)
	}
	if msgs[1].Content != huge {
		t.Error("the caller's message was changed")
	}
}

// A request under the limit goes out unchanged.
func TestSideGuard_SmallInputUnchanged(t *testing.T) {
	parallel(t)
	msgs := []llm.Message{{Role: "user", Content: "short"}}
	if out := capSideInput(1000, msgs, nil, nil); &out[0] != &msgs[0] {
		t.Error("a small request was copied or clipped")
	}
}

// fold.go: a rejected summary's retry on a request with no messages does
// not index an empty slice.
func TestFoldRunner_EmptyRequestNoPanic(t *testing.T) {
	parallel(t)
	r := &cutRunner{mode: "ok"} // "fine" fails the summary check
	h := rephraseHarness(t, r)
	fr := foldRunner{inner: r, h: h}
	ctx := agentFoldCtx(t, h, fr)
	ch, _ := fr.ChatStream(ctx, nil, nil, nil)
	for range ch {
	}
}

// agentFoldCtx is a ctx agent.IsFold reports true for, captured from a real
// Shaper fold (shaperFold).
func agentFoldCtx(t *testing.T, _ *Harness, _ foldRunner) context.Context {
	t.Helper()
	var got context.Context
	var once sync.Once
	shaperFold(t, capRunner{f: func(ctx context.Context) { once.Do(func() { got = ctx }) }})
	if got == nil || !agent.IsFold(got) {
		t.Fatal("no fold ctx from the Shaper")
	}
	return got
}

type capRunner struct{ f func(context.Context) }

func (c capRunner) ChatStream(ctx context.Context, _ []llm.Message, _ []llm.ToolDef, _ *llm.ChatOpts) (<-chan llm.StreamChunk, error) {
	c.f(ctx)
	ch := make(chan llm.StreamChunk, 2)
	ch <- llm.StreamChunk{Content: "## Task\ns"}
	ch <- llm.StreamChunk{Done: true}
	close(ch)
	return ch, nil
}

// RecoverSide at a goroutine root keeps a panic there from ending the
// process.
func TestRecoverSide_StopsAPanic(t *testing.T) {
	parallel(t)
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer RecoverSide("test")
		var s []string
		_ = s[0]
	}()
	<-done
}

// optsRunner replies per request: modes[i] ("length", "ok") for the i-th,
// and keeps each request's options.
type optsRunner struct {
	modes []string
	opts  []*llm.ChatOpts
}

func (r *optsRunner) ChatStream(_ context.Context, _ []llm.Message, _ []llm.ToolDef, opts *llm.ChatOpts) (<-chan llm.StreamChunk, error) {
	i := len(r.opts)
	r.opts = append(r.opts, opts)
	mode := r.modes[min(i, len(r.modes)-1)]
	ch := make(chan llm.StreamChunk, 3)
	if mode == "length" {
		ch <- llm.StreamChunk{Content: "## Task\ncut summ"}
		ch <- llm.StreamChunk{Done: true, StopReason: llm.StopReasonLength, FinishReason: "length"}
	} else {
		ch <- llm.StreamChunk{Content: "## Task\nwhole"}
		ch <- llm.StreamChunk{Done: true, FinishReason: "stop"}
	}
	close(ch)
	return ch, nil
}

// A fold cut at the length limit is asked once more, thinking off and twice
// the cap, and the second reply stands.
func TestFoldRunner_CutRetriesOnce(t *testing.T) {
	parallel(t)
	r := &optsRunner{modes: []string{"length", "ok"}}
	h := rephraseHarness(t, r)
	var told []string
	h.cfg.OnNotify = func(s string) { told = append(told, s) }
	first := &llm.ChatOpts{MaxTokens: 1000, Effort: llm.EffortMinimal}
	text, _, errMsg, err := foldRunner{inner: r, h: h}.call(context.Background(), []llm.Message{{Role: "user", Content: "fold"}}, nil, first)
	if err != nil || errMsg != "" || text != "## Task\nwhole" {
		t.Fatalf("got %q %q %v", text, errMsg, err)
	}
	if len(r.opts) != 2 || r.opts[1].MaxTokens != 2000 || r.opts[1].Effort != llm.EffortNone {
		t.Errorf("retry opts %+v", r.opts)
	}
	if first.MaxTokens != 1000 || first.Effort != llm.EffortMinimal {
		t.Errorf("the caller's options changed: %+v", first)
	}
	if len(told) != 0 {
		t.Errorf("notices %q", told)
	}
}

// A fold cut twice is kept as it is, with a notice, not failed.
func TestFoldRunner_CutTwiceIsKept(t *testing.T) {
	parallel(t)
	r := &optsRunner{modes: []string{"length"}}
	h := rephraseHarness(t, r)
	var told []string
	h.cfg.OnNotify = func(s string) { told = append(told, s) }
	text, _, errMsg, err := foldRunner{inner: r, h: h}.call(context.Background(), []llm.Message{{Role: "user", Content: "fold"}}, nil, &llm.ChatOpts{MaxTokens: 1000})
	if err != nil || errMsg != "" || !strings.Contains(text, "cut summ") {
		t.Fatalf("got %q %q %v", text, errMsg, err)
	}
	if len(r.opts) != 2 {
		t.Errorf("%d requests, want 2", len(r.opts))
	}
	if len(told) != 1 || told[0] != "compaction summary was cut at 2000 tokens; kept as is" {
		t.Errorf("notices %q", told)
	}
}

// cutRetryOpts holds the larger cap to the output limit, never below the first.
func TestCutRetryOpts(t *testing.T) {
	parallel(t)
	if o := cutRetryOpts(&llm.ChatOpts{MaxTokens: 12500}, 16000); o.MaxTokens != 16000 {
		t.Errorf("bounded: %d", o.MaxTokens)
	}
	if o := cutRetryOpts(&llm.ChatOpts{MaxTokens: 12500}, 8000); o.MaxTokens != 12500 {
		t.Errorf("limit under the first: %d", o.MaxTokens)
	}
	if o := cutRetryOpts(&llm.ChatOpts{}, 8000); o.MaxTokens != 0 || o.Effort != llm.EffortNone {
		t.Errorf("unset cap: %+v", o)
	}
}

// The guard lets rescue's cut summary through, marked; rescue says so.
func TestRescue_KeepsACutSummary(t *testing.T) {
	parallel(t)
	r := &optsRunner{modes: []string{"length"}}
	h := rephraseHarness(t, r)
	var told []string
	h.cfg.OnNotify = func(s string) { told = append(told, s) }
	text, errMsg, _, cut, err := collectReply(context.Background(), h.sideRunner("rescue", r), []llm.Message{{Role: "user", Content: "x"}}, nil, &llm.ChatOpts{MaxTokens: 500})
	if err != nil || errMsg != "" || !cut || !strings.Contains(text, "cut summ") {
		t.Fatalf("got %q %q %v cut=%v", text, errMsg, err, cut)
	}
	if len(told) != 0 {
		t.Errorf("the guard told %q", told)
	}
}
