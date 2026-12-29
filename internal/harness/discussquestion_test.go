package harness

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/taskgraph"

	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/std/testwait"
)

// A question's discussion (Carl 2026-12-28: "subagent for the ask is not
// clear that they should be able to answer the question, modify the
// question, and notify their parent"; docs/asks.md "One discussion per
// item").

// questionOne makes the main agent's question "Which db?" (SQLite,
// Postgres) its plan's step 1, kept by link's asks.
func questionOne(t *testing.T, h *Harness, link PlanAskLink) {
	t.Helper()
	if _, err := h.askNode(context.Background(), link, "Which db?", askParams{Options: []string{"SQLite", "Postgres"}, Recommended: []string{"SQLite"}}); err != nil {
		t.Fatal(err)
	}
	if n := h.currentPlan().Get("1"); n == nil || !plansvc.PendingQuestion(n) {
		t.Fatalf("no question on step 1: %s", planfile.Show(h.currentPlan()))
	}
}

// questionDiscussion is the discussion of step 1, its first run settled.
func questionDiscussion(t *testing.T, h *Harness) (*subAgent, *Harness) {
	t.Helper()
	r, err := h.Discuss("1", "", true, "")
	if err != nil {
		t.Fatal(err)
	}
	sa := h.agentByID(r.Agent)
	testwait.Until(t, "its first run", 0, func() bool { return idleNow(sa) })
	return sa, sa.harness()
}

// The question's brief names the three acts first, each with its command:
// record the person's answer, change the question in place, tell the
// parent. It never answers on its own judgment.
func TestDiscussBrief_AQuestionAnswersRevisesTellsItsParent(t *testing.T) {
	parallel(t)
	h, link := proposeHarness(t)
	questionOne(t, h, link)
	b := discussBrief(h.currentPlan(), h.currentPlan().Get("1"), "", "S")
	do := b[strings.Index(b, "What you do:"):]
	research := strings.Index(do, "Answer the person's questions about this item alone")
	for _, c := range []string{`dunctl interpret --as answered --words "<their words>"`, `dunctl revise 1 --question "<new question>"`, `dunctl msg S "<note>"`} {
		if i := strings.Index(do, c); i < 0 || i > research {
			t.Fatalf("%q is not among the first lines of What you do:\n%s", c, b)
		}
	}
	for _, w := range []string{"never record your draft without their yes in words", "Never ask it again as a new item", "Never approve, reject or answer it on your own judgment"} {
		if !strings.Contains(b, w) {
			t.Fatalf("no %q:\n%s", w, b)
		}
	}
	if strings.Contains(b, "say what you would ask instead") {
		t.Fatalf("the old line:\n%s", b)
	}
}

// The person's answer in words closes the question with their words cited
// (the answer line on the step, through the one answer path); with no
// words, or read as an approval, it is refused; the parent is told.
func TestInterpret_AnsweredClosesAQuestionCitingTheWords(t *testing.T) {
	parallel(t)
	h, pl := proposeHarness(t)
	link := &interpretLink{proposeLink: pl, h: h}
	h.cfg.Peers = link
	questionOne(t, h, link)
	_, child := questionDiscussion(t, h)
	if err := child.store.Append(context.Background(), child.Session.SessionID, agent.Entry{ID: "c-1", Kind: agent.KindUser, Content: "Answer: SQLite.", CreatedAt: time.Now().UnixNano()}); err != nil {
		t.Fatal(err)
	}
	tok := child.control.token
	if _, msg := ctlCall(t, child, tok, "interpret", map[string]any{"as": "answered", "words": ""}); msg == "" {
		t.Fatal("an answer with no words was recorded")
	}
	if _, msg := ctlCall(t, child, tok, "interpret", map[string]any{"as": "approved", "words": "SQLite"}); !strings.Contains(msg, "a question: --as answered") {
		t.Fatalf("a question read as approved: %q", msg)
	}
	if len(link.read) != 0 {
		t.Fatalf("a refused reading reached the host: %+v", link.read)
	}
	out, msg := ctlCall(t, child, tok, "interpret", map[string]any{"as": "answered", "words": "SQLite"})
	if msg != "" || !strings.Contains(out, "Recorded") {
		t.Fatalf("interpret: %q %q", out, msg)
	}
	n := h.currentPlan().Get("1")
	if n.Status == taskgraph.Blocked || !strings.Contains(n.Details, `you chose "SQLite" (in words, read by its chat: "SQLite", the person's message c-1)`) {
		t.Fatalf("the step: %s\n%s", n.Status, n.Details)
	}
	testwait.Until(t, "the discussion told the answer", 0, func() bool {
		for _, e := range child.store.raw() {
			if e.Kind == agent.KindUser && strings.Contains(e.Content, `The person answered the item in words: (asked "Which db?"): you chose "SQLite"`) {
				return true
			}
		}
		return false
	})
	if len(link.asks.All()) != 0 {
		t.Fatalf("the question still waits: %+v", link.asks.All())
	}
	testwait.Until(t, "the parent told", 0, func() bool {
		for _, s := range notices(h) {
			if strings.Contains(s, `the chat of your question step 1: the person's "SQLite" (message c-1) read as answered`) {
				return true
			}
		}
		return false
	})
}

