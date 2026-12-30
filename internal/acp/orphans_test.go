package acp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/iodesystems/dun/proto"
	"github.com/iodesystems/std/testwait"
)

// orphanEnded reports whether updates end call id for the editor as a call
// its turn left running (orphanEnd): failed, orphanText, _meta.dun.ended.
func orphanEnded(updates []sdk.SessionUpdate, id string) bool {
	for _, u := range updates {
		tu := u.ToolCallUpdate
		if tu == nil || string(tu.ToolCallId) != id {
			continue
		}
		st, _ := tu.Status.Value()
		meta, _ := tu.Meta.Value()
		content, _ := tu.Content.Value()
		if st != sdk.ToolCallStatusFailed || len(content) != 1 || content[0].Content == nil || content[0].Content.Content.Text == nil {
			continue
		}
		if content[0].Content.Content.Text.Text == orphanText && strings.Contains(string(meta["dun"]), `"ended":"turn"`) {
			return true
		}
	}
	return false
}

// waitOrphanEnded waits for the editor to get call id's orphan end.
func waitOrphanEnded(t *testing.T, r *rig, id string) {
	t.Helper()
	var seen []sdk.SessionUpdate
	testwait.Until(t, "the call "+id+" ended for the editor", 0, func() bool {
		seen = append(seen, r.ed.take()...)
		return orphanEnded(seen, id)
	})
}

// askStart is the tool_call of a main agent's lone dunctl ask, as the
// clients are told it (Carl's: "Asking approval to merge proto#2283").
var askStart = &proto.ToolCall{CallID: "c1", Tool: "ask_user", TitleForUser: "Asking approval to merge proto#2283",
	Args: map[string]any{"question": "Merge proto#2283?", "options": []string{"yes", "no"}}}

// The engine stops while its call runs and a new one comes up idle (a
// kill: no suspended done, no question asked again): the call the editor
// was told started is ended for it, failed, once the engine settles idle.
// Before 2026-12-18 it stayed running for good.
func TestOrphanEndedAfterRestart(t *testing.T) {
	r, _, ch := restartRig(t)
	r.d.emit(askStart)
	r.barrier()
	r.ed.take()
	r.d.restart("e2", nil, &proto.EngineState{State: "started"}, &proto.TurnState{Phase: proto.PhaseIdle, Queued: []proto.QueuedMsg{}})
	resubscribed(t, r)
	endedTurn(t, ch)
	waitOrphanEnded(t, r, "c1")
}

// A question the stop suspended is not ended: the next engine asks it
// again, in the same call.
func TestOrphanSuspendedKept(t *testing.T) {
	r, _, ch := restartRig(t)
	r.ed.asked = make(chan sdk.RequestPermissionRequest, 4)
	r.d.emit(askStart, &proto.Ask{AskID: "a1", CallID: "c1", Question: "Merge proto#2283?", Options: []string{"yes", "no"}})
	<-r.ed.asked
	r.d.emit(&proto.Done{Reason: "suspended"})
	r.d.restart("e2", []proto.HistoryItem{{Kind: "tool_call", CallID: "c1", Tool: "ask_user"}}, &proto.EngineState{State: "started"},
		&proto.TurnState{Phase: proto.PhaseIdle, Queued: []proto.QueuedMsg{}})
	resubscribed(t, r)
	pending(t, ch, "suspended")
	r.barrier()
	if orphanEnded(r.ed.take(), "c1") {
		t.Fatal("a suspended question's call was ended")
	}
}

// A turn whose calls all ended ends nothing more; one that ends (done)
// with a call still running ends it.
func TestOrphanAtDone(t *testing.T) {
	r := newRig(t)
	sid := r.newSession()
	ch := r.prompt(sid, "go")
	r.d.next()
	r.d.emit(&proto.UserEcho{ID: "m1", Content: "go"}, &proto.Turn{Kind: "user"},
		&proto.ToolCall{CallID: "x1", Tool: "exec"}, &proto.ToolResult{CallID: "x1", Tool: "exec", Result: "ok"}, askStart, &proto.Done{})
	endedTurn(t, ch)
	r.barrier()
	got := r.ed.take()
	if orphanEnded(got, "x1") || !orphanEnded(got, "c1") {
		t.Fatalf("updates %+v", got)
	}
}

// A new bridge (a woken process, a load) whose snapshot's history holds a
// call with no result, the engine idle with no question: the call is
// ended for the editor. With a question open for it, it is not.
func TestOrphanFromHistory(t *testing.T) {
	hist := []proto.HistoryItem{{Kind: "user", Content: "merge it"}, {Kind: "tool_call", CallID: "c1", Tool: "ask_user"}}
	t.Run("idle", func(t *testing.T) {
		r := newRig(t)
		r.d.items = hist
		r.d.state = []any{&proto.TurnState{Phase: proto.PhaseIdle, Queued: []proto.QueuedMsg{}}}
		r.newSession()
		waitOrphanEnded(t, r, "c1")
	})
	t.Run("asking", func(t *testing.T) {
		r := newRig(t)
		r.ed.asked = make(chan sdk.RequestPermissionRequest, 4)
		ask := &proto.Ask{AskID: "a1", CallID: "c1", Question: "Merge proto#2283?", Options: []string{"yes", "no"}}
		r.d.items = hist
		r.d.state = []any{&proto.TurnState{Phase: proto.PhaseWaitingAnswer, Ask: ask}}
		r.newSession()
		<-r.ed.asked
		r.barrier()
		if orphanEnded(r.ed.take(), "c1") {
			t.Fatal("a call whose question is open was ended")
		}
	})
}

// A load by record seq: the snapshot's items are only the record's after
// W, so a call started at or below W and never answered is not in them.
// dund says it as an open call, and the bridge ends it as it does one in
// a full history's (the 2026-12-18 bug: such a call ran for good).
func TestOrphanAtOrBelowW(t *testing.T) {
	r := newRig(t)
	r.d.items = []proto.HistoryItem{{Kind: "assistant", Content: "after W", RecordSeq: 9}}
	r.d.openCalls = []string{"c1"}
	r.d.state = []any{&proto.TurnState{Phase: proto.PhaseIdle, Queued: []proto.QueuedMsg{}}}
	if _, err := r.cc.LoadSession(context.Background(), sdk.LoadSessionRequest{SessionId: "s1", Cwd: r.cwd, McpServers: []sdk.McpServer{},
		Meta: sdk.Meta{afterSeqKey: json.RawMessage(`7`), afterMaxKey: json.RawMessage(`100`)}}); err != nil {
		t.Fatal(err)
	}
	waitOrphanEnded(t, r, "c1")
}

// Stop with no turn to end (the engine idle) ends a call left running.
func TestOrphanStop(t *testing.T) {
	r := newRig(t)
	sid := r.newSession()
	r.d.emit(askStart, &proto.TurnState{Phase: proto.PhaseIdle, Ask: &proto.Ask{AskID: "a0"}}) // idle, a question: no settle
	r.barrier()
	r.ed.take()
	if err := r.cc.Cancel(context.Background(), sdk.CancelNotification{SessionId: sid, Meta: sdk.Meta{stopTurnKey: []byte("true")}}); err != nil {
		t.Fatal(err)
	}
	waitOrphanEnded(t, r, "c1")
}
