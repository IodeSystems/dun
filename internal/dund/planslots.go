package dund

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"

	"sort"
	"time"

	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/internal/yourasks"

	"github.com/iodesystems/dun/internal/dunconfig"
	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/proto"
)

// Running plan owners, dund's host side (docs/sessions.md "The queue";
// the rules are plansvc's: the held and waiting owners, admission under
// plans.running and the folder lock, the yield and idle rules, the
// budget's trip and its ask). dund gives what is its own:
//
//   - The queue of commands is dund's existing delivery path: send. A
//     delivery to an owner with no running engine (its kickoff and the
//     controls before it, an answered ask, a scheduled message, a peer's
//     message) is kept in the session's queued commands (in the registry),
//     and the owner waits (plansvc.Queue.Wait). When the queue starts it
//     (StartOwner), its queued commands go in order (flushQueued). The
//     person's own word to an owner (a client's message, sendPerson) is
//     never queued, nor is a session that is not an owner.
//   - A slot is a running engine: attach and adopt take it, the engine's
//     exit gives it back (planHeld). An owner that yields is stopped
//     (StopOwner); its files stay, and the next delivery starts it again.
//     That is the push path, for an engine that does not pull. An engine
//     that pulls (pull.go) asks for each item: its slot is the queue's
//     held mark from an answer to its next Next.
//   - The knobs are dund's config file's nudges and its env, read at each
//     use (planKnobs).
//
// Lock order: a session's mu, then the queue's, then a session's actMu.
// The kick reads each session first (OwnersNow).

// planYieldIdle is how long an idle owner keeps its slot while another
// waits (plansvc.DefaultYieldIdle). Tests set it to 0: at once.
var planYieldIdle = plansvc.DefaultYieldIdle

// budgetTrace records budget trip/ask and slot give-back events for a
// test's timestamped trace (planslots_budgetonce_diag_test.go). Nil in
// production, and it changes no behaviour. Some sites call it with the
// session's actMu held, so it must only append to its own synchronised
// store: never take actMu, never block. spent is -1 when none is reported.
var budgetTrace func(site, id string, paused string, once bool, spent float64)

func budgetSpent(b plansvc.Budget) float64 {
	if b.Spent == nil {
		return -1
	}
	return *b.Spent
}

// planKnobs is plans.running and plans.budget (USD) in force: the config
// file's nudges and the env (harness.PlanKnobs), read at each use. Tests
// swap it.
var planKnobs = func() (running int, budget float64) {
	return harness.PlanKnobs(dunconfig.LoadConfig().Nudges, os.Getenv)
}

// planHost is the Service as the task layer's host: its engines, its
// delivery, and what it sees of its owners.
type planHost struct{ s *Service }

var (
	_ plansvc.Engines = (*planHost)(nil)
	_ plansvc.Feed    = (*planHost)(nil)
	_ plansvc.Writer  = (*planHost)(nil)
	_ plansvc.Waker   = (*planHost)(nil)
)

// initPlans sets up the queue and the asks.
func (s *Service) initPlans() {
	h := planHost{s}
	s.plans = &plansvc.Queue{Feed: h, Engines: h,
		Running:    func() int { r, _ := planKnobs(); return r },
		PerSpawner: func() int { return agentsMax() },
		Hold:       func() bool { return s.isClosing() || s.UpgradeStatus() != nil },
		YieldIdle:  planYieldIdle, NoYieldWait: planYieldIdle == 0,
		Log: func(line string) { log.Printf("dund: %s", line) }}
	s.asks = plansvc.OpenAsks(dundState{s.dir}, s.dir)
	s.heard = plansvc.OpenHeard(dundState{s.dir})
	s.asks.Edited = s.proposalEdited
	s.modelGrants = plansvc.OpenModelGrants(dundState{s.dir}, s.asks) // modelask.go
	s.yours = yourasks.Open(dundState{s.dir})                         // yourasks.go
	s.yours.Decided = s.asks.Decided                                  // a decided subject's steps stay; it is never merged
	s.xneeds = &plansvc.XNeeds{Plans: dundPlans{s}, Writer: h, Waker: h, State: dundState{s.dir}}
	s.live = s.newLive() // live.go
}

