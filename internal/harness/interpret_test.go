package harness

import (
	"context"

	"github.com/iodesystems/dun/internal/plansvc"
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
