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
	"fmt"
	"log"
	"maps"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/iodesystems/dun/proto"
)

// wantsPull: this session's engine is to pull: any session whose engine
// dund runs, a root's too (docs/notes/work-queue-pull.md "Sent means
// kept"); not a client's, which dund cannot start again for an item. The
// engine's caps decide (setPull, pullReady). Called with mu held.
func (s *session) wantsPull() bool { return s.clientEng == nil }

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
func newWorkItem() string { return newItemID("w") }

// newPersonItem is a fresh id for the person's own message: its prefix
// marks it in the registry too, so it goes first after a restart.
func newPersonItem() string { return newItemID(personItemPrefix) }

const personItemPrefix = "p"

func newItemID(prefix string) string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return prefix + hex.EncodeToString(b[:])
}

// wakes reports whether c, an item, needs a turn: not a quiet notice, not
// a peer message that wakes nothing. A quiet one starts no engine and
// makes no owner owed a slot; it is handed with the next work, or at once
// to an engine in its Next, which commits it with no turn.
func wakes(c proto.Command) bool {
	switch p := c.Payload.(type) {
	case *proto.ServiceNotice:
		return !p.Quiet
	case *proto.PeerMsg:
		return p.Wake
	}
	return true
}

// queuedWakes reports whether an item queued for s needs a turn (the caller locks actMu).
func (s *session) queuedWakes() bool { return slices.ContainsFunc(s.unpushed(), wakes) }

// answerItems reports whether s's running engine takes the person's
// answer as a work item: it pulls and says CapAnswerItems.
func (s *session) answerItems() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.running || s.eng == nil {
		return false
	}
	s.actMu.Lock()
	defer s.actMu.Unlock()
	return s.pull && proto.HasCap(s.engCaps, proto.CapAnswerItems)
}

// rawAnswers marks the answers at the head of what waits for s that its
// engine cannot take as items (no CapAnswerItems: an engine started after
// the item was made) as pushing, to be written as commands, as before
// (actMu held). An answer item handed to it would never be committed.
// They stay queued until written (answerNext puts each, pushItem).
func (s *session) rawAnswers() []proto.Command {
	if proto.HasCap(s.engCaps, proto.CapAnswerItems) {
		return nil
	}
	var out []proto.Command
	for _, c := range s.unpushed() {
		if _, ok := c.Payload.(*proto.Answer); !ok || c.WorkItem == "" {
			break
		}
		s.markPushing(c.WorkItem, s.writer())
		out = append(out, c)
	}
	return out
}

// markPushing puts id under the push cursor, put to ew (mu and actMu
// held).
func (s *session) markPushing(id string, ew *engWriter) {
	if s.pushing == nil {
		s.pushing = map[string]*engWriter{}
	}
	s.pushing[id] = ew
}

// pushItem writes queued item c, marked pushing (markPushing, mu held),
// as a command: it leaves the queue when its line is written to the
// engine's pipe, and the registry is saved (saveRegistrySoon). A refusal
// now or a failure later clears the mark if it is still this writer's: it
// waits at the head, in order, for the next engine, and was never out of
// the queue (a forget tells its sender). A late failure offers it again.
// Written is the pipe's word, not the engine's: a line written but not
// read before the engine exits is lost (push engines only; docs/sessions.md
// "The queue").
func (s *session) pushItem(c proto.Command) error {
	id := c.WorkItem
	c.WorkItem = "" // a push engine reads commands, not items
	s.actMu.Lock()
	ew := s.pushing[id]
	s.actMu.Unlock()
	unmark := func() {
		s.actMu.Lock()
		if s.pushing[id] == ew {
			delete(s.pushing, id) // another writer's mark is the next engine's: it stays
		}
		s.actMu.Unlock()
	}
	wrote := func() {
		s.actMu.Lock()
		if s.pushing[id] == ew {
			delete(s.pushing, id)
		}
		s.queued = slices.DeleteFunc(slices.Clone(s.queued), func(q proto.Command) bool { return q.WorkItem == id })
		s.actMu.Unlock()
		s.svc.saveRegistrySoon()
	}
	failed := func(bool) {
		unmark()
		s.svc.bg.Go(func() { s.svc.offer(s) })
	}
	if err := s.writeOr(c, failed, wrote); err != nil {
		unmark()
		return err
	}
	return nil
}

