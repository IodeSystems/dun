package acp

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/iodesystems/dun/internal/fileperm"
	"github.com/iodesystems/dun/proto"

	"github.com/iodesystems/dun/internal/testwait"
)

// The ask contract (docs/dun-acp.md "The ask contract"): one test per row
// of its matrix, on the form dun sends.

type dunMeta struct {
	Agent       string   `json:"agent"`
	Question    string   `json:"question"`
	Seq         int      `json:"seq"`
	Recommended []string `json:"recommended"`
	Deadline    string   `json:"deadline"`
	OnTimeout   string   `json:"onTimeout"`
}

func metaOf(t *testing.T, r sdk.CreateElicitationRequest) dunMeta {
	t.Helper()
	var m dunMeta
	if err := json.Unmarshal(r.Form.Meta["dun"], &m); err != nil {
		t.Fatalf("_meta.dun: %v (%s)", err, r.Form.Meta["dun"])
	}
	return m
}

// 1. One answer, one recommended: an enum of the bare options, the
// recommended one the default, named in _meta and in the field's title.
func TestAskContract_SingleRecommended(t *testing.T) {
	r := elicitRequest("s1", &proto.Ask{AskID: "a", Question: "Single choice", Options: []string{"A", "B"}, Recommended: "A", RecommendedAll: []string{"A"}}, 1)
	f := r.Form.RequestedSchema.Properties[fieldAnswer].String
	if f == nil || !slices.Equal(f.Enum, []string{"A", "B"}) || f.Default == nil || *f.Default != "A" {
		t.Fatalf("answer %+v", f)
	}
	if *f.Title != "Choose one (recommended: A)" {
		t.Errorf("title %q", *f.Title)
	}
	if m := metaOf(t, r); !slices.Equal(m.Recommended, []string{"A"}) || m.Agent != "dun" || m.Question != "Single choice" || m.Seq != 1 {
		t.Errorf("meta %+v", m)
	}
	if r.Form.Message != "Single choice" {
		t.Errorf("message %q", r.Form.Message)
	}
}

// 2. No recommendation: none marked, no default.
func TestAskContract_NoRecommendation(t *testing.T) {
	r := elicitRequest("s1", &proto.Ask{AskID: "a", Question: "q", Options: []string{"A", "B"}}, 1)
	f := r.Form.RequestedSchema.Properties[fieldAnswer].String
	if f.Default != nil || *f.Title != "Choose one" {
		t.Fatalf("answer %+v", f)
	}
	if m := metaOf(t, r); len(m.Recommended) != 0 {
		t.Errorf("meta %+v", m)
	}
}

// 3. Several answers, several recommended: an array of the enum, the
// recommended ones its default and in _meta; the picks go to dun joined
// ", " (the harness splits them one per line for the model).
func TestAskContract_MultiRecommended(t *testing.T) {
	a := &proto.Ask{AskID: "a", Question: "Multi-recommend test", Options: []string{"Red", "Green", "Blue"}, Multi: true,
		Recommended: "Green", RecommendedAll: []string{"Green", "Blue"}}
	r := elicitRequest("s1", a, 1)
	arr := r.Form.RequestedSchema.Properties[fieldAnswer].Array
	if arr == nil || !slices.Equal(arr.Items.String.Enum, []string{"Red", "Green", "Blue"}) || !slices.Equal(arr.Default, []string{"Green", "Blue"}) {
		t.Fatalf("answer %+v", arr)
	}
	if *arr.Title != "Choose one or more (recommended: Green, Blue)" {
		t.Errorf("title %q", *arr.Title)
	}
	if m := metaOf(t, r); !slices.Equal(m.Recommended, []string{"Green", "Blue"}) {
		t.Errorf("meta %+v", m)
	}
	picked := sdk.ElicitationContentValueStringArray{"Red", "Blue"}
	if v := elicitAnswer(a, map[string]sdk.ElicitationContentValue{fieldAnswer: {StringArray: &picked}}); v != "Red, Blue" {
		t.Errorf("answer %q", v)
	}
}

