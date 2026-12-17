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
var _ harness.PlanAskLink = (*peerLink)(nil)

var _ harness.AskAnswerLink = (*peerLink)(nil)

// AnswerAsk sends an ask's discussion's answer (the person confirmed it)
// to dund, which delivers it to the owner; with a.Dry, what it would say.
func (p *peerLink) AnswerAsk(ctx context.Context, a proto.PlanAnswer) (string, error) {
	rep, err := p.callFor(ctx, proto.PeerRequest{Op: "plan_answer", Answer: &a}, spawnTimeout) // the answer may start the owner
	if err != nil {
		return "", err
	}
	return rep.Sent, nil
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
