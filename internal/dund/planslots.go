package dund

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/iodesystems/agentkit/llm"

	"github.com/iodesystems/dun/internal/dunconfig"
	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/proto"
)

// Running plan owners (docs/sessions.md "Running plan owners"; Carl
// 2026-12-16: "collect my obligations on slack, and end up with 16 tasks
// that need resolving"). Open plans have no cap: an owner asleep is its
// files, not a process. What dund caps is the owners whose engines run at
// once (plans.running, default 3), over every originator, and one working
// owner per folder.
//
//   - The queue is dund's existing delivery path: send. A delivery to an
//     owner with no slot (its kickoff and the controls before it, an
//     answered ask, a scheduled message, a peer's message) is kept in the
//     session's queued commands (in the registry), and the owner waits.
//     When a slot frees, the waiting owners start oldest first; each one's
//     queued commands go in order (flushQueued). The person's own word to
//     an owner (a client's message, sendPerson) is never queued, nor is a
//     session that is not an owner.
//   - A slot is a running engine (planHeld: attach takes it, the engine's
//     exit gives it back). An owner gives its slot back when its turn has
//     ended and it has nothing left to do by itself: no turn, question,
//     job or sub-agent, no /until run under way (it is blocked on you,
//     done, or its run stopped), no message written that no turn has read,
//     and nothing from it for planYieldIdle. Then, if another owner waits,
//     dund stops its engine at once (the next delivery starts it again);
//     with nobody waiting it runs on until the idle reaper, as any session.
//   - One working owner per folder: an owner whose folder has another
//     owner running waits, the same way, unless one of the two works in a
//     git worktree of its own (--worktree, dunctl plan spawn --worktree).
//   - The budget (planBudget below): a plan whose reported spend reaches
//     its budget pauses: its /until run is turned off, its deliveries wait,
//     its engine gives its slot back once its turn ends, and an ask goes to
//     the person (a plan ask of kind answer, dund's own: Add $X, Stop the
//     plan, Keep going this once).
//
// Lock order: a session's mu, then plans.mu, then a session's actMu.
// plans.mu is held only over the maps; the kick reads each session first.

var (
	// planYieldIdle is how long an owner with nothing to do waits before
	// it gives its slot to a queued one: the gap between a turn's end and
	// the next one its run or a pending message starts. Tests set it to 0.
	planYieldIdle = 3 * time.Second
	// planKnobs is plans.running and plans.budget (USD) in force: the
	// config file's nudges and the env (harness.PlanKnobs), read at each
	// use. Tests swap it.
	planKnobs = func() (running int, budget float64) {
		return harness.PlanKnobs(dunconfig.LoadConfig().Nudges, os.Getenv)
	}
)

// planSlots are the running slots and the queue.
type planSlots struct {
	mu   sync.Mutex
	held map[string]bool      // owner ids whose engine runs or starts
	wait map[string]time.Time // owner ids waiting for a slot, since
	// yielding are the held owners being stopped to give their slot back.
	yielding map[string]bool
	poke     chan struct{}
	kick     sync.Mutex // one planKick at a time
}

func (p *planSlots) init() {
	p.held, p.wait, p.yielding, p.poke = map[string]bool{}, map[string]time.Time{}, map[string]bool{}, make(chan struct{}, 1)
}

// planOwner: the session was spawned to own a plan.
func (ses *session) planOwner() bool {
	ses.actMu.Lock()
	defer ses.actMu.Unlock()
	return ses.spawnedBy != ""
}

// planPoke asks the loop to look at the slots again.
func (s *Service) planPoke() {
	select {
	case s.plans.poke <- struct{}{}:
	default:
	}
}

func (s *Service) planLoop() {
	for {
		select {
		case <-s.done:
			return
		case <-s.plans.poke:
		}
		s.planKick()
	}
}

// planLoad marks the owners a restart found waiting: work queued, or a
// /until run under way (owed its next turn), oldest session first.
func (s *Service) planLoad() {
	var ids []string
	for _, ses := range s.all() {
		ses.actMu.Lock()
		owner, paused, n := ses.spawnedBy != "", ses.planPaused != "", len(ses.queued)
		ses.actMu.Unlock()
		if owner && !paused && (n > 0 || harness.UntilOwedOf(harness.SessionFile(ses.workspace, ses.id))) {
			ids = append(ids, ses.id)
		}
	}
	sort.Strings(ids)
	now := time.Now()
	s.plans.mu.Lock()
	for i, id := range ids {
		s.plans.wait[id] = now.Add(time.Duration(i))
	}
	s.plans.mu.Unlock()
}

