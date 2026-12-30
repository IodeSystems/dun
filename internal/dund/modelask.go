package dund

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/proto"
)

// Model approvals (docs/dun-acp.md "Model approvals (as built)"): a
// spawn's move to a costlier or unknown-price model, or one without ZDR,
// is dund's own ask (proto.AskModel), as a budget ask is. The engine asks
// on each such spawn (peer op move_ask); dund answers from the person's
// answers it keeps (plansvc.ModelGrants), or keeps the ask open. Only
// the person answers it: never a session (askAnswer), never a process
// inside one (PlanAnswerFrom). The answer reaches the engine as the
// control modelAnswerCtl, at the answer and, if it did not, when the
// session's engine next starts (modelTellUntold).

// modelAnswerCtl is the control that tells the engine the person's answer
// (proto.ModelAnswer as JSON).
const modelAnswerCtl = "model-answer"

// modelMoveAsk is the peer op move_ask: from's spawn moves as m.
func (s *Service) modelMoveAsk(from *session, m proto.ModelMove) (plansvc.ModelVerdict, error) {
	m.Asker, m.From, m.To = strings.TrimSpace(m.Asker), strings.TrimSpace(m.From), strings.TrimSpace(m.To)
	if m.Asker == "" || m.To == "" || strings.TrimSpace(m.Question) == "" {
		return plansvc.ModelVerdict{}, errors.New("move_ask: an asker, a to model and a question")
	}
	v := s.modelGrants.Check(from.owner, from.id, m, time.Now())
	if v.New {
		s.modelNow(from.owner) // the ask, in the model as it is kept (model.go)
	}
	return v, nil
}

// modelAnswer is the person's answer to model ask r: kept as a grant,
// then told to its session's engine.
func (s *Service) modelAnswer(principal string, r plansvc.Rec, p proto.PlanAnswer) (proto.PlanAnswered, error) {
	ses, err := s.Get(principal, r.Session)
	if err != nil {
		return proto.PlanAnswered{}, plansvc.ErrNoAsk
	}
	choice := p.Choice
	if plansvc.Rejected(p) {
		choice = proto.ModelDeny
	}
	g, err := s.modelGrants.Answer(r, choice, strings.TrimSpace(p.Note), time.Now())
	if err != nil {
		return proto.PlanAnswered{}, err
	}
	s.modelTell(ses, g)
	s.modelNow(principal)
	return proto.PlanAnswered{Sent: fmt.Sprintf("a sub-agent on %s: you chose %q", g.To, g.Choice)}, nil
}

// modelTell sends g to ses's engine (starting it, as an answer does); one
// that does not reach it is sent when its engine next starts.
func (s *Service) modelTell(ses *session, g plansvc.ModelGrant) {
	b, err := json.Marshal(g.Answer())
	if err != nil {
		return
	}
	if err := ses.send(proto.NewCommand("", &proto.ControlCmd{ID: modelAnswerCtl, Action: string(b)})); err != nil {
		log.Printf("dund: model answer ask:%s to %s: %v (sent when its engine starts)", g.Ask, ses.id, err)
		return
	}
	s.modelGrants.MarkTold(g.Ask)
}

// modelTellUntold sends ses's engine, just started, the answers its
// engine did not read. The engine tells each ask's answer once.
func (s *Service) modelTellUntold(ses *session) {
	for _, g := range s.modelGrants.Untold(ses.id) {
		b, err := json.Marshal(g.Answer())
		if err != nil {
			continue
		}
		if ses.sendLoaded(proto.NewCommand("", &proto.ControlCmd{ID: modelAnswerCtl, Action: string(b)})) == nil {
			s.modelGrants.MarkTold(g.Ask)
		}
	}
}
