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
	"sort"
	"time"

	"github.com/iodesystems/dun/proto"
)

// wantsPull: this session's engine is to pull: a spawned session whose
// engine dund runs (not a client's). Called with mu held.
func (s *session) wantsPull() bool {
	s.actMu.Lock()
	spawned := s.spawnedBy != ""
	s.actMu.Unlock()
	return spawned && s.clientEng == nil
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
	ses.startFailed = false // new work: a start is worth trying again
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
		s.answerNext(ses)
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
		s.answerNext(ses)
	}
	// A Next can be what settles the tree (pullSettled): a child whose
	// report its parent read before the child's Next came.
	s.treeChanged(ses)
}

// answerNext answers ses's pending Next when it can: Mid at once; else
// with a slot (the queue's, or none outside the queue) and work (an item,
// or own_wake's grant), not paused. One not answered now ends the slot it
// rode, if it holds one.
func (s *Service) answerNext(ses *session) {
	s.pullIDs(ses)
	// Which holders are Asked is read before mu: asked takes the askers'
	// locks, never under another session's mu. The slots are read under
	// mu (the person's Take is made under it), once, and both words below
	// come from that one read; a holder come since the asked read counts
	// toward the cap (the safe side: at worst this one gives back early).
	asked := map[string]bool{}
	for id := range s.plans.HeldSince() {
		asked[id] = s.asked(id)
	}
	asked[ses.id] = s.asked(ses.id)
	ses.mu.Lock()
	slots := s.plans.HeldSince() // the queue's before actMu (planslots.go)
	_, holds := slots[ses.id]
	over := !asked[ses.id] && givesBack(ses.id, slots, asked, s.plans.Cap())
	ses.actMu.Lock()
	n := ses.next
	if n == nil || !ses.pull || ses.eng == nil || !ses.running {
		ses.actMu.Unlock()
		ses.mu.Unlock()
		return
	}
	paused := ses.spend.Paused != ""
	inQ := ses.inQueue()
	// paused: it waits on the person, not a slot.
	want := (len(ses.queued) > 0 || n.OwnWake) && !paused
	held := inQ && holds
	var c *proto.Command
	switch {
	case n.Mid:
		none := proto.NewCommand("", &proto.ControlCmd{ID: proto.NextCtl, Action: proto.NextNone})
		c = &none
		if len(ses.queued) > 0 && !paused {
			c = &ses.queued[0]
		}
	case !want || (inQ && !held) || (held && over):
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
	defer ses.mu.Unlock()
	if c != nil {
		if err := ses.write(*c); err != nil {
			log.Printf("dund: session %s: the answer to its next did not go: %v", ses.id, err)
		}
	}
	// The queue's word under mu: the person's message or answer (pullPerson,
	// under mu) takes a slot that this must not clear after. Held and Wait
	// do not block.
	switch {
	case c != nil || n.Mid || !inQ:
	case held && over && want:
		s.plans.GiveBack(ses.id) // past the cap: it keeps its place in the order
	case held:
		// Its slot goes back; with work owed it waits again (OwnerNow.Owed).
		// Not only for a Next just come: the queue's choice that this
		// answers nothing (it was paused meanwhile) leaves no slot held.
		s.plans.Held(ses.id, false)
	case want:
		s.plans.Wait(ses.id)
		s.plans.Poke() // the queue answers it (StartOwner), not pullAnswerSoon: that would loop
	}
}

// givesBack: the slots counted toward the cap (an Asked holder's is not:
// its slot is lent by the turn blocked on it) are over it, and id is one
// of the latest come of them (by since, then id), as many as are over.
// So the overshoot ends at the owner that caused it, an Asked one past
// its answer or the person's Take, not at one counted inside the cap
// before. Two giving back at once leave the box one under the cap until
// the next kick fills it.
func givesBack(id string, slots map[string]time.Time, asked map[string]bool, limit int) bool {
	var counted []string
	for h := range slots {
		if !asked[h] {
			counted = append(counted, h)
		}
	}
	over := len(counted) - limit
	if over <= 0 {
		return false
	}
	sort.Slice(counted, func(i, j int) bool {
		if !slots[counted[i]].Equal(slots[counted[j]]) {
			return slots[counted[i]].After(slots[counted[j]])
		}
		return counted[i] > counted[j]
	})
	return slices.Contains(counted[:over], id)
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

// pullAnswerSoon runs pullAnswerAll off the caller, one pass at a time:
// asks while a pass runs make one more pass after it, however many.
func (s *Service) pullAnswerSoon() {
	s.pullMu.Lock()
	if s.pullRunning {
		s.pullAgain = true
		s.pullMu.Unlock()
		return
	}
	s.pullRunning = true
	s.pullMu.Unlock()
	s.bg.Go(func() {
		for {
			s.pullAnswerAll()
			s.pullMu.Lock()
			if !s.pullAgain {
				s.pullRunning = false
				s.pullMu.Unlock()
				return
			}
			s.pullAgain = false
			s.pullMu.Unlock()
		}
	})
}

// pullAnswerAll answers every pull session's pending Next that now can
// be (a pause lifted, a slot freed outside the queue). An owner with no
// engine is the queue's: OwnerNow.Owed at the next kick.
func (s *Service) pullAnswerAll() {
	for _, ses := range s.all() {
		ses.actMu.Lock()
		pending := ses.pull && ses.next != nil
		ses.actMu.Unlock()
		if pending {
			s.answerNext(ses)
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

// setPull decides pull for eng, this session's engine now; its Next
// state starts over (mu held). Pull is negotiated by caps, never a flag
// (an older engine refuses an unknown flag and exits): one on the link
// says CapPull in its hello, and dund turns it on now (NextOn); one on
// stdio says it in its Ready, read later (pullReady), and is taken to
// pull until then, so nothing is pushed to it meanwhile.
//
// nextOn: a linked engine is owed its NextOn now; the caller sends it
// (pullOn) after planHeld, so a failed one gives back the slot it took.
func (s *session) setPull(eng Engine) (nextOn bool) {
	want := s.wantsPull()
	le, linked := eng.(*linkEngine)
	on := want && (!linked || proto.HasCap(le.hello.Caps, proto.CapPull))
	s.actMu.Lock()
	s.pull, s.next, s.nextDone = on, nil, 0
	s.pullReadyOwed = on && !linked
	s.actMu.Unlock()
	return on && linked
}

// pullOn tells the engine to pull (mu held). One that does not go leaves
// no slot held: the engine is not pulling, and no Next would end it.
func (s *session) pullOn() {
	if err := s.write(proto.NewCommand("", &proto.ControlCmd{ID: proto.NextCtl, Action: proto.NextOn})); err != nil {
		log.Printf("dund: session %s: pull on: %v", s.id, err)
		s.actMu.Lock()
		inQ := s.inQueue()
		s.actMu.Unlock()
		if inQ {
			s.svc.plans.Held(s.id, false)
		}
	}
}

// pullReady is an engine on stdio's Ready: with CapPull it is told to
// pull; without, it is an older engine, on push, and what waited for its
// Next is pushed. On the event reader: it takes no mu (a write under mu
// waits on the engine, which waits on this reader); the word goes off it.
func (s *session) pullReady(eng Engine, caps []string) {
	s.actMu.Lock()
	owed := s.pullReadyOwed
	s.pullReadyOwed = false
	on := owed && proto.HasCap(caps, proto.CapPull)
	if owed && !on {
		s.pull, s.next = false, nil
	}
	s.actMu.Unlock()
	switch {
	case on:
		s.svc.bg.Go(func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			if s.eng == eng {
				s.pullOn()
			}
		})
	case owed:
		s.svc.bg.Go(s.flushQueued) // Remove after v0.27.x: an engine with no CapPull
	}
}

// discussionStart sends a discussion's first commands: its engine starts
// and, pulling, asks for them (pullOffer); an older one is pushed them.
func (s *Service) discussionStart(ses *session) {
	if ses.pulls() {
		s.pullOffer(ses)
		return
	}
	ses.flushQueued() // Remove after v0.27.x: an engine with no CapPull
}
