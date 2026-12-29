package harness

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/taskgraph"

	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/proto"
)

// The check's reply for an ask that lacks parts (docs/product.md F22).
const missingReply = "MISSING: done-when, out of scope\n" +
	"Goal: tally prints its counts as JSON with --json\n" +
	"Flow: none\n" +
	"Constraints: the text output stays as it is\n" +
	"Done when: `go test ./tally/...` passes with a test of --json\n" +
	"Out of scope: other formats\n" +
	"Ruled out: none\n" +
	"Open questions: none"

// completeHarness is an interactive root session under dund (its row has no
// spawner) whose side calls answer reply.
func completeHarness(t *testing.T, reply string) (*Harness, *askLink, *cannedRephraseRunner) {
	t.Helper()
	link := &askLink{fakePeers: fakePeers{list: []PeerSession{{ID: "me", You: true}}}}
	r := &cannedRephraseRunner{reply: reply}
	h, _ := harness(t, func(c *Config) { c.Peers = link; c.Client = r; c.NonInteractive = false; c.NoPlanAdvance = true })
	return h, link, r
}

// blockingReply is missingReply with one blocking open question.
const blockingReply = missingReply + "\nBLOCKING: Which output keeps its order? | the text | the JSON | recommend: the text"

// An incomplete ask starts work at once on the rewrite: no ask, no hold,
// and the person sees the line that says so.
func TestCompleteAsk_IncompleteAskStartsOnTheRewrite(t *testing.T) {
	parallel(t)
	h, link, r := completeHarness(t, missingReply)
	words := "add a json flag to tally"
	c := h.CompleteAsk(context.Background(), words)
	if c.Held || !strings.Contains(c.Text, "Done when: `go test ./tally/...`") || !strings.Contains(c.Text, h.askRewriteDoc()) {
		t.Fatalf("the turn: %+v", c)
	}
	if c.Note != "Working from a completed brief: done-when, out of scope filled in. Reply to change it. ("+h.askRewriteDoc()+")" {
		t.Fatalf("the decision line: %q", c.Note)
	}
	if r.called != 1 || !strings.HasPrefix(r.seen[0].Content, completeInstruction) || !strings.HasSuffix(r.seen[0].Content, words) {
		t.Fatalf("one side call with the instruction and the words: %d %+v", r.called, r.seen)
	}
	if len(link.got()) != 0 {
		t.Fatalf("asked: %+v", link.got())
	}
	doc, err := os.ReadFile(h.askRewriteDoc())
	if err != nil || !strings.Contains(string(doc), "## Rewrite\n\n"+strings.SplitN(missingReply, "\n", 2)[1]) || !strings.Contains(string(doc), "## Your words\n\n"+words) {
		t.Fatalf("the rewrite beside the words: %v\n%s", err, doc)
	}
	if g := h.currentPlan().Goal; g != "tally prints its counts as JSON with --json" {
		t.Errorf("the plan's goal: %q", g)
	}
}

// A reply after the start changes the brief: it is recorded in the brief's
// file and the turn reads it as the change; later messages run as typed.
func TestCompleteAsk_AReplyAfterTheStartChangesTheBrief(t *testing.T) {
	parallel(t)
	h, _, r := completeHarness(t, missingReply)
	h.CompleteAsk(context.Background(), "add a json flag to tally")
	if c := h.CompleteAsk(context.Background(), "[dun] job 1 ended"); c.Text != "[dun] job 1 ended" {
		t.Fatalf("a notice was taken as the reply: %+v", c)
	}
	c := h.CompleteAsk(context.Background(), "no: call it --format=json")
	if c.Held || !strings.Contains(c.Text, "changes the brief") || !strings.HasSuffix(c.Text, "no: call it --format=json") {
		t.Fatalf("the reply's turn: %+v", c)
	}
	if doc, _ := os.ReadFile(h.askRewriteDoc()); !strings.Contains(string(doc), "## Changed by the person\n\nno: call it --format=json") {
		t.Fatalf("the brief's file: %s", doc)
	}
	if c := h.CompleteAsk(context.Background(), "and add a test"); c.Text != "and add a test" || r.called != 1 {
		t.Fatalf("after the change: %+v, calls %d", c, r.called)
	}
}

