package acp

import (
	"slices"
	"strings"
	"testing"
	"time"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/iodesystems/dun/internal/fileperm"
	"github.com/iodesystems/dun/proto"

	"github.com/iodesystems/dun/internal/testwait"
)

// The file-access question's two stages are two permission requests on the
// same tool call: allow, then expand. The expand choices are allow_once
// buttons; another directory, typed text, has no button here.
func TestPermission_TwoStages(t *testing.T) {
	r := newRig(t)
	r.ed.asked = make(chan sdk.RequestPermissionRequest, 2)
	r.ed.perm = func(q sdk.RequestPermissionRequest) sdk.RequestPermissionResponse {
		if q.Options[0].Kind == sdk.PermissionOptionKindRejectOnce { // the allow question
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

// With forms the file-access allow question is a form (Carl 2026-12-10,
// approved as a mockup): yes this session, this project or everywhere, or
// no, this session the default, and the custom-answer field (IntelliJ
// shows it inline; any other field is a step of its own); on the tool call
// that asked. Typed words win over the pick and go as typed, for
// fileperm.ParseAllow: the scope after the yes, the rest the note.
func TestAllowForm(t *testing.T) {
	r := newRigCaps(t, formCaps)
	r.ed.elicited = make(chan sdk.CreateElicitationRequest, 1)
	r.ed.elicit = accept(map[string]sdk.ElicitationContentValue{
		fieldAnswer: strVal("yes, this session"), fieldOther: strVal(" yes project, for the notes ")})
	f := askAllowForm(t, r)
	if f.Form.Session == nil || f.Form.Session.ToolCallId == nil || *f.Form.Session.ToolCallId != "c1" || f.Form.Message != "file_read wants to read /r/f.go?" {
		t.Fatalf("form %+v", f.Form)
	}
	props := f.Form.RequestedSchema.Properties
	ans, other := props[fieldAnswer].String, props[fieldOther].String
	if len(props) != 2 || ans == nil || other == nil || other.Meta == nil ||
		!slices.Equal(ans.Enum, []string{"yes, this session", "yes, this project", "yes, everywhere (every project)", "no"}) ||
		ans.Default == nil || *ans.Default != "yes, this session" || len(f.Form.RequestedSchema.Required) != 0 {
		t.Fatalf("schema %+v", f.Form.RequestedSchema)
	}
	a := answerSent(t, r)
	if a.Value != "yes project, for the notes" || a.AskID != "a1" {
		t.Fatalf("answer %+v", a)
	}
	if scope, note, clear := fileperm.ParseAllow(a.Value); scope != fileperm.ScopeProject || note != "for the notes" || !clear {
		t.Fatalf("ParseAllow(%q) = %q, %q, %v", a.Value, scope, note, clear)
	}
}

// A no, by the select or the form's decline or cancel, is a no: the turn
// goes on without the file, never the question left open. Words typed
// after a no are its reason.
func TestAllowForm_No(t *testing.T) {
	for name, c := range map[string]struct {
		elicit func(sdk.CreateElicitationRequest) sdk.CreateElicitationResponse
		want   string
	}{
		"picked": {accept(map[string]sdk.ElicitationContentValue{fieldAnswer: strVal("no")}), "no"},
		"typed": {accept(map[string]sdk.ElicitationContentValue{fieldOther: strVal("no, it's my tax folder")}),
			"no, it's my tax folder"},
		"decline": {func(sdk.CreateElicitationRequest) sdk.CreateElicitationResponse {
			return sdk.CreateElicitationResponse{Decline: &sdk.CreateElicitationDecline{Action: "decline"}}
		}, "no"},
		"cancel": {func(sdk.CreateElicitationRequest) sdk.CreateElicitationResponse {
			return sdk.CreateElicitationResponse{Cancel: &sdk.CreateElicitationCancel{Action: "cancel"}}
		}, "no"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRigCaps(t, formCaps)
			r.ed.elicited = make(chan sdk.CreateElicitationRequest, 1)
			r.ed.elicit = c.elicit
			askAllowForm(t, r)
			if a := answerSent(t, r); a.Value != c.want || a.AskID != "a1" {
				t.Fatalf("answer %+v", a)
			}
		})
	}
}

// An editor that advertises forms and fails the request is asked with
// request_permission, as one without forms.
func TestAllowForm_FailsToPermission(t *testing.T) {
	r := newRigCaps(t, formCaps)
	r.ed.elicit = nil // method not found
	q := askAllow(t, r, "0")
	if q.Options[2].Name != "Allow for now (this session)" {
		t.Fatalf("request %+v", q)
	}
	if a := answerSent(t, r); a.Value != "yes, for this session" || a.AskID != "a1" {
		t.Fatalf("answer %+v", a)
	}
}

// askAllowForm starts a turn on r and asks the file-access allow question
// on tool call c1; the form the editor gets is returned.
func askAllowForm(t *testing.T, r *rig) sdk.CreateElicitationRequest {
	t.Helper()
	r.ed.asked = make(chan sdk.RequestPermissionRequest, 1)
	sid := r.newSession()
	r.prompt(sid, "read it")
	r.d.next()
	allow := &proto.Ask{AskID: "a1", CallID: "c1", Question: "file_read wants to read /r/f.go?",
		Options: []string{"yes, for this session", "yes, for this project", "yes, everywhere", "no"}, Recommended: "yes, for this session"}
	r.d.emit(&proto.UserEcho{ID: "m1", Content: "read it"}, &proto.Turn{Kind: "user"},
		&proto.ToolCall{CallID: "c1", Tool: "file_read", Args: map[string]any{"path": "/r/f.go"}}, allow)
	select {
	case f := <-r.ed.elicited:
		return f
	case q := <-r.ed.asked:
		t.Fatalf("the allow question was a permission request: %+v", q)
	case <-testwait.After(t):
		t.Fatal("no allow form")
	}
	return sdk.CreateElicitationRequest{}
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
	case <-testwait.After(t):
		t.Fatal("no request_permission")
	}
	if q.ToolCall.ToolCallId != "c1" || len(q.Options) != 3 || q.Options[0].Kind != sdk.PermissionOptionKindRejectOnce {
		t.Fatalf("request %+v", q)
	}
	return q
}

// The allow question without forms is three options, one per kind (Carl
// 2026-12-09: IntelliJ collapses options by kind and sent project for
// global), each id the index of the answer it sends, the primary action on
// the right (Carl 2026-12-10): no, global, session.
func TestPermission_UniqueKinds(t *testing.T) {
	opts, _ := fileperm.AllowOptions()
	r := permissionRequest("s1", &proto.Ask{AskID: "a1", Question: "q", Options: opts})
	seen := map[sdk.PermissionOptionKind]bool{}
	for _, o := range r.Options {
		if seen[o.Kind] {
			t.Fatalf("kind %s twice: %+v", o.Kind, r.Options)
		}
		seen[o.Kind] = true
	}
	want := map[sdk.PermissionOptionId]string{"0": fileperm.ScopeSession, "2": fileperm.ScopeGlobal, "3": ""}
	if len(r.Options) != 3 || r.Options[0].OptionId != "3" || r.Options[1].OptionId != "2" || r.Options[2].OptionId != "0" {
		t.Fatalf("options %+v", r.Options)
	}
	for _, o := range r.Options {
		v, ok := permAnswer(&proto.Ask{Options: opts}, o.OptionId)
		sc, _, clear := fileperm.ParseAllow(v)
		if w, in := want[o.OptionId]; !ok || !in || sc != w || !clear {
			t.Errorf("id %s (%s) answers %q, scope %q", o.OptionId, o.Kind, v, sc)
		}
	}
	if _, ok := permAnswer(&proto.Ask{Options: opts}, "1"); ok {
		t.Error("id 1 (project) is not offered")
	}
	// Any other question keeps an option per answer.
	if r := permissionRequest("s1", &proto.Ask{Options: []string{"x", "y"}}); len(r.Options) != 2 || r.Options[1].OptionId != "1" {
		t.Errorf("other question %+v", r.Options)
	}
}

// An editor without forms: allow always is global, and says so.
func TestPermission_AlwaysIsGlobalWithoutForms(t *testing.T) {
	r := newRig(t)
	q := askAllow(t, r, "2")
	if o := q.Options[1]; o.Kind != sdk.PermissionOptionKindAllowAlways || !strings.Contains(o.Name, "every project") {
		t.Fatalf("allow always %+v", o)
	}
	if a := answerSent(t, r); a.Value != "yes, everywhere" || a.AskID != "a1" {
		t.Fatalf("answer %+v", a)
	}
}

// With forms the question after a yes has no scope field (the allow form
// picked it); the narrowest choice is its default, and a cancel opens it:
// the person said yes to it.
func TestFollowupForm(t *testing.T) {
	for name, c := range map[string]struct {
		elicit func(sdk.CreateElicitationRequest) sdk.CreateElicitationResponse
		want   string
	}{
		"typed in the select": {accept(map[string]sdk.ElicitationContentValue{fieldAnswer: strVal("/Users/me/src")}), "/Users/me/src"},
		"cancel": {func(sdk.CreateElicitationRequest) sdk.CreateElicitationResponse {
			return sdk.CreateElicitationResponse{Cancel: &sdk.CreateElicitationCancel{Action: "cancel"}}
		}, "just this file: /r/f.go"},
		"decline": {func(sdk.CreateElicitationRequest) sdk.CreateElicitationResponse {
			return sdk.CreateElicitationResponse{Decline: &sdk.CreateElicitationDecline{Action: "decline"}}
		}, "just this file: /r/f.go"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRigCaps(t, formCaps)
			r.ed.elicited = make(chan sdk.CreateElicitationRequest, 1)
			r.ed.elicit = accept(map[string]sdk.ElicitationContentValue{fieldAnswer: strVal("yes, this project")})
			askAllowForm(t, r)
			if a := answerSent(t, r); a.Value != "yes, for this project" {
				t.Fatalf("allow answer %+v", a)
			}
			r.ed.elicit = c.elicit
			file := "just this file: /r/f.go"
			expand := &proto.Ask{AskID: "a2", CallID: "c1", Question: "Expand access? …",
				Options: []string{file, "git root: /r/"}, Recommended: file}
			r.d.emit(&proto.Answered{AskID: "a1", Value: "yes, for this project"}, expand)
			var f sdk.CreateElicitationRequest
			select {
			case f = <-r.ed.elicited:
			case <-testwait.After(t):
				t.Fatal("no expand form")
			}
			props := f.Form.RequestedSchema.Properties
			if _, ok := props["scope"]; ok || props[fieldAnswer].String == nil || *props[fieldAnswer].String.Default != file {
				t.Fatalf("expand schema %+v", f.Form.RequestedSchema)
			}
			if a := answerSent(t, r); a.Value != c.want || a.AskID != "a2" {
				t.Fatalf("expand answer %+v", a)
			}
		})
	}
}

// An editor without forms: a no is sent as it is.
func TestPermission_DenyWithoutForms(t *testing.T) {
	r := newRig(t)
	askAllow(t, r, "3")
	if a := answerSent(t, r); a.Value != "no" || a.AskID != "a1" {
		t.Fatalf("answer %+v", a)
	}
}

// The question answered elsewhere while the allow form is up withdraws the
// form, and the bridge sends no answer of its own.
func TestAllowForm_Withdrawn(t *testing.T) {
	r := newRigCaps(t, formCaps)
	r.ed.elicited = make(chan sdk.CreateElicitationRequest, 1)
	r.ed.withdrawn = make(chan struct{})
	askAllowForm(t, r)
	r.d.emit(&proto.Answered{AskID: "a1", Value: "no"})
	select {
	case <-r.ed.withdrawn:
	case <-testwait.After(t):
		t.Fatal("the allow form was not withdrawn")
	}
	select {
	case c := <-r.d.cmds:
		t.Fatalf("sent %s %+v after the answer elsewhere", c.Type, c.Payload)
	case <-time.After(200 * time.Millisecond): // testlint:timer a window: nothing happens within it
	}
}
