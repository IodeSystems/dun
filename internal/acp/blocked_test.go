package acp

import (
	"strings"
	"testing"
	"time"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/iodesystems/dun/proto"
)

// A node blocked on the person does not read as a plain todo: ACP has no
// blocked status, so its entry's text says it waits on you and on what,
// at priority medium (Carl 2026-12-07: waiting is the least urgent of what
// waits on the person). A node a child owns is blocked on that child, not
// on you. i_1m92ax8046wc7yxanm0hjs.
func TestPlanBlockedEntry(t *testing.T) {
	e := planEntries(&proto.Plan{Rows: []proto.PlanNode{
		{ID: "1", Title: "pick a db", Status: "blocked", Why: "postgres or sqlite?"},
		{ID: "2", Title: "migrate", Status: "todo"},
		{ID: "3", Title: "index", Status: "blocked", Owner: "agent:3", Why: "needs the schema"},
		{ID: "4", Title: "ask", Status: "blocked"},
		{ID: "5", Title: "deploy", Status: "blocked", Owner: "parent", Why: "which host?"},
	}}, nil, time.Now())
	if e[4].Content != "Waiting on you: which host? (deploy)" {
		t.Errorf("the parent's blocked step: %+v", e[4])
	}
	if e[0].Content != "Waiting on you: postgres or sqlite? (pick a db)" || e[0].Priority != sdk.PlanEntryPriorityHigh || e[0].Status != sdk.PlanEntryStatusPending {
		t.Errorf("blocked: %+v", e[0])
	}
	if e[1].Content != "migrate" || e[1].Priority != sdk.PlanEntryPriorityMedium {
		t.Errorf("todo: %+v", e[1])
	}
	if e[2].Content != "Blocked: index: needs the schema" || e[2].Priority != sdk.PlanEntryPriorityMedium {
		t.Errorf("owned blocked: %+v", e[2])
	}
	if e[3].Content != "Waiting on you: ask" {
		t.Errorf("blocked, no why: %+v", e[3])
	}
}

// A turn that ends with a node blocked on the person ends on its
// question, as the agent's text before the prompt's answer, so the editor
// does not show "done" with the question unseen. The same question is not
// said again at the next turn's end. i_1m92ax8046wc7yxanm0hjs.
func TestTurnEndsOnBlockedQuestion(t *testing.T) {
	r := newRig(t)
	sid := r.newSession()
	r.ed.take()
	plan := &proto.Plan{Rows: []proto.PlanNode{
		{ID: "1", Title: "pick a db", Status: "blocked", Why: "postgres or sqlite?"},
		{ID: "2", Title: "migrate", Status: "todo"}}}
	ch := r.prompt(sid, "set it up")
	r.d.next()
	r.d.emit(&proto.UserEcho{ID: "m1", Content: "set it up"}, &proto.Turn{Kind: "user"}, plan,
		&proto.Message{Role: "assistant", Content: "Done for now."}, &proto.Done{})
	if res := waitPrompt(t, ch); res.stop != sdk.StopReasonEndTurn {
		t.Fatalf("prompt: %+v", res)
	}
	said := saidText(r.ed.take())
	if !strings.Contains(said, "Waiting on you:\n- pick a db: postgres or sqlite?") {
		t.Fatalf("said %q", said)
	}
	if strings.Contains(said, "migrate") {
		t.Errorf("a plain todo is not a question: %q", said)
	}

	ch = r.prompt(sid, "and the docs")
	r.d.next()
	r.d.emit(&proto.UserEcho{ID: "m2", Content: "and the docs"}, &proto.Turn{Kind: "user"},
		&proto.Message{Role: "assistant", Content: "Docs written."}, &proto.Done{})
	waitPrompt(t, ch)
	if said := saidText(r.ed.take()); strings.Contains(said, "Waiting on you") {
		t.Errorf("said again: %q", said)
	}
}

// saidText is the agent's text among updates.
func saidText(ups []sdk.SessionUpdate) string {
	var b strings.Builder
	for _, u := range ups {
		if u.AgentMessageChunk != nil && u.AgentMessageChunk.Content.Text != nil {
			b.WriteString(u.AgentMessageChunk.Content.Text.Text)
		}
	}
	return b.String()
}
