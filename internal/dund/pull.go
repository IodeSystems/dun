package dund

// pull.go — dund's half of the work queue for an engine that pulls
// (docs/sessions.md "The queue"; docs/notes/work-queue-pull.md). A
// delivery to a pull session waits in its queued commands with a work id;
// the engine asks for it (proto.Next) and dund answers with one item, the
// grant, or later. The slot is the queue's held mark only: decide or Take
// sets it, the engine's Next that is not Mid ends it (unless answered at
// once), the engine's exit ends it. dund drops the head item when a Next
// names it committed (Last). A session paused (its budget, Stop all) gets
// no answer.

import (
	"crypto/rand"
	"encoding/hex"
	"log"
	"slices"

	"github.com/iodesystems/dun/proto"
)

// pullArg is the engine flag that turns pull on (cmd/dun pull.go).
const pullArg = "--pull"

// wantsPull: this session's engine is started on pull: a spawned session
// whose engine dund runs (not a client's). Called with mu held.
func (s *session) wantsPull() bool {
	s.actMu.Lock()
	spawned := s.spawnedBy != ""
	s.actMu.Unlock()
	return spawned && s.clientEng == nil
}

// pullEngine is an engine that says whether its pull is on (a linked
// one: its hello's caps and the resume). Another is on pull as started.
type pullEngine interface{ Pull() bool }

// enginePulls is whether eng pulls; asked: it was started with pullArg.
func enginePulls(eng Engine, asked bool) bool {
	if p, ok := eng.(pullEngine); ok {
		return p.Pull()
	}
	return asked
}

// pulls: this session's engine pulls, or (none running) would.
func (s *session) pulls() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running && s.eng != nil {
		s.actMu.Lock()
		defer s.actMu.Unlock()
		return s.pull
	}
	return s.wantsPull()
}

// newWorkItem is a fresh work item id.
func newWorkItem() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return "w" + hex.EncodeToString(b[:])
}

// pullGate is planGate for a pull session: c waits in the queued commands
// with a work id, and goes as an answer to a Next.
func (s *Service) pullGate(ses *session, c proto.Command) error {
	c.WorkItem = newWorkItem()
	ses.actMu.Lock()
	ses.queued = append(ses.queued, c)
	ses.actMu.Unlock()
	if err := s.saveRegistry(); err != nil {
		ses.actMu.Lock()
		ses.queued = slices.DeleteFunc(ses.queued, func(q proto.Command) bool { return q.WorkItem == c.WorkItem })
		ses.actMu.Unlock()
		return err
	}
	s.pullOffer(ses)
	return nil
}

// pullOffer looks at ses's work: a pending Next is answered, a running
// turn told an item is due, an engine asleep started (in the queue: it
// waits for a slot).
func (s *Service) pullOffer(ses *session) {
	if !ses.loaded() {
		ses.actMu.Lock()
		inQ, paused, n := ses.inQueue(), ses.spend.Paused != "", len(ses.queued)
		ses.actMu.Unlock()
		switch {
		case n == 0 || paused:
		case inQ:
			s.plans.Wait(ses.id)
			s.plans.Poke()
		default:
			s.bg.Go(func() { _ = ses.ensureRunning() })
		}
		return
	}
	ses.mu.Lock()
	ses.actMu.Lock()
	pending, due := ses.next != nil, ses.inTurn && len(ses.queued) > 0 && ses.spend.Paused == ""
	ses.actMu.Unlock()
	if !pending && due && ses.eng != nil {
		_ = ses.write(proto.NewCommand("", &proto.ControlCmd{ID: proto.NextCtl, Action: proto.NextDue}))
	}
	ses.mu.Unlock()
	if pending {
		s.answerNext(ses, false)
	}
}

// nextIn is the engine's Next.
func (ses *session) nextIn(n proto.Next) {
	s := ses.svc
	ses.actMu.Lock()
	popped := n.Last != "" && len(ses.queued) > 0 && ses.queued[0].WorkItem == n.Last
	if popped {
		ses.queued = slices.Clone(ses.queued[1:])
	}
	stale := n.Prev < ses.nextDone
	if !stale {
		ses.next = &n
	}
	ses.actMu.Unlock()
	if popped {
		if err := s.saveRegistry(); err != nil {
			log.Printf("dund: registry: %v", err)
		}
	}
	if !stale {
		s.answerNext(ses, true)
	}
}

