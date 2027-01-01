package plansvc

import (
	"fmt"
	"maps"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/iodesystems/dun/internal/bgwork"
	"github.com/iodesystems/dun/internal/numfmt"
)

// The running queue (docs/sessions.md "The queue"; Carl 2026-12-16:
// "collect my obligations on slack, and end up with 16 tasks that need
// resolving"). Open plans have no cap: an owner asleep is its files, not
// a process. What is capped is the spawned sessions whose agents run at
// once (plans.running, default 3), over every originator; the ones one
// session spawned (agents.max, default 4: PerSpawner; the person's spawns
// have no such cap); and one working plan owner per folder.
//
//   - A delivery to an owner with no slot waits in the host's queue for it
//     (Writer), and the owner waits here (Wait). When a slot frees, the
//     waiting owners start oldest first (Engines.StartOwner).
//   - A slot is a running agent (Held: a start takes it, the agent's exit
//     gives it back). An idle owner (Activity.Idle) gives its slot back at
//     once when another owner waits, after YieldIdle; with nobody waiting
//     it runs on until the host's own idle reaper. A paused owner (its
//     budget) always gives it back once idle.
//   - One working owner per folder: an owner whose folder has another
//     owner running waits, unless one of the two works in a git worktree
//     of its own (--worktree) or is a brief's child (Beside: it runs beside
//     the others in its folder, as an in-process child did).
//   - Every wait ends on an event: a start, an exit, a yield, a spawn, a
//     poke from the host. No timer starts anyone; the yield rule's
//     YieldIdle is the one timer, and it stops an idle owner.
//
// The person's own word to an owner is never queued: that is the host's
// (it writes past the Writer).

// DefaultYieldIdle is how long an idle owner waits before it gives its
// slot to a queued one: the gap between a turn's end and the next one its
// run or a pending message starts.
const DefaultYieldIdle = 3 * time.Second

// OwnerNow is one owner as the host sees it now (Feed).
type OwnerNow struct {
	ID       string
	Folder   string
	Worktree bool // it works in a git worktree of its own
	// Beside: a brief's child; the folder lock neither holds it nor
	// is held by it.
	Beside bool
	// Spawner is the session that spawned it ("" or Person: the person;
	// no PerSpawner cap).
	Spawner string
	Loaded  bool // its agent runs
	Idle    bool // Activity.Idle: nothing left to do by itself
	IdleFor time.Duration
	Paused  bool // at its budget, or stopped (Budget.Paused)
	// Pull: its engine pulls its work (Next): its slot goes back at its
	// next Next, never by the yield rule.
	Pull bool
	// Occupied: a job or an agent of its runs: the folder lock holds it
	// with no slot (a turn waiting on another session does not).
	Occupied bool
	// Owed: it is owed a start or a slot: no engine and work queued (or a
	// /until run owed its next turn), or its engine pulls and its Next
	// waits with work; the host's mayStart says it may start. Who waits is
	// this, read at each kick: the queue's wait times are order only.
	Owed bool
	// Root: a session no one spawned into the queue (a root, a
	// discussion): the queue starts it, with no cap, no folder lock and no
	// slot; it never yields.
	Root bool
	// Barred: the host's mayStart refuses it now (paused, forgotten,
	// given up, its start failed). One that holds a slot with no engine
	// (a crash's, in its restart delay) gives it back.
	Barred bool
	// Person: the person's own item is at the head of its queue: it
	// starts past plans.running and past a pause (it takes a slot past the
	// cap, given back at its next Next).
	Person bool
}

// Queue is the running slots and the owners waiting for one.
type Queue struct {
	Feed    Feed
	Engines Engines
	// Running is plans.running now (read at each kick; at least 1).
	Running func() int
	// PerSpawner is agents.max now: the children of one session running
	// at once (read at each kick; nil or under 1: no cap).
	PerSpawner func() int
	// Hold: start and stop nothing now (dund: closing, or an upgrade
	// pending: the owners wait for the new build). Nil: never.
	Hold func() bool
	// YieldIdle is how long an idle owner keeps its slot while another
	// waits (0: DefaultYieldIdle; tests set NoYieldWait).
	YieldIdle time.Duration
	// NoYieldWait: an idle owner yields at once (tests).
	NoYieldWait bool
	// Log says a queueing and a start from the queue, one line each
	// (dund.log); nil none.
	Log func(line string)

	mu       sync.Mutex
	seq      int64                // wait stamps, one per stamp: distinct, in stamp order (q.mu held)
	starting map[string]bool      // ids whose start (StartOwner) is under way: never two at once
	held     map[string]time.Time // owner ids whose agent runs or starts: since they waited
	wait     map[string]time.Time // owner ids waiting for a slot, since: the last kick's Owed ones (and stamps since), for the order
	why      map[string]string    // a waiting owner's reason, as the last kick found it
	yielding map[string]bool      // held owners being stopped to give their slot back
	poke     chan struct{}
	// passes counts Loop's kicks begun and done, for Sync; passed
	// broadcasts each end.
	begun, done int64
	passed      *sync.Cond
	looping     bool
	kick        sync.Mutex   // one Kick at a time (Loop's and a test's)
	starts      bgwork.Group // the starts and stops a Kick began (Stop waits)
}

