package proto

import (
	"encoding/json"
	"strings"
	"testing"
)

// A record of a type or kind this build does not know decodes, is kept
// whole, and is sent on as it came: a newer host's records pass through an
// older reader (docs/model.md "Unknown kinds").
func TestModelUnknownKindRoundTrips(t *testing.T) {
	in := `{"id":"x1","type":"artifact","kind":"mockup","version":3,` +
		`"owner":{"kind":"agent","id":"s1"},"by":{"kind":"person","id":"you"},"at":"2026-12-23T10:00:00Z",` +
		`"body":{"title":"Login screen","frames":[{"w":390,"h":844}],"future":{"nested":true}}}`
	var r Record
	if err := json.Unmarshal([]byte(in), &r); err != nil {
		t.Fatal(err)
	}
	if r.Known() {
		t.Fatal("a mockup artifact is not a kind this build knows")
	}
	ev := NewEvent(&ModelReply{Schema: ModelSchema, Epoch: "e", Seq: 7, Snapshot: true, Records: []Record{r}})
	b, err := json.Marshal(ev)
	if err != nil {
		t.Fatal(err)
	}
	var back Event
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	rep, ok := back.Payload.(*ModelReply)
	if !ok {
		t.Fatalf("payload %T, want *ModelReply", back.Payload)
	}
	got, _ := json.Marshal(rep.Records[0])
	want, _ := json.Marshal(r)
	if string(got) != string(want) {
		t.Fatalf("round trip changed it:\n got %s\nwant %s", got, want)
	}
	if !strings.Contains(string(got), `"future":{"nested":true}`) {
		t.Fatalf("the unknown body's fields were lost: %s", got)
	}
	// An unknown type, too.
	var u Record
	if err := json.Unmarshal([]byte(`{"id":"r","type":"room","version":1,"owner":{"kind":"person","id":"you"},"by":{"kind":"person","id":"you"},"at":"2026-12-23T10:00:00Z","body":{"x":1}}`), &u); err != nil || u.Known() || string(u.Body) != `{"x":1}` {
		t.Fatalf("an unknown type: %+v %v", u, err)
	}
}

// A question's body is one of options, fields or calls, with its answers in
// order; owner and by are principals.
func TestModelQuestionShape(t *testing.T) {
	q := Question{Title: "Cookie scope", Size: SizeDirection, State: QAnswered, Asking: MessageRef{Chat: "s1", Message: "m4"},
		Options: []QOption{{Label: "per host", Pros: []string{"simple"}, Cons: []string{"two logins"}, Risks: []string{"none known"}, Confidence: "high", Impact: "drops step 3"}},
		Answers: []QAnswer{{Answer: "per host", By: PersonPrincipal(PersonYou)}, {Answer: "per domain", By: PersonPrincipal(PersonYou), Note: "reversed"}}}
	r := Record{ID: "q:1", Type: RecArtifact, Kind: ArtQuestion, Version: 2, Owner: AgentPrincipal("s1"), By: PersonPrincipal(PersonYou), Body: RecordBody(q)}
	b, _ := json.Marshal(r)
	var back Record
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	got, err := back.Question()
	if err != nil || !back.Known() {
		t.Fatal(err)
	}
	if got.Size != SizeDirection || len(got.Answers) != 2 || got.Answers[1].Answer != "per domain" || got.Options[0].Confidence != "high" {
		t.Fatalf("%+v", got)
	}
	if !back.Owner.IsPerson() && back.Owner.Kind != PrincipalAgent {
		t.Fatalf("owner %+v", back.Owner)
	}
	if GlobalID("laptop", r.ID) != "laptop/q:1" {
		t.Fatal(GlobalID("laptop", r.ID))
	}
}

// A record's state is new beside old: a record pending, failed or loading
// round-trips with what was asked; a state this build does not know
// decodes and reads as settled (drawn as confirmed); a record with none is
// settled and sends no state at all, so an older reader sees what it did.
func TestModelRecordStates(t *testing.T) {
	r := Record{ID: "q:a1", Type: RecArtifact, Kind: ArtQuestion, Version: 2, Owner: AgentPrincipal("s1"), State: RecFailed,
		Pending: &Pending{Kind: PendAnswer, What: "approve", By: PersonPrincipal(PersonYou), Op: json.RawMessage(`{"id":"a1","choice":"approve"}`), Error: "the step is gone"}}
	b, _ := json.Marshal(r)
	var back Record
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	if back.Settled() || back.State != RecFailed || back.Pending == nil || back.Pending.Error != "the step is gone" || string(back.Pending.Op) != `{"id":"a1","choice":"approve"}` {
		t.Fatalf("%s → %+v", b, back)
	}
	var u Record
	if err := json.Unmarshal([]byte(`{"id":"c","type":"chat","version":1,"owner":{"kind":"person","id":"you"},"by":{"kind":"person","id":"you"},"at":"2026-12-23T10:00:00Z","state":"frozen","pending":{"kind":"thaw","by":{"kind":"person","id":"you"},"at":"2026-12-23T10:00:00Z"}}`), &u); err != nil {
		t.Fatal(err)
	}
	if !u.Settled() || !u.Known() {
		t.Fatalf("an unknown state reads as settled: %+v", u)
	}
	plain, _ := json.Marshal(Record{ID: "c", Type: RecChat, Version: 1})
	if strings.Contains(string(plain), "state") || strings.Contains(string(plain), "pending") {
		t.Fatalf("a settled record sends no state: %s", plain)
	}
}
