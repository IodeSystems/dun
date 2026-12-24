package plansvc

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/taskgraph"

	"github.com/iodesystems/dun/proto"
)

// A proposal's chat's reading of the person's words is kept on its record,
// citing their message: approved is their answer through the one answer
// path, the step done and the decision saying approved with the reading;
// revised is kept on the open proposal; withdrawn only once it is
// withdrawn. A reading of something else, or with no words, is refused.
func TestInterpret_KeptOnTheRecordCitingTheMessage(t *testing.T) {
	st := DirState(t.TempDir())
	asks := OpenAsks(st, "")
	asks.PrincipalOf = func(string) string { return "alice" }
	s := &Service{Store: &MapStore{}, Asks: asks}
	ctx := context.Background()
	got, err := s.Propose(ctx, "p", "p", post("Friday: shipped it."))
	if err != nil {
		t.Fatal(err)
	}
	to := AnswerTo{Writer: writerFunc(func(session string, c ...proto.Command) error {
		var ctl proto.PlanAnswerCtl
		if err := json.Unmarshal([]byte(c[0].Payload.(*proto.ControlCmd).Action), &ctl); err != nil {
			return err
		}
		_, err := s.AnswerCtl(ctx, session, ctl)
		return err
	})}
	read := func(as string) proto.Interpretation {
		return proto.Interpretation{As: as, Message: "m-7", Words: "go, post it", By: "agent #2"}
	}
	for _, bad := range []proto.Interpretation{{As: "approved", Message: "m-7"}, {As: "maybe", Message: "m-7", Words: "hm"}} {
		if _, err := asks.Interpret("alice", "p", got.ID, bad, to); err == nil {
			t.Fatalf("kept %+v", bad)
		}
	}
	if _, err := asks.Interpret("alice", "p", "1", read(proto.InterpretWithdrawn), to); err == nil || !strings.Contains(err.Error(), "withdraw it first") {
		t.Fatalf("withdrawn while pending: %v", err)
	}
	if _, err := asks.Interpret("alice", "other", got.ID, read(proto.InterpretApproved), to); err == nil {
		t.Fatal("another session's proposal approved")
	}
	if _, err := asks.Interpret("alice", "p", "1", read(proto.InterpretRevised), to); err != nil {
		t.Fatal(err)
	}
	if r, _ := asks.Get("alice", got.ID); len(r.Interpreted) != 1 || r.Interpreted[0].As != "revised" {
		t.Fatalf("open: %+v", r.Interpreted)
	}
	sent, err := asks.Interpret("alice", "p", "1", read(proto.InterpretApproved), to)
	if err != nil || !strings.Contains(sent, "step 1") {
		t.Fatalf("%q %v", sent, err)
	}
	if stt := asks.Status("p", got.ID, nil); stt.Status != proto.ProposalApproved || !strings.Contains(stt.Note, `"go, post it" (the person's message m-7)`) {
		t.Fatalf("status: %+v", stt)
	}
	d, _ := s.Store.Load(ctx, "p")
	if n := d.Graph.Get("1"); n.Status != taskgraph.Done {
		t.Fatalf("step: %s", n.Status)
	}
	again := OpenAsks(st, "") // kept across a restart
	again.mu.Lock()
	dec := again.decided
	again.mu.Unlock()
	if len(dec) != 1 || dec[0].Status != proto.ProposalApproved || len(dec[0].Interpreted) != 1 ||
		dec[0].Interpreted[0].Message != "m-7" || dec[0].Interpreted[0].As != "approved" || dec[0].Interpreted[0].At == "" {
		t.Fatalf("decided: %+v", dec)
	}
}

// Heard is the person's words as they sent them: a quote is found whole
// words, case and punctuation aside, in the session it was said to.
func TestHeard_WholeWordsOfThePersonsMessages(t *testing.T) {
	var h Heard
	h.Add("s1", "Looks good -- GO, ship it!")
	h.Add("s1", " ")
	for words, want := range map[string]bool{"go": true, "go ship it": true, "looks good": true, "Go,": true, "goo": false, "ship": true, "": false, "it go": false} {
		if got := h.Said("s1", words); got != want {
			t.Errorf("%q: %v", words, got)
		}
	}
	if h.Said("s2", "go") {
		t.Fatal("said to another session")
	}
	for range HeardMax {
		h.Add("s1", "something else")
	}
	if h.Said("s1", "ship it") {
		t.Fatal("kept past HeardMax")
	}
}
