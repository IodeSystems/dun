package acp

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/iodesystems/dun/proto"

	"github.com/iodesystems/dun/internal/testwait"
)

// The one choice list (docs/acp.md "The choice list"): the keys the desk
// reads in _meta.dun, and the skip both ways.

type choiceMeta struct {
	Options []struct {
		Value       string `json:"value"`
		Detail      string `json:"detail"`
		Recommended bool   `json:"recommended"`
	} `json:"options"`
	FreeText       *bool  `json:"freeText"`
	Skip           bool   `json:"skip"`
	Multi          bool   `json:"multi"`
	Index          int    `json:"index"`
	Total          *int   `json:"total"`
	Deadline       string `json:"deadline"`
	TimeoutSeconds *int   `json:"timeoutSeconds"`
}

func choiceMetaOf(t *testing.T, r sdk.CreateElicitationRequest) choiceMeta {
	t.Helper()
	var m choiceMeta
	if err := json.Unmarshal(r.Form.Meta["dun"], &m); err != nil {
		t.Fatalf("_meta.dun: %v (%s)", err, r.Form.Meta["dun"])
	}
	return m
}

// Each option's detail and the recommended one, in order; free text and
// the skip offered; the details also in the field's description for an
// editor that shows only the schema, whose enum is unchanged.
func TestChoiceMeta_Options(t *testing.T) {
	a := &proto.Ask{AskID: "a", Question: "Which db?", Options: []string{"SQLite", "Postgres"}, Details: []string{"one file", ""},
		Recommended: "SQLite", RecommendedAll: []string{"SQLite"}, Skip: true}
	r := elicitRequest("s1", a, 2)
	m := choiceMetaOf(t, r)
	if len(m.Options) != 2 || m.Options[0].Value != "SQLite" || m.Options[0].Detail != "one file" || !m.Options[0].Recommended ||
		m.Options[1].Value != "Postgres" || m.Options[1].Detail != "" || m.Options[1].Recommended {
		t.Errorf("options %+v", m.Options)
	}
	if m.FreeText == nil || !*m.FreeText || !m.Skip || m.Multi || m.Index != 2 || m.Total != nil {
		t.Errorf("meta %+v", m)
	}
	f := r.Form.RequestedSchema.Properties[fieldAnswer].String
	if f == nil || !slices.Equal(f.Enum, a.Options) || f.Description == nil || *f.Description != "SQLite: one file" {
		t.Errorf("answer field %+v", f)
	}
	if _, ok := r.Form.RequestedSchema.Properties[fieldOther]; !ok {
		t.Error("no other field")
	}
}

// A closed set (--closed): freeText false and no other field; multi says
// so (the client keeps its Send button).
func TestChoiceMeta_ClosedAndMulti(t *testing.T) {
	m := choiceMetaOf(t, elicitRequest("s1", &proto.Ask{AskID: "a", Question: "Ship?", Options: []string{"yes", "no"}, NoCustom: true, Skip: true}, 1))
	if m.FreeText == nil || *m.FreeText {
		t.Errorf("closed: %+v", m)
	}
	m = choiceMetaOf(t, elicitRequest("s1", &proto.Ask{AskID: "a", Question: "Which?", Options: []string{"a", "b"}, Multi: true}, 1))
	if !m.Multi || m.Skip {
		t.Errorf("multi: %+v", m)
	}
}

// A timeout: the deadline and the seconds left, for a countdown.
func TestChoiceMeta_Timeout(t *testing.T) {
	dl := time.Now().Add(5 * time.Minute).UTC().Truncate(time.Second)
	m := choiceMetaOf(t, elicitRequest("s1", &proto.Ask{AskID: "a", Question: "q", Options: []string{"a", "b"}, Deadline: dl.Format(time.RFC3339)}, 1))
	if m.Deadline == "" || m.TimeoutSeconds == nil || *m.TimeoutSeconds < 280 || *m.TimeoutSeconds > 300 {
		t.Errorf("meta %+v", m)
	}
}