// A blocking open question holds the turn and asks that one question, with
// its recommendation; the answer's wake runs on the rewrite and the answer.
func TestCompleteAsk_ABlockingQuestionHoldsWithOneQuestion(t *testing.T) {
	parallel(t)
	h, link, _ := completeHarness(t, blockingReply)
	c := h.CompleteAsk(context.Background(), "add a json flag to tally")
	if !c.Held || c.Text != "" {
		t.Fatalf("not held: %+v", c)
	}
	asks := link.got()
	if len(asks) != 1 {
		t.Fatalf("%d asks", len(asks))
	}
	a := asks[0]
	var labels []string
	for _, o := range a.Options {
		labels = append(labels, o.Label)
	}
	if a.Question != "Which output keeps its order?" || strings.Join(labels, ",") != "the text,the JSON" || a.Recommend != "the text" {
		t.Fatalf("the ask: %+v", a)
	}
	if n := h.currentPlan().Get(a.Step); n == nil || n.Status != taskgraph.Blocked || planfile.Ask(n) != a.Question {
		t.Fatalf("the ask's step: %+v", n)
	}
	if _, err := h.PlanAnswered(proto.PlanAnswerCtl{Step: a.Step, Line: `(asked "Which output keeps its order?"): you chose "the JSON".`, Closes: string(taskgraph.Done)}); err != nil {
		t.Fatal(err)
	}
	wake := `[dun] step ` + a.Step + ` ("Which output keeps its order?") answered by you` + "\n" + `you chose "the JSON".`
	got := h.CompleteAsk(context.Background(), wake)
	if got.Held || !strings.Contains(got.Text, "Done when:") || !strings.Contains(got.Text, `The person's answer: you chose "the JSON"`) || strings.Contains(got.Text, "BLOCKING") {
		t.Fatalf("the answer's turn: %+v", got)
	}
}

// plan-answer runs off the input reader: its wake can reach the turn
// before its record. The wake's own words answer, and the record that
// lands after changes nothing.
func TestCompleteAsk_TheWakeBeforeTheRecord(t *testing.T) {
	parallel(t)
	h, link, _ := completeHarness(t, blockingReply)
	if c := h.CompleteAsk(context.Background(), "add a json flag to tally"); !c.Held {
		t.Fatal("not held")
	}
	step := link.got()[0].Step
	wake := `[dun] step ` + step + ` ("Which output keeps its order?") answered by you` + "\n" +
		`you chose "the text", and wrote: keep both.` + "\n" + `Step ` + step + `, your question, is done with the answer: decide what follows from it.`
	got := h.CompleteAsk(context.Background(), wake)
	if got.Held || !strings.HasSuffix(got.Text, `you chose "the text", and wrote: keep both`) {
		t.Fatalf("the turn runs on %q", got.Text)
	}
	if h.askRewriteAnswered(step, `(asked "Which output keeps its order?"): you chose "the text".`) {
		t.Fatal("the late record was taken")
	}
}

// A message typed while the question waits answers it: the ask's step is
// dropped and work starts on the rewrite with their words.
func TestCompleteAsk_AMessageWhileItWaitsAnswersIt(t *testing.T) {
	parallel(t)
	h, link, _ := completeHarness(t, blockingReply)
	h.CompleteAsk(context.Background(), "add a json flag to tally")
	got := h.CompleteAsk(context.Background(), "the json one")
	if got.Held || !strings.HasSuffix(got.Text, "The person's answer: the json one") {
		t.Fatalf("%+v", got)
	}
	if n := h.currentPlan().Get(link.got()[0].Step); n.Status != taskgraph.Dropped {
		t.Fatalf("the ask's step: %+v", n)
	}
}

