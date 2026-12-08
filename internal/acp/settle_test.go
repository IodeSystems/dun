package acp

import (
	"testing"
	"time"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/iodesystems/dun/proto"
)

// Every session/prompt gets exactly one answer with a stop reason
// (docs/acp.md, "Prompts while a turn runs"). These follow the paths a
// prompt's answer can come by: its own turn, a turn it was merged into, a
// later turn, and dun going idle with no turn left to answer it.

var idleState = &proto.TurnState{Phase: proto.PhaseIdle, Queued: []proto.QueuedMsg{}}

// noPrompts fails unless the bridge holds no prompt, as its last
// client_state to dund says: none waits on a second answer, and none is
// left unanswered.
func noPrompts(t *testing.T, r *rig) {
	t.Helper()
	time.Sleep(50 * time.Millisecond) // the reporter sends the last change
	last := proto.ClientState{Pending: -1}
	for {
		select {
		case c := <-r.d.clients:
			last = c
			continue
		default:
		}
		break
	}
	if last.Pending != 0 {
		t.Fatalf("prompts still held: %+v", last)
	}
}

func answeredWith(t *testing.T, ch chan promptResult, stop sdk.StopReason) {
	t.Helper()
	if res := waitPrompt(t, ch); res.err != nil || res.stop != stop {
		t.Fatalf("prompt: %+v, want %s", res, stop)
	}
}

// The events the engine sends, in its order: a prompt while a turn runs,
// merged into it; one queued past its end, taken by the continue turn
// after it; and one sent once the agent is idle. Each is answered once,
// with the turn_states dun sends between them.
func TestEveryPromptAnswered(t *testing.T) {
	r := newRig(t)
	sid := r.newSession()
	one := r.prompt(sid, "one")
	r.d.next()
	r.d.emit(&proto.UserEcho{ID: "m1", Content: "one"}, &proto.Turn{Kind: "user"},
		&proto.TurnState{Phase: proto.PhaseWorking, Queued: []proto.QueuedMsg{}})
	two := r.prompt(sid, "two")
	r.d.next()
	r.d.emit(&proto.UserEcho{ID: "m2", Content: "two", Queued: true},
		&proto.TurnState{Phase: proto.PhaseWorking, Queued: []proto.QueuedMsg{{ID: "m2", Text: "two"}}},
		&proto.ToolCall{CallID: "c1", Tool: "exec"}, &proto.ToolResult{CallID: "c1", Tool: "exec"},
		&proto.Delivered{IDs: []string{"m2"}, CallID: "c1"},
		&proto.TurnState{Phase: proto.PhaseWorking, Queued: []proto.QueuedMsg{}})
	three := r.prompt(sid, "three")
	r.d.next()
	r.d.emit(&proto.UserEcho{ID: "m3", Content: "three", Queued: true},
		&proto.TurnState{Phase: proto.PhaseWorking, Queued: []proto.QueuedMsg{{ID: "m3", Text: "three"}}},
		&proto.Done{}, &proto.TurnState{Phase: proto.PhaseIdle, Queued: []proto.QueuedMsg{{ID: "m3", Text: "three"}}})
	answeredWith(t, one, sdk.StopReasonEndTurn)
	answeredWith(t, two, sdk.StopReasonEndTurn)
	// The engine is idle with "three" queued only until its loop starts
	// the continue turn: the idle state does not answer it.
	time.Sleep(2 * settleWait)
	pending(t, three, "queued, its turn about to start")
	r.d.emit(&proto.Turn{Kind: "continue"}, &proto.TurnState{Phase: proto.PhaseWorking, Queued: []proto.QueuedMsg{{ID: "m3", Text: "three"}}},
		&proto.Delivered{IDs: []string{"m3"}}, &proto.TurnState{Phase: proto.PhaseWorking, Queued: []proto.QueuedMsg{}},
		&proto.Done{}, idleState)
	answeredWith(t, three, sdk.StopReasonEndTurn)

	time.Sleep(2 * settleWait) // the idle state after the agent settled
	four := r.prompt(sid, "four")
	r.d.next()
	r.d.emit(&proto.UserEcho{ID: "m4", Content: "four"}, &proto.Turn{Kind: "user"},
		&proto.TurnState{Phase: proto.PhaseWorking, Queued: []proto.QueuedMsg{}}, &proto.Done{}, idleState)
	answeredWith(t, four, sdk.StopReasonEndTurn)
	time.Sleep(2 * settleWait)
	noPrompts(t, r)
}