func (q *Queue) init() {
	if q.held == nil {
		q.held, q.wait, q.yielding, q.why = map[string]time.Time{}, map[string]time.Time{}, map[string]bool{}, map[string]string{}
		q.starting = map[string]bool{}
		q.poke = make(chan struct{}, 1)
		q.passed = sync.NewCond(&q.mu)
	}
}

// Poke asks Loop to look at the slots again.
func (q *Queue) Poke() {
	q.mu.Lock()
	q.init()
	p := q.poke
	q.mu.Unlock()
	select {
	case p <- struct{}{}:
	default:
	}
}

// Loop kicks on each Poke until done; it is the host's one caller of Kick.
func (q *Queue) Loop(done <-chan struct{}) {
	q.mu.Lock()
	q.init()
	p := q.poke
	q.looping = true
	q.mu.Unlock()
	defer func() {
		q.mu.Lock()
		q.looping = false
		q.passed.Broadcast()
		q.mu.Unlock()
	}()
	for {
		select {
		case <-done:
			return
		case <-p:
		}
		q.mu.Lock()
		q.begun++
		q.mu.Unlock()
		q.Kick()
		q.mu.Lock()
		q.done++
		q.passed.Broadcast()
		q.mu.Unlock()
	}
}

// Sync pokes Loop and waits for a kick that began after the poke to end
// (a spawn's note reads its reason). No Loop: it returns at once.
func (q *Queue) Sync() {
	q.mu.Lock()
	q.init()
	want := q.begun + 1
	q.mu.Unlock()
	q.Poke()
	q.mu.Lock()
	defer q.mu.Unlock()
	for q.looping && q.done < want {
		q.passed.Wait()
	}
}

// Holds: owner id has a slot.
func (q *Queue) Holds(id string) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	_, ok := q.held[id]
	return ok
}

// HeldSince is the owners holding a slot, each with its since (when it
// began to wait): the latest come are the first to give one back.
func (q *Queue) HeldSince() map[string]time.Time {
	q.mu.Lock()
	defer q.mu.Unlock()
	return maps.Clone(q.held)
}

// Cap is plans.running now.
func (q *Queue) Cap() int { return q.running() }

// since is id's wait time, now when it waits not (q.mu held).
func (q *Queue) since(id string) time.Time {
	if at, ok := q.wait[id]; ok {
		return at
	}
	return time.Now()
}

// Stop starts and stops no owner from here, and waits for the starts and
// stops under way: the host closes after it, with no agent starting
// behind its back.
func (q *Queue) Stop() { q.starts.Close() }

// Load stamps the wait order of the owners a restart found owed, oldest
// first; not one that holds a slot (an engine adopted mid-turn). Who
// waits is OwnerNow.Owed.
// stampLocked is a wait stamp after every earlier one (q.mu held): the
// order is the stamp order, never the id's. Equal stamps fell back to
// the id, and ids sort out of spawn order past "-9" ("-10" < "-2").
func (q *Queue) stampLocked() time.Time {
	q.seq++
	return time.Now().Add(time.Duration(q.seq) * time.Nanosecond)
}

func (q *Queue) Load(ids []string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.init()
	for _, id := range ids {
		if _, held := q.held[id]; !held {
			q.wait[id] = q.stampLocked()
		}
	}
}

// Wait stamps owner id's wait time, unless it holds a slot or has one:
// the order only. Whether it waits is OwnerNow.Owed, at the next kick.
func (q *Queue) Wait(id string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.init()
	_, held := q.held[id]
	if _, ok := q.wait[id]; !ok && !held {
		q.wait[id] = q.stampLocked()
	}
}

