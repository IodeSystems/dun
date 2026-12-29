package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/iodesystems/agentkit/taskgraph"

	"github.com/iodesystems/dun/internal/ctl"
	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/proto"
)

// A proposal's answer is read by its own chat (docs/product.md, Carl
// 2026-12-24). What the person says about a pending proposal is read by
// the proposal's discussion (discuss.go), never by the main agent: said
// in the main chat, the main agent hands the message over (dunctl discuss
// <step> --say "<their words>") and does not act on it; the discussion
// reads it and records its reading (dunctl interpret --as approved|
// revised|retargeted|withdrawn --words "<their words>"), tied to the
// person's message. The host keeps the reading only when the words were
// the person's (dund's heard record: plansvc Interpret), so the record
// that says approved always cites a real message. The discussion's parent
// is told (its bubble in the main chat); when the words could mean more
// than one thing, the discussion asks once, in its chat.
//
// A question's discussion reads the person's answer the same way (Carl
// 2026-12-28): dunctl interpret --as answered --words "<their words>"
// answers it for them, the answer line citing their words and message.

// InterpretLink is a PeerLink that keeps a proposal's chat's reading of
// the person's words (dund's peer op proposal_interpret): what was sent
// (approved: the answer's line) or kept.
type InterpretLink interface {
	InterpretProposal(ctx context.Context, id string, in proto.Interpretation) (string, error)
}

// interpretMsgs is how many of the person's latest messages a quote is
// looked for in: the discussion's own, then its parent's chat.
const interpretMsgs = 20

// personMessageOf is the person's message that holds words: in h's own
// chat, else its root's (the main chat, whose agent handed it over).
func (h *Harness) personMessageOf(words string) (proto.YourQuote, error) {
	own := h.personMessages(interpretMsgs)
	if h.self != nil { // a sub-agent's brief is its first message, not the person's
		own = slices.DeleteFunc(own, func(m proto.YourQuote) bool { return m.Text == h.self.prompt })
	}
	m, err := quotedIn(words, own)
	if err == nil || h.root() == h {
		return m, err
	}
	return quotedIn(words, h.root().personMessages(interpretMsgs))
}

// interpret is a discussion's `dunctl interpret`: its reading of the
// person's words about the proposal it discusses, kept by dund. Withdrawn
// withdraws it too (the reason the note, else their words); revised and
// retargeted are kept beside the revision (dunctl revise) or new target
// (dunctl retarget) the discussion made.
func (h *Harness) interpret(ctx context.Context, as, words, note string) (string, error) {
	step := ""
	if h.self != nil {
		step, _ = h.self.discussState()
	}
	if !h.isChild() || step == "" || yoursOf(step) != "" || itemOf(step) != "" || reviewOf(step) != "" {
		return "", errors.New("interpret is a proposal's or a question's own chat's: the main agent hands the person's words about one to it, dunctl discuss <step> --say \"<their words>\"")
	}
	n := h.root().currentPlan().Get(step)
	what := "proposal"
	switch {
	case n != nil && plansvc.PendingQuestion(n):
		what = "question"
		if as != proto.InterpretAnswered && as != proto.InterpretRevised {
			return "", fmt.Errorf("you discuss step %s, a question: --as answered (their words are its answer) or revised (after dunctl revise %s)", step, step)
		}
	case n == nil || !planfile.IsProposal(n):
		return "", fmt.Errorf("you discuss step %s, which holds no proposal or question: say what the person decided in your report", step)
	case as == proto.InterpretAnswered:
		return "", fmt.Errorf("you discuss step %s, a proposal: --as approved, revised, retargeted or withdrawn", step)
	}
	m, err := h.personMessageOf(words)
	if err != nil {
		return "", fmt.Errorf("interpret: %w", err)
	}
	link, _ := h.root().cfg.Peers.(InterpretLink)
	if link == nil {
		return "", errors.New("interpret reaches nobody: this session runs without dund, so nothing keeps the proposal for the person")
	}
	if as == proto.InterpretWithdrawn && n.Status != taskgraph.Dropped { // withdrawn already: its words are kept beside it
		reason := strings.TrimSpace(note)
		if reason == "" {
			reason = "the person: " + strings.TrimSpace(words)
		}
		if err := h.withdrawProposal(ctx, step, "discussion", reason); err != nil {
			return "", err
		}
	}
	in := proto.Interpretation{As: as, Message: m.ID, Words: strings.TrimSpace(words), Note: strings.TrimSpace(note), By: fmt.Sprintf("agent #%d", h.self.num)}
	got, err := link.InterpretProposal(ctx, step, in)
	if err != nil {
		return "", fmt.Errorf("interpret: %w", err)
	}
	h.parent.notifyAndWake(fmt.Sprintf("agent #%d, the chat of your %s step %s: the person's %q (message %s) read as %s; the record says so and cites it. Do not act on it yourself: %s",
		h.self.num, what, step, in.Words, in.Message, as, interpretNext(as)))
	return got, nil
}

