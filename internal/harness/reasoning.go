package harness

import (
	"context"
	"time"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/llm"
)

// Live reasoning. agentkit streams the model's reasoning on every chunk
// (llm.StreamChunk.Reasoning) and stamps the round's whole text on the entry
// it produced, but its loop has no callback for the deltas — only
// OnAssistantToken, for the reply. A UI that wants to show thinking AS it
// happens has to read the stream itself.
//
// reasoningTee is that reader: it sits between the Session and the LLM,
// forwards every chunk unchanged, and reports each reasoning delta on the
// way past. Only the TURN's rounds go through it. The side calls that borrow
// Session.Runner (suggest, rephrase, commit messages, the memory fork) call
// untee first: their thinking is not the conversation's, and showing it
// would put a suggestion's reasoning in the middle of a reply.

type reasoningTee struct {
	agent.LLMRunner
	on func(string)
	// round, when set, records what each round streams, for an interrupt to
	// save (interrupt.go). Every ChatStream call through the tee is a round of
	// the turn: side calls untee first.
	round *roundCapture
	// send makes the request: h.showSend, the title_for_user fallback
	// (titleforuser.go); nil is the runner's ChatStream.
	send func(ctx context.Context, r agent.LLMRunner, msgs []llm.Message, tools []llm.ToolDef, opts *llm.ChatOpts) (<-chan llm.StreamChunk, error)
	// firstRequest ends the turn's ledger as a round is sent (timings.go).
	firstRequest func()
	// req, when set, measures each round's speed (reqstats.go).
	req *reqMeter
	// offRefused, when set, is told when a round asked for off on a model
	// that cannot stop reasoning: agentkit sent it at the lowest effort
	// instead (reasoningoff.go).
	offRefused func()
	// trace names each round's request (trace.go); nil sends none.
	trace *tracer
	// usage, when set, gets each round's usage once its stream ended: a
	// child's own track of what its rounds cost (conduct.go).
	usage func(llm.Usage)
	// deliberation, when set, is the content tokens a round with this
	// output cap may stream with no reasoning and no tool call (0: off), and
	// onDeliberation is told of a round stopped there (deliberation.go).
	deliberation   func(maxTokens int) int
	onDeliberation func(tokens, maxTokens int)
}

// teeTurn is the turn's runner: teed for live reasoning (when on is set) and
// for the interrupt's partial capture.
func (h *Harness) teeTurn(r agent.LLMRunner, on func(string)) agent.LLMRunner {
	if r == nil {
		return r
	}
	h.req = h.newReqMeter()
	return &reasoningTee{LLMRunner: r, on: on, round: &h.round, send: h.showSend, req: h.req, firstRequest: h.firstRequest, offRefused: h.noteOffRefused, trace: h.trace,
		deliberation: h.deliberationLimit, onDeliberation: h.noteDeliberationCut,
		usage: func(u llm.Usage) {
			if h.self != nil {
				h.self.track.noteCost(u)
			}
			if h.stepTrack != nil {
				h.stepTrack.noteCost(u) // a step's child's own run (stepchild.go)
			}
		}}
}

// untee is the runner under a tee, for a call that is not the turn's.
func untee(r agent.LLMRunner) agent.LLMRunner {
	if t, ok := r.(*reasoningTee); ok {
		return t.LLMRunner
	}
	return r
}