// decline of a question that takes a skip is the skip: the answer says
// skip, not the question's "no".
func TestElicitDecline_Skip(t *testing.T) {
	r := newRigCaps(t, formCaps)
	r.ed.elicit = func(sdk.CreateElicitationRequest) sdk.CreateElicitationResponse {
		return sdk.CreateElicitationResponse{Decline: &sdk.CreateElicitationDecline{Action: "decline"}}
	}
	askVia(t, r, &proto.Ask{AskID: "a1", CallID: "c1", Question: "Ship?", Options: []string{"yes", "no"}, Skip: true})
	if a := answerSent(t, r); !a.Skip || a.Value != "" || a.AskID != "a1" {
		t.Fatalf("answer %+v", a)
	}
}

// An editor without forms: Skip is the request's last option, a kind of
// its own beside a "no"; picking it sends the skip.
func TestPermission_Skip(t *testing.T) {
	a := &proto.Ask{AskID: "a1", Question: "Ship?", Options: []string{"yes", "no"}, Skip: true}
	opts := permOptions(a)
	last := opts[len(opts)-1]
	if len(opts) != 3 || last.OptionId != skipOptionID || last.Name != "Skip" || last.Kind != sdk.PermissionOptionKindRejectAlways {
		t.Fatalf("options %+v", opts)
	}
	if o := permOptions(&proto.Ask{Options: []string{"a", "b"}, Skip: true}); o[2].Kind != sdk.PermissionOptionKindRejectOnce {
		t.Errorf("skip kind with no no: %+v", o[2])
	}
	if o := permOptions(&proto.Ask{Options: []string{"a", "b"}}); len(o) != 2 {
		t.Errorf("no skip asked, offered: %+v", o)
	}

	r := newRig(t)
	r.ed.asked = make(chan sdk.RequestPermissionRequest, 1)
	r.ed.perm = func(sdk.RequestPermissionRequest) sdk.RequestPermissionResponse {
		return sdk.RequestPermissionResponse{Outcome: sdk.NewRequestPermissionOutcomeSelected(skipOptionID)}
	}
	sid := r.newSession()
	r.prompt(sid, "go")
	r.d.next()
	r.d.emit(&proto.UserEcho{ID: "m1", Content: "go"}, &proto.Turn{Kind: "user"}, a, &proto.TurnState{Phase: proto.PhaseWaitingAnswer, Ask: a})
	select {
	case q := <-r.ed.asked:
		if !strings.EqualFold(q.Options[len(q.Options)-1].Name, "skip") {
			t.Fatalf("request %+v", q)
		}
	case <-testwait.After(t):
		t.Fatal("no session/request_permission")
	}
	if got := answerSent(t, r); !got.Skip || got.AskID != "a1" {
		t.Fatalf("answer %+v", got)
	}
}

// The briefing and the owner ride in _meta.dun as they are (proto.Brief,
// proto.AskOwner): the desk's queue reads them there.
func TestChoiceMeta_Brief(t *testing.T) {
	a := &proto.Ask{AskID: "a", Question: "Which db?", Options: []string{"SQLite", "Postgres"}, Recommended: "SQLite", RecommendedAll: []string{"SQLite"},
		Brief: &proto.Brief{TLDR: "the cache needs a store", Options: []proto.BriefOption{{Label: "SQLite", Pros: "one file", Cons: "one writer", Risks: "none"}}, Why: "w", Files: []string{"a.go"}},
		Owner: &proto.AskOwner{Session: "o1", Step: "1", Parent: "m1", ParentStep: "4"}}
	var m struct {
		Brief *proto.Brief    `json:"brief"`
		Owner *proto.AskOwner `json:"owner"`
	}
	if err := json.Unmarshal(elicitRequest("s1", a, 1).Form.Meta["dun"], &m); err != nil {
		t.Fatal(err)
	}
	if m.Brief == nil || m.Brief.TLDR != a.Brief.TLDR || m.Brief.Options[0].Pros != "one file" || m.Owner == nil || m.Owner.ParentStep != "4" {
		t.Fatalf("%+v %+v", m.Brief, m.Owner)
	}
	if b, _ := json.Marshal(elicitRequest("s1", &proto.Ask{AskID: "b", Question: "q", Options: []string{"x", "y"}}, 1).Form.Meta["dun"]); strings.Contains(string(b), "brief") {
		t.Fatalf("no brief, none sent: %s", b)
	}
}