// The engine stops mid-turn (a crash, /exit, a kill): it sends no done,
// and its queue goes with it. dund says the session idle; the prompt whose
// turn it was and the one queued behind it are answered. Before
// 2026-12-08 both waited for good, dun idle.
func TestEngineStopAnswersPrompts(t *testing.T) {
	r := newRig(t)
	sid := r.newSession()
	one := r.prompt(sid, "one")
	r.d.next()
	r.d.emit(&proto.UserEcho{ID: "m1", Content: "one"}, &proto.Turn{Kind: "user"})
	two := r.prompt(sid, "two")
	r.d.next()
	r.d.emit(&proto.UserEcho{ID: "m2", Content: "two", Queued: true},
		&proto.TurnState{Phase: proto.PhaseWorking, Queued: []proto.QueuedMsg{{ID: "m2", Text: "two"}}})
	pending(t, one, "mid-turn")
	r.d.emit(&proto.EngineState{State: "stopped"}, idleState)
	answeredWith(t, one, sdk.StopReasonEndTurn)
	answeredWith(t, two, sdk.StopReasonEndTurn)
	noPrompts(t, r)
}

// The idle state that comes before the turn's error (a retry given up)
// does not answer the prompt: the error does, as an error.
func TestIdleBeforeErrorKeepsError(t *testing.T) {
	r := newRig(t)
	sid := r.newSession()
	ch := r.prompt(sid, "go")
	r.d.next()
	r.d.emit(&proto.UserEcho{ID: "m1", Content: "go"}, &proto.Turn{Kind: "user"},
		&proto.Retry{Kind: "giveup"}, idleState, &proto.Error{Error: "provider down"})
	if res := waitPrompt(t, ch); res.err == nil {
		t.Fatalf("prompt: %+v, want the turn's error", res)
	}
	noPrompts(t, r)
}

// A question shown as text, then the engine stops with no done: the
// prompt is answered, and the next prompt is a message, not an answer to
// a question no engine has. Before 2026-12-08 it was sent as that answer:
// no turn ran for it, and an engine took no input after it.
func TestStaleTextQuestion(t *testing.T) {
	r := newRig(t)
	sid := r.newSession()
	first := r.prompt(sid, "pick")
	r.d.next()
	ask := &proto.Ask{AskID: "a1", Question: "which ones?", Options: []string{"x", "y"}, Multi: true}
	r.d.emit(&proto.UserEcho{ID: "m1", Content: "pick"}, &proto.Turn{Kind: "user"}, ask,
		&proto.TurnState{Phase: proto.PhaseWaitingAnswer, Ask: ask, Queued: []proto.QueuedMsg{}})
	r.ed.waitSaid(t, "Your next message is the answer.")
	r.d.emit(&proto.EngineState{State: "stopped"}, idleState)
	answeredWith(t, first, sdk.StopReasonEndTurn)

	second := r.prompt(sid, "x and y")
	if c := r.d.next(); c.Type != "user" {
		t.Fatalf("want a user message, got %s %+v", c.Type, c.Payload)
	}
	r.d.emit(&proto.UserEcho{ID: "m2", Content: "x and y"}, &proto.Turn{Kind: "user"}, &proto.Done{})
	answeredWith(t, second, sdk.StopReasonEndTurn)
}

// The same, before the settle check: the engine's idle state alone keeps a
// prompt from being sent as an answer.
func TestIdleEngineNoAnswer(t *testing.T) {
	r := newRig(t)
	sid := r.newSession()
	first := r.prompt(sid, "pick")
	r.d.next()
	ask := &proto.Ask{AskID: "a1", Question: "which ones?", Options: []string{"x", "y"}, Multi: true}
	r.d.emit(&proto.UserEcho{ID: "m1", Content: "pick"}, &proto.Turn{Kind: "user"}, ask)
	r.ed.waitSaid(t, "Your next message is the answer.")
	r.d.emit(idleState)
	time.Sleep(20 * time.Millisecond)
	second := r.prompt(sid, "x and y")
	if c := r.d.next(); c.Type != "user" {
		t.Fatalf("want a user message, got %s %+v", c.Type, c.Payload)
	}
	answeredWith(t, first, sdk.StopReasonEndTurn)
	r.d.emit(&proto.UserEcho{ID: "m2", Content: "x and y"}, &proto.Turn{Kind: "user"}, &proto.Done{})
	answeredWith(t, second, sdk.StopReasonEndTurn)
}

// A session/cancel whose turn ends with no done (the engine stopped): the
// prompt is answered cancelled once, by cancelWait or the idle state,
// whichever is first.
func TestCancelEngineStopped(t *testing.T) {
	r := newRig(t)
	sid := r.newSession()
	ch := r.prompt(sid, "long")
	r.d.next()
	r.d.emit(&proto.UserEcho{ID: "m1", Content: "long"}, &proto.Turn{Kind: "user"})
	if err := r.cc.Cancel(t.Context(), sdk.CancelNotification{SessionId: sid}); err != nil {
		t.Fatal(err)
	}
	if c := r.d.next(); c.Type != "interrupt" {
		t.Fatalf("want an interrupt, got %s", c.Type)
	}
	r.d.emit(&proto.EngineState{State: "stopped"}, idleState)
	answeredWith(t, ch, sdk.StopReasonCancelled)
	noPrompts(t, r)
}