// unpushed is what waits in s's queue (actMu held): the items after the
// push cursor's (pushing), those put to the writer and not yet written.
func (s *session) unpushed() []proto.Command {
	i := 0
	for i < len(s.queued) && s.queued[i].WorkItem != "" && s.pushing[s.queued[i].WorkItem] != nil {
		i++
	}
	return s.queued[i:]
}

// refuseGone is a send to a session a forget or DeleteEmpty took
// (deleting): nothing is queued or started, the sender of a peer's
// message is told it was not read (undelivered, forget's notice), and the
// send is refused. Called with no lock of ses held.
func (s *Service) refuseGone(ses *session, c proto.Command) error {
	if mustDeliver(c) {
		name := nameOr(s.sessionNames(ses.owner)[ses.id], ses.id)
		s.undelivered(ses.owner, name, []proto.Command{c}, "", nil)
	}
	return errDeleted
}

// offer looks at what waits for ses (enqueue, a late write failure): for a session
// with no engine the plans loop is kicked (kick: it starts one if
// mayStart), a pull engine is offered it (pullOffer), an older one is
// pushed it (flushQueued). offer starts nothing itself.
func (s *Service) offer(ses *session) {
	switch {
	case !ses.loaded():
		s.kick(ses)
	case ses.pulls():
		s.pullOffer(ses)
	default:
		s.bg.Go(ses.flushQueued) // off the sender: a flush waits for the one under way
	}
}

// wakingQueued is how many items queued for s need a turn (the caller
// locks actMu): what the idle rules count (a quiet one waits on no turn).
func (s *session) wakingQueued() int {
	n := 0
	for _, c := range s.unpushed() {
		if wakes(c) {
			n++
		}
	}
	return n
}

// personItem reports whether c is the person's own message, an item.
func personItem(c proto.Command) bool { return strings.HasPrefix(c.WorkItem, personItemPrefix) }

// personHead reports whether the head item is the person's (actMu held).
func (s *session) personHead() bool { w := s.unpushed(); return len(w) > 0 && personItem(w[0]) }

// owedNow reports whether the head item may go now: the person's own, or
// any while the session is not paused (the caller locks actMu). The one
// rule for planHeld, flushQueued, pullOffer and answerNext: a pause (Stop
// all) stops every item but the person's word.
func (s *session) owedNow() bool {
	return s.personHead() || len(s.unpushed()) > 0 && s.spend.Paused == "" && !s.upgradeHeld()
}

// enqueue is the one way into ses.queued: a session a forget or
// DeleteEmpty took refuses it (refuseGone, its sender told); else c gets
// its work id (a `p` one when front: the person's, ahead of all but the
// person's own), the registry is saved, and the session is offered it
// (offer). It returns once c is saved: a failed start fails no send (the
// item stays; the log says why, startOwed). A failed save is the
// sender's error, nothing kept.
func (s *Service) enqueue(ses *session, c proto.Command, front bool) error {
	ses.actMu.Lock()
	if ses.deleting {
		ses.actMu.Unlock()
		return s.refuseGone(ses, c)
	}
	if front {
		c.WorkItem = newPersonItem()
		i := len(ses.queued) - len(ses.unpushed()) // behind what is being written
		for i < len(ses.queued) && personItem(ses.queued[i]) {
			i++
		}
		ses.queued = slices.Insert(slices.Clone(ses.queued), i, c)
	} else {
		if c.WorkItem == "" {
			c.WorkItem = newWorkItem()
		}
		ses.queued = append(slices.Clone(ses.queued), c)
	}
	ses.startFailed = false // new work: a start is worth trying again
	ses.actMu.Unlock()
	if err := s.saveRegistry(); err != nil {
		ses.actMu.Lock()
		ses.queued = slices.DeleteFunc(slices.Clone(ses.queued), func(q proto.Command) bool { return q.WorkItem == c.WorkItem })
		ses.actMu.Unlock()
		return fmt.Errorf("the message could not be saved: %w", err)
	}
	s.offer(ses)
	return nil
}