// 4 and 5. Every question with options takes the person's words: the
// custom-answer field (Air's _meta), and typed words win over the pick.
func TestAskContract_TypedWords(t *testing.T) {
	for _, multi := range []bool{false, true} {
		a := &proto.Ask{AskID: "a", Question: "q", Options: []string{"A", "B"}, Multi: multi, Recommended: "A"}
		r := elicitRequest("s1", a, 1)
		o := r.Form.RequestedSchema.Properties[fieldOther].String
		if o == nil || string(o.Meta["_askUserQuestionCustomAnswer"]) != "true" {
			t.Fatalf("multi=%v other %+v", multi, o)
		}
		content := map[string]sdk.ElicitationContentValue{fieldOther: strVal("neither")}
		if !multi {
			content[fieldAnswer] = strVal("A")
		}
		want := "neither"
		if v := elicitAnswer(a, content); v != want {
			t.Errorf("multi=%v answer %q", multi, v)
		}
	}
}

// 6. A timeout: the deadline and what follows it, in _meta and the
// message.
func TestAskContract_Deadline(t *testing.T) {
	dl := time.Now().Add(2 * time.Minute).UTC().Truncate(time.Second)
	a := &proto.Ask{AskID: "a", Question: "Quick?", Options: []string{"A", "B"}, Deadline: dl.Format(time.RFC3339)}
	r := elicitRequest("s1", a, 1)
	m := metaOf(t, r)
	if m.Deadline != a.Deadline || m.OnTimeout != askOnTimeout || m.Question != "Quick?" {
		t.Fatalf("meta %+v", m)
	}
	want := "Quick?\n\nAnswer within "
	if !strings.HasPrefix(r.Form.Message, want) || !strings.Contains(r.Form.Message, "(by "+dl.Format("15:04 UTC")+"); after that the question closes and dun decides without your answer.") {
		t.Fatalf("message %q", r.Form.Message)
	}
	if got := askMessage(a, 1, dl.Add(-90*time.Second)); !strings.Contains(got, "within 1m30s ") {
		t.Errorf("message %q", got)
	}
	for d, want := range map[time.Duration]string{2 * time.Minute: "2m", 30 * time.Second: "30s", time.Hour: "1h", 65 * time.Minute: "1h5m"} {
		if got := shortDuration(d); got != want {
			t.Errorf("shortDuration(%s) = %q, want %q", d, got, want)
		}
	}
}

// 7. The second question of a prompt says so; a new prompt counts from 1.
func TestAskContract_Sequence(t *testing.T) {
	r := newRigCaps(t, formCaps)
	r.ed.elicit = accept(map[string]sdk.ElicitationContentValue{fieldAnswer: strVal("x")})
	q := askVia(t, r, &proto.Ask{AskID: "a1", Question: "first?", Options: []string{"x", "y"}})
	if m := metaOf(t, q); m.Seq != 1 || q.Form.Message != "first?" {
		t.Fatalf("first: %+v %q", m, q.Form.Message)
	}
	answerSent(t, r)
	a2 := &proto.Ask{AskID: "a2", Question: "second?", Options: []string{"x", "y"}}
	r.d.emit(&proto.Answered{AskID: "a1", Value: "x"}, a2, &proto.TurnState{Phase: proto.PhaseWaitingAnswer, Ask: a2})
	select {
	case q2 := <-r.ed.elicited:
		if m := metaOf(t, q2); m.Seq != 2 || m.Question != "second?" || q2.Form.Message != "Question 2: second?" {
			t.Fatalf("second: %+v %q", m, q2.Form.Message)
		}
	case <-testwait.After(t):
		t.Fatal("no second elicitation/create")
	}
}

// 8. Who asks: always the root session's dun (a sub-agent's dunctl ask
// goes to its parent, never to the person).
func TestAskContract_Asker(t *testing.T) {
	r := elicitRequest("s1", &proto.Ask{AskID: "a", Question: "q"}, 3)
	if m := metaOf(t, r); m.Agent != "dun" || m.Seq != 3 {
		t.Fatalf("meta %+v", m)
	}
	// The file-access form carries it too.
	allow, _ := fileperm.AllowOptions()
	r = elicitRequest("s1", &proto.Ask{AskID: "a", Question: "read ~/x?", Options: allow}, 1)
	if m := metaOf(t, r); m.Agent != "dun" {
		t.Fatalf("allow form meta %+v", m)
	}
}
