package acp

import (
	"testing"
	"time"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/iodesystems/dun/proto"

	"github.com/iodesystems/dun/internal/testwait"
)

func waitPresence(t *testing.T, r *rig, what string) {
	t.Helper()
	select {
	case <-r.d.presence:
	case <-testwait.After(t):
		t.Fatalf("%s sent no presence", what)
	}
}

func noPresence(t *testing.T, r *rig, what string) {
	t.Helper()
	select {
	case <-r.d.presence:
		t.Fatalf("%s sent presence within presencePing of the last", what)
	case <-time.After(100 * time.Millisecond): // testlint:timer a window: nothing happens within it
	}
}

// Anything the editor sends for the session tells the engine the person is
// here (control "presence"), which restarts a pending settle: a config
// change, a cancel. At most one every presencePing.
func TestPresenceFromEditor(t *testing.T) {
	r, res := configRig(t)
	sid := res.SessionId
	done := make(chan struct{})
	go func() {
		defer close(done)
		if _, err := set(r, sid, optEffort, "1.0"); err != nil {
			t.Error(err)
		}
	}()
	waitPresence(t, r, "set_config_option")
	if c := r.d.next(); c.Type != "control" {
		t.Fatalf("sent %s %+v", c.Type, c.Payload)
	}
	r.d.emit(&proto.ControlEvent{ID: "effort", Message: "effort: 1.0"}, effortCommands("1.0"))
	<-done
	cancel := func() {
		if err := r.cc.Cancel(t.Context(), sdk.CancelNotification{SessionId: sid}); err != nil {
			t.Fatal(err)
		}
	}
	cancel()
	noPresence(t, r, "a cancel right after")
	passPresencePing()
	cancel()
	waitPresence(t, r, "session/cancel")
}

// The person's answer to a permission request is presence too.
func TestPresenceOnPermissionAnswer(t *testing.T) {
	r := newRig(t)
	r.ed.asked = make(chan sdk.RequestPermissionRequest, 1)
	r.ed.perm = func(sdk.RequestPermissionRequest) sdk.RequestPermissionResponse {
		return sdk.RequestPermissionResponse{Outcome: sdk.NewRequestPermissionOutcomeSelected("0")}
	}
	sid := r.newSession()
	ch := r.prompt(sid, "read /etc/hosts")
	waitPresence(t, r, "session/prompt")
	r.d.next()
	passPresencePing()
	ask := &proto.Ask{AskID: "a1", CallID: "c1", Question: "file_read wants to read /etc/hosts?", Options: []string{"yes", "no"}}
	r.d.emit(&proto.UserEcho{ID: "m1", Content: "read /etc/hosts"}, &proto.Turn{Kind: "user"},
		&proto.ToolCall{CallID: "c1", Tool: "file_read", Args: map[string]any{"path": "/etc/hosts"}},
		ask, &proto.TurnState{Phase: proto.PhaseWaitingAnswer, Ask: ask})
	<-r.ed.asked
	waitPresence(t, r, "the permission answer")
	if c := r.d.next(); c.Type != "answer" {
		t.Fatalf("sent %s %+v", c.Type, c.Payload)
	}
	r.d.emit(&proto.Answered{AskID: "a1", Value: "yes"}, &proto.Done{})
	if res := waitPrompt(t, ch); res.stop != sdk.StopReasonEndTurn {
		t.Fatalf("prompt: %+v", res)
	}
}
