package acpgw

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/iodesystems/dun/proto"
)

// GET /plans lists the decisions made for the person (F13), each with
// its session as the desk opens it.
func TestPlans_ListsDecisions(t *testing.T) {
	t.Parallel()
	s, hs := tasksServer(t, 3)
	d := dial(t, hs)
	d.init()
	sid := d.newSessionIn(t.TempDir())
	kept, err := s.tasks.asks.Decide("", proto.Decision{Session: "fake:" + sid, Question: "Which date format?", Choice: "ISO 8601",
		Why: "the importer parses ISO", Source: proto.DecisionAgent})
	if err != nil {
		t.Fatal(err)
	}
	_, l := call(t, hs, "GET", "/plans", nil)
	b, _ := json.Marshal(l)
	var got struct {
		Decisions []decisionRow `json:"decisions"`
	}
	_ = json.Unmarshal(b, &got)
	if len(got.Decisions) != 1 || got.Decisions[0].ID != kept.ID || got.Decisions[0].Choice != "ISO 8601" || got.Decisions[0].SessionID == "" {
		t.Fatalf("/plans: %s", b)
	}
}

// The mutation reverseDecision: the person's words go to the gateway's
// deciding session as a prompt naming the decision, and the record is
// marked reversed; no words, an unknown id and a second reversal are
// refused.
func TestPlans_ReverseADecision(t *testing.T) {
	t.Parallel()
	s, hs := tasksServer(t, 3)
	d := dial(t, hs)
	d.init()
	sid := d.newSessionIn(t.TempDir())
	kept, _ := s.tasks.asks.Decide("", proto.Decision{Session: "fake:" + sid, Question: "Which date format?", Choice: "ISO 8601", Source: proto.DecisionAgent})
	reverse := `mutation($b: dun_DecisionReverseInput!) { dun { v1 { reverseDecision(body: $b) { sent } } } }`
	do := func(id, words string) (string, int) {
		raw, msg, code := op(t, hs, reverse, map[string]any{"b": map[string]any{"id": id, "words": words}}, "reverseDecision")
		var r struct{ Sent string }
		_ = json.Unmarshal(raw, &r)
		return r.Sent + msg, code
	}
	if _, c := do(kept.ID, " "); c != http.StatusBadRequest {
		t.Fatalf("no words: %d", c)
	}
	if _, c := do("pagd99", "US dates"); c == http.StatusOK {
		t.Fatalf("an unknown decision: %d", c)
	}
	if sent, c := do(kept.ID, "use US dates"); c != http.StatusOK || !strings.Contains(sent, "reverses decision "+kept.ID) {
		t.Fatalf("reverse: %d %s", c, sent)
	}
	if got, _ := s.tasks.asks.Decision("", kept.ID); got.Reversed == nil || got.Reversed.Words != "use US dates" {
		t.Fatalf("the record: %+v", got)
	}
	if _, c := do(kept.ID, "again"); c == http.StatusOK {
		t.Fatalf("a second reversal: %d", c)
	}
}
