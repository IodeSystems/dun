package acp

import (
	"testing"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/iodesystems/dun/internal/modelperm"
	"github.com/iodesystems/dun/proto"

	"github.com/iodesystems/std/testwait"
)

// A model approval (harness/modelgate.go) without forms is a permission
// with a kind per answer, the primary on the right: Deny, Allow for this
// session, Allow once; each sends its answer's words.
func TestPermission_ModelApproval(t *testing.T) {
	opts, _ := modelperm.Options()
	a := &proto.Ask{AskID: "a1", Question: "The main agent wants a sub-agent on big …", Options: opts}
	r := permissionRequest("s1", a)
	want := []struct {
		name   string
		kind   sdk.PermissionOptionKind
		answer modelperm.Answer
	}{
		{modelperm.Deny, sdk.PermissionOptionKindRejectOnce, modelperm.Denied},
		{modelperm.AllowSession, sdk.PermissionOptionKindAllowAlways, modelperm.Session},
		{modelperm.AllowOnce, sdk.PermissionOptionKindAllowOnce, modelperm.Once},
	}
	if len(r.Options) != len(want) {
		t.Fatalf("options %+v", r.Options)
	}
	for i, w := range want {
		o := r.Options[i]
		v, ok := permAnswer(a, o.OptionId)
		got, _ := modelperm.Parse(v)
		if o.Name != w.name || o.Kind != w.kind || !ok || got != w.answer {
			t.Errorf("option %d: %+v answers %q", i, o, v)
		}
	}
}

// A model approval outlives its turn (harness modelgate.go: a spawn's
// question stays open after its call returned): the turn's end does not
// withdraw its form; its answered event does. Carl 2026-12-30: the form
// said "no longer asked" at the turn's end, with the engine still waiting.
func TestElicit_ModelApprovalOutlivesItsTurn(t *testing.T) {
	r := newRigCaps(t, formCaps)
	r.ed.withdrawn = make(chan struct{})
	opts, rec := modelperm.Options()
	a := &proto.Ask{AskID: "a1", Question: "The main agent wants a sub-agent on gem …", Options: opts, Recommended: rec[0], RecommendedAll: rec}
	sid := r.newSession()
	ch := r.prompt(sid, "go")
	r.d.next()
	r.ed.elicited = make(chan sdk.CreateElicitationRequest, 1)
	r.d.emit(&proto.UserEcho{ID: "m1", Content: "go"}, &proto.Turn{Kind: "user"}, a,
		&proto.TurnState{Phase: proto.PhaseWaitingAnswer, Ask: a})
	testwait.Recv(t, "the form", 0, r.ed.elicited)
	r.d.emit(&proto.Message{Role: "assistant", Content: "Waiting on you to allow gem."}, &proto.Done{})
	waitPrompt(t, ch)
	select {
	case <-r.ed.withdrawn:
		t.Fatal("the turn's end withdrew the model approval")
	default:
	}
	r.d.emit(&proto.Answered{AskID: "a1", Value: modelperm.AllowOnce})
	select {
	case <-r.ed.withdrawn:
	case <-testwait.After(t):
		t.Fatal("the form was not withdrawn at its answer")
	}
}