// answerNext answers ses's pending Next when it can: Mid at once; else
// with a slot (the queue's, or none outside the queue) and work (an item,
// or own_wake's grant), not paused. fromNext: the Next just came; one not
// answered now ends the slot it rode.
func (s *Service) answerNext(ses *session, fromNext bool) {
	s.pullIDs(ses)
	ses.mu.Lock()
	holds := s.plans.Holds(ses.id) // the queue's before actMu (planslots.go)
	ses.actMu.Lock()
	n := ses.next
	if n == nil || !ses.pull || ses.eng == nil || !ses.running {
		ses.actMu.Unlock()
		ses.mu.Unlock()
		return
	}
	paused := ses.spend.Paused != ""
	inQ := ses.inQueue()
	want := (len(ses.queued) > 0 || n.OwnWake) && !paused // paused: it waits on the person, not a slot
	held := inQ && holds
	var c *proto.Command
	switch {
	case n.Mid:
		none := proto.NewCommand("", &proto.ControlCmd{ID: proto.NextCtl, Action: proto.NextNone})
		c = &none
		if len(ses.queued) > 0 && !paused {
			c = &ses.queued[0]
		}
	case !want || (inQ && !held):
	case len(ses.queued) > 0:
		c = &ses.queued[0]
	default:
		g := proto.NewCommand("", &proto.ControlCmd{ID: proto.NextCtl, Action: proto.NextGrant})
		c = &g
	}
	if c != nil {
		ses.next, ses.nextDone = nil, n.Seq
	}
	ses.actMu.Unlock()
	if c != nil {
		if err := ses.write(*c); err != nil {
			log.Printf("dund: session %s: the answer to its next did not go: %v", ses.id, err)
		}
	}
	ses.mu.Unlock()
	if c != nil || n.Mid || !inQ {
		return
	}
	if held && fromNext {
		s.plans.Held(ses.id, false, want) // its slot goes back; with work owed it waits again
		return
	}
	if want && !held {
		s.plans.Wait(ses.id)
		s.plans.Poke() // the queue answers it (StartOwner), not pullAnswerSoon: that would loop
	}
}

// pullIDs gives each queued command of ses that has no work id one, and
// keeps them, before any is handed: one queued by a spawn (its kickoff),
// an upgrade or an older dund.
func (s *Service) pullIDs(ses *session) {
	ses.actMu.Lock()
	added := false
	for i := range ses.queued {
		if ses.queued[i].WorkItem == "" {
			ses.queued[i].WorkItem, added = newWorkItem(), true
		}
	}
	ses.actMu.Unlock()
	if added {
		if err := s.saveRegistry(); err != nil {
			log.Printf("dund: registry: %v", err)
		}
	}
}

// pullPerson is the person's message or answer written to a pull
// session (mu held): the Next out is void, and in the queue the session
// takes a slot past the cap (Take).
func (ses *session) pullPerson(c proto.Command) {
	if c.WorkItem != "" {
		return
	}
	switch c.Payload.(type) {
	case *proto.User, *proto.Answer:
	default:
		return
	}
	ses.actMu.Lock()
	if !ses.pull {
		ses.actMu.Unlock()
		return
	}
	if ses.next != nil {
		ses.nextDone, ses.next = ses.next.Seq, nil
	}
	inQ := ses.inQueue()
	ses.actMu.Unlock()
	if inQ {
		ses.svc.plans.Take(ses.id)
	}
}

// pullAnswerSoon runs pullAnswerAll off the caller, one pass per burst of
// asks: an ask while a pass waits to start joins it.
func (s *Service) pullAnswerSoon() {
	if s.pullAsked.Swap(true) {
		return
	}
	s.bg.Go(func() {
		for s.pullAsked.Swap(false) {
			s.pullAnswerAll()
		}
	})
}

// pullAnswerAll answers every pull session's pending Next that now can
// be (a pause lifted, a slot freed outside the queue).
func (s *Service) pullAnswerAll() {
	for _, ses := range s.all() {
		ses.actMu.Lock()
		pending := ses.pull && ses.next != nil
		ses.actMu.Unlock()
		if pending {
			s.answerNext(ses, false)
		}
	}
}

// pullSettled: a pull session waits in Next with nothing to give it, no
// turn and no job or agent running. actMu held.
func (ses *session) pullSettled() bool {
	if ses.next == nil || ses.next.OwnWake || ses.inTurn || len(ses.jobs) > 0 || len(ses.agents) > 0 {
		return false
	}
	return len(ses.queued) == 0 || ses.spend.Paused != ""
}

// setPull notes whether eng, this session's engine now, pulls; its Next
// state starts over (mu held).
func (s *session) setPull(eng Engine) {
	on := enginePulls(eng, s.wantsPull())
	s.actMu.Lock()
	s.pull, s.next, s.nextDone = on, nil, 0
	s.actMu.Unlock()
}

// discussionStart sends a discussion's first commands: its engine starts
// and, pulling, asks for them (pullOffer); an older one is pushed them.
func (s *Service) discussionStart(ses *session) {
	if ses.pulls() {
		s.pullOffer(ses)
		return
	}
	ses.flushQueued()
}

// Pull: the resume turned the engine's pull on (its hello listed it).
func (e *linkEngine) Pull() bool { return e.pull }