// dundState is dund's State for the task layer: files in its directory,
// written as the registry is.
type dundState struct{ dir string }

var _ plansvc.State = (*dundState)(nil)

func (d dundState) ReadState(name string) ([]byte, error) {
	return plansvc.DirState(d.dir).ReadState(name)
}

func (d dundState) WriteState(name string, b []byte) error {
	return writeFileAtomic(filepath.Join(d.dir, name), b)
}

// inQueue: the session is a spawned one the queue runs (plans.running,
// agents.max): every spawned session but a discussion, which the person
// waits on (subject.go). actMu held.
func (ses *session) inQueue() bool { return ses.spawnedBy != "" && !ses.child.discussion() }

// planPoke asks the queue to look at the slots again.
func (s *Service) planPoke() {
	s.plans.Poke()
	s.pullAnswerSoon() // outside the queue too: a pause lifted
}

// planLoad reads, at a restart, which owners a /until run is owed its
// next turn (untilOwed, from disk), and stamps the owed ones' wait order,
// oldest session first. Who waits is OwnerNow.Owed at each kick: a
// paused owner with work queued is owed once its pause lifts.
func (s *Service) planLoad() {
	var ids []string
	for _, ses := range s.all() {
		ses.actMu.Lock()
		owner, paused, n := ses.inQueue(), ses.spend.Paused != "", len(ses.queued)
		discussion := ses.child.discussion() && !ses.child.Ended
		ses.actMu.Unlock()
		if discussion && n > 0 {
			s.bg.Go(func() { s.discussionStart(ses) }) // a discussion's first message, not sent before the restart
		}
		if !owner {
			continue
		}
		until := n == 0 && harness.UntilOwedOf(harness.SessionFile(ses.workspace, ses.id))
		ses.actMu.Lock()
		ses.untilOwed = until
		ses.actMu.Unlock()
		if !paused && (n > 0 || until) {
			ids = append(ids, ses.id)
		}
	}
	sort.Strings(ids)
	s.plans.Load(ids)
}

// planHeld notes that ses's engine started (it holds a slot) or is gone
// (it gives it back). An owner gone with work still queued, or a /until
// run still owed, waits again; "this once" past its budget ends with it.
func (s *Service) planHeld(ses *session, on bool) {
	_, holds := s.plans.HeldSince()[ses.id] // the queue's before actMu
	ses.actMu.Lock()
	owner, pull := ses.inQueue(), ses.pull
	again := ses.owedNow() // the person's message goes past a pause
	none := len(ses.queued) == 0
	if !on {
		// The engine's epoch ends: its Next, the item it was handed and
		// (below) its slot go with it, the one place they are dropped.
		ses.pull, ses.next, ses.handed, ses.pushing = false, nil, "", nil
	}
	if !on && owner && holds && !ses.stopPaused {
		// "This once" ends with the slot it was given in. Not here: a slot
		// given back at a Next (answerNext) ended it there, and an engine
		// that exits after that holds none; the queue's yield of it paused
		// at its budget is the pause's, though it may run after the answer.
		// A "this once" said since either is the next slot's
		// (i_1mb462a2592tt56c6bsaa7).
		if ses.spend.Once && budgetTrace != nil {
			budgetTrace("planHeld-released", ses.id, ses.spend.Paused, true, budgetSpent(ses.spend))
		}
		ses.spend.Released()
	}
	// The yield's mark is its engine's: cleared at each start too, as an
	// engine that replaced the paused one before its exit was read
	// (exited returns early for it) starts a slot of its own.
	ses.stopPaused = false
	if on {
		ses.untilOwed = false // its engine runs the run
	}
	ses.actMu.Unlock()
	if !owner {
		if on && !pull && again { // Remove after v0.27.x: an engine with no CapPull
			s.bg.Go(ses.flushQueued) // what waited for its pull is pushed
		}
		return
	}
	if on && pull {
		// The queue's held mark is the slot. Started by the queue it holds
		// one already; adopted mid-turn after a restart it holds one now
		// (its Next gives it back once idle), so the owners planLoad finds
		// waiting do not start beside it past the cap.
		s.plans.Held(ses.id, true)
		return
	}
	if on && again {
		// Started some other way (the person opened it): what waited goes.
		// Remove after v0.27.x: a push owner (an engine with no CapPull).
		s.bg.Go(ses.flushQueued)
	}
	if !on && none {
		// A /until run under way when its engine went is owed its next
		// turn (OwnerNow.Owed). Read with no engine on the file.
		until := harness.UntilOwedOf(harness.SessionFile(ses.workspace, ses.id))
		ses.actMu.Lock()
		ses.untilOwed = until
		ses.actMu.Unlock()
	}
	s.plans.Held(ses.id, on)
}

