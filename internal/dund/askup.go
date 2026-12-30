package dund

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"regexp"
	"strings"

	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/proto"
)

// Owner first, dund's half (docs/asks.md "Owner first"; plansvc
// parentfirst.go). A session-spawned owner's ask (dunctl ask, dunctl
// propose, a plan file's ask:) is a Rec in the one ask store with To its
// spawner, from the registry's SpawnedBy: one store, one answer path.
//
//   - planAsk addresses it (askHop) and tells To (tellAsk): a waking
//     notice naming the ask's id, by the scheduler's wake (planHost.Tell).
//   - Only To answers it, by that id: dunctl answer (op ask_answer), or a
//     message whose text names ask:<id> (askNamed). Any other message is a
//     message. The first answer takes it (Asks.Take); a later one is
//     refused by name. A proposal's approval is the person's only.
//   - To forwards it up (PlanAnswer.Forward): To becomes the next hop,
//     the person at the top. Nothing is copied: the record stays the
//     child's, so the person's approval binds it and moves its step.
//   - A hop is passed over on events only: forgotten (Forget), paused at
//     its budget (budgetTrip), its engine failed to start (startFailed).
//     A slow one keeps the ask, listed as waiting on it.

// askHop is where an ask from session from goes first: its spawner, past
// the hops that are gone, up to the person (""). why names who was passed
// over and why ("" none).
func (s *Service) askHop(from string) (to, why string) {
	return s.hopFrom(s.parentOf(from), nil)
}

// hopFrom walks from hop up the chain: the first hop that is here and not
// paused, "" for the person; passed are the hops passed over so far.
func (s *Service) hopFrom(hop string, passed []string) (to, why string) {
	seen := map[string]bool{}
	for hop != "" && hop != plansvc.Person && !seen[hop] {
		seen[hop] = true
		ses := s.byID(hop)
		if ses == nil {
			passed = append(passed, hop+" is gone (deleted)")
			break // a forgotten session's own spawner is not known
		}
		ses.actMu.Lock()
		paused := ses.spend.Paused != ""
		ses.actMu.Unlock()
		if !paused {
			return hop, strings.Join(passed, "; ")
		}
		passed = append(passed, nameOr(s.sessionNames(ses.owner)[hop], hop)+" is gone (paused at its budget)")
		hop = s.parentOf(hop)
	}
	return "", strings.Join(passed, "; ")
}

// tellAsk tells the session r waits on (r.To) the ask, naming its id: a
// waking notice, as the scheduler's wake delivers one. Nothing is sent for
// the person: Waiting on you lists it. An engine that fails to start
// passes the ask on (startFailed); a session gone, here.
func (s *Service) tellAsk(r plansvc.Rec) {
	if r.To == "" {
		return
	}
	names := s.sessionNames(r.Owner)
	who := "session " + r.Session
	if n := names[r.Session]; n != "" {
		who = n + " (session " + r.Session + ")"
	}
	err := planHost{s}.Tell(r.Owner, r.To, r.Session, plansvc.AskNotice(r.StepAsk, who))
	if err == nil {
		return
	}
	log.Printf("dund: ask %s: to %s: %v", r.ID, r.To, err)
	if s.byID(r.To) == nil {
		s.passOver(r.To, "", "deleted")
	}
}

// passOver readdresses every ask waiting on session id, which is gone
// (why: deleted, paused at its budget, its engine did not start), to the
// next hop up from up (id's spawner, "" none known), and tells it. The
// words say who was passed over and why.
func (s *Service) passOver(id, up, why string) {
	s.passOverNamed(id, nameOr(s.byIDName(id), id), up, why)
}

// passOverNamed is passOver for a session named name: a forgotten one's
// name is read before it goes.
func (s *Service) passOverNamed(id, name, up, why string) {
	for _, r := range s.asks.WaitingOn(id) {
		passed := []string{}
		if r.ToWhy != "" {
			passed = append(passed, r.ToWhy)
		}
		to, w := s.hopFrom(up, append(passed, name+" is gone ("+why+")"))
		if _, ok := s.moveAsk(r, to, w); ok {
			log.Printf("dund: ask %s passes over %s (%s): now waits on %s", r.ID, id, why, nameOr(to, "the person"))
		}
	}
}