func (t *reasoningTee) ChatStream(ctx context.Context, msgs []llm.Message, tools []llm.ToolDef, opts *llm.ChatOpts) (<-chan llm.StreamChunk, error) {
	// A turn already cut (an interrupt during a tool call) does not start
	// another round.
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	t.req.begin() // the request is sent from here: ttft counts from now
	if t.firstRequest != nil {
		t.firstRequest() // the turn's ledger ends here (timings.go)
	}
	var in <-chan llm.StreamChunk
	var err error
	r := t.LLMRunner
	// The round's trace id (trace.go), watched in this tee's own loop: a
	// second goroutine between the client and the tee would hold chunks an
	// interrupt's partial capture must see.
	var call *traceCall
	if t.trace != nil {
		opts, call = t.trace.open(t.trace.mainRole(), opts)
	}
	// The deliberation guard stops a round by cancelling its request: the
	// server stops generating when the stream closes. Its own context, so
	// the turn's is untouched.
	var guard *deliberationGuard
	maxTokens := 0
	if opts != nil {
		maxTokens = opts.MaxTokens
	}
	if t.deliberation != nil {
		if n := t.deliberation(maxTokens); n > 0 {
			guard = &deliberationGuard{limit: n}
		}
	}
	reqCtx, stop := ctx, context.CancelFunc(func() {})
	if guard != nil {
		reqCtx, stop = context.WithCancel(ctx)
	}
	if t.send != nil {
		in, err = t.send(reqCtx, r, msgs, tools, opts)
	} else {
		in, err = r.ChatStream(reqCtx, msgs, tools, opts)
	}
	if err != nil || in == nil {
		stop()
		t.req.end(ctx.Err() != nil)
		call.failed(err)
		return in, err
	}
	// A model that refuses /effort off got the round at the lowest effort.
	if t.offRefused != nil && sendsOff(opts) && thinkingOnly(t.LLMRunner) {
		t.offRefused()
	}
	if t.round != nil {
		t.round.begin()
	}
	out := make(chan llm.StreamChunk, cap(in))
	go func() {
		defer close(out)
		defer stop()
		defer func() { t.req.end(ctx.Err() != nil) }()
		defer call.close()
		var lastU *llm.Usage
		var priced bool
		// price is idempotent: the round is priced before its held chunks
		// reach the reader (below), and this defer only covers the paths
		// that return without a flush.
		price := func() {
			if t.usage != nil && lastU != nil && !priced {
				priced = true
				t.usage(*lastU)
			}
		}
		if t.usage != nil {
			defer price()
		}
		sawDone := false
		var held []llm.StreamChunk
		for c := range in {
			call.see(c)
			if c.Usage != nil {
				lastU = c.Usage // a stream may send two: the last is what the client bills
			}
			if t.round != nil {
				t.round.add(c)
			}
			t.req.chunk(c)
			if c.Reasoning != "" && t.on != nil {
				t.on(c.Reasoning)
			}
			sawDone = sawDone || c.Done
			if c.Done {
				// The final chunk waits for the stream's close. Every one: a
				// stream can end twice (the finish chunk with the usage, then
				// [DONE]), and the reader takes the usage from the first. The
				// round is priced before these held chunks are delivered
				// below, so a reader that stops at Done finds it priced.
				held = append(held, c)
				continue
			}
			select {
			case out <- c:
			case <-ctx.Done():
				// The reader may have gone. Drain, so the producer under us is
				// not left blocked on a send nobody will take.
				go func() {
					for range in {
					}
				}()
				if !sawDone {
					cancelled(ctx, out)
				}
				return
			}
			if guard.see(c) {
				// Stopped: the text so far is the round's reply, ended as a
				// length cut that onOverflow answers (deliberation.go).
				stop()
				go func() {
					for range in {
					}
				}()
				end := llm.StreamChunk{Done: true, StopReason: llm.StopReasonLength, FinishReason: finishDeliberation}
				t.req.chunk(end)
				if t.onDeliberation != nil {
					t.onDeliberation(guard.tokens, maxTokens)
				}
				held = append(held, end)
				break
			}
		}
		// Price the round before the flush below: a reader that stops at Done
		// ends the turn and snapshots the run's cost, which would race the
		// deferred pricing for track.mu.
		price()
		t.req.end(ctx.Err() != nil) // after the usage hook, before the reader sees Done
		call.close()                // so the round's stats are written before the turn ends
		if len(held) > 0 {
			for _, c := range held {
				select {
				case out <- c:
				case <-ctx.Done():
					return
				}
			}
			return
		}
		if ctx.Err() != nil && !sawDone {
			cancelled(ctx, out)
		}
	}()
	return out, nil
}

// teeGrace is how long the tee offers a cancelled stream's error to a reader
// that may already have gone.
const teeGrace = time.Second

// cancelled tells a reader still ranging over out that the stream was cut.
// A plain close would read as a finished round: agentkit would persist the
// partial text as the reply and end the turn as if it had succeeded, which is
// what an interrupt is NOT.
func cancelled(ctx context.Context, out chan<- llm.StreamChunk) {
	select {
	case out <- llm.StreamChunk{Error: "stream cut: " + context.Cause(ctx).Error()}:
	case <-time.After(teeGrace):
	}
}