// planGate is send's look at a plan owner: c is queued when the owner has
// no running engine, is paused at its budget, or has commands queued
// ahead of it. queued false: send delivers c now (not an owner, or one
// running with nothing ahead, or a command that is not a delivery).
func (s *Service) planGate(ses *session, c proto.Command) (queued bool, err error) {
	switch c.Payload.(type) {
	case *proto.User, *proto.ControlCmd, *proto.PeerMsg, *proto.ServiceNotice:
	default:
		return false, nil
	}
	if ses.pulls() {
		if _, ctl := c.Payload.(*proto.ControlCmd); ctl && !ses.loaded() && !ses.inQueue() {
			// A control is no send to save: one that no engine can answer
			// is its sender's error (a deadline's switch escalates). A gone
			// session refuses it as any send (refuseGone); one mayStart
			// refuses (paused: Stop all; given up) is not started: the
			// control waits with its work.
			ses.actMu.Lock()
			gone := ses.deleting
			ses.actMu.Unlock()
			if gone {
				return true, s.refuseGone(ses, c)
			}
			if err := ses.startIfMay(); errors.Is(err, errDeleted) {
				return true, s.refuseGone(ses, c)
			} else if err != nil {
				return true, err
			}
		}
		return true, s.enqueue(ses, c, false) // handed at a Next (answerNext)
	}
	// Remove after v0.27.x, to the end: the push path (an engine with no CapPull).
	ses.actMu.Lock()
	if !ses.inQueue() {
		ses.actMu.Unlock()
		return false, nil
	}
	paused := ses.spend.Paused != ""
	ahead := ses.flushing || len(ses.queued) > 0
	ses.actMu.Unlock()
	if ses.loaded() && !paused && !ahead {
		return false, nil
	}
	if err := s.enqueue(ses, c, false); err != nil {
		return true, err
	}
	s.planPoke()
	return true, nil
}

// flushQueued sends ses's queued commands in order, each once, through
// the push cursor (pushItem): one leaves the queue when its line is
// written; one that does not go stays first, for the next start. A plan
// paused at its budget keeps them.
func (ses *session) flushQueued() {
	ses.flushMu.Lock()
	defer ses.flushMu.Unlock()
	ses.svc.pullIDs(ses) // the cursor marks work ids: a kickoff's, an older dund's
	defer func() {
		ses.actMu.Lock()
		ses.flushing = false
		ses.actMu.Unlock()
	}()
	for {
		if ses.host != nil {
			return
		}
		ses.actMu.Lock()
		owed := ses.owedNow()
		ses.actMu.Unlock()
		if !owed { // nothing to send starts nothing: a flush after a stop
			return
		}
		if !ses.loaded() {
			ses.svc.kick(ses) // the plans loop starts it, and its start flushes
			return
		}
		ses.mu.Lock()
		if ses.stopping || ses.eng == nil {
			// Its stop line is out: the next engine's Ready flushes them.
			ses.mu.Unlock()
			return
		}
		ses.actMu.Lock()
		if !ses.owedNow() {
			ses.actMu.Unlock()
			ses.mu.Unlock()
			return
		}
		c := ses.unpushed()[0]
		ses.markPushing(c.WorkItem, ses.writer())
		ses.flushing = true
		ses.actMu.Unlock()
		err := ses.pushItem(c)
		ses.mu.Unlock()
		if err != nil {
			log.Printf("dund: session %s: a queued command did not go: %v", ses.id, err)
			return
		}
	}
}

