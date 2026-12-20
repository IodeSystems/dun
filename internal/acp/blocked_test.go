package acp

import (
	"strings"
	"testing"
	"time"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/internal/testwait"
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
		{ID: "5", Title: "deploy", Status: "blocked", Owner: "parent", Why: "vranovaz has the creds"},
		{ID: "6", Title: "review", Status: "blocked", Owner: "parent", BlockedBy: "vranovaz", Why: "his review"},
		{ID: "7", Title: "pick a host", Status: "blocked", Owner: "parent", BlockedBy: "you", Why: "which host?"},
		{ID: "8", Title: "join", Status: "blocked", BlockedBy: "step 2"},
		{ID: "9", Title: "Postgres or SQLite?", Status: "blocked", BlockedBy: "you", Why: planfile.AskNodeWhy},
	}}, nil, time.Now())
	// A main agent's ask node: its title is the question, said once.
	if e[8].Content != "Waiting on you: Postgres or SQLite?" {
		t.Errorf("an ask node: %+v", e[8])
	}
	// A step dun gave the parent is not the person's for that alone: its
	// reason named vranovaz and it read as waiting on you
	// (i_1m9y3ts2efmrtbcnsd87zv). The blocker field decides when given.
	if e[4].Content != "Blocked: deploy: vranovaz has the creds" || e[4].Priority != sdk.PlanEntryPriorityMedium {
		t.Errorf("the parent's blocked step, no blocker: %+v", e[4])
	}
	if e[5].Content != "Blocked on vranovaz: review: his review" || e[5].Priority != sdk.PlanEntryPriorityMedium {
		t.Errorf("blocked by a person: %+v", e[5])
	}
	if e[6].Content != "Waiting on you: which host? (pick a host)" || e[6].Priority != sdk.PlanEntryPriorityHigh {
		t.Errorf("blocked by you: %+v", e[6])
	}
	if e[7].Content != "Blocked on step 2: join" {
		t.Errorf("blocked by a step: %+v", e[7])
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
	waiting, open, _ := strings.Cut(said, "Left open:")
	if strings.Contains(waiting, "migrate") {
		t.Errorf("a plain todo is not a question: %q", said)
	}
	// A plain todo left open is said too, apart from the questions: a
	// turn does not end silently with open nodes (proposal 3).
	if !strings.Contains(open, "\n- migrate (todo)") || strings.Contains(open, "pick a db") {
		t.Errorf("left open: %q", said)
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

// A blocked entry carries its state in _meta, as ACP's status has no
// blocked: an editor that reads dun's _meta tells waiting on you from a
// todo without parsing the text. i_1m92ax8046wc7yxanm0hjs. One on you
// names its step, which the desk's plan sheet opens in Waiting on you.
func TestPlanBlockedMeta(t *testing.T) {
	e := planEntries(&proto.Plan{Rows: []proto.PlanNode{
		{ID: "1", Title: "pick a db", Status: "blocked", Why: "postgres or sqlite?"},
		{ID: "2", Title: "index", Status: "blocked", Owner: "agent:3", Why: "needs the schema"},
		{ID: "3", Title: "migrate", Status: "todo"},
	}}, nil, time.Now())
	if got := string(e[0].Meta["dun"]); got != `{"status":"blocked","waitingOn":"you","why":"postgres or sqlite?","step":"1"}` {
		t.Errorf("on you: %s", got)
	}
	if got := string(e[1].Meta["dun"]); got != `{"status":"blocked","waitingOn":"child 3","why":"needs the schema","child":3,"title":"index"}` {
		t.Errorf("on a child: %s", got)
	}
	if e[2].Meta != nil {
		t.Errorf("a todo has no dun meta: %v", e[2].Meta)
	}
}

// A turn that ends with plain todo or doing nodes open, none blocked,
// says what it left open, once per change of that list: ending silently
// with open nodes reads as done. i_1m92ax8046wc7yxanm0hjs proposal 3.
func TestTurnEndsSayingLeftOpen(t *testing.T) {
	r := newRig(t)
	sid := r.newSession()
	r.ed.take()
	plan := &proto.Plan{Rows: []proto.PlanNode{
		{ID: "1", Title: "schema", Status: "done"},
		{ID: "2", Title: "migrate", Status: "doing", Owner: "agent:2"},
		{ID: "3", Title: "docs", Status: "todo"},
		{ID: "4", Title: "old", Status: "dropped"}}}
	ch := r.prompt(sid, "go")
	r.d.next()
	r.d.emit(&proto.UserEcho{ID: "m1", Content: "go"}, &proto.Turn{Kind: "user"}, plan,
		&proto.Message{Role: "assistant", Content: "Started."}, &proto.Done{})
	if res := waitPrompt(t, ch); res.stop != sdk.StopReasonEndTurn {
		t.Fatalf("prompt: %+v", res)
	}
	said := saidText(r.ed.take())
	if !strings.Contains(said, "Left open:\n- migrate (doing, child 2)\n- docs (todo)") {
		t.Fatalf("said %q", said)
	}
	if strings.Contains(said, "Waiting on you") || strings.Contains(said, "schema") || strings.Contains(said, "old") {
		t.Errorf("only open nodes: %q", said)
	}

	ch = r.prompt(sid, "more")
	r.d.next()
	r.d.emit(&proto.UserEcho{ID: "m2", Content: "more"}, &proto.Turn{Kind: "user"},
		&proto.Message{Role: "assistant", Content: "Ok."}, &proto.Done{})
	waitPrompt(t, ch)
	if said := saidText(r.ed.take()); strings.Contains(said, "Left open") {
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

// Each turn's text is a message of its own (messageId), so two turns
// with no prompt between them, as dund's notices wake, are not one
// message run together ("…release.Noted: …", the first desk round,
// 2026-12-19); the turn end's account of what waits is a message of its
// own too, marked turnNoteMeta, which the desk leaves out (it has its own
// lines for asks) and any other editor shows.
func TestTurnTextIsItsOwnMessage(t *testing.T) {
	r := newRig(t)
	sid := r.newSession()
	r.ed.take()
	plan := &proto.Plan{Rows: []proto.PlanNode{{ID: "1", Title: "pick a db", Status: "blocked", Why: "postgres or sqlite?"}}}
	ch := r.prompt(sid, "set it up")
	r.d.next()
	r.d.emit(&proto.UserEcho{ID: "m1", Content: "set it up"}, &proto.Turn{Kind: "user"}, plan,
		&proto.Message{Role: "assistant", Content: "Asked."}, &proto.Done{})
	waitPrompt(t, ch)
	first := r.ed.take()
	// A turn dund woke, with no prompt: its own message.
	r.d.emit(&proto.Turn{Kind: "notice"}, &proto.Message{Role: "assistant", Content: "Noted."}, &proto.Done{})
	var second []sdk.SessionUpdate
	testwait.Until(t, "the woken turn's text", 0, func() bool {
		second = append(second, r.ed.take()...)
		return strings.Contains(saidText(second), "Noted.")
	})
	ids := func(ups []sdk.SessionUpdate) (text, note []string) {
		for _, u := range ups {
			c := u.AgentMessageChunk
			if c == nil || c.Content.Text == nil {
				continue
			}
			if c.MessageId == nil {
				t.Fatalf("no messageId: %q", c.Content.Text.Text)
			}
			if string(c.Content.Text.Meta[turnNoteMeta]) == "true" {
				note = append(note, string(*c.MessageId))
			} else {
				text = append(text, string(*c.MessageId))
			}
		}
		return
	}
	t1, n1 := ids(first)
	t2, _ := ids(second)
	if len(t1) != 1 || len(n1) != 1 || len(t2) != 1 {
		t.Fatalf("texts %v, notes %v, then %v", t1, n1, t2)
	}
	if t1[0] == n1[0] || t1[0] == t2[0] || n1[0] == t2[0] {
		t.Errorf("one message for two: %q %q %q", t1[0], n1[0], t2[0])
	}
}

// A `dunctl ask` call is titled by its question, not by its command and
// flags (the side bar's line under the session read "bash: dunctl ask
// "Which greeting… --tldr …", the first desk round, 2026-12-19).
func TestDunctlAskTitle(t *testing.T) {
	for _, c := range []struct{ cmd, want string }{
		{`dunctl ask "Which greeting should Friday's release print?" --tldr "x" --option "A"`, "Asked you: Which greeting should Friday's release print?"},
		{`cd /w && dunctl ask 'Ship it?' --option yes`, "Asked you: Ship it?"},
		{`dunctl ask "Say \"hi\"?"`, `Asked you: Say "hi"?`},
		{`dunctl ask --help`, "bash: dunctl ask --help"},
		{`echo mydunctl ask x`, "bash: echo mydunctl ask x"},
		{`dunctl propose --name "release-note.md" --text "greet 1.1" --use "the release note for Friday, saved as release-note.md" --why "x"`, "Proposed: the release note for Friday, saved as release-note.md"},
		{`dunctl propose --use='reply to Dana' --text x`, "Proposed: reply to Dana"},
	} {
		if got := toolTitle("bash", map[string]any{"command": c.cmd}, "/w"); got != c.want {
			t.Errorf("%s: %q, want %q", c.cmd, got, c.want)
		}
	}
}

func TestPlanFileTitle(t *testing.T) {
	t.Setenv(plansvc.EnvSessionRoot, "/home/sam/.dun/acp")
	for _, c := range []struct{ path, want string }{
		{"/home/sam/.dun/acp/dun-20261220-140857/plan.md", "write: the plan"},
		{"$DUN_PLAN", "write: the plan"},
		{"/w/plan.md", "write: plan.md"},
		{"/w/docs/acp/x/plan.md", "write: docs/acp/x/plan.md"}, // a project's own acp/ folder: not the session root
	} {
		if got := toolTitle("write", map[string]any{"path": c.path}, "/w"); got != c.want {
			t.Errorf("%s: %q, want %q", c.path, got, c.want)
		}
	}
}
