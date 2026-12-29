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

// An ask that lacks parts runs no turn: it becomes an ask step listing
// the rewrite beside the person's words, with accept, edit, use my words.
func TestCompleteAsk_IncompleteAskIsAnAskStepWithTheRewrite(t *testing.T) {
	parallel(t)
	h, link, r := completeHarness(t, missingReply)
	words := "add a json flag to tally"
	out, held := h.CompleteAsk(context.Background(), words)
	if !held || out != "" {
		t.Fatalf("held %v, %q: want the ask held", held, out)
	}
	if r.called != 1 || !strings.HasPrefix(r.seen[0].Content, completeInstruction) || !strings.HasSuffix(r.seen[0].Content, words) {
		t.Fatalf("one side call with the instruction and the words: %d %+v", r.called, r.seen)
	}
	asks := link.got()
	if len(asks) != 1 {
		t.Fatalf("%d asks, want 1", len(asks))
	}
	a := asks[0]
	var labels []string
	for _, o := range a.Options {
		labels = append(labels, o.Label)
	}
	if a.Question != "Start work on this brief?" || strings.Join(labels, ",") != "accept,edit,use my words" || a.Recommend != "accept" ||
		a.Brief == nil || a.Brief.Why != "missing: done-when, out of scope" || len(a.Brief.Files) != 1 {
		t.Fatalf("the ask: %+v brief %+v", a, a.Brief)
	}
	doc, err := os.ReadFile(a.Brief.Files[0])
	if err != nil || !strings.Contains(string(doc), "## Rewrite\n\n"+strings.SplitN(missingReply, "\n", 2)[1]) || !strings.Contains(string(doc), "## Your words\n\n"+words) {
		t.Fatalf("the rewrite beside the words: %v\n%s", err, doc)
	}
	pl := h.currentPlan()
	if pl.Goal != "tally prints its counts as JSON with --json" {
		t.Errorf("the plan's goal: %q", pl.Goal)
	}
	if n := pl.Get(a.Step); n == nil || n.Status != taskgraph.Blocked || planfile.Ask(n) != a.Question {
		t.Fatalf("the ask's step: %+v", n)
	}
}

// accept: the answer's wake runs on the rewrite; edit with text runs on
// the text; use my words on the words.
func TestCompleteAsk_TheAnswerPicksTheBrief(t *testing.T) {
	parallel(t)
	for _, c := range []struct{ line, want, not string }{
		{`you chose "accept"`, "Done when: `go test ./tally/...`", "add a json flag"},
		{`you chose "edit", and wrote: add --json; done when the golden test passes`, "add --json; done when the golden test passes", "Out of scope"},
		{`you chose "use my words"`, "add a json flag to tally", "Out of scope"},
	} {
		h, link, _ := completeHarness(t, missingReply)
		if _, held := h.CompleteAsk(context.Background(), "add a json flag to tally"); !held {
			t.Fatal("not held")
		}
		step := link.got()[0].Step
		if _, err := h.PlanAnswered(proto.PlanAnswerCtl{Step: step, Line: `(asked "Start work on this brief?"): ` + c.line + ".", Closes: string(taskgraph.Done)}); err != nil {
			t.Fatal(err)
		}
		if n := h.currentPlan().Get(step); n == nil || n.Status != taskgraph.Done {
			t.Fatalf("%s: the ask's step after the answer: %+v", c.line, n)
		}
		wake := `[dun] step ` + step + ` ("Start work on this brief?") answered by you` + "\n" + c.line + "."
		got, held := h.CompleteAsk(context.Background(), wake)
		if held || !strings.Contains(got, c.want) || strings.Contains(got, c.not) || strings.Contains(got, "[dun] step") {
			t.Fatalf("%s: the turn runs on %q (held %v)", c.line, got, held)
		}
		// Work started: the next message runs as typed, with no call.
		if got, held := h.CompleteAsk(context.Background(), "and add a test for it"); held || got != "and add a test for it" {
			t.Fatalf("after the start: %q %v", got, held)
		}
	}
}

