package main

import (
	"context"
	"errors"
	"strings"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/proto"
)

// The engine's half of asks on plan steps (harness/planask.go,
// docs/sessions.md "Asks on plan steps"): dund keeps the ask (peer op
// plan_ask) and, once the person answers, sends the control plan-answer
// and a message.

// The production link keeps asks: the assertion fails to compile if the
// method goes away.
var (
	_ harness.PlanAskLink   = (*peerLink)(nil)
	_ harness.ProposalLink  = (*peerLink)(nil)
	_ harness.WithdrawLink  = (*peerLink)(nil)
	_ harness.InterpretLink = (*peerLink)(nil)
)

// InterpretProposal asks dund to keep a proposal's chat's reading of the
// person's words (harness interpret.go): what it sent or kept.
func (p *peerLink) InterpretProposal(ctx context.Context, id string, in proto.Interpretation) (string, error) {
	rep, err := p.call(ctx, proto.PeerRequest{Op: "proposal_interpret", Proposal: &proto.ProposalQuery{ID: id, Interpret: &in}})
	if err != nil {
		return "", err
	}
	if rep.ID == "" {
		return "", errors.New("dund answered without keeping the reading (an older dund? restart it: /upgrade)")
	}
	return rep.Name, nil
}

// Ask hands an ask on a step to dund, which keeps it and addresses it:
// to the person, or to the session that spawned this one (owner first).
func (p *peerLink) Ask(ctx context.Context, ask proto.StepAsk) (proto.StepAsk, error) {
	rep, err := p.call(ctx, proto.PeerRequest{Op: "plan_ask", Ask: &ask})
	if err != nil {
		return proto.StepAsk{}, err
	}
	if rep.ID == "" {
		return proto.StepAsk{}, errors.New("dund answered without keeping the ask (an older dund? restart it: /upgrade)")
	}
	kept := ask
	if rep.Asked != nil {
		kept = *rep.Asked
	}
	kept.ID = rep.ID
	to := "you"
	if kept.To != "" {
		to = kept.ToName
	}
	p.em.emit(&proto.Notification{Kind: "plan", Text: "plan: step " + ask.Step + " asks " + to + ": " + ask.Question})
	return kept, nil
}

// AnswerAsk is this session's answer to, or forward of, an ask that waits
// on it (dunctl answer; op ask_answer): what dund sent.
func (p *peerLink) AnswerAsk(ctx context.Context, a proto.PlanAnswer) (string, error) {
	rep, err := p.call(ctx, proto.PeerRequest{Op: "ask_answer", Answer: &a})
	if err != nil {
		return "", err
	}
	if rep.Sent == "" {
		return "", errors.New("dund answered without taking the answer (an older dund? restart it: /upgrade)")
	}
	return rep.Sent, nil
}

// AskRecord is this session's asks as dund keeps them (op ask_record).
func (p *peerLink) AskRecord(ctx context.Context) (proto.AskRecord, error) {
	rep, err := p.call(ctx, proto.PeerRequest{Op: "ask_record"})
	if err != nil {
		return proto.AskRecord{}, err
	}
	if rep.Asks == nil {
		return proto.AskRecord{}, errors.New("dund answered without the ask record (an older dund? restart it: /upgrade)")
	}
	return *rep.Asks, nil
}

// ProposalStatus asks dund for one of this session's proposals: its
// record of the person's answer (harness propose.go).
func (p *peerLink) ProposalStatus(ctx context.Context, q proto.ProposalQuery) (proto.ProposalStatus, error) {
	rep, err := p.call(ctx, proto.PeerRequest{Op: "proposal_status", Proposal: &q})
	if err != nil {
		return proto.ProposalStatus{}, err
	}
	if rep.Proposal == nil {
		return proto.ProposalStatus{}, errors.New("dund answered without the proposal's status (an older dund? restart it: /upgrade)")
	}
	return *rep.Proposal, nil
}

// WithdrawProposal asks dund to keep one of this session's proposals (its
// id, or its step's) as withdrawn, by whom and why; its id.
func (p *peerLink) WithdrawProposal(ctx context.Context, id, by, reason string) (string, error) {
	rep, err := p.call(ctx, proto.PeerRequest{Op: "proposal_withdraw", Proposal: &proto.ProposalQuery{ID: id, By: by, Withdraw: reason}})
	if err != nil {
		return "", err
	}
	if rep.ID == "" {
		return "", errors.New("dund answered without withdrawing the proposal (an older dund? restart it: /upgrade)")
	}
	return rep.ID, nil
}

// The production link keeps the person's asks.
var _ harness.YourAsksLink = (*peerLink)(nil)

// RecordAsks hands dund the engine's record of the person's asks (adds,
// sets, or the list of its session's open ones): the items it touched.
func (p *peerLink) RecordAsks(ctx context.Context, r proto.YoursRecord) ([]proto.YourAsk, error) {
	rep, err := p.call(ctx, proto.PeerRequest{Op: "your_asks", Yours: &r})
	if err != nil {
		return nil, err
	}
	return rep.Yours, nil
}

// The production link keeps decisions made for the person (F13).
var _ harness.DecideLink = (*peerLink)(nil)

// Decide hands dund a decision this session made for the person (peer op
// decide): its id.
func (p *peerLink) Decide(ctx context.Context, d proto.Decision) (string, error) {
	rep, err := p.call(ctx, proto.PeerRequest{Op: "decide", Decision: &d})
	if err != nil {
		return "", err
	}
	if rep.ID == "" {
		return "", errors.New("dund answered without keeping the decision (an older dund? restart it: /upgrade)")
	}
	return rep.ID, nil
}

// The production link asks dund about a spawn's model move (harness
// modelask.go).
var _ harness.MoveAskLink = (*peerLink)(nil)

// MoveAsk is dund's verdict on a spawn's model move m (op move_ask): allow,
// deny with the person's words, or wait on ask id. An older dund answers
// an unknown op: harness.ErrNoMoveAsk, and the engine asks itself.
func (p *peerLink) MoveAsk(ctx context.Context, m proto.ModelMove) (verdict, id, note string, err error) {
	rep, err := p.call(ctx, proto.PeerRequest{Op: "move_ask", Move: &m})
	switch {
	case err != nil && strings.Contains(err.Error(), "unknown peer op"):
		return "", "", "", harness.ErrNoMoveAsk
	case err != nil:
		return "", "", "", err
	case rep.Move == "":
		return "", "", "", harness.ErrNoMoveAsk // a dund that knows the op but not its reply
	case rep.Move == proto.ModelWait && rep.ID == "":
		return "", "", "", errors.New("dund kept no ask for the move")
	}
	return rep.Move, rep.ID, rep.Sent, nil
}