// interpretNext is what the main agent does after a reading of as.
func interpretNext(as string) string {
	switch as {
	case proto.InterpretApproved:
		return "the approval reaches you as the person's answer; carry it out then."
	case proto.InterpretAnswered:
		return "the answer reaches you as the person's answer; go on from it then."
	case proto.InterpretWithdrawn:
		return "it is withdrawn, its step dropped."
	}
	return "it waits on the person at its new version."
}

// handOver is the main agent's `dunctl discuss <step> --say "<words>"`:
// the person's words about pending proposal or question step, said in
// the main chat, handed to the item's own chat (started if there is
// none), which reads them. The main agent does not act on the item itself.
func (h *Harness) handOver(ctx context.Context, ref, words string) (string, error) {
	if h.isChild() {
		return "", errors.New("discuss --say is the main agent's: you are in a chat of your own")
	}
	if h.noSpawn() {
		return "", errors.New("discuss --say: " + h.spawnRefusal())
	}
	step, _ := h.stepOfRef(ctx, ref)
	n := h.currentPlan().Get(step)
	if n == nil || !waitsOnPerson(n) {
		return "", fmt.Errorf("%s is no pending proposal or question of this plan (dunctl plan show lists them)", ref)
	}
	m, err := quotedIn(words, h.personMessages(interpretMsgs))
	if err != nil {
		return "", fmt.Errorf("discuss --say: %w", err)
	}
	var msg string
	if planfile.IsProposal(n) {
		msg = fmt.Sprintf("[dun] The person wrote about this proposal in your parent's chat (message %s): %q\n"+
			"Read what they mean (approve it, change it, a new target, drop it), and record it: dunctl interpret --as approved|revised|retargeted|withdrawn --words \"<their words>\" "+
			"(revise or retarget it first for those). If the words could mean more than one thing, ask them once, here, and record it after.", m.ID, m.Text)
	} else {
		msg = fmt.Sprintf("[dun] The person wrote about this question in your parent's chat (message %s): %q\n"+
			"Read what they mean (an answer, a change to the question), and act on it: an answer, dunctl interpret --as answered --words \"<their words>\"; "+
			"a change, dunctl revise %s --question \"…\" (--option, once per option). If the words could mean more than one thing, ask them once, here.", m.ID, m.Text, step)
	}
	// Started now, the hand-over is its first message: no kickoff turn.
	r, err := h.Discuss(step, "", true, msg)
	if err != nil {
		return "", err
	}
	sa := h.discussionOf(step)
	if sa == nil {
		return "", fmt.Errorf("no discussion of step %s to hand it to", step)
	}
	if !r.Said {
		sa.tell(msg)
	}
	how := "its chat"
	if r.Started {
		how = "its chat, started for it"
	}
	return fmt.Sprintf("Handed to agent #%d, %s: it reads what the person meant and records it; you are told. Do not act on step %s yourself.", sa.num, how, step), nil
}

// interpretHandlers are `dunctl interpret` and `dunctl discuss`.
func (h *Harness) interpretHandlers(srv *ctl.Server) {
	srv.Handle("interpret", func(ctx context.Context, c ctl.Caller, raw json.RawMessage) (any, error) {
		ch, _ := c.Ref.(*Harness)
		if ch == nil {
			return nil, errors.New("no session for this token")
		}
		var p struct{ As, Words, Note string }
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, err
		}
		got, err := ch.interpret(ctx, strings.TrimSpace(p.As), p.Words, p.Note)
		if err != nil {
			return nil, err
		}
		return text("Recorded: " + got + ". Your parent is told; say it to the person in one line."), nil
	})
	srv.Handle("discuss", func(ctx context.Context, c ctl.Caller, raw json.RawMessage) (any, error) {
		ch, _ := c.Ref.(*Harness)
		if ch == nil {
			return nil, errors.New("no session for this token")
		}
		var p struct{ ID, Say string }
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, err
		}
		if strings.TrimSpace(p.Say) == "" {
			return nil, errors.New(`discuss needs --say "<the person's words>": the part of their message about the proposal or question`)
		}
		got, err := ch.handOver(ctx, p.ID, p.Say)
		if err != nil {
			return nil, err
		}
		return text(got), nil
	})
}