// Held notes that owner id's agent started (it holds a slot) or is gone
// (it gives it back). Whether it waits again is OwnerNow.Owed.
func (q *Queue) Held(id string, on bool) {
	q.mu.Lock()
	q.init()
	if on {
		if _, ok := q.held[id]; !ok {
			q.held[id] = q.since(id)
		}
		delete(q.wait, id)
		delete(q.why, id)
	} else {
		if at, ok := q.held[id]; ok {
			// The slot goes back, but the owner's place does not: it
			// waits again at its held stamp, as GiveBack keeps it.
			// Dropping the stamp re-stamped it behind every waiter
			// stamped since, so a yielded owner fell to the back.
			delete(q.held, id)
			q.wait[id] = at
		} else {
			delete(q.held, id)
		}
		delete(q.yielding, id)
	}
	q.mu.Unlock()
	if !on {
		q.Poke()
	}
}

// GiveBack is owner id's slot given back with work owed, past the cap: it
// keeps its since, so it is not sent to the back.
func (q *Queue) GiveBack(id string) {
	q.mu.Lock()
	q.init()
	if at, ok := q.held[id]; ok {
		delete(q.held, id)
		delete(q.yielding, id)
		q.wait[id] = at
	}
	q.mu.Unlock()
	q.Poke()
}

// Forget drops owner id (its session is gone).
func (q *Queue) Forget(id string) {
	q.mu.Lock()
	q.init()
	delete(q.held, id)
	delete(q.wait, id)
	delete(q.why, id)
	delete(q.yielding, id)
	q.mu.Unlock()
	q.Poke()
}

// Queued reports whether owner id waits for a slot.
func (q *Queue) Queued(id string) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	_, ok := q.wait[id]
	return ok
}

// Starting reports whether owner id holds a slot whose start is under
// way: decide marked it held before StartOwner ran, so it is out of the
// wait set but its engine has not started yet. It reads as queued until
// the start returns, not as no state. A root starting holds no slot.
func (q *Queue) Starting(id string) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	_, held := q.held[id]
	return q.starting[id] && held
}

// String is the slots, for a test's log.
func (q *Queue) String() string {
	q.mu.Lock()
	defer q.mu.Unlock()
	return fmt.Sprintf("held %v wait %v yielding %v", q.held, q.wait, q.yielding)
}

func (q *Queue) running() int {
	if q.Running == nil {
		return DefaultRunning
	}
	return max(q.Running(), 1)
}

func (q *Queue) yieldIdle() time.Duration {
	switch {
	case q.NoYieldWait:
		return 0
	case q.YieldIdle > 0:
		return q.YieldIdle
	}
	return DefaultYieldIdle
}

func (q *Queue) perSpawner() int {
	if q.PerSpawner == nil {
		return 0
	}
	return q.PerSpawner()
}

// spawnerHeld is how many held owners spawner spawned (q.mu held).
func (q *Queue) spawnerHeld(spawner string, owners map[string]*OwnerNow) int {
	n := 0
	for id := range q.held {
		if o := owners[id]; o != nil && o.Spawner == spawner {
			n++
		}
	}
	return n
}

// spawnerFull: o's spawner has PerSpawner children held (q.mu held).
func (q *Queue) spawnerFull(o *OwnerNow, owners map[string]*OwnerNow) bool {
	lim := q.perSpawner()
	return lim > 0 && o.Spawner != "" && o.Spawner != Person && q.spawnerHeld(o.Spawner, owners) >= lim
}

// WaitNote is the spawn's word on owner id's run: "" started, else
// queued and why (the last kick's reason; before any kick, the cap's or
// the folder's).
func (q *Queue) WaitNote(id, folder string) string {
	q.mu.Lock()
	defer q.mu.Unlock()
	if _, waits := q.wait[id]; !waits {
		return ""
	}
	if why := q.why[id]; why != "" {
		return "It is queued: " + why + "."
	}
	if n, r := len(q.held), q.running(); n >= r {
		return "It is queued: " + capWhy(n, r) + "."
	}
	return "It is queued: " + folderWhy(folder) + "."
}

func capWhy(n, r int) string {
	return fmt.Sprintf("%s (plans.running %d); it starts when one gives its slot back", numfmt.Plural(n, "spawned session is running", "spawned sessions are running"), r)
}

func spawnerWhy(n, lim int) string {
	return fmt.Sprintf("its spawner has %s running (agents.max %d); it starts when one finishes", numfmt.Plural(n, "child", "children"), lim)
}

func folderWhy(folder string) string {
	return "another plan owner works in " + folder + "; it starts when that one's turn is over"
}

// Decision is one kick's outcome: the owners to start, the ones to stop
// (yield, with why), and when to look again (0: on the next poke).
type Decision struct {
	Start []string
	Yield map[string]string
	Later time.Duration
}