// personFront reports whether c is the person's own word (a message
// they typed, an answer): enqueue puts it at the front.
func personFront(c proto.Command) bool {
	switch p := c.Payload.(type) {
	case *proto.User:
		return !p.Auto
	case *proto.Answer:
		return true
	}
	return false
}

// pullOffer looks at ses's work: a pending Next is answered, a running
// turn told an item is due; for an engine asleep the plans loop is kicked
// (kick).
func (s *Service) pullOffer(ses *session) {
	if !ses.loaded() {
		s.kick(ses)
		return
	}
	ses.mu.Lock()
	ses.actMu.Lock()
	pending, due := ses.next != nil, ses.inTurn && ses.owedNow()
	ses.actMu.Unlock()
	if !pending && due && ses.eng != nil && !ses.stopping {
		_ = ses.write(proto.NewCommand("", &proto.ControlCmd{ID: proto.NextCtl, Action: proto.NextDue}))
	}
	ses.sayStuck() // its engine's stop gave up: the person sees why nothing reads it
	ses.mu.Unlock()
	if pending {
		s.answerNext(ses)
	}
}

// nextIn is the engine's Next.
func (ses *session) nextIn(n proto.Next) {
	s := ses.svc
	ses.actMu.Lock()
	// The item named, wherever it is: the person's message goes in ahead
	// of one already handed.
	i := slices.IndexFunc(ses.queued, func(q proto.Command) bool { return n.Last != "" && q.WorkItem == n.Last })
	popped := i >= 0
	if popped {
		ses.queued = slices.Delete(slices.Clone(ses.queued), i, i+1)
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
	// The slots are read under mu, once: both words below come from that
	// one read. The person's item with no slot is given one past the cap
	// by the queue (OwnerNow.Person): this kicks it (want, below).
	ses.mu.Lock()
	slots := s.plans.HeldSince() // the queue's before actMu (planslots.go)
	_, holds := slots[ses.id]
	over := givesBack(ses.id, slots, s.plans.Cap())
	ses.actMu.Lock()
	n := ses.next
	// stopping: its stop line is out, and a line after it is never read
	// (the next engine pulls what waits).
	if n == nil || !ses.pull || ses.eng == nil || !ses.running || ses.stopping {
		ses.actMu.Unlock()
		ses.mu.Unlock()
		return
	}
	raw := ses.rawAnswers()
	w := ses.unpushed() // after raw, now pushing
	paused := ses.spend.Paused != ""
	inQ := ses.inQueue()
	person := ses.personHead()
	owed := ses.owedNow()
	// paused: it waits on the person, not a slot; the person's own message
	// is their word, and goes.
	want := owed || n.OwnWake && !paused
	held := inQ && holds
	// A quiet head (pull.go wakes) costs no turn: an engine in its Next
	// commits it with none, so it goes with no slot, in or out of the
	// queue (owed nothing for it, the owner would wait forever).
	quiet := owed && !paused && !wakes(w[0])
	var c *proto.Command
	switch {
	case n.Mid:
		none := proto.NewCommand("", &proto.ControlCmd{ID: proto.NextCtl, Action: proto.NextNone})
		c = &none
		if owed {
			c = &w[0]
		}
	case quiet:
		c = &w[0]
	case !want || (inQ && !held) || (held && over && !person):
	case len(w) > 0:
		c = &w[0]
	default:
		g := proto.NewCommand("", &proto.ControlCmd{ID: proto.NextCtl, Action: proto.NextGrant})
		c = &g
	}
	// Write first, then close the Next (the engine's epoch: what it was
	// handed): a refused write leaves the Next open as it was, nothing to
	// undo. A late failure is the engine gone with it, and its Next and
	// handed item with it (exited); the item is still queued.
	var answer proto.Command
	if c != nil {
		answer = *c // c points into ses.queued, which may change once actMu goes
	}
	if c == nil && !n.Mid && held {
		// Its slot goes back (below): "this once" ends with it, decided
		// under the same actMu as the pause it read, so a "this once" the
		// person says after this is the next slot's
		// (i_1mb462a2592tt56c6bsaa7).
		if ses.spend.Once && budgetTrace != nil {
			budgetTrace("answerNext-released", ses.id, ses.spend.Paused, true, budgetSpent(ses.spend))
		}
		ses.spend.Released()
	}
	ses.actMu.Unlock()
	defer ses.mu.Unlock()
	// The raw answers first, in order, each through the push cursor
	// (pushItem): one refused now and all after it wait again, unwritten
	// (one after it would go before it), and the Next stays open.
	wrote := true
	for i, r := range raw { // Remove after v0.27.x: an engine with CapPull alone
		if err := ses.pushItem(r); err != nil {
			log.Printf("dund: session %s: an answer did not go, saved for the next engine: %v", ses.id, err)
			ses.actMu.Lock()
			for _, rest := range raw[i+1:] {
				delete(ses.pushing, rest.WorkItem)
			}
			ses.actMu.Unlock()
			wrote = false
			break
		}
	}
	if c != nil && wrote {
		if err := ses.write(answer); err != nil {
			log.Printf("dund: session %s: the answer to its next did not go, its Next stays open: %v", ses.id, err)
		} else {
			ses.actMu.Lock()
			if ses.next == n {
				ses.next, ses.nextDone = nil, n.Seq
				if answer.WorkItem != "" {
					ses.handed = answer.WorkItem // the engine has it, until a Next names it (forget's word)
				}
			}
			ses.actMu.Unlock()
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

// givesBack: the slots are over the cap, and id is one of the latest
// come of them (by since, then id), as many as are over. So the
// overshoot ends at the owner that caused it (the person's item, past the
// cap: OwnerNow.Person), not at
// one counted inside the cap before. Two giving back at once leave the
// box one under the cap until the next kick fills it.
func givesBack(id string, slots map[string]time.Time, limit int) bool {
	counted := slices.Collect(maps.Keys(slots))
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

// pullPerson is the person's message or answer written raw (no work id)
// to a pull session, once it is put (mu held): the Next out is void, as
// the engine answers its own Next with it. Written first: a refused write
// voids nothing. It takes no slot: the person's items take theirs from
// the queue (OwnerNow.Person).
func (ses *session) pullPerson(c proto.Command, out *proto.Next) {
	if c.WorkItem != "" || out == nil {
		return
	}
	switch c.Payload.(type) {
	case *proto.User, *proto.Answer:
	default:
		return
	}
	ses.actMu.Lock()
	defer ses.actMu.Unlock()
	// out, the Next open before the put: one the engine sent since (it
	// read c, ran its turn and asks again) is not voided.
	if ses.pull && ses.next == out {
		ses.nextDone, ses.next = out.Seq, nil
	}
}

// nextOut is the engine's open Next now, or nil (pullPerson's).
func (ses *session) nextOut() *proto.Next {
	ses.actMu.Lock()
	defer ses.actMu.Unlock()
	return ses.next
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
	if ses.next == nil || ses.next.OwnWake || ses.inTurn || ses.loudJobs() || len(ses.agents) > 0 {
		return false
	}
	return !ses.queuedWakes() || ses.spend.Paused != "" // a quiet item waits on no turn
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

// pullOn tells the engine to pull (mu held). It releases nothing: a slot
// ends with its engine (exited, planHeld), the one place. A NextOn
// refused now is an engine that is gone or not reading: its exit gives
// the slot back; one failed later is that engine gone.
func (s *session) pullOn() {
	if err := s.write(proto.NewCommand("", &proto.ControlCmd{ID: proto.NextCtl, Action: proto.NextOn})); err != nil {
		log.Printf("dund: session %s: pull on: %v", s.id, err)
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
