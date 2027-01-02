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

// Heard written by Add is read back by OpenHeard over the same State,
// per session and trimmed to HeardMax; a missing or corrupt stored
// record, or no State, starts empty instead of failing.
func TestHeard_PersistsAcrossOpenHeard(t *testing.T) {
	st := DirState(t.TempDir())
	// A missing file starts empty.
	if h := OpenHeard(st); h.Said("s1", "go") {
		t.Fatal("nothing stored yet, yet Said")
	}
	h := OpenHeard(st)
	h.Add("s1", "Looks good -- GO, ship it!")
	h.Add("s1", " ")
	h.Add("s2", "meet at noon")
	again := OpenHeard(st)
	for words, want := range map[string]bool{"go": true, "go ship it": true, "looks good": true, "goo": false, "it go": false} {
		if got := again.Said("s1", words); got != want {
			t.Errorf("after reopen s1 %q: %v, want %v", words, got, want)
		}
	}
	if !again.Said("s2", "noon") || again.Said("s2", "go") || again.Said("s1", "noon") {
		t.Fatal("per-session answers changed across reopen")
	}
	// Only the last HeardMax per session survive a reopen.
	for range HeardMax {
		again.Add("s1", "something else")
	}
	if got := OpenHeard(st); got.Said("s1", "ship it") || !got.Said("s1", "something else") || !got.Said("s2", "noon") {
		t.Fatal("trim or other session lost across reopen")
	}
	// A corrupt file starts empty, and the record is usable again.
	if err := st.WriteState(HeardState, []byte("{not json")); err != nil {
		t.Fatal(err)
	}
	h = OpenHeard(st)
	if h.Said("s1", "something else") || h.Said("s2", "noon") {
		t.Fatal("corrupt stored heard state did not start empty")
	}
	if bad, err := st.ReadState(HeardState + ".bad"); err != nil || string(bad) != "{not json" {
		t.Fatalf("corrupt file not kept aside: %q %v", bad, err)
	}
	h.Add("s1", "ship it again")
	if again := OpenHeard(st); !again.Said("s1", "ship it again") {
		t.Fatal("Add after corrupt state did not persist")
	}
	// No State keeps the in-memory-only behaviour.
	var mem Heard
	mem.Add("s1", "go")
	if none := OpenHeard(nil); !mem.Said("s1", "go") || none.Said("s1", "go") {
		t.Fatal("nil State should be in-memory only")
	}
}

// A question's chat records the person's answer in words (Carl
// 2026-12-28): answered closes it through the one answer path, the line
// citing their words and message; an option they name is their choice; a
// draft their yes confirmed (Note) is the answer. No words, a proposal,
// or a document to approve is refused.
func TestInterpret_AnsweredAQuestionCitesTheWords(t *testing.T) {
	asks := OpenAsks(DirState(t.TempDir()), "")
	var lines []string
	to := AnswerTo{Writer: writerFunc(func(_ string, c ...proto.Command) error {
		var ctl proto.PlanAnswerCtl
		if err := json.Unmarshal([]byte(c[0].Payload.(*proto.ControlCmd).Action), &ctl); err != nil {
			return err
		}
		lines = append(lines, ctl.Line)
		return nil
	})}
	db := asks.Put("alice", proto.StepAsk{Session: "p", Step: "1", Kind: proto.AskChoose, Question: "Which db?", Options: []proto.StepAskOption{{Label: "SQLite"}, {Label: "Postgres"}}})
	name := asks.Put("alice", proto.StepAsk{Session: "p", Step: "2", Kind: proto.AskClarify, Question: "What is the cache called?"})
	doc := asks.Put("alice", proto.StepAsk{Session: "p", Step: "3", Kind: proto.AskApprove, Question: "Approve the spec?", Doc: "spec.md"})
	read := func(words, note string) proto.Interpretation {
		return proto.Interpretation{As: proto.InterpretAnswered, Message: "m-3", Words: words, Note: note, By: "agent #2"}
	}
	if _, err := asks.Interpret("alice", "p", db.ID, read("", ""), to); err == nil {
		t.Fatal("an answer with no words")
	}
	if _, err := asks.Interpret("alice", "p", doc.ID, read("yes", ""), to); err == nil || !strings.Contains(err.Error(), "on its card") {
		t.Fatalf("a document approved in words: %v", err)
	}
	if _, err := asks.Interpret("alice", "other", db.ID, read("sqlite", ""), to); err == nil {
		t.Fatal("another session's question answered")
	}
	if _, err := asks.Interpret("alice", "p", "1", read("sqlite", ""), to); err != nil {
		t.Fatal(err)
	}
	if _, err := asks.Interpret("alice", "p", name.ID, read("yes", "blobcache"), to); err != nil {
		t.Fatal(err)
	}
	want := []string{`you chose "SQLite" (in words, read by its chat: "sqlite", the person's message m-3)`,
		`you answered: blobcache (in words, read by its chat: "yes", the person's message m-3)`}
	if len(lines) != 2 || !strings.Contains(lines[0], want[0]) || !strings.Contains(lines[1], want[1]) {
		t.Fatalf("the answers:\n%q\nwant\n%q", lines, want)
	}
	if _, ok := asks.Get("alice", db.ID); ok {
		t.Fatal("the answered question still waits")
	}
}