// plan-answer runs off the input reader: its wake can reach the turn
// before its record. The wake's own words pick the brief, and the record
// that lands after starts nothing again.
func TestCompleteAsk_TheWakeBeforeTheRecord(t *testing.T) {
	parallel(t)
	h, link, _ := completeHarness(t, missingReply)
	if _, held := h.CompleteAsk(context.Background(), "add a json flag to tally"); !held {
		t.Fatal("not held")
	}
	step := link.got()[0].Step
	wake := `[dun] step ` + step + ` ("Start work on this brief?") answered by you` + "\n" +
		`you chose "edit", and wrote: add --json only.` + "\n" + `Step ` + step + `, your question, is done with the answer: the answer is the person's, as given: decide what follows from it.`
	got, held := h.CompleteAsk(context.Background(), wake)
	if held || !strings.HasSuffix(got, "add --json only") {
		t.Fatalf("the turn runs on %q (held %v)", got, held)
	}
	if _, err := h.PlanAnswered(proto.PlanAnswerCtl{Step: step, Line: `(asked "Start work on this brief?"): you chose "edit", and wrote: add --json only.`, Closes: string(taskgraph.Done)}); err != nil {
		t.Fatal(err)
	}
	if got, held := h.CompleteAsk(context.Background(), "go on"); held || got != "go on" {
		t.Fatalf("the late record started it again: %q %v", got, held)
	}
}

// A terse ask that is complete passes with no prompt: no ask, no plan,
// and no check again on the next message.
func TestCompleteAsk_CompleteAskPassesWithNoPrompt(t *testing.T) {
	parallel(t)
	h, link, r := completeHarness(t, "COMPLETE")
	words := "Run `go test ./...` and report the failures."
	if got, held := h.CompleteAsk(context.Background(), words); held || got != words {
		t.Fatalf("%q %v", got, held)
	}
	if len(link.got()) != 0 || len(h.currentPlan().Nodes) != 0 {
		t.Fatalf("asks %+v, plan %+v", link.got(), h.currentPlan().Nodes)
	}
	if _, held := h.CompleteAsk(context.Background(), "now fix the first one please"); held || r.called != 1 {
		t.Fatalf("a second check: held %v, calls %d", held, r.called)
	}
}

// Not checked: a spawned session (its row has a spawner), a short word,
// a slash command.
func TestCompleteAsk_OnlyARootsFirstAsk(t *testing.T) {
	parallel(t)
	h, _, r := completeHarness(t, missingReply)
	for _, w := range []string{"hi there", "/plan show"} {
		if got, held := h.CompleteAsk(context.Background(), w); held || got != w {
			t.Fatalf("%q: %q %v", w, got, held)
		}
	}
	link := &askLink{fakePeers: fakePeers{list: []PeerSession{{ID: "kid", You: true, SpawnedBy: "parent"}}}}
	r2 := &cannedRephraseRunner{reply: missingReply}
	h2, _ := harness(t, func(c *Config) { c.Peers = link; c.Client = r2; c.NonInteractive = false })
	if _, held := h2.CompleteAsk(context.Background(), "add a json flag to tally"); held || r2.called != 0 {
		t.Fatalf("a spawned session was checked: held %v calls %d", held, r2.called)
	}
	if r.called != 0 || h == nil {
		t.Fatalf("calls %d", r.called)
	}
}

// A message typed while the ask waits ends the wait: the ask's step is
// dropped and the turn runs on both messages.
func TestCompleteAsk_AMessageWhileItWaitsStartsWork(t *testing.T) {
	parallel(t)
	h, link, _ := completeHarness(t, missingReply)
	if _, held := h.CompleteAsk(context.Background(), "add a json flag to tally"); !held {
		t.Fatal("not held")
	}
	got, held := h.CompleteAsk(context.Background(), "also yaml")
	if held || got != "add a json flag to tally\n\nalso yaml" {
		t.Fatalf("%q %v", got, held)
	}
	if n := h.currentPlan().Get(link.got()[0].Step); n.Status != taskgraph.Dropped {
		t.Fatalf("the ask's step: %+v", n)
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
	} {
		got, ok := parseCompleteness(c.in)
		if ok != c.ok || got.Complete != c.done || strings.Join(got.Missing, ",") != c.miss {
			t.Errorf("%q: %+v %v", c.in, got, ok)
		}
	}
}
