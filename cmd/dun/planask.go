package main

import (
	"context"
	"errors"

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

// AskPerson hands an ask on a step to dund, which keeps it for the person.
func (p *peerLink) AskPerson(ctx context.Context, ask proto.StepAsk) (string, error) {
	rep, err := p.call(ctx, proto.PeerRequest{Op: "plan_ask", Ask: &ask})
	if err != nil {
		return "", err
	}
	if rep.ID == "" {
		return "", errors.New("dund answered without keeping the ask (an older dund? restart it: /upgrade)")
	}
	p.em.emit(&proto.Notification{Kind: "plan", Text: "plan: step " + ask.Step + " asks you: " + ask.Question})
	return rep.ID, nil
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
