package acp

import (
	"slices"
	"strings"
	"testing"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/iodesystems/dun/proto"

	"github.com/iodesystems/dun/internal/testwait"
)

// dunctlAsk is a session's `dunctl ask`: a bash (exec) call c1 and
// the question it asks, on that call.
func dunctlAsk(multi bool) (*proto.ToolCall, *proto.Ask) {
	cmd := `dunctl ask "Which db?" --option Postgres --pros p --cons c --risks none --option SQLite --pros p --cons c --risks none --recommend SQLite --tldr t --why w --file f.go`
	tc := &proto.ToolCall{CallID: "c1", Tool: "exec", Args: map[string]any{"command": cmd}}
	a := &proto.Ask{AskID: "a1", CallID: "c1", Question: "Which db?", Options: []string{"Postgres", "SQLite"},
		Recommended: "SQLite", RecommendedAll: []string{"SQLite"}, Multi: multi}
	return tc, a
}

// One answer: session/request_permission on the bash call, an option per
// answer; the pick is sent as the answer to that ask id.
func TestDunctlAsk_Permission(t *testing.T) {
	r := newRig(t)
	r.ed.asked = make(chan sdk.RequestPermissionRequest, 1)
	r.ed.perm = func(sdk.RequestPermissionRequest) sdk.RequestPermissionResponse {
		return sdk.RequestPermissionResponse{Outcome: sdk.NewRequestPermissionOutcomeSelected("1")}
	}
	sid := r.newSession()
	ch := r.prompt(sid, "go")
	r.d.next()
	tc, ask := dunctlAsk(false)
	r.d.emit(&proto.UserEcho{ID: "m1", Content: "go"}, &proto.Turn{Kind: "user"}, tc,
		ask, &proto.TurnState{Phase: proto.PhaseWaitingAnswer, Ask: ask})
	var q sdk.RequestPermissionRequest
	select {
	case q = <-r.ed.asked:
	case <-testwait.After(t):
		t.Fatal("no session/request_permission")
	}
	var names []string
	for _, o := range q.Options {
		names = append(names, o.Name)
	}
	if q.ToolCall.ToolCallId != "c1" || !slices.Equal(names, []string{"Postgres", "SQLite"}) {
		t.Fatalf("request %+v", q)
	}
	if a := answerSent(t, r); a.Value != "SQLite" || a.AskID != "a1" {
		t.Fatalf("answer %+v", a)
	}
	r.d.emit(&proto.Answered{AskID: "a1", Value: "SQLite"}, &proto.ToolResult{CallID: "c1", Tool: "exec", Result: "SQLite\n"}, &proto.Done{})
	if res := waitPrompt(t, ch); res.stop != sdk.StopReasonEndTurn {
		t.Fatalf("prompt: %+v", res)
	}
}

// An editor with forms: the elicitation form on the bash call, the
// recommended option its default; --multi is an array of the options.
func TestDunctlAsk_Elicitation(t *testing.T) {
	for _, multi := range []bool{false, true} {
		r := newRigCaps(t, formCaps)
		var content map[string]sdk.ElicitationContentValue
		if multi {
			picked := sdk.ElicitationContentValueStringArray{"Postgres", "SQLite"}
			content = map[string]sdk.ElicitationContentValue{fieldAnswer: {StringArray: &picked}}
		} else {
			content = map[string]sdk.ElicitationContentValue{fieldAnswer: strVal("Postgres")}
		}
		r.ed.elicit = accept(content)
		tc, ask := dunctlAsk(multi)
		r.ed.elicited = make(chan sdk.CreateElicitationRequest, 1)
		sid := r.newSession()
		r.prompt(sid, "go")
		r.d.next()
		r.d.emit(&proto.UserEcho{ID: "m1", Content: "go"}, &proto.Turn{Kind: "user"}, tc,
			ask, &proto.TurnState{Phase: proto.PhaseWaitingAnswer, Ask: ask})
		var q sdk.CreateElicitationRequest
		select {
		case q = <-r.ed.elicited:
		case <-testwait.After(t):
			t.Fatal("no elicitation/create")
		}
		f := q.Form
		if f == nil || f.Message != "Which db?" || f.Session == nil || f.Session.ToolCallId == nil || *f.Session.ToolCallId != "c1" {
			t.Fatalf("multi=%v form %+v", multi, f)
		}
		want := "Postgres"
		if multi {
			want = "Postgres, SQLite"
			if arr := f.RequestedSchema.Properties[fieldAnswer].Array; arr == nil || !slices.Equal(arr.Default, []string{"SQLite"}) {
				t.Fatalf("array field %+v", arr)
			}
		} else if s := f.RequestedSchema.Properties[fieldAnswer].String; s == nil || s.Default == nil || *s.Default != "SQLite" {
			t.Fatalf("select field %+v", s)
		}
		if a := answerSent(t, r); a.Value != want || a.AskID != "a1" {
			t.Fatalf("multi=%v answer %+v", multi, a)
		}
	}
}

// Carl's dunctl ask (2026-12-17; harness TestAsk_CarlsCall): options with
// commas, a detail each, one recommended. The form has the options as
// they are, the recommended one its default, the details in _meta and in
// the field's description; the pick goes back whole, comma and all.
func TestDunctlAsk_CarlsCall(t *testing.T) {
	r := newRigCaps(t, formCaps)
	opts := []string{"samapi, tileapi and chromeapi", "samapi only"}
	r.ed.elicit = accept(map[string]sdk.ElicitationContentValue{fieldAnswer: strVal(opts[0])})
	r.ed.elicited = make(chan sdk.CreateElicitationRequest, 1)
	q := "Which repos should get a Makefile and bin/doctor so an Ubuntu Docker image with Go installed can bring them up?"
	ask := &proto.Ask{AskID: "a1", CallID: "c1", Question: q, Options: opts, Recommended: opts[0], RecommendedAll: opts[:1], Skip: true,
		Details: []string{"pros: all three get make doctor / make dev; cons: three repos to write and verify; risk: none.",
			"pros: smallest change; cons: tileapi and chromeapi stay without a Makefile."}}
	tc := &proto.ToolCall{CallID: "c1", Tool: "ask_user", Args: map[string]any{"question": q, "options": opts}}
	sid := r.newSession()
	r.prompt(sid, "go")
	r.d.next()
	r.d.emit(&proto.UserEcho{ID: "m1", Content: "go"}, &proto.Turn{Kind: "user"}, tc,
		ask, &proto.TurnState{Phase: proto.PhaseWaitingAnswer, Ask: ask})
	var got sdk.CreateElicitationRequest
	select {
	case got = <-r.ed.elicited:
	case <-testwait.After(t):
		t.Fatal("no elicitation/create")
	}
	s := got.Form.RequestedSchema.Properties[fieldAnswer].String
	if s == nil || !slices.Equal(s.Enum, opts) || s.Default == nil || *s.Default != opts[0] ||
		s.Description == nil || !strings.Contains(*s.Description, "samapi only: pros: smallest change;") {
		t.Fatalf("field %+v", s)
	}
	if a := answerSent(t, r); a.Value != opts[0] || a.AskID != "a1" {
		t.Fatalf("answer %+v", a)
	}
}
