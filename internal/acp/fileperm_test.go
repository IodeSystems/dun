package acp

import (
	"slices"
	"testing"
	"time"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/iodesystems/dun/internal/fileperm"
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

// The file-access allow question is a permission: an editor that takes
// forms still gets it as session/request_permission, the editor's own
// approval UI, while the expand question after it, and any other question,
// is a form. A permission is the most urgent of what waits on the person
// (Carl 2026-12-07, i_1m92ax8046wc7yxanm0hjs). A yes is sent as it is: only
// a no is followed by the reason form.
func TestPermission_NotAFormWithForms(t *testing.T) {
	r := newRigCaps(t, formCaps)
	r.ed.elicited = make(chan sdk.CreateElicitationRequest, 1)
	r.ed.elicit = accept(nil)
	askAllow(t, r, "0")
	if a, ok := r.d.next().Payload.(*proto.Answer); !ok || a.Value != "yes, for this session" || a.AskID != "a1" {
		t.Fatalf("answer %+v", a)
	}
	select {
	case f := <-r.ed.elicited:
		t.Fatalf("the permission was also a form: %+v", f)
	default:
	}

	r.d.emit(&proto.Answered{AskID: "a1", Value: "yes, for this session"},
		&proto.Ask{AskID: "a2", CallID: "c2", Question: "which?", Options: []string{"x", "y"}})
	select {
	case <-r.ed.elicited:
	case <-time.After(5 * time.Second):
		t.Fatal("a question is still a form")
	}
}

// askAllow starts a turn on r, asks the file-access allow question on
// tool call c1, and has the editor pick option pick in the
// session/request_permission it gets; the request is checked and returned.
func askAllow(t *testing.T, r *rig, pick string) sdk.RequestPermissionRequest {
	t.Helper()
	r.ed.asked = make(chan sdk.RequestPermissionRequest, 1)
	r.ed.perm = func(sdk.RequestPermissionRequest) sdk.RequestPermissionResponse {
		return sdk.RequestPermissionResponse{Outcome: sdk.NewRequestPermissionOutcomeSelected(sdk.PermissionOptionId(pick))}
	}
	sid := r.newSession()
	r.prompt(sid, "read it")
	r.d.next()
	allow := &proto.Ask{AskID: "a1", CallID: "c1", Question: "file_read wants to read /r/f.go?",
		Options: []string{"yes, for this session", "yes, for this project", "yes, everywhere", "no"}, Recommended: "yes, for this session"}
	r.d.emit(&proto.UserEcho{ID: "m1", Content: "read it"}, &proto.Turn{Kind: "user"},
		&proto.ToolCall{CallID: "c1", Tool: "file_read", Args: map[string]any{"path": "/r/f.go"}}, allow)
	var q sdk.RequestPermissionRequest
	select {
	case q = <-r.ed.asked:
	case f := <-r.ed.elicited:
		t.Fatalf("the permission was a form: %+v", f)
	case <-time.After(5 * time.Second):
		t.Fatal("no request_permission")
	}
	if q.ToolCall.ToolCallId != "c1" || len(q.Options) != 4 || q.Options[3].Kind != sdk.PermissionOptionKindRejectOnce {
		t.Fatalf("request %+v", q)
	}
	return q
}

// A no in the editor's approval UI has no field for why. An editor that
// takes forms gets a form after it, on the same tool call: one optional
// text field, and the words are sent with the no as fileperm.ParseAllow
// reads them (the model gets "They said: <words>").
func TestPermission_DenyReason(t *testing.T) {
	r := newRigCaps(t, formCaps)
	r.ed.elicited = make(chan sdk.CreateElicitationRequest, 1)
	r.ed.elicit = accept(map[string]sdk.ElicitationContentValue{fieldReason: strVal("  it's my tax folder ")})
	askAllow(t, r, "3")
	var f sdk.CreateElicitationRequest
	select {
	case f = <-r.ed.elicited:
	case <-time.After(5 * time.Second):
		t.Fatal("no reason form after the no")
	}
	if f.Form == nil || f.Form.Session == nil || f.Form.Session.ToolCallId == nil || *f.Form.Session.ToolCallId != "c1" ||
		f.Form.Session.SessionId != "s1" || len(f.Form.RequestedSchema.Required) != 0 {
		t.Fatalf("form %+v", f.Form)
	}
	p, ok := f.Form.RequestedSchema.Properties[fieldReason]
	if !ok || p.String == nil || len(f.Form.RequestedSchema.Properties) != 1 {
		t.Fatalf("schema %+v", f.Form.RequestedSchema)
	}
	a := answerSent(t, r)
	if a.Value != "no — it's my tax folder" || a.AskID != "a1" {
		t.Fatalf("answer %+v", a)
	}
	if scope, note, clear := fileperm.ParseAllow(a.Value); scope != "" || note != "it's my tax folder" || !clear {
		t.Fatalf("ParseAllow(%q) = %q, %q, %v", a.Value, scope, note, clear)
	}
}

// The reason is optional: a declined, cancelled, empty or failed reason
// form is a plain no, never the question left open as text.
func TestPermission_DenyNoReason(t *testing.T) {
	for name, elicit := range map[string]func(sdk.CreateElicitationRequest) sdk.CreateElicitationResponse{
		"decline": func(sdk.CreateElicitationRequest) sdk.CreateElicitationResponse {
			return sdk.CreateElicitationResponse{Decline: &sdk.CreateElicitationDecline{Action: "decline"}}
		},
		"cancel": func(sdk.CreateElicitationRequest) sdk.CreateElicitationResponse {
			return sdk.CreateElicitationResponse{Cancel: &sdk.CreateElicitationCancel{Action: "cancel"}}
		},
		"empty": accept(map[string]sdk.ElicitationContentValue{fieldReason: strVal("  ")}),
		"none":  accept(nil),
		"fails": nil, // method not found
	} {
		t.Run(name, func(t *testing.T) {
			r := newRigCaps(t, formCaps)
			r.ed.elicit = elicit
			askAllow(t, r, "3")
			if a := answerSent(t, r); a.Value != "no" || a.AskID != "a1" {
				t.Fatalf("answer %+v", a)
			}
		})
	}
}

// An editor without forms gets no reason form: the no is sent as it is.
func TestPermission_DenyWithoutForms(t *testing.T) {
	r := newRig(t)
	r.ed.elicited = make(chan sdk.CreateElicitationRequest, 1)
	r.ed.elicit = accept(map[string]sdk.ElicitationContentValue{fieldReason: strVal("x")})
	askAllow(t, r, "3")
	if a := answerSent(t, r); a.Value != "no" || a.AskID != "a1" {
		t.Fatalf("answer %+v", a)
	}
	select {
	case f := <-r.ed.elicited:
		t.Fatalf("a reason form without forms: %+v", f)
	default:
	}
}

// The question answered elsewhere while the reason form is up withdraws the
// form, and the bridge sends no answer of its own.
func TestPermission_DenyReasonWithdrawn(t *testing.T) {
	r := newRigCaps(t, formCaps)
	r.ed.elicited = make(chan sdk.CreateElicitationRequest, 1)
	r.ed.withdrawn = make(chan struct{})
	askAllow(t, r, "3")
	select {
	case <-r.ed.elicited:
	case <-time.After(5 * time.Second):
		t.Fatal("no reason form after the no")
	}
	r.d.emit(&proto.Answered{AskID: "a1", Value: "no"})
	select {
	case <-r.ed.withdrawn:
	case <-time.After(5 * time.Second):
		t.Fatal("the reason form was not withdrawn")
	}
	select {
	case c := <-r.d.cmds:
		t.Fatalf("sent %s %+v after the answer elsewhere", c.Type, c.Payload)
	case <-time.After(200 * time.Millisecond):
	}
}