// OwnersNow is every session the queue may start as dund sees it now
// (plansvc.Feed): the plan owners, and the roots (Root).
func (h planHost) OwnersNow() []plansvc.OwnerNow {
	var out []plansvc.OwnerNow
	for _, ses := range h.s.all() {
		if o, ok := ses.ownerNow(); ok {
			// A budget up its chain spent by its tree holds it too: it
			// waits, and gives its slot back once idle (briefchild.go).
			if !o.Paused && o.Spawner != "" && o.Spawner != plansvc.Person && h.s.budgetAbove(o.Spawner) != nil {
				o.Paused = true
			}
			out = append(out, o)
		}
	}
	return out
}

func (ses *session) ownerNow() (plansvc.OwnerNow, bool) {
	if ses.host != nil {
		return plansvc.OwnerNow{}, false // an older engine's in-process child: no engine of its own
	}
	o := plansvc.OwnerNow{ID: ses.id, Folder: filepath.Clean(ses.workspace), Worktree: ses.ownWT, Loaded: ses.loaded()}
	ses.mu.Lock()
	gaveUp := ses.gaveUp // its restarts ran out: the person's send or restart is the retry
	ses.mu.Unlock()
	ses.actMu.Lock()
	defer ses.actMu.Unlock()
	may := ses.mayStartLocked(gaveUp)
	o.Barred = !may
	// Work owed now (owedNow: not paused but the person's, nor an
	// automatic item an upgrade holds) that needs a turn: a quiet notice
	// waits for the next work, owed nothing.
	work := ses.owedNow() && ses.queuedWakes()
	o.Paused = ses.spend.Paused != ""
	o.Person = ses.personHead()
	if !ses.inQueue() {
		// A root: started when owed; its engine's Next is answered by
		// pullOffer, not the queue.
		o.Root = true
		o.Owed = may && !o.Loaded && (work || ses.engineOwed)
		return o, true
	}
	o.Spawner, o.Beside = ses.spawnedBy, ses.child != nil
	o.Pull, o.Occupied = ses.pull && o.Loaded, len(ses.jobs) > 0 || len(ses.agents) > 0
	pending := o.Pull && ses.next != nil && !ses.next.Mid && (work || ses.next.OwnWake)
	o.Owed = may && ((!o.Loaded && (work || ses.untilOwed || ses.engineOwed)) || pending)
	o.Idle = ses.act.Idle(plansvc.IdleInputs{Occupied: ses.occupied(), Flushing: ses.flushing, Tripping: ses.tripping,
		Queued: ses.wakingQueued(), Paused: o.Paused})
	o.IdleFor = time.Since(ses.lastActive)
	return o, true
}

// StartOwner starts an owner given a slot, and sends what waited for it
// (plansvc.Engines).
func (h planHost) StartOwner(id string) error {
	ses := h.s.byID(id)
	if ses == nil {
		return fmt.Errorf("no session %s", id)
	}
	if ses.host != nil {
		return errLegacyChild(ses)
	}
	if ses.loaded() && ses.pulls() {
		h.s.answerNext(ses) // its pending Next, if any; else its next one ends the slot
		return nil
	}
	if err := ses.start(ses.mayGate); errors.Is(err, errNoStart) {
		return err
	} else if err != nil {
		ses.startFailedNow(err)
		return err
	}
	ses.setStartFailed(false)
	if ses.pulls() {
		h.s.answerNext(ses) // its first Next may have come already
		return nil
	}
	ses.flushQueued() // Remove after v0.27.x: a push owner
	return nil
}