// planHeld notes that ses's engine started (it holds a slot) or is gone
// (it gives it back). An owner gone with work still queued, or a /until
// run still owed, waits again; "this once" past its budget ends with it.
func (s *Service) planHeld(ses *session, on bool) {
	ses.actMu.Lock()
	owner, paused := ses.spawnedBy != "", ses.planPaused != ""
	again := len(ses.queued) > 0 && !paused
	if !on && owner {
		ses.budgetOnce = false
	}
	ses.actMu.Unlock()
	if !owner {
		return
	}
	if on && again {
		// Started some other way (the person opened it): what waited goes.
		go ses.flushQueued()
	}
	if !on && !again && !paused {
		again = harness.UntilOwedOf(harness.SessionFile(ses.workspace, ses.id))
	}
	s.plans.mu.Lock()
	if on {
		s.plans.held[ses.id] = true
		delete(s.plans.wait, ses.id)
	} else {
		delete(s.plans.held, ses.id)
		delete(s.plans.yielding, ses.id)
		if _, ok := s.plans.wait[ses.id]; again && !ok {
			s.plans.wait[ses.id] = time.Now()
		}
	}
	s.plans.mu.Unlock()
	if !on {
		s.planPoke()
	}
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
	ses.actMu.Lock()
	if ses.spawnedBy == "" {
		ses.actMu.Unlock()
		return false, nil
	}
	paused := ses.planPaused != ""
	ahead := ses.flushing || len(ses.queued) > 0
	ses.actMu.Unlock()
	loaded := ses.loaded()
	if loaded && !paused && !ahead {
		return false, nil
	}
	ses.actMu.Lock()
	ses.queued = append(ses.queued, c)
	ses.actMu.Unlock()
	if !loaded {
		s.plans.mu.Lock()
		if _, ok := s.plans.wait[ses.id]; !ok && !s.plans.held[ses.id] {
			s.plans.wait[ses.id] = time.Now()
		}
		s.plans.mu.Unlock()
	}
	if err := s.saveRegistry(); err != nil {
		ses.actMu.Lock()
		if i := len(ses.queued) - 1; i >= 0 {
			ses.queued = ses.queued[:i]
		}
		ses.actMu.Unlock()
		return true, fmt.Errorf("the plan owner waits for a running slot, and the message could not be kept for it: %w", err)
	}
	if loaded && !paused {
		go ses.flushQueued()
	}
	s.planPoke()
	return true, nil
}

// flushQueued sends ses's queued commands in order, each once; one that
// does not go stays first, for the next start. A plan paused at its
// budget keeps them.
func (ses *session) flushQueued() {
	ses.flushMu.Lock()
	defer ses.flushMu.Unlock()
	sent := false
	for {
		ses.actMu.Lock()
		if len(ses.queued) == 0 || ses.planPaused != "" {
			ses.flushing = false
			ses.actMu.Unlock()
			break
		}
		c := ses.queued[0]
		ses.queued = slices.Clone(ses.queued[1:])
		ses.flushing = true
		ses.actMu.Unlock()
		if err := ses.sendNow(c); err != nil {
			ses.actMu.Lock()
			ses.queued = append([]proto.Command{c}, ses.queued...)
			ses.flushing = false
			ses.actMu.Unlock()
			log.Printf("dund: plan owner %s: a queued command did not go: %v", ses.id, err)
			break
		}
		sent = true
	}
	if sent {
		if err := ses.svc.saveRegistry(); err != nil {
			log.Printf("dund: registry: %v", err)
		}
	}
}

// ownerNow is one owner as the kick sees it.
type ownerNow struct {
	ses     *session
	folder  string
	wt      bool
	loaded  bool
	idle    bool // nothing left to do by itself (see the top)
	idleFor time.Duration
	paused  bool
}

