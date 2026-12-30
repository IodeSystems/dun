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
	"sync"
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
func (s *session) queuedWakes() bool { return slices.ContainsFunc(s.queued, wakes) }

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

// rawAnswers takes the answers at the head of s's queue that its engine
// cannot take as items (no CapAnswerItems: an engine started after the
// item was made), to be pushed as commands, as before (actMu held). An
// answer item handed to it would never be committed. Each keeps its work
// id: one whose write fails goes back (pushRaw).
func (s *session) rawAnswers() []proto.Command {
	if proto.HasCap(s.engCaps, proto.CapAnswerItems) {
		return nil
	}
	var out []proto.Command
	for len(s.queued) > 0 {
		if _, ok := s.queued[0].Payload.(*proto.Answer); !ok {
			break
		}
		out = append(out, s.queued[0])
		s.queued = slices.Clone(s.queued[1:])
	}
	return out
}

// pushRaw writes rawAnswers' answers as commands, in order (mu held).
// One the writer refuses, now or later, goes back to the head of the
// queue in send order (headBack). ok is false on a refusal now: it and
// all after it go back, and nothing after them is written (it would go
// before them).
func (s *session) pushRaw(raw []proto.Command) (ok bool) {
	back := &headBack{ses: s}
	for i, r := range raw { // Remove after v0.27.x: an engine with CapPull alone
		c := r
		c.WorkItem = ""
		if err := s.writeOr(c, back.onFail(i, r)); err != nil {
			log.Printf("dund: session %s: an answer did not go, saved for the next engine: %v", s.id, err)
			for j := i; j < len(raw); j++ {
				back.put(j, raw[j], false)
			}
			return false
		}
	}
	return true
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

// offer looks at what waits for ses after a put-back: a session with no
// engine is started for it (startOwed), a pull engine is offered it
// (pullOffer), an older one is pushed it (flushQueued).
func (s *Service) offer(ses *session) {
	switch {
	case !ses.loaded():
		s.startOwed(ses)
	case ses.pulls():
		s.pullOffer(ses)
	default:
		ses.flushQueued()
	}
}

// headBack puts commands back at the head of ses's queue when their write
// fails, at once or late (writeOr's failed): in the order they were sent
// (rank), whatever order the failures come in. One per batch (a flush,
// pushRaw's answers). A late one may land after the next engine's Ready
// flush: the registry is saved and the session offered it again (offer).
type headBack struct {
	ses   *session
	ranks []int // ranks put back; under actMu
}

func (h *headBack) put(rank int, c proto.Command, late bool) {
	s := h.ses
	s.actMu.Lock()
	at := 0
	for _, r := range h.ranks {
		if r < rank {
			at++
		}
	}
	h.ranks = append(h.ranks, rank)
	s.queued = slices.Insert(slices.Clone(s.queued), at, c)
	s.actMu.Unlock()
	if late {
		s.svc.bg.Go(func() {
			if err := s.svc.saveRegistry(); err != nil {
				log.Printf("dund: registry: %v", err)
			}
			s.svc.offer(s)
		})
	}
}

// onFail is writeOr's failed for c, rank in its batch: put back once.
func (h *headBack) onFail(rank int, c proto.Command) func(bool) {
	var once sync.Once
	return func(bool) { once.Do(func() { h.put(rank, c, true) }) }
}

// startOwed starts ses's engine when work waits that may go and needs a
// turn (owedNow, a waking item): a root, or the person's own item, now;
// an owner by the queue's wait (never past the cap); a pause stops all
// but the person's. The one start for what waits with no engine: a send
// (pullOffer), an engine's end after a stop (exited).
func (s *Service) startOwed(ses *session) {
	ses.actMu.Lock()
	inQ, owed, person := ses.inQueue(), ses.owedNow() && ses.queuedWakes() && !ses.deleting, ses.personHead()
	ses.actMu.Unlock()
	switch {
	case !owed:
	case inQ && !person:
		s.plans.Wait(ses.id)
		s.plans.Poke()
	default:
		s.bg.Go(func() { _ = ses.ensureRunning() })
	}
}

// startToRead starts ses's engine for dund's own quiet note after a
// restart (resumeFlagged, restoredReply): a root at once; an owner by the
// queue's wait, never past the cap (one owed nothing else reads it with
// its next work); a paused one not at all.
func (s *Service) startToRead(ses *session) error {
	ses.actMu.Lock()
	inQ, paused := ses.inQueue(), ses.spend.Paused != ""
	ses.actMu.Unlock()
	switch {
	case paused:
		return nil
	case inQ:
		s.plans.Wait(ses.id)
		s.plans.Poke()
		return nil
	}
	return ses.ensureRunning()
}

// wakingQueued is how many items queued for s need a turn (the caller
// locks actMu): what the idle rules count (a quiet one waits on no turn).
func (s *session) wakingQueued() int {
	n := 0
	for _, c := range s.queued {
		if wakes(c) {
			n++
		}
	}
	return n
}

// personItem reports whether c is the person's own message, an item.
func personItem(c proto.Command) bool { return strings.HasPrefix(c.WorkItem, personItemPrefix) }

// personHead reports whether the head item is the person's (actMu held).
func (s *session) personHead() bool { return len(s.queued) > 0 && personItem(s.queued[0]) }

// owedNow reports whether the head item may go now: the person's own, or
// any while the session is not paused (the caller locks actMu). The one
// rule for planHeld, flushQueued, pullOffer and answerNext: a pause (Stop
// all) stops every item but the person's word.
func (s *session) owedNow() bool {
	return s.personHead() || len(s.queued) > 0 && s.spend.Paused == ""
}

// pullPersonGate is the person's message to a pull session: an item, kept
// before it returns, ahead of every item but the person's own earlier
// ones. It is handed at the next Next past the cap (Take) and past a
// pause, as the person's word was when written straight in: they are
// there, and asked. An engine not running is started now.
func (s *Service) pullPersonGate(ses *session, c proto.Command) error {
	c.WorkItem = newPersonItem()
	ses.actMu.Lock()
	if ses.deleting {
		ses.actMu.Unlock()
		return s.refuseGone(ses, c)
	}
	i := 0
	for i < len(ses.queued) && personItem(ses.queued[i]) {
		i++
	}
	ses.queued = slices.Insert(slices.Clone(ses.queued), i, c)
	ses.startFailed = false
	ses.actMu.Unlock()
	drop := func() {
		ses.actMu.Lock()
		ses.queued = slices.DeleteFunc(ses.queued, func(q proto.Command) bool { return q.WorkItem == c.WorkItem })
		ses.actMu.Unlock()
	}
	if err := s.saveRegistry(); err != nil {
		drop()
		return fmt.Errorf("the message could not be saved: %w", err)
	}
	if err := ses.ensureRunning(); err != nil {
		drop()
		if err2 := s.saveRegistry(); err2 != nil {
			log.Printf("dund: registry: %v", err2)
		}
		return err
	}
	s.pullOffer(ses)
	return nil
}

// keepForNext saves c, sent to an engine whose stop line is out, for the
// next engine (sendNow): an item in ses.queued, in the registry before
// the send returns. The person's message or answer goes ahead of all but
// the person's own (a `p` id), the rest after. The engine's exit starts
// the next one for it (exited, startOwed); one gone already is started
// now (pullOffer). A failed save is the sender's error, nothing saved.
func (s *Service) keepForNext(ses *session, c proto.Command) error {
	person := false
	switch p := c.Payload.(type) {
	case *proto.User:
		person = !p.Auto
	case *proto.Answer:
		person = true
	}
	ses.actMu.Lock()
	if ses.deleting {
		ses.actMu.Unlock()
		return s.refuseGone(ses, c)
	}
	if person {
		c.WorkItem = newPersonItem()
		i := 0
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
	ses.startFailed = false
	ses.actMu.Unlock()
	if err := s.saveRegistry(); err != nil {
		ses.actMu.Lock()
		ses.queued = slices.DeleteFunc(ses.queued, func(q proto.Command) bool { return q.WorkItem == c.WorkItem })
		ses.actMu.Unlock()
		return fmt.Errorf("the message could not be saved: %w", err)
	}
	s.pullOffer(ses)
	return nil
}

// pullGate is planGate for a pull session: c waits in the queued commands
// with a work id, and goes as an answer to a Next. A session outside the
// queue (a root), not paused, with no engine is started now, as a send started it:
// a failed start is the sender's error, and the item is not kept.
func (s *Service) pullGate(ses *session, c proto.Command) error {
	c.WorkItem = newWorkItem()
	ses.actMu.Lock()
	if ses.deleting {
		ses.actMu.Unlock()
		return s.refuseGone(ses, c)
	}
	ses.queued = append(ses.queued, c)
	ses.startFailed = false // new work: a start is worth trying again
	// Paused (Stop all): it waits for the person. Quiet: it rides the next
	// work, and starts nothing.
	startNow := !ses.inQueue() && ses.spend.Paused == "" && wakes(c)
	ses.actMu.Unlock()
	drop := func() {
		ses.actMu.Lock()
		ses.queued = slices.DeleteFunc(ses.queued, func(q proto.Command) bool { return q.WorkItem == c.WorkItem })
		ses.actMu.Unlock()
	}
	if err := s.saveRegistry(); err != nil {
		drop()
		return err
	}
	if startNow {
		if err := ses.ensureRunning(); err != nil {
			drop()
			if err2 := s.saveRegistry(); err2 != nil {
				log.Printf("dund: registry: %v", err2)
			}
			return err
		}
	}
	s.pullOffer(ses)
	return nil
}

// pullOffer looks at ses's work: a pending Next is answered, a running
// turn told an item is due, an engine asleep started (in the queue: it
// waits for a slot).
func (s *Service) pullOffer(ses *session) {
	if !ses.loaded() {
		s.startOwed(ses)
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
	// The slots are read under mu (the person's Take is made under it),
	// once: both words below come from that one read.
	ses.mu.Lock()
	ses.actMu.Lock()
	person, inQ := ses.personHead(), ses.inQueue()
	ses.actMu.Unlock()
	if person && inQ {
		s.plans.Take(ses.id) // the person's message runs now, past the cap
	}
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
	paused := ses.spend.Paused != ""
	inQ = ses.inQueue()
	person = ses.personHead()
	owed := ses.owedNow()
	// paused: it waits on the person, not a slot; the person's own message
	// is their word, and goes.
	want := owed || n.OwnWake && !paused
	held := inQ && holds
	// A quiet head (pull.go wakes) costs no turn: an engine in its Next
	// commits it with none, so it goes with no slot, in or out of the
	// queue (owed nothing for it, the owner would wait forever).
	quiet := owed && !paused && !wakes(ses.queued[0])
	var c *proto.Command
	switch {
	case n.Mid:
		none := proto.NewCommand("", &proto.ControlCmd{ID: proto.NextCtl, Action: proto.NextNone})
		c = &none
		if owed {
			c = &ses.queued[0]
		}
	case quiet:
		c = &ses.queued[0]
	case !want || (inQ && !held) || (held && over && !person):
	case len(ses.queued) > 0:
		c = &ses.queued[0]
	default:
		g := proto.NewCommand("", &proto.ControlCmd{ID: proto.NextCtl, Action: proto.NextGrant})
		c = &g
	}
	prevDone, prevHanded := ses.nextDone, ses.handed
	if c != nil {
		ses.next, ses.nextDone = nil, n.Seq
		if c.WorkItem != "" {
			ses.handed = c.WorkItem // the engine has it, until a Next names it (forget's word)
		}
	}
	ses.actMu.Unlock()
	defer ses.mu.Unlock()
	wrote := ses.pushRaw(raw)
	if !wrote && c != nil {
		// Nothing went: the Next stays open, as it was, for a later answer.
		ses.actMu.Lock()
		if ses.next == nil {
			ses.next, ses.nextDone, ses.handed = n, prevDone, prevHanded
		}
		ses.actMu.Unlock()
	}
	if len(raw) > 0 {
		s.bg.Go(func() {
			if err := s.saveRegistry(); err != nil {
				log.Printf("dund: registry: %v", err)
			}
		})
	}
	if c != nil && wrote {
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

// givesBack: the slots are over the cap, and id is one of the latest
// come of them (by since, then id), as many as are over. So the
// overshoot ends at the owner that caused it (the person's Take), not at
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

// pullPerson is the person's message or answer written to a pull
// session (mu held): the Next out is void, and in the queue the session
// takes a slot past the cap (Take). undo puts the Next back when the
// write is refused (the engine never read c).
func (ses *session) pullPerson(c proto.Command) (undo func()) {
	undo = func() {}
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
	if n := ses.next; n != nil {
		done := ses.nextDone
		ses.nextDone, ses.next = n.Seq, nil
		undo = func() {
			ses.actMu.Lock()
			if ses.next == nil && ses.nextDone == n.Seq {
				ses.next, ses.nextDone = n, done
			}
			ses.actMu.Unlock()
		}
	}
	inQ := ses.inQueue()
	ses.actMu.Unlock()
	if inQ {
		ses.svc.plans.Take(ses.id)
	}
	return undo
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

// pullOn tells the engine to pull (mu held). One that does not go leaves
// no slot held: the engine is not pulling, and no Next would end it.
func (s *session) pullOn() {
	// Refused now, or not written later by the writer: either way the
	// engine never pulls, so no slot stays held. Later only while that
	// engine is still the session's: the next engine's slot is its own.
	release := func() {
		s.actMu.Lock()
		inQ := s.inQueue()
		s.actMu.Unlock()
		if inQ {
			s.svc.plans.Held(s.id, false)
		}
	}
	late := func(same bool) {
		if same {
			release()
		}
	}
	if err := s.writeOr(proto.NewCommand("", &proto.ControlCmd{ID: proto.NextCtl, Action: proto.NextOn}), late); err != nil {
		release()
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
