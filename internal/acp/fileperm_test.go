package acp

import (
	"slices"
	"testing"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/iodesystems/dun/proto"
)

// The file-access question's two stages are two permission requests on the
// same tool call: allow, then expand. The expand choices are allow_once
// buttons; another directory, typed text, has no button here.
func TestPermission_TwoStages(t *testing.T) {
	r := newRig(t)
	r.ed.asked = make(chan sdk.RequestPermissionRequest, 2)
	r.ed.perm = func(q sdk.RequestPermissionRequest) sdk.RequestPermissionResponse {
		if len(q.Options) == 4 {
			return sdk.RequestPermissionResponse{Outcome: sdk.NewRequestPermissionOutcomeSelected("0")}
		}
		return sdk.RequestPermissionResponse{Outcome: sdk.NewRequestPermissionOutcomeSelected("2")}
	}
	sid := r.newSession()
	ch := r.prompt(sid, "read it")
	r.d.next()
	allow := &proto.Ask{AskID: "a1", CallID: "c1", Question: "file_read wants to read /r/sub/f.go?",
		Options: []string{"yes, for this session", "yes, for this project", "yes, everywhere", "no"}}
	r.d.emit(&proto.UserEcho{ID: "m1", Content: "read it"}, &proto.Turn{Kind: "user"},
		&proto.ToolCall{CallID: "c1", Tool: "file_read", Args: map[string]any{"path": "/r/sub/f.go"}}, allow)
	<-r.ed.asked
	if a, ok := r.d.next().Payload.(*proto.Answer); !ok || a.Value != "yes, for this session" {
		t.Fatalf("allow answer %+v", a)
	}
	expand := &proto.Ask{AskID: "a2", CallID: "c1", Question: "Expand access? …",
		Options: []string{"just this file: /r/sub/f.go", "parent directory: /r/sub/", "git root: /r/"}, Recommended: "git root: /r/"}
	r.d.emit(&proto.Answered{AskID: "a1", Value: "yes, for this session"}, expand)
	q := <-r.ed.asked
	var kinds []sdk.PermissionOptionKind
	for _, o := range q.Options {
		kinds = append(kinds, o.Kind)
	}
	if q.ToolCall.ToolCallId != "c1" || !slices.Equal(kinds, []sdk.PermissionOptionKind{
		sdk.PermissionOptionKindAllowOnce, sdk.PermissionOptionKindAllowOnce, sdk.PermissionOptionKindAllowOnce}) {
		t.Fatalf("expand request %+v kinds %v", q, kinds)
	}
	if a, ok := r.d.next().Payload.(*proto.Answer); !ok || a.Value != "git root: /r/" || a.AskID != "a2" {
		t.Fatalf("expand answer %+v", a)
	}
	r.d.emit(&proto.Answered{AskID: "a2", Value: "git root: /r/"}, &proto.Done{})
	if res := waitPrompt(t, ch); res.stop != sdk.StopReasonEndTurn {
		t.Fatalf("prompt: %+v", res)
	}
}