// The yields' reasons.
const (
	YieldQueued = "its turn is over: it gives its slot to a queued plan owner"
	YieldPaused = "paused at its spend budget: an ask waits on you"
)

// decide is the admission and the yield rule over owners, the maps held
// (q.mu); the starts are marked held, the yields yielding.
func (q *Queue) decide(owners map[string]*OwnerNow, hold bool) Decision {
	running := q.running()
	d := Decision{Yield: map[string]string{}}
	// Roots first: no cap, no slot, one start at a time each. Held (an
	// upgrade pending): a root starts as before it, its automatic items
	// held by the host (owedNow).
	for id, o := range owners {
		if !o.Root {
			continue
		}
		delete(q.wait, id)
		if o.Owed && !o.Loaded && !q.starting[id] {
			q.starting[id] = true
			d.Start = append(d.Start, id)
		}
	}
	// An owner that holds its slot with no engine: owed one, a crash's
	// restart (a restart keeps the slot: the same run); barred since (a
	// budget's pause in the restart delay), it gives the slot back.
	for id := range q.held {
		o := owners[id]
		if o == nil || o.Root || o.Loaded || q.starting[id] {
			continue
		}
		switch {
		case o.Owed:
			q.starting[id] = true
			d.Start = append(d.Start, id)
		case o.Barred:
			delete(q.held, id)
			delete(q.yielding, id)
		}
	}
	type waiter struct {
		id    string
		since time.Time
	}
	// Who waits is derived: each Owed owner with no slot, at its stamped
	// time (or a fresh one, distinct from every other). One not Owed
	// waits no more. An id not among the owners is left as it is: a
	// spawn registered it since the feed was read (a session forgotten
	// gives its slot back as its agent exits).
	for id, o := range owners {
		if o.Root {
			continue
		}
		_, held := q.held[id]
		_, waits := q.wait[id]
		switch {
		case o.Owed && !held && !waits:
			q.wait[id] = q.stampLocked()
		case (!o.Owed || held) && waits:
			delete(q.wait, id)
			delete(q.why, id)
		}
	}
	var queue []waiter
	for id, at := range q.wait {
		if o := owners[id]; o != nil && !o.Root {
			queue = append(queue, waiter{id, at})
		}
	}
	sort.Slice(queue, func(i, j int) bool {
		if !queue[i].since.Equal(queue[j].since) {
			return queue[i].since.Before(queue[j].since)
		}
		return queue[i].id < queue[j].id
	})
	// The folder lock: an owner in its own worktree is exempt, and so is
	// any owner beside one.
	busyIn := func(o *OwnerNow) bool {
		if o.Worktree || o.Beside {
			return false
		}
		for _, h := range owners {
			if _, held := q.held[h.ID]; h != o && (held || h.Occupied) && !h.Worktree && !h.Beside && filepath.Clean(h.Folder) == filepath.Clean(o.Folder) {
				return true
			}
		}
		return false
	}
	// blocked: a waiter is held back by plans.running or a folder, which
	// any idle owner's yield may free; spawnerBlocked: by agents.max,
	// which only its spawner's idle children's yield frees.
	blocked, spawnerBlocked := false, map[string]bool{}
	for _, w := range queue {
		o := owners[w.id]
		if (o.Paused || hold) && !o.Person {
			continue // the person's own item goes past a pause and an upgrade's hold
		}
		was := q.why[w.id]
		switch {
		case o.Person:
			q.why[w.id] = "" // past the cap: the person's word runs now
		case len(q.held) >= running:
			q.why[w.id] = capWhy(len(q.held), running)
		case q.spawnerFull(o, owners):
			q.why[w.id] = spawnerWhy(q.spawnerHeld(o.Spawner, owners), q.perSpawner())
		case busyIn(o):
			q.why[w.id] = folderWhy(o.Folder)
		default:
			q.why[w.id] = ""
		}
		if why := q.why[w.id]; why != "" && why != was && q.Log != nil {
			q.Log("queue: " + w.id + " queued: " + why)
		}
		if q.why[w.id] != "" {
			if len(q.held) < running && q.spawnerFull(o, owners) {
				spawnerBlocked[o.Spawner] = true
			} else {
				blocked = true
			}
			continue
		}
		delete(q.why, w.id)
		q.held[w.id] = w.since
		delete(q.wait, w.id)
		if !q.starting[w.id] {
			q.starting[w.id] = true
			d.Start = append(d.Start, w.id)
		}
	}
	// The yield rule: an idle owner gives its slot back when one waits; a
	// paused one always does. A push owner's only (a pull owner's Next
	// gives it back): Remove after v0.27.x, with OwnerNow.Pull.
	idle := q.yieldIdle()
	for id := range q.held {
		o := owners[id]
		if hold || o == nil || o.Pull || !o.Loaded || !o.Idle || (!blocked && !spawnerBlocked[o.Spawner] && !o.Paused) || q.yielding[id] {
			continue
		}
		if o.IdleFor < idle {
			if left := idle - o.IdleFor; d.Later == 0 || left < d.Later {
				d.Later = left
			}
			continue
		}
		q.yielding[id] = true
		d.Yield[id] = YieldQueued
		if o.Paused {
			d.Yield[id] = YieldPaused
		}
	}
	return d
}