// setStartFailed notes the queue's start of ses failed (on), or it
// started or was given new work (off).
func (ses *session) setStartFailed(on bool) {
	ses.actMu.Lock()
	ses.startFailed = on
	ses.actMu.Unlock()
}

// errNoStart refuses the queue's start of a session mayStart refuses
// since it was chosen.
var errNoStart = errors.New("may not start now")

// mayStartLocked is the one rule for whether an engine may be started for
// s (actMu held; gaveUp read under mu): not forgotten (deleting), not a
// client's engine that ended, not given up (its restarts ran out), its
// last start not failed (new work, a restart or a person's send clears
// it), and not paused unless the person's own item is at the head.
func (s *session) mayStartLocked(gaveUp bool) bool {
	if s.deleting || s.ended.Load() || gaveUp || s.startFailed {
		return false
	}
	return s.spend.Paused == "" || s.personHead()
}

// mayGate is mayStart as start's gate, under mu: paused, forgotten or
// given up since the caller looked (a Stop all, a forget) starts
// nothing (errNoStart), and a stop after it sees the engine the start
// makes.
func (s *session) mayGate() error {
	s.actMu.Lock()
	defer s.actMu.Unlock()
	if !s.mayStartLocked(s.gaveUp) {
		return errNoStart
	}
	return nil
}

// mayStart is mayStartLocked with no lock of s held.
func (s *session) mayStart() bool {
	s.mu.Lock()
	gaveUp := s.gaveUp
	s.mu.Unlock()
	s.actMu.Lock()
	defer s.actMu.Unlock()
	return s.mayStartLocked(gaveUp)
}

// startFailedNow is a start of s that failed (the queue's): its work
// stays queued, a send of it does not fail, and the person is told why
// (start_failed, the log, dund.log). It is not tried again until new work,
// a restart or the person's send (startFailed, mayStart). dund closing is
// no failure: nothing is said.
func (s *session) startFailedNow(err error) {
	if errors.Is(err, errDeleted) || errors.Is(err, errNoStart) || err.Error() == proto.ErrServiceClosing {
		return
	}
	s.actMu.Lock()
	s.startFailed = true
	person := s.personHead()
	s.actMu.Unlock()
	s.svc.startFailed(s.id, err) // the asks that wait on it go up the chain (askup.go)
	log.Printf("dund: session %s: the engine did not start: %v", s.id, err)
	s.log.Append(proto.NewEvent(&proto.EngineState{State: "start_failed", Reason: err.Error(), Person: person}))
}

// startIfMay starts s's engine unless mayStart refuses, for a client that
// views it (Poll, Stream, a socket's subscribe) and planGate's control: it
// starts no paused, forgotten or given-up session, and none whose start
// failed.
func (s *session) startIfMay() error {
	if s.host != nil {
		return errLegacyChild(s)
	}
	// The rule is read again under mu (mayGate): a Stop all between a
	// look and the start starts nothing.
	err := s.start(s.mayGate)
	if errors.Is(err, errNoStart) {
		return nil
	}
	if err != nil {
		s.svc.startFailed(s.id, err) // as ensureRunning: the asks that wait on it go up the chain
	}
	return err
}

// wakeToStart owes s an engine with no waking item (engineOwed): a crash's
// restart, a question to ask again. The plans loop starts it if mayStart,
// an owner within the cap (a crashed one in the slot it kept).
func (s *Service) wakeToStart(ses *session) {
	ses.actMu.Lock()
	ses.engineOwed = true
	ses.actMu.Unlock()
	s.kick(ses)
}

// wakeToRead is dund's own quiet note to read after a restart
// (resumeFlagged, restoredReply): a root is owed an engine for it
// (wakeToStart); an owner reads it with its next work, owed nothing for
// it (a quiet item alone starts none, pull.go wakes).
func (s *Service) wakeToRead(ses *session) {
	ses.actMu.Lock()
	root := !ses.inQueue()
	ses.actMu.Unlock()
	if root {
		s.wakeToStart(ses)
	}
}

