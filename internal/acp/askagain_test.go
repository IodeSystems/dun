package acp

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/iodesystems/dun/proto"
)

// Ask again: the engine waits on a call's question whose form the editor
// lost (here cancelled: the question parked as text): the bridge raises it
// again, as a form with the same ask id, and its answer is the engine's.
// A call with no question open, or another call, is refused with how to
// end it.
func TestAskAgain(t *testing.T) {
	if _, ok := agentMeta()["dun/askAgain"]; !ok {
		t.Fatal("initialize does not offer _dun/ask/again")
	}
	r := newRigCaps(t, formCaps)
	var n atomic.Int32
	r.ed.elicited = make(chan sdk.CreateElicitationRequest, 4)
	r.ed.elicit = func(sdk.CreateElicitationRequest) sdk.CreateElicitationResponse {
		if n.Add(1) == 1 {
			return sdk.CreateElicitationResponse{Cancel: &sdk.CreateElicitationCancel{Action: "cancel"}}
		}
		return sdk.CreateElicitationResponse{Accept: &sdk.CreateElicitationAccept{Action: "accept",
			Content: map[string]sdk.ElicitationContentValue{fieldAnswer: strVal("yes")}}}
	}
	sid := r.newSession()
	r.prompt(sid, "merge it")
	r.d.next()
	ask := &proto.Ask{AskID: "a1", CallID: "c1", Question: "Merge proto#2283?", Options: []string{"yes", "no"}, Skip: true}
	r.d.emit(&proto.UserEcho{ID: "m1", Content: "merge it"}, &proto.Turn{Kind: "user"}, askStart, ask)
	<-r.ed.elicited
	r.ed.waitSaid(t, "Your next message is the answer") // parked as text

	again := func(call string) error {
		_, err := r.cc.CallExtension(context.Background(), methodAskAgain, map[string]any{"sessionId": sid, "toolCallId": call})
		return err
	}
	if err := again("c9"); err == nil || !strings.Contains(err.Error(), "End call") {
		t.Fatalf("another call: %v", err)
	}
	if err := again("c1"); err != nil {
		t.Fatal(err)
	}
	req := <-r.ed.elicited
	if f := req.Form; f == nil || f.Session == nil || f.Session.ToolCallId == nil || *f.Session.ToolCallId != "c1" {
		t.Fatalf("raised again as %+v", req)
	}
	if a := answerSent(t, r); a.AskID != "a1" || a.Value != "yes" {
		t.Fatalf("answer %+v", a)
	}
	r.d.emit(&proto.Answered{AskID: "a1", Value: "yes"})
	r.barrier()
	if err := again("c1"); err == nil {
		t.Error("answered: asked again")
	}
}