func (s *Service) ownerNow(ses *session) (ownerNow, bool) {
	o := ownerNow{ses: ses, folder: filepath.Clean(ses.workspace), wt: ses.ownWT, loaded: ses.loaded()}
	ses.actMu.Lock()
	defer ses.actMu.Unlock()
	if ses.spawnedBy == "" {
		return o, false
	}
	o.paused = ses.planPaused != ""
	o.idle = !ses.occupied() && !ses.userPending && !ses.flushing && !ses.tripping && len(ses.queued) == 0 && (!ses.untilOn || o.paused)
	o.idleFor = time.Since(ses.lastActive)
	return o, true
}

// planKick starts the waiting owners that fit, oldest first, and stops
// the idle ones whose slot another waits for (and the ones paused at their
// budget, once idle).
func (s *Service) planKick() {
	s.plans.kick.Lock()
	defer s.plans.kick.Unlock()
	if s.isClosing() || s.UpgradeStatus() != nil {
		return // the owners wait for the new build
	}
	running, _ := planKnobs()
	owners := map[string]*ownerNow{}
	for _, ses := range s.all() {
		if o, ok := s.ownerNow(ses); ok {
			owners[ses.id] = &o
		}
	}
	s.plans.mu.Lock()
	// An id not among the owners read above is left as it is: a spawn
	// registered it since (a session forgotten gives its slot back as its
	// engine exits).
	type waiter struct {
		id    string
		since time.Time
	}
	var queue []waiter
	for id, at := range s.plans.wait {
		if owners[id] != nil {
			queue = append(queue, waiter{id, at})
		}
	}
	sort.Slice(queue, func(i, j int) bool {
		if !queue[i].since.Equal(queue[j].since) {
			return queue[i].since.Before(queue[j].since)
		}
		return queue[i].id < queue[j].id
	})
	busyIn := func(o *ownerNow) bool {
		if o.wt {
			return false
		}
		for id := range s.plans.held {
			if h := owners[id]; h != nil && h != o && !h.wt && h.folder == o.folder {
				return true
			}
		}
		return false
	}
	var start []*session
	blocked := false
	for _, w := range queue {
		o := owners[w.id]
		if o.paused {
			continue
		}
		if len(s.plans.held) >= running || busyIn(o) {
			blocked = true
			continue
		}
		s.plans.held[w.id] = true
		delete(s.plans.wait, w.id)
		start = append(start, o.ses)
	}
	var yield []*session
	var later time.Duration
	for id := range s.plans.held {
		o := owners[id]
		if o == nil || !o.loaded || !o.idle || (!blocked && !o.paused) || s.plans.yielding[id] {
			continue
		}
		if o.idleFor < planYieldIdle {
			if d := planYieldIdle - o.idleFor; later == 0 || d < later {
				later = d
			}
			continue
		}
		s.plans.yielding[id] = true
		yield = append(yield, o.ses)
	}
	s.plans.mu.Unlock()
	for _, ses := range start {
		go s.planStart(ses)
	}
	for _, ses := range yield {
		why := "its turn is over: it gives its slot to a queued plan owner"
		if ses.planPausedNow() {
			why = "paused at its spend budget: an ask waits on you"
		}
		go s.planYield(ses, why)
	}
	if later > 0 {
		time.AfterFunc(later, s.planPoke)
	}
}

func (ses *session) planPausedNow() bool {
	ses.actMu.Lock()
	defer ses.actMu.Unlock()
	return ses.planPaused != ""
}

// planStart starts an owner given a slot, and sends what waited for it.
func (s *Service) planStart(ses *session) {
	if err := ses.ensureRunning(); err != nil {
		log.Printf("dund: plan owner %s did not start: %v", ses.id, err)
		ses.log.Append(proto.NewEvent(&proto.EngineState{State: "gave_up", Reason: err.Error()}))
		s.plans.mu.Lock()
		delete(s.plans.held, ses.id)
		s.plans.mu.Unlock()
		s.planPoke()
		return
	}
	ses.flushQueued()
}

// planYield stops an owner's engine: its slot frees as the engine exits
// (planHeld), and its files stay; the next delivery starts it again.
func (s *Service) planYield(ses *session, why string) {
	ses.log.Append(proto.NewEvent(&proto.EngineState{State: "stopping", Reason: why}))
	ses.stop()
}

// planQueued reports whether owner id waits for a slot.
func (s *Service) planQueued(id string) bool {
	s.plans.mu.Lock()
	defer s.plans.mu.Unlock()
	_, ok := s.plans.wait[id]
	return ok
}