// moveAsk readdresses ask r to to ("" the person), why the words of the
// move, and makes it so everywhere: the asking engine re-blocks the step
// on who has it now (control plan-block, sent off the caller: the asker
// may be starting), that one is told, and the model changes. ok false:
// the ask is gone.
func (s *Service) moveAsk(r plansvc.Rec, to, why string) (plansvc.Rec, bool) {
	name := ""
	if to != "" {
		name = nameOr(s.sessionNames(r.Owner)[to], to)
	}
	nr, ok := s.asks.Readdress(r.ID, to, name, why)
	if !ok {
		return nr, false
	}
	if nr.Step != "" {
		by := nameOr(name, proto.PlanOwnerOf)
		b, _ := json.Marshal(proto.PlanBlockCtl{Step: nr.Step, By: by})
		s.bg.Go(func() {
			if err := (planHost{s}).WriteCommands(nr.Session, proto.NewCommand("", &proto.ControlCmd{ID: "plan-block", Action: string(b)})); err != nil {
				log.Printf("dund: ask %s: step %s of %s not re-blocked on %s: %v", nr.ID, nr.Step, nr.Session, by, err)
			}
		})
	}
	s.tellAsk(nr)
	s.modelNow(r.Owner)
	return nr, true
}

// startFailed is an engine of session id that did not start: the asks
// that wait on it go up the chain. Run off the starting caller's locks.
func (s *Service) startFailed(id string, err error) {
	if errors.Is(err, errDeleted) || s.isClosing() || len(s.asks.WaitingOn(id)) == 0 {
		return
	}
	s.bg.Go(func() { s.passOver(id, s.parentOf(id), "its engine did not start: "+err.Error()) })
}

// byIDName is session id's name ("" none, or gone).
func (s *Service) byIDName(id string) string {
	if ses := s.byID(id); ses != nil {
		return s.sessionNames(ses.owner)[id]
	}
	return ""
}

// askAnswer is op ask_answer: from's answer to, or forward of, ask p.ID,
// which must wait on from. A proposal's approval is refused: only the
// person approves an irreversible act.
func (s *Service) askAnswer(from *session, p proto.PlanAnswer) (string, error) {
	principal := from.owner
	s.PlanList(principal) // the step must still wait on it: PlanList drops what does not
	r, ok := s.asks.Get(principal, p.ID)
	if !ok {
		return "", fmt.Errorf("ask:%s: %w", p.ID, errNoAsk)
	}
	names := s.sessionNames(principal)
	if r.To != from.id {
		to := "the person"
		if r.To != "" {
			to = nameOr(names[r.To], r.To)
		}
		return "", fmt.Errorf("ask:%s waits on %s, not on this session: only it answers or forwards it", r.ID, to)
	}
	if why := strings.TrimSpace(p.Forward); why != "" {
		me := nameOr(names[from.id], from.id)
		passed := []string{}
		if r.ToWhy != "" {
			passed = append(passed, r.ToWhy)
		}
		to, w := s.hopFrom(s.parentOf(from.id), append(passed, "forwarded by "+me+": "+why))
		if _, ok := s.moveAsk(r, to, w); !ok {
			return "", fmt.Errorf("ask:%s: %w", p.ID, errNoAsk)
		}
		return "ask:" + r.ID + " forwarded to " + nameOr(names[to], nameOr(to, "the person")) + ".", nil
	}
	if len(r.Artifacts) > 0 && !plansvc.Rejected(p) {
		return "", fmt.Errorf("ask:%s is a proposal: only the person approves it. Forward it (dunctl answer %s --forward \"<why>\"), "+
			"or reject it with what to change (dunctl answer %s --reject --note \"…\")", r.ID, r.ID, r.ID)
	}
	if _, err := s.Get(principal, r.Session); err != nil {
		return "", fmt.Errorf("ask:%s: %w", p.ID, errNoAsk)
	}
	got, err := s.asks.Answer(principal, r, p, plansvc.AnswerTo{
		Writer: planHost{s},
		PlanDir: func(id string) string {
			if ses, err := s.Get(principal, id); err == nil {
				return planDirOf(ses.workspace, ses.id)
			}
			return ""
		},
		Name: func(id string) string { return names[id] },
		By:   nameOr(names[from.id], from.id),
	})
	if errors.Is(err, errNoAsk) {
		return "", fmt.Errorf("ask:%s: %w", p.ID, err)
	}
	if err != nil {
		s.tellAnswerFailed(r, err)
		return "", err
	}
	s.modelNow(principal)
	return "ask:" + r.ID + " answered: " + got.Sent, nil
}

