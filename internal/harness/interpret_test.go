package harness

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/taskgraph"

	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/internal/testwait"
	"github.com/iodesystems/dun/proto"
)

// interpretLink is proposeLink that keeps readings as dund does once it
// heard the words (dund's check is its own test): approved answers the
// proposal for the person, delivered to the engine as dund's plan-answer.
type interpretLink struct {
	*proposeLink
	h    *Harness
	read []proto.Interpretation
}

func (l *interpretLink) InterpretProposal(ctx context.Context, id string, in proto.Interpretation) (string, error) {
	l.read = append(l.read, in)
	return l.asks.Interpret("alice", "s1", id, in, plansvc.AnswerTo{Writer: writerTo(func(c ...proto.Command) error {
		l.h.PlanAnswerCmd(c[0].Payload.(*proto.ControlCmd).Action)
		return nil
	})})
}

// The person's "go" said in the main chat: the main agent hands it to the
// proposal's own chat (dunctl discuss --say), which is started for it and
// told the words and their message; it reads them and records approved,
// citing that message (dunctl interpret); the step is done by the person's
// answer and the parent is told. Neither may do the other's part, and no
// reading is made of words the person did not write.
func TestInterpret_TheProposalsChatReadsTheMainChatsGo(t *testing.T) {
	parallel(t)
	h, pl := proposeHarness(t)
	link := &interpretLink{proposeLink: pl, h: h}
	h.cfg.Peers = link
	p := proposeOne(t, h, "mark PR 12 ready for review")
	ctx := context.Background()
	if err := h.store.Append(ctx, h.Session.SessionID, agent.Entry{ID: "m-9", Kind: agent.KindUser, Content: "Looks good, go.", CreatedAt: time.Now().UnixNano()}); err != nil {
		t.Fatal(err)
	}
	tok := h.control.token
	if _, msg := ctlCall(t, h, tok, "interpret", map[string]any{"as": "approved", "words": "go"}); !strings.Contains(msg, "a proposal's own chat's") {
		t.Fatalf("the main agent read it: %q", msg)
	}
	if _, msg := ctlCall(t, h, tok, "discuss", map[string]any{"id": "1", "say": "ship it"}); !strings.Contains(msg, "not in the person's latest messages") {
		t.Fatalf("words the person did not write: %q", msg)
	}
	out, msg := ctlCall(t, h, tok, "discuss", map[string]any{"id": p.ID, "say": "looks good, go"})
	if msg != "" || !strings.Contains(out, "started for it") || !strings.Contains(out, "Do not act on step 1 yourself") {
		t.Fatalf("discuss --say: %q %q", out, msg)
	}
	sa := h.discussionOf("1")
	if sa == nil {
		t.Fatal("no discussion")
	}
	child := sa.harness()
	testwait.Until(t, "the words handed over", 0, func() bool {
		for _, e := range child.store.raw() {
			if e.Kind == agent.KindUser && strings.Contains(e.Content, "(message m-9)") && strings.Contains(e.Content, "dunctl interpret") {
				return true
			}
		}
		return false
	})
	ctok := child.control.token
	if _, msg := ctlCall(t, child, ctok, "discuss", map[string]any{"id": "1", "say": "go"}); !strings.Contains(msg, "the main agent's") {
		t.Fatalf("a discussion handed it on: %q", msg)
	}
	if _, msg := ctlCall(t, child, ctok, "interpret", map[string]any{"as": "approved", "words": "approve all of it"}); msg == "" {
		t.Fatal("words the person did not write were read")
	}
	out, msg = ctlCall(t, child, ctok, "interpret", map[string]any{"as": "approved", "words": "looks good, go"})
	if msg != "" || !strings.Contains(out, "Recorded") {
		t.Fatalf("interpret: %q %q", out, msg)
	}
	if len(link.read) != 1 || link.read[0].Message != "m-9" || link.read[0].As != "approved" || link.read[0].By != "agent #"+itoa(sa.num) {
		t.Fatalf("read: %+v", link.read)
	}
	if st := link.asks.Status("s1", p.ID, nil); st.Status != proto.ProposalApproved || !strings.Contains(st.Note, "(the person's message m-9)") {
		t.Fatalf("the record: %+v", st)
	}
	if n := h.currentPlan().Get("1"); n.Status != taskgraph.Done {
		t.Fatalf("the step: %s", n.Status)
	}
	testwait.Until(t, "the parent told", 0, func() bool {
		for _, n := range notices(h) {
			if strings.Contains(n, `the person's "looks good, go" (message m-9) read as approved`) {
				return true
			}
		}
		return false
	})
}

// "Drop it" said in the proposal's own chat: read as withdrawn, it is
// withdrawn (the step dropped, the record withdrawn with the reading); one
// the discussion withdrew first keeps the reading beside it.
func TestInterpret_WithdrawnInItsOwnChat(t *testing.T) {
	parallel(t)
	h, pl := proposeHarness(t)
	link := &interpretLink{proposeLink: pl, h: h}
	h.cfg.Peers = link
	p1 := proposeOne(t, h, "mark PR 12 ready for review")
	p2 := proposeOne(t, h, "reply to Dana in #beta")
	ctx := context.Background()
	for i, sid := range []string{"1", "2"} {
		r, err := h.Discuss(sid, "", true)
		if err != nil {
			t.Fatal(err)
		}
		child := h.agentByID(r.Agent).harness()
		if err := child.store.Append(ctx, child.Session.SessionID, agent.Entry{ID: "c-" + sid, Kind: agent.KindUser, Content: "Nah, drop it.", CreatedAt: time.Now().UnixNano()}); err != nil {
			t.Fatal(err)
		}
		if i == 1 {
			if _, msg := ctlCall(t, child, child.control.token, "withdraw", map[string]any{"id": sid, "reason": "not wanted"}); msg != "" {
				t.Fatal(msg)
			}
		}
		if out, msg := ctlCall(t, child, child.control.token, "interpret", map[string]any{"as": "withdrawn", "words": "drop it"}); msg != "" || !strings.Contains(out, "withdrawn") {
			t.Fatalf("step %s: %q %q", sid, out, msg)
		}
		if n := h.currentPlan().Get(sid); n.Status != taskgraph.Dropped {
			t.Fatalf("step %s: %s", sid, n.Status)
		}
	}
	for _, id := range []string{p1.ID, p2.ID} {
		if st := link.asks.Status("s1", id, nil); st.Status != proto.ProposalWithdrawn {
			t.Fatalf("%s: %+v", id, st)
		}
	}
	if len(link.read) != 2 || link.read[0].Message != "c-1" || link.read[1].Message != "c-2" {
		t.Fatalf("read: %+v", link.read)
	}
}