// Kick starts the waiting owners that fit, oldest first, and stops the
// idle ones whose slot another waits for (and the paused ones, once idle).
func (q *Queue) Kick() {
	q.kick.Lock()
	defer q.kick.Unlock()
	if q.starts.Closed() {
		return
	}
	hold := q.Hold != nil && q.Hold()
	owners := map[string]*OwnerNow{}
	if q.Feed != nil {
		for _, o := range q.Feed.OwnersNow() {
			o := o
			owners[o.ID] = &o
		}
	}
	q.mu.Lock()
	q.init()
	d := q.decide(owners, hold)
	q.mu.Unlock()
	for _, id := range d.Start {
		q.starts.Go(func() { q.start(id) })
	}
	for id, why := range d.Yield {
		q.starts.Go(func() { q.Engines.StopOwner(id, why) })
	}
	if d.Later > 0 {
		time.AfterFunc(d.Later, q.Poke)
	}
}

// start starts an owner given a slot; one that does not start gives it
// back.
func (q *Queue) start(id string) {
	err := q.Engines.StartOwner(id)
	q.mu.Lock()
	delete(q.starting, id)
	_, held := q.held[id]
	if err != nil {
		if at, ok := q.held[id]; ok {
			// The slot goes back, but the owner's place in the order
			// does not: it waits again at its held stamp, as GiveBack
			// keeps it. Dropping the stamp sent it to the back, behind
			// every waiter stamped since, on its next kick.
			delete(q.held, id)
			q.wait[id] = at
		}
	}
	q.mu.Unlock()
	// A kick while it started passed it over (decide skips one starting):
	// its engine may have stopped meanwhile with work owed (a budget's
	// pause and its answer), and that kick was the last. Look again.
	q.Poke()
	if err != nil {
		return
	}
	if !held {
		return // a root: no slot, nothing to say
	}
	if q.Log != nil {
		q.Log("queue: " + id + " started from the queue")
	}
}

// Activity is what an owner's events say of its work, for the idle rule:
// noted by the host as they come (its event feed).
type Activity struct {
	// UntilOn: its agent said its /until run is under way and not paused
	// (it starts its next turn itself).
	UntilOn bool
	// UserPending: a message was written and no turn has ended since
	// (sawWork: one began).
	UserPending, sawWork bool
}

// Wrote notes a message written to the agent (before the write: its turn
// may begin before the write returns); ok false: the write failed.
func (a *Activity) Wrote(ok bool) {
	if ok {
		a.UserPending, a.sawWork = true, false
	} else {
		a.UserPending = false
	}
}

// Work notes a turn beginning (true) or ending (false): a turn that began
// after a message and then ended has read it.
func (a *Activity) Work(working bool) {
	switch {
	case working && a.UserPending:
		a.sawWork = true
	case !working && a.sawWork:
		a.UserPending, a.sawWork = false, false
	}
}

// Until notes the agent's /until run: under way and not paused, or not.
func (a *Activity) Until(running, paused bool) { a.UntilOn = running && !paused }

// Reset is the agent gone.
func (a *Activity) Reset() { *a = Activity{} }

// IdleInputs are the host's own facts for the idle rule.
type IdleInputs struct {
	// Occupied: a turn, a question, a job or a sub-agent is under way.
	Occupied bool
	// Flushing: its queued commands are being delivered; Queued: how many
	// wait. Tripping: its budget tripped and its run is not yet off.
	Flushing, Tripping bool
	Queued             int
	Paused             bool
}

// Idle is the idle rule: an owner has nothing left to do by itself when
// no turn, question, job or sub-agent is under way, no message it was
// sent is unread, nothing waits to reach it, and no /until run is under
// way (it is blocked on someone, done, or its run stopped) or it is
// paused.
func (a Activity) Idle(in IdleInputs) bool {
	return !in.Occupied && !a.UserPending && !in.Flushing && !in.Tripping && in.Queued == 0 && (!a.UntilOn || in.Paused)
}