// planWaitNote is the spawn's word on a new owner's run: started, or
// queued and why.
func (s *Service) planWaitNote(ses *session) string {
	if !s.planQueued(ses.id) {
		return ""
	}
	running, _ := planKnobs()
	s.plans.mu.Lock()
	n := len(s.plans.held)
	s.plans.mu.Unlock()
	if n >= running {
		return fmt.Sprintf("It is queued: %d plan owners are running (plans.running %d); it starts when one gives its slot back.", n, running)
	}
	return "It is queued: another plan owner works in " + ses.workspace + "; it starts when that one's turn is over."
}

// ── the budget ─────────────────────────────────────────────────────────

// usdCost: a cost in this currency is the gateway's USD (reported, or its
// estimate); dun prices nothing itself.
func usdCost(cur string) bool { return cur == llm.CurrencyUSD || cur == llm.CurrencyUSDEstimate }

// noteSpend keeps an owner's spend from its engine's spend event, and
// trips its budget. Called by track, actMu held.
func (ses *session) noteSpend(p *proto.Spend) {
	if ses.spawnedBy == "" {
		return
	}
	if p.Session != nil && usdCost(p.Currency) {
		v := *p.Session
		ses.spent, ses.spendUnknown = &v, false
	} else if p.Calls > 0 && p.CostedCalls == 0 {
		ses.spendUnknown = true
	}
	if ses.budget > 0 && ses.planPaused == "" && !ses.budgetOnce && ses.spent != nil && *ses.spent >= ses.budget {
		ses.planPaused, ses.tripping = "budget", true
		go ses.svc.budgetTrip(ses)
	}
}

// noteWork follows whether a turn read the last message written: one
// began, and then one ended. Called by track, actMu held.
func (ses *session) noteWork(working bool) {
	switch {
	case working && ses.userPending:
		ses.sawWork = true
	case !working && ses.sawWork:
		ses.userPending, ses.sawWork = false, false
	}
}

// Budget ask choices.
const (
	budgetStop = "Stop the plan"
	budgetOnce = "Keep going this once"
)

func budgetAddLabel(add float64) string { return fmt.Sprintf("Add $%s", money(add)) }

// money is an amount in USD as the person reads it: "2", "0.42".
func money(v float64) string {
	if v == float64(int64(v)) {
		return fmt.Sprintf("%d", int64(v))
	}
	return fmt.Sprintf("%.2f", v)
}

// budgetTrip pauses a plan at its budget: the run is turned off (the turn
// in flight ends as usual), the engine gives its slot back once idle
// (planKick), and the person is asked.
func (s *Service) budgetTrip(ses *session) {
	if err := ses.sendIfRunning(proto.NewCommand("", &proto.ControlCmd{ID: "until", Action: "off"})); err != nil {
		// Gone already: its run ends on disk, so no start goes on with it.
		if err := harness.UntilEnd(harness.SessionFile(ses.workspace, ses.id)); err != nil {
			log.Printf("dund: plan owner %s: %v", ses.id, err)
		}
	}
	ses.actMu.Lock()
	ses.tripping = false
	spent, budget, add := 0.0, ses.budget, ses.budgetAdd
	if ses.spent != nil {
		spent = *ses.spent
	}
	ses.actMu.Unlock()
	if add <= 0 {
		add = budget
	}
	goal := ""
	if g, ok := harness.PlanOf(harness.SessionFile(ses.workspace, ses.id)); ok {
		goal = g.Goal
	}
	s.asks.put(ses.owner, proto.StepAsk{Session: ses.id, Step: proto.BudgetStep, StepTitle: "its spend budget", Goal: goal,
		Kind: proto.AskAnswer, Budget: true, At: time.Now().UTC().Format(time.RFC3339),
		Question: fmt.Sprintf("This plan has spent $%s of its $%s budget, as the gateway reports it. It is paused: go on?", money(spent), money(budget)),
		Options: []proto.StepAskOption{
			{Label: budgetAddLabel(add), Detail: fmt.Sprintf("the budget becomes $%s, and the plan goes on", money(budget+add))},
			{Label: budgetStop, Detail: "it does no more work; its steps stay as they are"},
			{Label: budgetOnce, Detail: "it goes on until its run stops; past the budget, its next start asks again"},
		}})
	if err := s.saveRegistry(); err != nil {
		log.Printf("dund: registry: %v", err)
	}
	s.planPoke()
}