// kick asks the plans loop to look at ses: the one start owner. Whether
// it is owed is ownerNow's; the loop stamps an owed owner's wait (decide).
func (s *Service) kick(*session) { s.plans.Poke() }

// StopOwner stops an owner's engine: its slot frees as the engine exits
// (planHeld), and its files stay; the next delivery starts it again.
func (h planHost) StopOwner(id, why string) {
	ses := h.s.byID(id)
	if ses == nil {
		return
	}
	ses.log.Append(proto.NewEvent(&proto.EngineState{State: "stopping", Reason: why}))
	ses.stopEngine(why == plansvc.YieldPaused)
}

// WriteCommands delivers cmds to session id, in order, through send (an
// owner waiting for a slot has them queued; an engine asleep is started).
func (h planHost) WriteCommands(id string, cmds ...proto.Command) error {
	ses := h.s.byID(id)
	if ses == nil {
		return fmt.Errorf("no session %s", id)
	}
	for _, c := range cmds {
		if err := ses.send(c); err != nil {
			return err
		}
	}
	return nil
}

// Tell delivers notice n to session to (plansvc.Waker) as a service
// notice, which the engine shows as dun's own line ("[dun] …"), not the
// person's: one that needs action wakes the session (an owner waiting for
// a slot gets it with its slot, planGate); one that does not reaches a
// running engine quietly and rides its next turn, and for one not running
// waits here for the session's next message or wake. Notices the engine
// has not yet read are one message (the session's inbox, harness inbox.go).
func (h planHost) Tell(principal, to, from string, n plansvc.Notice) error {
	s := h.s
	ses, err := s.Get(principal, to)
	if err != nil {
		return fmt.Errorf("the session to tell (%s) is gone", to)
	}
	if names := s.sessionNames(principal); n.Plan != "" {
		if nm := names[n.Plan]; nm != "" {
			n.Plan = nm // a session's plan, by its name
		}
	}
	if ses.pulls() {
		// An item when it is posted, saved in the registry by send; a
		// quiet one starts nothing and rides the next work (pull.go wakes).
		s.notices.Put(to, n) // joined to any the inbox stored while its engine was on push
		return s.sendNotices(ses)
	}
	if !n.Wake && !ses.loaded() {
		s.notices.Put(to, n)
		return nil
	}
	s.notices.Put(to, n)
	return s.sendNotices(ses)
}

// sendNotices sends what waits for ses as one notice, waking it when one
// in it needs action. Not sent: they go back, for the next try.
func (s *Service) sendNotices(ses *session) error {
	ns := s.notices.TakeNotices(ses.id)
	text, wake := plansvc.Digest(ns)
	if text == "" {
		return nil
	}
	if err := ses.send(proto.NewCommand("", &proto.ServiceNotice{Text: text, Quiet: !wake})); err != nil {
		s.notices.Return(ses.id, ns)
		return err
	}
	return nil
}

// byID is the session id, of any principal (nil: none).
func (s *Service) byID(id string) *session {
	for _, ses := range s.all() {
		if ses.id == id {
			return ses
		}
	}
	return nil
}

// planQueued reports whether owner id waits for a slot.
func (s *Service) planQueued(id string) bool { return s.plans.Queued(id) }

// planWaitNote is the spawn's word on a new owner's run: started, or
// queued and why.
func (s *Service) planWaitNote(ses *session) string { return s.plans.WaitNote(ses.id, ses.workspace) }

// ── the budget ─────────────────────────────────────────────────────────