// tellAnswerFailed tells the asking session that an answer to its ask r
// did not reach it (kept, to answer again): the answerer hears it in its
// reply, and the asker by a notice, not only dund's log.
func (s *Service) tellAnswerFailed(r plansvc.Rec, err error) {
	n := plansvc.Notice{Plan: r.Session, Step: r.Step, Event: "ask:" + r.ID + " answer not recorded", By: "dun",
		Body: []string{err.Error() + ". The ask stays open; its answer comes again."}}
	if terr := (planHost{s}).Tell(r.Owner, r.Session, r.To, n); terr != nil {
		log.Printf("dund: ask %s: the asker was not told the answer failed: %v", r.ID, terr)
	}
}

// askIDIn finds ask ids named in a message's text ("ask:pa7").
var askIDIn = regexp.MustCompile(`\bask:([a-z]+[0-9]+)\b`)

// askNamed is from's message text to session to as an answer: when it
// names an ask of to's that waits on from, it answers it in from's words
// (handled true). A message that names none is a message.
func (s *Service) askNamed(from *session, to, text string) (string, bool, error) {
	for _, m := range askIDIn.FindAllStringSubmatch(text, -1) {
		r, ok := s.asks.Get(from.owner, m[1])
		if !ok || r.To != from.id || (r.Session != to && nameOr(s.sessionNames(from.owner)[r.Session], "") != to) {
			continue
		}
		p := proto.PlanAnswer{ID: r.ID, Note: strings.TrimSpace(text)}
		if r.Kind == proto.AskApprove {
			return "", true, fmt.Errorf("ask:%s is an approval: answer it typed, dunctl answer %s --approve, or --reject --note \"what is missing\"", r.ID, r.ID)
		}
		out, err := s.askAnswer(from, p)
		return out, true, err
	}
	return "", false, nil
}

// errBlockedOnSession is dund's answer to a turn blocked on a session's
// answer. The invariant (docs/notes/work-queue-pull.md): no turn blocks
// on a session's answer. An ask addressed to a session returns at once
// (askNode); only an ask step's owner blocks, and it asks the person. A
// turn blocked on a session's answer would keep its slot while that
// session waits for one: dund refuses it instead of deadlocking.
const errBlockedOnSession = "dun refused this question: no turn waits on a session's answer. " +
	"Ask with dunctl ask, which returns at once, and end the turn; the answer comes as a message."

// refuseBlockedAsk answers ses's open ask_user with errBlockedOnSession
// when its ask id names an ask of ses's addressed to a session. Called
// when ses's ask changes and when an ask of ses's is addressed.
func (s *Service) refuseBlockedAsk(ses *session) {
	ses.actMu.Lock()
	id := ses.askID()
	ses.actMu.Unlock()
	if id == "" {
		return
	}
	r, ok := s.asks.ByID(id)
	if !ok || r.Session != ses.id || r.To == "" {
		return
	}
	log.Printf("session %s: its turn waits on ask %s, addressed to session %s: refused", ses.id, id, r.To)
	_ = ses.sendIfRunning(proto.NewCommand("", &proto.Answer{AskID: id, Value: errBlockedOnSession, By: "dun"}))
}