// dunctl revise on a question: the same item at version 2, its new text
// and options on the step and the ask, the edit old → new; the parent is
// told. A revise with nothing to change is refused.
func TestRevise_AQuestionInPlaceTellsTheParent(t *testing.T) {
	parallel(t)
	h, link := proposeHarness(t)
	questionOne(t, h, link)
	id := link.asks.All()[0].ID
	_, child := questionDiscussion(t, h)
	tok := child.control.token
	if _, msg := ctlCall(t, child, tok, "revise", map[string]any{"id": "1"}); !strings.Contains(msg, "--question") {
		t.Fatalf("an empty revise: %q", msg)
	}
	out, msg := ctlCall(t, child, tok, "revise", map[string]any{"id": "1", "question": "Which store for the cache?", "options": []string{"SQLite", "Redis"}})
	if msg != "" || !strings.Contains(out, `question "Which db?" → "Which store for the cache?"`) || !strings.Contains(out, `options "SQLite, Postgres" → "SQLite, Redis"`) {
		t.Fatalf("revise: %q %q", out, msg)
	}
	all := link.asks.All()
	if len(all) != 1 || all[0].ID != id || plansvc.AskVersion(all[0].StepAsk) != 2 || all[0].Question != "Which store for the cache?" || len(all[0].Edits) != 1 ||
		len(all[0].Options) != 2 || all[0].Options[1].Label != "Redis" {
		t.Fatalf("one item, v2: %+v", all)
	}
	if n := h.currentPlan().Get("1"); !plansvc.PendingQuestion(n) || planfile.Ask(n) != "Which store for the cache?" || n.Title != "Which store for the cache?" {
		t.Fatalf("the step: %s", planfile.Section(h.currentPlan(), "1"))
	}
	if ns := notices(h); len(ns) != 1 || !strings.Contains(ns[0], "revised your question, step 1") || !strings.Contains(ns[0], "→ \"Which store for the cache?\"") {
		t.Fatalf("the parent's notice: %q", ns)
	}
}

// A discussion tells its parent mid-discussion (dunctl msg <parent>): the
// parent's notice names it and the note; the discussion goes on. A message
// to oneself is refused.
func TestDiscuss_TellsItsParentMidDiscussion(t *testing.T) {
	parallel(t)
	h, link := proposeHarness(t)
	link.loop = h
	questionOne(t, h, link)
	sa, child := questionDiscussion(t, h)
	if _, msg := ctlCall(t, h, h.control.token, "msg", map[string]any{"to": h.SessionID(), "message": "x"}); !strings.Contains(msg, "that is you") {
		t.Fatalf("a root messaged itself: %q", msg)
	}
	if _, msg := ctlCall(t, child, child.control.token, "msg", map[string]any{"to": h.SessionID(), "message": " "}); msg == "" {
		t.Fatal("an empty note was sent")
	}
	out, msg := ctlCall(t, child, child.control.token, "msg", map[string]any{"to": h.SessionID(), "message": "the person wants Redis weighed too"})
	if msg != "" || !strings.Contains(out, "Sent to "+h.SessionID()) {
		t.Fatalf("msg to the parent: %q %q", out, msg)
	}
	want := "Agent #" + itoa(sa.num) + " (" + sa.address() + "), the discussion of your step 1, says:\nthe person wants Redis weighed too"
	var q queued
	testwait.Until(t, "the parent's notice", 0, func() bool { var ok bool; q, ok = inboxNotice(h); return ok })
	if q.kind != queuedNotice || !strings.Contains(q.text, want) {
		t.Fatalf("the parent's notice: %+v", q)
	}
	if h.discussionOf("1") != sa {
		t.Fatal("the discussion ended")
	}
}