// noteSpend keeps a session's spend from its engine's spend event, and
// trips its budget at its own spend; then, off the reader, the budget of
// it and each session up its chain at its tree's spend (budgetCheckUp).
// A root's budget is its engine's cost budget (rootBudget). Called by
// track, actMu held.
func (ses *session) noteSpend(p *proto.Spend) {
	if ses.spawnedBy == "" {
		ses.rootBudget(p)
	}
	if ses.spend.Note(p) {
		if budgetTrace != nil {
			budgetTrace("noteSpend-trip", ses.id, ses.spend.Paused, ses.spend.Once, budgetSpent(ses.spend))
		}
		ses.tripping = true
		if !ses.svc.bg.Go(func() { ses.svc.budgetTrip(ses) }) {
			ses.tripping = false // dund is closing: the trip is the next start's
		}
		return
	}
	if budgetTrace != nil {
		budgetTrace("noteSpend-checkUp", ses.id, ses.spend.Paused, ses.spend.Once, budgetSpent(ses.spend))
	}
	ses.svc.bg.Go(func() { ses.svc.budgetCheckUp(ses) })
}

// rootBudget takes a root's cost budget from its engine's spend event
// (proto.Spend.CostBudget, its /budget cost): dund checks the root's tree's
// spend against it as it does a spawned session's (docs/sessions.md "A
// tree's"). Taken when the engine's value changes, so an Add $X dund made
// stands until the engine's follows it (budgetAnswer). A new budget
// re-arms a root paused at its budget (budgetRearm). An older engine sends
// none: its root keeps the budget it had (none). actMu held.
func (ses *session) rootBudget(p *proto.Spend) {
	if p.CostBudget != nil && *p.CostBudget != ses.engineBudget {
		v := max(*p.CostBudget, 0)
		ses.engineBudget = v
		ses.spend.Limit, ses.spend.Add = v, v
		if ses.spend.Paused == plansvc.PausedBudget {
			ses.svc.bg.Go(func() { ses.svc.budgetRearm(ses) })
		}
	}
}

// budgetRearm ends a root's budget pause when its budget is now above its
// tree's spend (or none): its budget ask is dropped and its run goes on.
func (s *Service) budgetRearm(ses *session) {
	tree := s.subtreeSpent(ses.id)
	ses.actMu.Lock()
	b := ses.spend
	resume := b.Paused == plansvc.PausedBudget && (b.Limit <= 0 || tree < b.Limit)
	if resume {
		ses.spend.Paused = ""
	}
	until := ses.planUntil
	ses.actMu.Unlock()
	if !resume {
		return
	}
	s.asks.Drop(func(r plansvc.Rec) bool { return r.Session == ses.id && r.Step == proto.BudgetStep })
	if until != "" {
		_ = ses.sendIfRunning(proto.NewCommand("", &proto.ControlCmd{ID: "until", Action: until}))
	}
	if err := s.saveRegistry(); err != nil {
		log.Printf("dund: registry: %v", err)
	}
	s.planPoke()
}

// budgetTrip pauses a plan at its budget: the run is turned off (the turn
// in flight ends as usual), the engine gives its slot back once idle (a
// pull engine at its next Next, which goes unanswered while paused; an
// older one by the queue's yield rule), and the person is asked.
func (s *Service) budgetTrip(ses *session) {
	if err := ses.sendIfRunning(proto.NewCommand("", &proto.ControlCmd{ID: "until", Action: "off"})); err != nil {
		// Gone already: its run ends on disk, so no start goes on with it.
		if err := harness.UntilEnd(harness.SessionFile(ses.workspace, ses.id)); err != nil {
			log.Printf("dund: plan owner %s: %v", ses.id, err)
		}
	}
	ses.actMu.Lock()
	ses.tripping = false
	b := ses.spend
	ses.actMu.Unlock()
	goal := ""
	if g, ok := harness.PlanOf(harness.SessionFile(ses.workspace, ses.id)); ok {
		goal = g.Goal
	}
	if budgetTrace != nil {
		budgetTrace("ask", ses.id, b.Paused, b.Once, budgetSpent(b))
	}
	s.asks.AskPerson(ses.owner, b.Ask(ses.id, goal, time.Now()))
	s.passOver(ses.id, s.parentOf(ses.id), "paused at its budget") // the asks that waited on it go up the chain
	if err := s.saveRegistry(); err != nil {
		log.Printf("dund: registry: %v", err)
	}
	s.planPoke()
}

