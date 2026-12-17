package main

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/mcpserver"
	"github.com/iodesystems/dun/proto"
)

// turnStates plays engine events through the turn tracker (the engine's own
// path: emitter.emit → observe → StepTurnState) and returns the turn_state
// events they produced, in order.
func turnStates(t *testing.T, events ...any) []map[string]any {
	t.Helper()
	var buf bytes.Buffer
	em := &emitter{w: &buf}
	em.turn = newTurnTracker(em, func() *harness.Harness { return nil })
	em.turn.now = func() time.Time { return time.UnixMilli(1000) }
	for _, p := range events {
		em.emit(p)
	}
	var out []map[string]any
	for _, line := range strings.Split(buf.String(), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var ev map[string]any
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			t.Fatalf("event %q: %v", line, err)
		}
		if ev["type"] == "turn_state" {
			out = append(out, ev)
		}
	}
	return out
}

func signalCall(state string) *proto.ToolCall {
	return &proto.ToolCall{CallID: "s1", Tool: proto.ToolSignalState, Args: map[string]any{"state": state}}
}

// The idle decision keys on the state the session signaled through the
// interactivity tool, not on the bare finish_reason: the call records the
// state on the turn state; a turn that ends on a stop with waiting_on_other
// signaled is not reported idle; done signals its end and the turn goes idle
// as before; an unsigned stop signals nothing; and a state that is not one
// of the two records nothing.
func TestSignaledStateKeysTheIdleDecision(t *testing.T) {
	// waiting_on_other: the call records it; the turn's end is out of idle.
	st := turnStates(t,
		&proto.Turn{Kind: "user"},
		signalCall(proto.SignalWaitingOther),
		&proto.Done{})
	if len(st) != 3 {
		t.Fatalf("turn_states: %v", st)
	}
	if s := st[1]["signaled"]; s != proto.SignalWaitingOther {
		t.Errorf("the call did not record the signaled state: %v", st[1])
	}
	if last := st[2]; last["phase"] != proto.PhaseWaitingOther || last["signaled"] != proto.SignalWaitingOther {
		t.Errorf("a turn that signaled waiting_on_other was reported idle: %v", last)
	}
	// The next turn begins out of it, signaling nothing.
	st = turnStates(t, &proto.Turn{Kind: "user"})
	if len(st) != 1 || st[0]["phase"] != proto.PhaseWorking || st[0]["signaled"] != nil {
		t.Errorf("a new turn after waiting_on_other: %v", st)
	}

	// done: recorded, and the turn ends idle as an unsigned one does.
	st = turnStates(t,
		&proto.Turn{Kind: "user"},
		signalCall(proto.SignalDone),
		&proto.Done{})
	if len(st) != 3 {
		t.Fatalf("turn_states: %v", st)
	}
	if s := st[1]["signaled"]; s != proto.SignalDone {
		t.Errorf("done not recorded: %v", st[1])
	}
	if last := st[2]; last["phase"] != proto.PhaseIdle || last["signaled"] != nil {
		t.Errorf("a turn that signaled done did not end idle: %v", last)
	}

	// An unsigned stop: nothing signaled, idle as before.
	st = turnStates(t, &proto.Turn{Kind: "user"}, &proto.Done{})
	if len(st) != 2 || st[1]["phase"] != proto.PhaseIdle || st[1]["signaled"] != nil {
		t.Errorf("unsigned stop: %v", st)
	}

	// A state that is not one of the two records nothing: the turn ends on
	// the bare stop, idle.
	st = turnStates(t,
		&proto.Turn{Kind: "user"},
		&proto.ToolCall{CallID: "s1", Tool: proto.ToolSignalState, Args: map[string]any{"state": "banana"}},
		&proto.Done{})
	if last := st[len(st)-1]; last["phase"] != proto.PhaseIdle || last["signaled"] != nil {
		t.Errorf("a state that is not one of the two keyed the idle decision: %v", last)
	}
}

