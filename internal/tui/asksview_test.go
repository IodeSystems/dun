package tui

import (
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/proto"
)

// /asks approves a document as /asks show printed it: the answer names the
// hash of the text shown; one not shown is not approved; a revision since
// sends the old hash, which dund refuses (plansvc ErrTextChanged).
func TestAsks_ApproveSendsTheHashOfTheTextShown(t *testing.T) {
	sub := &proto.AskSubject{Item: "ya3", Folder: "/w", Acts: proto.ActsPick}
	ask := proto.StepAsk{ID: "pa4", Kind: proto.AskApprove, Question: "Start a fix?", Doc: "/w/findings-ya3.md", DocText: "- [x] f1: x\n", Subject: sub}
	var sent []proto.PlanAnswer
	oldList, oldAnswer := asksList, asksAnswer
	t.Cleanup(func() { asksList, asksAnswer = oldList, oldAnswer })
	asksList = func() (proto.PlanListing, error) { return proto.PlanListing{Asks: []proto.StepAsk{ask}}, nil }
	asksAnswer = func(p proto.PlanAnswer) (proto.PlanAnswered, error) {
		sent = append(sent, p)
		return proto.PlanAnswered{Sent: "step 2: you approved findings-ya3.md"}, nil
	}
	m := &tuiModel{}
	run := func(args ...string) asksMsg {
		msg := asksSlash(m, args)().(asksMsg)
		if msg.shown != "" { // as Update keeps it
			if m.asksShown == nil {
				m.asksShown = map[string]string{}
			}
			m.asksShown[msg.shown] = msg.at
		}
		return msg
	}
	if got := run("approve", "pa4"); !got.err || !strings.Contains(got.text, "read it first") || len(sent) != 0 {
		t.Fatalf("approved unread: %+v, %d sent", got, len(sent))
	}
	if got := run("show", "pa4"); got.err || !strings.Contains(got.text, "- [x] f1: x") {
		t.Fatalf("show: %+v", got)
	}
	run("approve", "ask:pa4", "go")
	if len(sent) != 1 || sent[0].ID != "pa4" || sent[0].Approve == nil || !*sent[0].Approve || sent[0].DocHash != plansvc.DocHash(ask.DocText) || sent[0].Note != "go" {
		t.Fatalf("sent: %+v", sent)
	}
	ask.DocText = "- [x] f1: x\n- [x] f2: y\n" // revised since it was shown
	run("approve", "pa4")
	if sent[1].DocHash != plansvc.DocHash("- [x] f1: x\n") {
		t.Fatalf("the hash of the text shown, not the ask's now: %+v", sent[1])
	}
	if got := run("list"); !got.err || !strings.Contains(got.text, "/asks [show") {
		t.Fatalf("usage: %+v", got)
	}
	if got := run(); got.err || got.text != "ask:pa4 · approve · Start a fix?" {
		t.Fatalf("the list: %+v", got)
	}
}