// budgetAnswer is the person's answer to a budget ask: dund's to act on.
func (s *Service) budgetAnswer(principal string, r askRec, p proto.PlanAnswer) (proto.PlanAnswered, error) {
	ses, err := s.Get(principal, r.Session)
	if err != nil {
		return proto.PlanAnswered{}, errNoAsk
	}
	ses.actMu.Lock()
	add, budget := ses.budgetAdd, ses.budget
	ses.actMu.Unlock()
	if add <= 0 {
		add = budget
	}
	choice := p.Choice
	switch choice {
	case budgetAddLabel(add), budgetStop, budgetOnce:
	default:
		return proto.PlanAnswered{}, fmt.Errorf("pick one: %s, %s or %s", budgetAddLabel(add), budgetStop, budgetOnce)
	}
	sent := "the plan's budget: you chose " + fmt.Sprintf("%q", choice)
	if p.Dry {
		return proto.PlanAnswered{Sent: sent}, nil
	}
	if _, ok := s.asks.take(principal, r.ID); !ok {
		return proto.PlanAnswered{}, errNoAsk
	}
	var msg string
	ses.actMu.Lock()
	spent := 0.0
	if ses.spent != nil {
		spent = *ses.spent
	}
	switch choice {
	case budgetStop:
		ses.planPaused = "stopped"
	case budgetOnce:
		ses.planPaused, ses.budgetOnce = "", true
		msg = fmt.Sprintf("[plan budget] The plan reached its $%s budget ($%s spent) and was paused; the person said to keep going this once. Carry on with the plan.", money(budget), money(spent))
	default:
		ses.budget += add
		ses.planPaused = ""
		msg = fmt.Sprintf("[plan budget] The plan reached its $%s budget ($%s spent) and was paused; the person added $%s (the budget is $%s now). Carry on with the plan.", money(budget), money(spent), money(add), money(ses.budget))
	}
	until := ses.planUntil
	ses.actMu.Unlock()
	if choice == budgetStop {
		if err := harness.UntilEnd(harness.SessionFile(ses.workspace, ses.id)); err != nil {
			log.Printf("dund: plan owner %s: %v", ses.id, err)
		}
		if err := s.saveRegistry(); err != nil {
			log.Printf("dund: registry: %v", err)
		}
		s.budgetTell(ses, fmt.Sprintf("[plan] stopped by the person at its budget ($%s of $%s spent)", money(spent), money(budget)))
		s.planPoke()
		return proto.PlanAnswered{Sent: sent}, nil
	}
	var cmds []any
	if until != "" {
		cmds = append(cmds, &proto.ControlCmd{ID: "until", Action: until})
	}
	cmds = append(cmds, &proto.User{Content: msg})
	for _, c := range cmds {
		if err := ses.send(proto.NewCommand("", c)); err != nil {
			s.asks.restore(r)
			return proto.PlanAnswered{}, fmt.Errorf("the answer did not reach session %s (kept, answer again): %w", ses.id, err)
		}
	}
	if err := s.saveRegistry(); err != nil {
		log.Printf("dund: registry: %v", err)
	}
	return proto.PlanAnswered{Sent: sent}, nil
}

// budgetTell tells an owner's originator, when it is a session, as the
// owner's own word goes (planReport: the scheduler, due now).
func (s *Service) budgetTell(ses *session, text string) {
	ses.actMu.Lock()
	by := ses.spawnedBy
	ses.actMu.Unlock()
	if by == "" || by == proto.PlanOwnerOf || s.sched == nil {
		return
	}
	if _, err := s.Get(ses.owner, by); err != nil {
		return
	}
	if g, ok := harness.PlanOf(harness.SessionFile(ses.workspace, ses.id)); ok {
		sum := harness.PlanCountsIn(g)
		text += " · " + nameOr(g.Goal, "the plan") + " · " + sum.Progress()
	}
	names := s.sessionNames(ses.owner)
	s.sched.add(schedEntry{Owner: ses.owner, SchedEntry: proto.SchedEntry{Session: by, At: s.sched.now(),
		Text: text, By: ses.id, ByName: names[ses.id]}})
}
