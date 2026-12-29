package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
// looked for in: the discussion's own chat, then its spawner's.
const interpretMsgs = 20

// interpret is a discussion's `dunctl interpret`: its reading of the
// person's words about the proposal or question it discusses. The words
// are looked for in its own chat; its spawner's engine checks the item,
// looks in its own chat for words handed over from there, has dund keep
// the reading and is told (interpretFor).
func (h *Harness) interpret(ctx context.Context, as, words, note string) (string, error) {
	if !stepDiscussion(h.discussKey()) {
		return "", errors.New("interpret is a proposal's or a question's own chat's: the main agent hands the person's words about one to it, dunctl discuss <step> --say \"<their words>\"")
	}
	p := editParams{As: as, Words: words, Note: note}
	if m, err := quotedIn(words, h.personMessages(interpretMsgs)); err == nil {
		p.Message = m.ID
	}
	return h.editSubject(ctx, "interpret", p)
}

// interpretFor is a discussion's reading (who: the discussion) of the
// person's words about step, on this session's plan: kept by dund.
// Withdrawn withdraws it too (the reason the note, else their words);
// revised and retargeted are kept beside the revision (dunctl revise) or
// new target (dunctl retarget) the discussion made.
func (h *Harness) interpretFor(ctx context.Context, step, who string, p editParams) (string, error) {
	as := strings.TrimSpace(p.As)
	n := h.currentPlan().Get(step)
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
	msg := strings.TrimSpace(p.Message)
	if msg == "" { // handed over from this chat (handOver)
		m, err := quotedIn(p.Words, h.personMessages(interpretMsgs))
		if err != nil {
			return "", fmt.Errorf("interpret: %w", err)
		}
		msg = m.ID
	}
	link, _ := h.cfg.Peers.(InterpretLink)
	if link == nil {
		return "", errors.New("interpret reaches nobody: this session runs without dund, so nothing keeps the proposal for the person")
	}
	if as == proto.InterpretWithdrawn && n.Status != taskgraph.Dropped { // withdrawn already: its words are kept beside it
		reason := strings.TrimSpace(p.Note)
		if reason == "" {
			reason = "the person: " + strings.TrimSpace(p.Words)
		}
		if err := h.withdrawProposal(ctx, step, "discussion", reason); err != nil {
			return "", err
		}
	}
	in := proto.Interpretation{As: as, Message: msg, Words: strings.TrimSpace(p.Words), Note: strings.TrimSpace(p.Note), By: who}
	got, err := link.InterpretProposal(ctx, step, in)
	if err != nil {
		return "", fmt.Errorf("interpret: %w", err)
	}
	h.notifyAndWake(fmt.Sprintf("%s, the chat of your %s step %s: the person's %q (message %s) read as %s; the record says so and cites it. Do not act on it yourself: %s",
		who, what, step, in.Words, in.Message, as, interpretNext(as)))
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
	if h.discussKey() != "" {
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
	if r.Session == "" {
		return "", fmt.Errorf("no discussion of step %s to hand it to", step)
	}
	if !r.Said {
		if _, err := h.cfg.Peers.Send(ctx, 0, r.Session, msg, true); err != nil {
			return "", fmt.Errorf("discuss --say: %w", err)
		}
	}
	how := "its chat"
	if r.Started {
		how = "its chat, started for it"
	}
	return fmt.Sprintf("Handed to %s, %s: it reads what the person meant and records it; you are told. Do not act on step %s yourself.", nameOr(r.Name, r.Session), how, step), nil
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