// The whole link, not its two ends: a real harness's signal_state call,
// dispatched through the session's own dispatcher with the engine's wiring
// (main.go's OnToolStart), emits the ToolCall event whose args carry the
// state, and the turn tracker's StepTurnState keys the turn's end on it —
// the phase is waiting_other, not idle. If any link broke (the tool not
// dispatched, the event not carrying the args, the tracker not reading
// them), this fails where the end-to-end tests above pass.
func TestHarnessSignalStateCallKeysTheIdleDecision(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("DUN_HOME", filepath.Join(home, ".dun"))
	ctx := context.Background()

	var buf bytes.Buffer
	em := &emitter{w: &buf}
	em.turn = newTurnTracker(em, func() *harness.Harness { return nil })
	em.turn.now = func() time.Time { return time.UnixMilli(1000) }

	ws := t.TempDir()
	h, err := harness.Start(ctx, harness.Config{
		Workspace:      ws,
		SessionFile:    filepath.Join(home, "s.jsonl"),
		Servers:        []mcpserver.Server{},
		Client:         diagStubClient{},
		Exec:           &harness.HostShell{Dir: ws},
		NonInteractive: true,
		// The engine's wiring (main.go): the call's event carries its args.
		OnToolStart: func(c harness.ToolStart) {
			em.emit(&proto.ToolCall{CallID: c.CallID, Tool: c.Tool, Args: c.Args, Agent: c.Agent})
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	em.emit(&proto.Turn{Kind: "user"})
	tc := llm.ToolCall{ID: "s1"}
	tc.Function.Name, tc.Function.Arguments = proto.ToolSignalState, `{"state":"waiting_on_other","note":"a job runs"}`
	out, err := h.Session.Dispatch(ctx, tc)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.Text, proto.SignalWaitingOther) {
		t.Errorf("the call did not record the signal: %q", out.Text)
	}
	em.emit(&proto.Done{})

	var states []map[string]any
	for _, line := range strings.Split(buf.String(), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var ev map[string]any
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			t.Fatalf("event %q: %v", line, err)
		}
		if ev["type"] == "turn_state" {
			states = append(states, ev)
		}
	}
	if len(states) == 0 {
		t.Fatal("no turn_state events")
	}
	last := states[len(states)-1]
	if last["phase"] != proto.PhaseWaitingOther || last["signaled"] != proto.SignalWaitingOther {
		t.Errorf("a real harness signal did not key the idle decision: %v", last)
	}
}

// waitingOtherRunner: call 1 emits the signal_state tool call and holds its
// stream until the test releases it (the queued message lands inside the
// turn); call 2 ends the turn with text; every later call — the continue
// turn a queued message asks for — records its messages and ends with text.
type waitingOtherRunner struct {
	mu      sync.Mutex
	n       int
	release chan struct{}
	started chan struct{}
	reqs    [][]llm.Message
}

func (r *waitingOtherRunner) ChatStream(_ context.Context, msgs []llm.Message, _ []llm.ToolDef, _ *llm.ChatOpts) (<-chan llm.StreamChunk, error) {
	r.mu.Lock()
	r.n++
	n := r.n
	r.reqs = append(r.reqs, msgs)
	r.mu.Unlock()
	out := make(chan llm.StreamChunk, 4)
	if n == 1 {
		// The first model call runs inside the turn with the gate open
		// (engine.go: Gate().Begin before Ask), so a message sent once this
		// fires is offered to the running turn.
		close(r.started)
		tc := &llm.ToolCall{ID: "sig1", Type: "function"}
		tc.Function.Name, tc.Function.Arguments = proto.ToolSignalState, `{"state":"waiting_on_other","note":"a job runs"}`
		out <- llm.StreamChunk{ToolCall: tc}
		<-r.release
	}
	out <- llm.StreamChunk{Content: "ok"}
	out <- llm.StreamChunk{Done: true, Usage: &llm.Usage{}}
	close(out)
	return out, nil
}

// lastReq is the newest request's text, system prompt left out.
func (r *waitingOtherRunner) lastReq() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var b strings.Builder
	if len(r.reqs) > 0 {
		for _, m := range r.reqs[len(r.reqs)-1] {
			if m.Role != "system" {
				b.WriteString(m.Role + ": " + m.Content + "\n")
			}
		}
	}
	return b.String()
}

// A message pending when the model signals waiting_on_other is not
// stranded: it is delivered INSIDE the running turn (engine.go's mid-turn
// queue — the message rides the tool result; the delivered event names
// it), the turn ends out of idle (the phase is waiting_other), and the
// turn's own request carries the message. The claim that a message
// pending at the signal is never delivered — that nothing in dun takes it
// — is false: the delivery inside the turn is the evidence.
func TestWaitingOtherEndStillStartsATurnForQueuedPrompt(t *testing.T) {
	r := &waitingOtherRunner{release: make(chan struct{}), started: make(chan struct{})}
	g := newEngineRig(t, r)
	g.waitFor("ready", isType("ready"))
	g.send(&proto.User{Content: "do the thing"})
	// The first model call runs with the gate open (engine.go: Gate().Begin
	// before Ask), so once it has started the second message is offered to
	// the running turn and queued for it.
	<-r.started
	g.send(&proto.User{Content: "the queued prompt"})
	g.waitFor("the message queued", isType("queued"))
	close(r.release) // the turn's first stream ends: the tool runs, the turn ends
	g.waitFor("the message delivered", isType("delivered"))
	g.waitFor("the turn's done", isType("done"))
	g.waitFor("waiting_other", func(ev map[string]any) bool {
		return ev["type"] == "turn_state" && ev["phase"] == proto.PhaseWaitingOther &&
			ev["signaled"] == proto.SignalWaitingOther
	})
	if got := r.lastReq(); !strings.Contains(got, "the queued prompt") {
		t.Errorf("the turn's request lacks the queued message:\n%s", got)
	}
}