// A terse ask that is complete passes with no prompt: no ask, no plan,
// and no check again on the next message.
func TestCompleteAsk_CompleteAskPassesWithNoPrompt(t *testing.T) {
	parallel(t)
	h, link, r := completeHarness(t, "COMPLETE")
	words := "Run `go test ./...` and report the failures."
	if c := h.CompleteAsk(context.Background(), words); c.Held || c.Text != words || c.Note != "" {
		t.Fatalf("%+v", c)
	}
	if len(link.got()) != 0 || len(h.currentPlan().Nodes) != 0 {
		t.Fatalf("asks %+v, plan %+v", link.got(), h.currentPlan().Nodes)
	}
	if c := h.CompleteAsk(context.Background(), "now fix the first one please"); c.Held || r.called != 1 {
		t.Fatalf("a second check: %+v, calls %d", c, r.called)
	}
}

// Not checked: a spawned session (its row has a spawner), a short word,
// a slash command.
func TestCompleteAsk_OnlyARootsFirstAsk(t *testing.T) {
	parallel(t)
	h, _, r := completeHarness(t, missingReply)
	for _, w := range []string{"hi there", "/plan show"} {
		if c := h.CompleteAsk(context.Background(), w); c.Held || c.Text != w {
			t.Fatalf("%q: %+v", w, c)
		}
	}
	link := &askLink{fakePeers: fakePeers{list: []PeerSession{{ID: "kid", You: true, SpawnedBy: "parent"}}}}
	r2 := &cannedRephraseRunner{reply: missingReply}
	h2, _ := harness(t, func(c *Config) { c.Peers = link; c.Client = r2; c.NonInteractive = false })
	if c := h2.CompleteAsk(context.Background(), "add a json flag to tally"); c.Held || c.Note != "" || r2.called != 0 {
		t.Fatalf("a spawned session was checked: %+v calls %d", c, r2.called)
	}
	if r.called != 0 || h == nil {
		t.Fatalf("calls %d", r.called)
	}
}

// A brief to a child that lacks done when is refused with the gaps, to
// the parent; the same brief again spawns.
func TestCompleteAsk_ABriefMissingDoneWhenGoesBackToTheParent(t *testing.T) {
	parallel(t)
	link := &ownerLink{}
	r := &cannedRephraseRunner{reply: "MISSING: done-when, files"}
	h, _ := harness(t, func(c *Config) { c.Client = r; c.NoPlanAdvance = true; c.Peers = link })
	brief := "Fix the flaky parse test."
	if _, msg := ctlCall(t, h, h.control.token, "agent.run", map[string]any{"brief": brief}); !strings.Contains(msg, "missing: done-when, files") {
		t.Fatalf("the refusal: %q", msg)
	}
	if spawns, _ := link.got(); len(spawns) != 0 {
		t.Fatalf("spawned: %+v", spawns)
	}
	if out, msg := ctlCall(t, h, h.control.token, "agent.run", map[string]any{"brief": brief}); msg != "" || !strings.Contains(out, "Started child") {
		t.Fatalf("the same brief again: %q %q", out, msg)
	}
	if spawns, _ := link.got(); len(spawns) != 1 || r.called != 1 {
		t.Fatalf("spawns %d, calls %d", len(spawns), r.called)
	}
}

func TestParseCompleteness(t *testing.T) {
	parallel(t)
	for _, c := range []struct {
		in   string
		ok   bool
		done bool
		miss string
	}{
		{"COMPLETE", true, true, ""},
		{"complete.", true, true, ""},
		{"MISSING: done-when, Files\nGoal: x", true, false, "done-when,files"},
		{"MISSING:", true, true, ""},
		{"Sure! Here is a rewrite", false, false, ""},
		{"MISSING: goal\nGoal: x\nBLOCKING: Which one? | a | b | recommend: a\nBLOCKING: again? | c | d", true, false, "goal"},
	} {
		got, ok := parseCompleteness(c.in)
		if ok != c.ok || got.Complete != c.done || strings.Join(got.Missing, ",") != c.miss {
			t.Errorf("%q: %+v %v", c.in, got, ok)
		}
	}
}
