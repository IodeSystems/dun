package acp

import (
	"context"
	"encoding/json"
	"testing"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/iodesystems/dun/internal/testwait"
	"github.com/iodesystems/dun/proto"
)

// The desk's Stop (Carl 2026-12-17: "Stopping a session in desk does not
// stop the running commands/toolcalls?"): a session the desk opened after
// its turn began, or whose turn this bridge did not start (a reload, a
// continuation, a woken process), holds no prompt in the turn, and its
// session/cancel sent nothing, so a `dunctl ask` call ran on. A cancel
// with _meta["dun/stopTurn"] interrupts the engine's turn whoever started
// it; a plain one still leaves another client's turn alone.
func TestCancel_StopTurnWithoutOwnPrompt(t *testing.T) {
	r := newRig(t)
	sid := r.newSession()
	r.d.emit(&proto.Turn{Kind: "continue"}, &proto.TurnState{Phase: proto.PhaseWorking},
		&proto.ToolCall{CallID: "c1", Tool: "ask_user", Args: map[string]any{"question": "Which?"}})
	testwait.Until(t, "the call shown", 0, func() bool {
		r.ed.mu.Lock()
		defer r.ed.mu.Unlock()
		return len(r.ed.updates) > 0
	})
	// A plain cancel: not this bridge's turn, nothing sent.
	if err := r.cc.Cancel(context.Background(), sdk.CancelNotification{SessionId: sid}); err != nil {
		t.Fatal(err)
	}
	if err := r.cc.Cancel(context.Background(), sdk.CancelNotification{SessionId: sid, Meta: sdk.Meta{"dun/stopTurn": json.RawMessage(`true`)}}); err != nil {
		t.Fatal(err)
	}
	if c := r.d.next(); c.Type != "interrupt" {
		t.Fatalf("want an interrupt, got %s %+v", c.Type, c.Payload)
	}
}
