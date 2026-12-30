package acpgw

import (
	"encoding/json"
	"testing"

	"github.com/iodesystems/dun/proto"
)

// GET /plans lists the decisions made for the person (F13), each with
// its session as the desk opens it.
func TestPlans_ListsDecisions(t *testing.T) {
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