// budgetAnswer is the person's answer to a budget ask: the choice is
// plansvc's to apply; dund ends the run, or starts it again and tells the
// owner.
func (s *Service) budgetAnswer(principal string, r plansvc.Rec, p proto.PlanAnswer) (proto.PlanAnswered, error) {
	ses, err := s.Get(principal, r.Session)
	if err != nil {
		return proto.PlanAnswered{}, plansvc.ErrNoAsk
	}
	ses.actMu.Lock()
	b := ses.spend
	ses.actMu.Unlock()
	if err := b.CheckChoice(p.Choice); err != nil {
		return proto.PlanAnswered{}, err
	}
	if _, ok := s.asks.Take(principal, r.ID); !ok {
		return proto.PlanAnswered{}, plansvc.ErrNoAsk
	}
	ses.actMu.Lock()
	out, _ := ses.spend.Answer(p.Choice)
	until := ses.planUntil
	if budgetTrace != nil {
		budgetTrace("answer", ses.id, ses.spend.Paused, ses.spend.Once, budgetSpent(ses.spend))
	}
	ses.actMu.Unlock()
	if out.Stop {
		if err := harness.UntilEnd(harness.SessionFile(ses.workspace, ses.id)); err != nil {
			log.Printf("dund: plan owner %s: %v", ses.id, err)
		}
		if err := s.saveRegistry(); err != nil {
			log.Printf("dund: registry: %v", err)
		}
		s.budgetTell(ses, out.StopWord)
		s.planPoke()
		return proto.PlanAnswered{Sent: out.Sent}, nil
	}
	var cmds []any
	if until != "" {
		cmds = append(cmds, &proto.ControlCmd{ID: "until", Action: until})
	}
	ses.actMu.Lock()
	root, limit, owner := ses.spawnedBy == "", ses.spend.Limit, ses.inQueue()
	ses.actMu.Unlock()
	if root && limit > 0 {
		// A root's budget is its engine's /budget cost (rootBudget): it
		// follows the Add.
		cmds = append(cmds, &proto.ControlCmd{ID: "budget", Action: "cost $" + plansvc.Money(limit)})
	}
	cmds = append(cmds, &proto.User{Content: out.Message})
	send := ses.send
	if owner {
		// An owner's go on goes through its queue, in order: the pause's
		// yield may be stopping its engine now (decided while paused, run
		// after this answer), and a send straight to it races that exit (a
		// control written after the stop line is lost, or refused once the
		// engine is gone). The queue hands them to the engine running, or
		// the next one (i_1mb462a2592tt56c6bsaa7).
		send = func(c proto.Command) error { return s.enqueue(ses, c, false) }
		ses.touch() // as send does: the person's answer is activity
	}
	for _, c := range cmds {
		if err := send(proto.NewCommand("", c)); err != nil {
			s.asks.Restore(r)
			return proto.PlanAnswered{}, fmt.Errorf("the answer did not reach session %s (kept, answer again): %w", ses.id, err)
		}
	}
	if err := s.saveRegistry(); err != nil {
		log.Printf("dund: registry: %v", err)
	}
	return proto.PlanAnswered{Sent: out.Sent}, nil
}

// budgetTell tells an owner's originator, when it is a session, dun's word
// on the owner's budget: a notice that wakes it (planHost.Tell), not the
// owner's message.
func (s *Service) budgetTell(ses *session, text string) {
	ses.actMu.Lock()
	by := ses.spawnedBy
	ses.actMu.Unlock()
	if g, ok := harness.PlanOf(harness.SessionFile(ses.workspace, ses.id)); ok {
		sum := harness.PlanCountsIn(g)
		text += " · " + nameOr(g.Goal, "the plan") + " · " + sum.Progress()
	}
	to, send, err := plansvc.ReportTo(by, text)
	if err == nil && send {
		err = planHost{s}.Tell(ses.owner, to, ses.id, plansvc.ReportNotice(ses.id, text))
	}
	if err != nil {
		log.Printf("dund: plan owner %s: %v", ses.id, err)
	}
}
