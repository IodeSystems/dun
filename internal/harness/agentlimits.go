package harness

import (
	"context"
	"errors"
	"fmt"
	"log"
	"runtime/debug"
	"runtime/pprof"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/iodesystems/dun/internal/plansvc"
)

// agentlimits.go — the limits on sub-agents and background jobs (Carl
// 2026-11-28, docs/decisions.md "One level of sub-agents; limits with
// defaults"; docs/nudges.md "Limits").
//
//   - Depth: sub-agents are one level. Every spawn path refuses a child's
//     spawn here (spawnAgentFor, agentRunWith) and on the socket
//     (parentOnly), not only by the child's tool set: "more than one level
//     is the description of work, not parallel execution".
//   - agents.max (default 2): sub-agents running at once, for every spawn
//     path (dunctl agent run, the conductor). A
//     spawn over it is queued, not refused: the call returns at once and
//     the start is a notice when a running child ends. A live child is a
//     running one or one starting; an idle (finished) one is not. A tell
//     that gives an idle child more work is not a spawn and is not held.
//   - Held children (agents.max again): a session holds at most
//     2 × agents.max children: running, starting, idle (finished, holding
//     its harness for the parent's review) and queued. A spawn at it is
//     refused, not queued (heldRefusal): the parent frees one by closing or
//     dropping a step, whose child is then dismissed (stepRelease), or
//     by stopping a child. Without it idle children accumulated with no
//     bound (docs/decisions.md "A cap on held sub-agents").
//   - agents.notice_chars (default 4000): the sub-agent report notices a
//     parent turn reads; the rest fold into one line (queue.go).
//   - agents.budget (default 0, none): sub-agent tokens a session spends
//     before a new spawn is refused; running children are not stopped.
//   - jobs.max (default 8): background jobs per session; a command past its
//     wait at the limit stays in the foreground (exec.go, holdForJobSlot).
//
// Each is a registry entry (nudges.go, Limit), so config.json's "nudges",
// the env vars and `dun nudges set|reset` set it; /limits sets it for the
// session (sessionLimits), above every other source.

const (
	defaultAgentsMax   = 2
	defaultNoticeChars = 4000
	defaultJobsMax     = 8
	// defaultPlansRunning: plan owners (planspawn.go) dund runs at once.
	// Open plans have no cap (Carl 2026-12-16: "collect my obligations on
	// slack, and end up with 16 tasks"): an owner asleep is files, not a
	// process. What bounds them is a model's throughput and spend.
	defaultPlansRunning = plansvc.DefaultRunning
	// defaultPlanBudgetCents: a spawned plan's budget when none is given,
	// $2.
	defaultPlanBudgetCents = plansvc.DefaultBudgetCents
)

// depthRefusal is what a sub-agent's spawn, or its plan change, is answered
// with. A sub-agent may edit only the details of its own step (docs/sessions.md
// "Refused edits"), so a split it proposes goes in its result.
func depthRefusal() string {
	return "a sub-agent does not launch sub-agents (one level: it is a session of its own, with a parent). " +
		"Write a sub-plan instead: break your step into steps in its details (the text under its fields in $DUN_PLAN) and work them yourself. " +
		"Work that needs another agent goes in your report as proposed plan steps (a title, effort and done when for each); " +
		"your parent adds them to its plan file and runs them"
}

// sessionLimits are /limits's values for this session, by "<entry>.<knob>"
// (the root's; nudgeAt applies them to every harness of the session).
type sessionLimits struct {
	mu sync.Mutex
	m  map[string]int
}

func (l *sessionLimits) apply(st *NudgeStatus) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for i := range st.Knobs {
		if v, ok := l.m[st.Name+"."+st.Knobs[i].Name]; ok {
			st.Knobs[i].Value, st.Knobs[i].Source = v, NudgeSrcSession
		}
	}
}

func (l *sessionLimits) set(key string, v int) {
	l.mu.Lock()
	if l.m == nil {
		l.m = map[string]int{}
	}
	l.m[key] = v
	l.mu.Unlock()
}

func (l *sessionLimits) unset(key string) {
	l.mu.Lock()
	delete(l.m, key)
	l.mu.Unlock()
}

// The limits in force for h's session.
func (h *Harness) agentsMax() int    { return max(h.nudgeKnob(nudgeAgents, "max"), 1) }
func (h *Harness) noticeChars() int  { return h.nudgeKnob(nudgeAgents, "notice_chars") }
func (h *Harness) agentsBudget() int { return h.nudgeKnob(nudgeAgents, "budget") }
func (h *Harness) jobsMax() int      { return max(h.nudgeKnob(nudgeJobs, "max"), 1) }

// agentsHeldMax is the most children a session holds at once: agents.max
// running, and as many again idle or queued.
func (h *Harness) agentsHeldMax() int { return 2 * h.agentsMax() }

// queuedSpawn is a spawn waiting for a slot.
type queuedSpawn struct {
	what string // "sub-agent on step 3": how the notices name it
	step string // the plan step it is for, "" none
	// start is the whole spawn, its checks included; later: it runs from
	// the queue, after the call that asked for it returned. ctx is the
	// start's (runStart): cancelled at its deadline or by agent stop, so
	// what it waits on (the person's approval of its model) gives up.
	start func(ctx context.Context, later bool) (string, error)
	// onQueue runs once the spawn is to wait, before it is in the queue
	// (a plan step goes [>], out of the ready lists).
	onQueue func()
	// onFail runs once when its start fails, however (an error, its
	// deadline, a panic, agent stop): a step set [>] for it goes back.
	onFail func()
	at     time.Time
}

// spawnQueue is the root's: spawns starting (counted as live until the
// child is on record) and those waiting, first in first out.
type spawnQueue struct {
	mu       sync.Mutex
	starting int           // len(inflight): the counts read it
	inflight []*spawnStart // the starts under way, oldest first
	waiting  []*queuedSpawn
	closed   bool
	// polling: queuePoller runs; stop is closed by spawnQueueClose to end it.
	polling bool
	stop    chan struct{}
	// Tests only: a start's bound by what it starts (0: spawnStartTimeout),
	// and a hook each start runs where its child's session is about to
	// start (a start that blocks, or panics, is made with it).
	testTimeout func(what string) time.Duration
	testHook    func(ctx context.Context)
}

// spawnStartTimeout bounds a start: past it the start is given up, its
// slot freed and the parent told why (Carl 2026-12-23: a start that never
// returned held its slot for days, and every later spawn queued behind
// it). Under ctl.DefaultTimeout, so the call that asked for it answers
// with the reason, not an i/o timeout.
const spawnStartTimeout = 90 * time.Second

// startTimeout is the bound in force: spawnStartTimeout, or a test's.
func (h *Harness) startTimeout(what string) time.Duration {
	h.spawnQ.mu.Lock()
	f := h.spawnQ.testTimeout
	h.spawnQ.mu.Unlock()
	if f != nil {
		if d := f(what); d > 0 {
			return d
		}
	}
	return spawnStartTimeout
}

// startHook runs a test's hook in the start under ctx; none in use.
func (h *Harness) startHook(ctx context.Context) {
	h.spawnQ.mu.Lock()
	f := h.spawnQ.testHook
	h.spawnQ.mu.Unlock()
	if f != nil {
		f(ctx)
	}
}

// spawnStart is one start under way: it holds a slot (spawnQ.starting)
// until it ends, its deadline passes or it is stopped, whichever is first
// (finishStart, once).
type spawnStart struct {
	e      *queuedSpawn
	at     time.Time
	ctx    context.Context
	cancel context.CancelCauseFunc

	mu    sync.Mutex
	phase string      // what it is doing now, for agent ls and its failure
	clk   *PhaseClock // its phases, timed: the engine log's one line at its end (finishStart)
	child *subAgent   // its child once on record (startAdopt)
	gone  bool        // given up: a child that comes later is dismissed
	over  bool        // its slot is freed (finishStart ran); under spawnQ.mu
}

type spawnStartKey struct{}

// startOf is the start ctx belongs to, nil none (a spawn not gated).
func startOf(ctx context.Context) *spawnStart {
	st, _ := ctx.Value(spawnStartKey{}).(*spawnStart)
	return st
}

// spawnPhase records what the start under ctx is doing now.
func spawnPhase(ctx context.Context, phase string) {
	if st := startOf(ctx); st != nil {
		st.mu.Lock()
		st.phase = phase
		st.mu.Unlock()
		st.clk.Begin(phase)
	}
}

// startAdopt hands the start under ctx its child, once it is on record.
// false: the start was given up meanwhile, and the caller dismisses it.
func startAdopt(ctx context.Context, sa *subAgent) bool {
	st := startOf(ctx)
	if st == nil {
		return true
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.gone {
		return false
	}
	st.child = sa
	return true
}

// startGivenUp is why the start under ctx was given up, nil when it was
// not.
func startGivenUp(ctx context.Context) error {
	if st := startOf(ctx); st != nil && ctx.Err() != nil {
		return context.Cause(ctx)
	}
	return nil
}

func (st *spawnStart) phaseNow() string {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.phase
}

// label is how agent ls names it: its step, or what it is.
func (st *spawnStart) label() string {
	if st.e.step != "" {
		return "step " + st.e.step
	}
	return st.e.what
}

// startFailure is a start given up: its deadline, a panic, a stop. Said to
// the parent as a notice, as well as to the call that asked for it.
type startFailure struct{ why string }

func (f *startFailure) Error() string { return f.why }

// beginStartLocked takes a slot for e's start. Caller holds spawnQ.mu.
func (h *Harness) beginStartLocked(e *queuedSpawn) *spawnStart {
	st := &spawnStart{e: e, at: time.Now(), phase: "checking it can start"}
	st.clk = startClock(e, st.at, st.phase, time.Now)
	ctx, cancel := context.WithCancelCause(context.Background())
	st.ctx, st.cancel = context.WithValue(ctx, spawnStartKey{}, st), cancel
	h.spawnQ.starting++
	h.spawnQ.inflight = append(h.spawnQ.inflight, st)
	return st
}

// runStart runs st's start, bounded: its answer, or at spawnStartTimeout
// (or a stop: cancelSpawnStart) the reason it was given up. Either way the slot
// is freed here, and a panic in the start is its failure, not the
// process's. A start given up and still running is told by its ctx; a
// child it puts on record later is dismissed (startAdopt). The start runs
// in h.spawnWork: it writes the plan and the child's files, and Close waits
// for it, bounded, after spawnQueueClose has given it up. Once Close has
// begun none starts.
func (h *Harness) runStart(st *spawnStart, later bool) (string, error) {
	type result struct {
		out string
		err error
	}
	res := make(chan result, 1)
	if !h.spawnWork.Go(func() {
		defer func() {
			if p := recover(); p != nil {
				log.Printf("dun: the start of the %s panicked: %v\n%s", st.e.what, p, debug.Stack())
				res <- result{err: &startFailure{fmt.Sprintf("its start failed (a panic: %v)", p)}}
			}
		}()
		out, err := st.e.start(st.ctx, later)
		res <- result{out, err}
	}) {
		err := &startFailure{"the session is ending"}
		h.finishStart(st, err)
		return "", err
	}
	bound := h.startTimeout(st.e.what)
	t := time.NewTimer(bound)
	defer t.Stop()
	var r result
	select {
	case r = <-res:
	case <-t.C:
		r.err = &startFailure{fmt.Sprintf("it did not start within %s (it was %s); it is given up and its slot freed. "+
			"Run it again; if it hangs again, the engine's log has where it was stuck", roundDur(bound), st.phaseNow())}
		logGoroutines("the start of the " + st.e.what + " passed its deadline")
	case <-st.ctx.Done():
		r.err = &startFailure{context.Cause(st.ctx).Error()}
	}
	h.finishStart(st, r.err)
	return r.out, r.err
}

// startClock times a start begun at at: from its queueing when it waited
// (the wait its first phase), then its phases from first on.
func startClock(e *queuedSpawn, at time.Time, first string, now func() time.Time) *PhaseClock {
	clk := NewPhaseClock(at)
	if !e.at.IsZero() {
		clk = NewPhaseClock(e.at)
	}
	clk.SetNow(now)
	if !e.at.IsZero() {
		clk.Mark("queued behind agents.max")
	}
	clk.Begin(first)
	return clk
}

// logStart is the engine log's line for a start that ended: what it was,
// its time and its phases (a slow discussion or sub-agent start is read
// here: "dun: sub-agent start, discussion of your ask ya3: 1.20s (…)").
func logStart(st *spawnStart, err error) { log.Print(startLine(st, err)) }

func startLine(st *spawnStart, err error) string {
	out := ""
	if err != nil {
		out = " (failed: " + err.Error() + ")"
	}
	return fmt.Sprintf("dun: sub-agent start, %s: %s%s", st.label(), st.clk.Timing().Summary(), out)
}

// finishStart frees st's slot, once: on its end, or when it is given up
// (err not nil: its ctx is cancelled, a child it put on record dismissed,
// and its onFail runs). Then the queue moves. The dismissal and onFail
// write the plan and the child's files: they run in h.spawnWork, which
// Close waits for (spawnQueueClose gives up a start under way from Close).
func (h *Harness) finishStart(st *spawnStart, err error) bool {
	q := &h.spawnQ
	q.mu.Lock()
	if st.over {
		q.mu.Unlock()
		return false
	}
	st.over = true
	st.clk.End()
	logStart(st, err)
	q.starting--
	for i, x := range q.inflight {
		if x == st {
			q.inflight = append(q.inflight[:i], q.inflight[i+1:]...)
			break
		}
	}
	q.mu.Unlock()
	if err != nil {
		st.cancel(err)
		st.mu.Lock()
		st.gone = true
		sa := st.child
		st.mu.Unlock()
		if sa != nil && !sa.isDismissed() {
			h.offSpawn(func() {
				defer RecoverSide("spawn_given_up")
				sa.quit()
			})
		}
		if st.e.onFail != nil {
			h.offSpawn(func() {
				defer RecoverSide("spawn_failed")
				st.e.onFail()
			})
		}
	} else {
		st.cancel(nil)
	}
	h.agentsChanged()
	h.spawnDrain()
	return true
}

// startingFor is step's start under way, nil none.
func (h *Harness) startingFor(step string) *spawnStart {
	if step == "" {
		return nil
	}
	q := &h.spawnQ
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, st := range q.inflight {
		if st.e.step == step {
			return st
		}
	}
	return nil
}

// cancelSpawnStart stops step's start under way and frees its slot; false
// when none is under way.
func (h *Harness) cancelSpawnStart(step, why string) bool {
	st := h.startingFor(step)
	if st == nil {
		return false
	}
	return h.finishStart(st, &startFailure{why})
}

// startingSpawns is a line per start under way, for the listings.
func (h *Harness) startingSpawns() []string {
	q := &h.spawnQ
	q.mu.Lock()
	list := slices.Clone(q.inflight)
	q.mu.Unlock()
	var out []string
	for _, st := range list {
		out = append(out, fmt.Sprintf("%s: starting since %s (%s; %s) · dunctl agent stop %s cancels it",
			st.label(), st.at.Format("15:04:05"), roundDur(time.Since(st.at)), st.phaseNow(), stopArg(st.e.step)))
	}
	return out
}

// stopArg is how agent stop names a start: its step; a brief's has none.
func stopArg(step string) string {
	if step == "" {
		return "(a brief's start: it ends at its deadline)"
	}
	return step
}

// logGoroutines writes every goroutine's stack to the engine's log, once
// per event: a start stuck past its deadline says where it is stuck.
func logGoroutines(why string) {
	var b strings.Builder
	_ = pprof.Lookup("goroutine").WriteTo(&b, 1)
	s := b.String()
	if len(s) > 512<<10 {
		s = s[:512<<10] + "\n… (cut)"
	}
	log.Printf("dun: %s; the goroutines:\n%s", why, s)
}

// runningAgents is how many of h's children are running.
func (h *Harness) runningAgents() int {
	n := 0
	for _, sa := range h.agentList() {
		if st, _, _, _ := sa.snapshot(); st == agentRunning {
			n++
		}
	}
	return n
}

// residentAgents is h's children that hold a harness: running or idle. A
// dismissed child, and a resumed session's stopped one, hold nothing.
func (h *Harness) residentAgents() (running, idle int) {
	for _, sa := range h.agentList() {
		switch st, _, _, _ := sa.snapshot(); st {
		case agentRunning:
			running++
		case agentIdle:
			idle++
		}
	}
	return running, idle
}

// heldLocked is the children h holds and will: resident, starting and
// queued. Caller holds spawnQ.mu. A start is counted twice for the moment
// between its child's record and its reservation's end: a spawn then is
// judged one too full, never one too empty.
func (h *Harness) heldLocked() (running, idle, held int) {
	running, idle = h.residentAgents()
	return running, idle, running + idle + h.spawnQ.starting + len(h.spawnQ.waiting)
}

// heldRefusal is a spawn's answer at agentsHeldMax: what is held, the
// limit, and how to free one.
func (h *Harness) heldRefusal(running, idle, held int) error {
	return fmt.Errorf("agents.max: this session holds %d sub-agents (%d running, %d idle, %d queued or starting), the most it holds "+
		"(2 × agents.max %d); an idle one keeps its context until it is ended. No new sub-agent starts or queues until one ends: "+
		"close or drop a finished step ([x] with account:, or [-] with reason:, on the step in $DUN_PLAN; its child is dismissed), "+
		"or dunctl agent stop N ends a step's child. Or do the work here; the user can raise the limit (/limits agents <n>)",
		held, running, idle, held-running-idle, h.agentsMax())
}

// residentCheck refuses a child's start when h already has agentsHeldMax
// resident children. spawnGated counts what is starting and queued too;
// this is the same bound at spawnAgentFor, so a path that skips the gate
// cannot pass it (a gated start is its own starting, not yet resident).
func (h *Harness) residentCheck() error {
	running, idle := h.residentAgents()
	if running+idle >= h.agentsHeldMax() {
		return h.heldRefusal(running, idle, running+idle)
	}
	return nil
}

// agentsLive is running children plus spawns starting.
func (h *Harness) agentsLive() int {
	h.spawnQ.mu.Lock()
	defer h.spawnQ.mu.Unlock()
	return h.runningAgents() + h.spawnQ.starting
}

// agentSlotFree: a spawn now would start, not queue.
func (h *Harness) agentSlotFree() bool {
	h.spawnQ.mu.Lock()
	defer h.spawnQ.mu.Unlock()
	if len(h.spawnQ.waiting) > 0 || h.runningAgents()+h.spawnQ.starting >= h.agentsMax() {
		return false
	}
	_, _, held := h.heldLocked()
	return held < h.agentsHeldMax()
}

// childTokens is what h's children have spent, every run.
func (h *Harness) childTokens() int {
	n := 0
	for _, sa := range h.agentList() {
		n += sa.spent()
	}
	return n
}

// budgetCheck refuses a spawn once agents.budget is spent.
func (h *Harness) budgetCheck() error {
	b := h.agentsBudget()
	if b <= 0 {
		return nil
	}
	if used := h.childTokens(); used >= b {
		return fmt.Errorf("agents.budget: sub-agents have used %s tokens of %s this session; no new sub-agent starts "+
			"(running ones go on). Do the work here, or the user raises it (/limits budget <tokens>)", tokenCount(used), tokenCount(b))
	}
	return nil
}

// spawnGated starts a child with start when a slot is free; otherwise it
// queues it and says so. start is the whole spawn (its checks included);
// it runs on this goroutine when a slot is free, else later on another. At
// agentsHeldMax children held it refuses: a queue past it would only grow.
func (h *Harness) spawnGated(e *queuedSpawn) (string, bool, error) {
	if h.parent != nil {
		return "", false, errors.New(depthRefusal())
	}
	if err := h.budgetCheck(); err != nil {
		return "", false, err
	}
	q := &h.spawnQ
	q.mu.Lock()
	if q.closed {
		q.mu.Unlock()
		return "", false, &startFailure{"the session is ending"}
	}
	running, idle, held := h.heldLocked()
	if held >= h.agentsHeldMax() {
		q.mu.Unlock()
		return "", false, h.heldRefusal(running, idle, held)
	}
	live, lim := running+q.starting, h.agentsMax()
	if len(q.waiting) == 0 && live < lim {
		st := h.beginStartLocked(e)
		q.mu.Unlock()
		h.agentsChanged()
		out, err := h.runStart(st, false)
		if f := (*startFailure)(nil); errors.As(err, &f) {
			h.notifyAndWake(fmt.Sprintf("[agents] the %s did not start: %v", e.what, err))
		}
		return out, false, err
	}
	q.mu.Unlock()
	if e.onQueue != nil {
		e.onQueue()
	}
	e.at = time.Now()
	q.mu.Lock()
	q.waiting = append(q.waiting, e)
	pos := len(q.waiting)
	q.mu.Unlock()
	h.agentsChanged()
	h.pollQueue()
	h.spawnDrain() // a slot freed meanwhile
	return fmt.Sprintf("queued: %d running (limit %d); it starts when one finishes (%s, %s in the queue). "+
		"Its start arrives as a notice. Meanwhile do other work, or end your turn.", live, lim, e.what, ordinal(pos)), true, nil
}

// spawnDrain starts what the queue can, in order. After every child's
// settle (a slot may be free), a start's end, and a /limits change.
func (h *Harness) spawnDrain() {
	if h == nil || h.parent != nil {
		return
	}
	q := &h.spawnQ
	for {
		q.mu.Lock()
		if q.closed || len(q.waiting) == 0 || h.runningAgents()+q.starting >= h.agentsMax() {
			q.mu.Unlock()
			return
		}
		e := q.waiting[0]
		q.waiting = q.waiting[1:]
		st := h.beginStartLocked(e)
		q.mu.Unlock()
		// In h.spawnWork: Close waits for it (runStart).
		if !h.spawnWork.Go(func() { h.startQueued(st) }) {
			h.finishStart(st, &startFailure{"the session is ending"})
		}
	}
}

// queuePoll is how often a session with queued spawns rereads
// config.json's agents.max: nothing else calls spawnDrain while the parent
// is idle and its children are busy, so a raise in the file would wait for
// a child to settle. Each tick is spawnDrain (a stat at most, dunconfig
// live.go).
const queuePoll = time.Second

// pollQueue starts queuePoller once spawns wait and config.json is read
// live (Config.Live); it ends when the queue is empty or closed.
func (h *Harness) pollQueue() {
	if h.cfg.Live == nil {
		return
	}
	q := &h.spawnQ
	q.mu.Lock()
	if q.polling || q.closed || len(q.waiting) == 0 {
		q.mu.Unlock()
		return
	}
	q.polling = true
	if q.stop == nil {
		q.stop = make(chan struct{})
	}
	stop := q.stop
	q.mu.Unlock()
	if !h.spawnWork.Go(func() { h.queuePoller(stop) }) {
		q.mu.Lock()
		q.polling = false
		q.mu.Unlock()
	}
}

func (h *Harness) queuePoller(stop <-chan struct{}) {
	defer RecoverSide("spawn_queue_poll")
	t := time.NewTicker(orDefault(h.cfg.Waits.QueuePoll, queuePoll))
	defer t.Stop()
	q := &h.spawnQ
	for {
		select {
		case <-stop:
			return
		case <-t.C:
		}
		q.mu.Lock()
		if q.closed || len(q.waiting) == 0 {
			q.polling = false
			q.mu.Unlock()
			return
		}
		q.mu.Unlock()
		h.spawnDrain() // a higher agents.max in the file starts what waits
	}
}

// offSpawn runs f in h.spawnWork; once Close has begun, on the caller's:
// what f owes is still done.
func (h *Harness) offSpawn(f func()) {
	if !h.spawnWork.Go(f) {
		f()
	}
}

// startQueued is a queued spawn's start, said to the parent either way.
func (h *Harness) startQueued(st *spawnStart) {
	defer RecoverSide("spawn_queued")
	e := st.e
	var out string
	err := h.budgetCheck()
	if err == nil {
		out, err = h.runStart(st, true)
	} else {
		h.finishStart(st, err)
	}
	if err != nil {
		h.notifyAndWake(fmt.Sprintf("[agents] the queued %s did not start: %v", e.what, err))
		return
	}
	h.notifyAndWake(fmt.Sprintf("[agents] the queued %s started (it waited %s): %s", e.what, roundDur(time.Since(e.at)), out))
}

// spawnQueuedFor: a queued spawn is for plan step step.
func (h *Harness) spawnQueuedFor(step string) bool {
	q := &h.spawnQ
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, e := range q.waiting {
		if step != "" && e.step == step {
			return true
		}
	}
	return false
}

// unqueueStep drops plan step step's queued spawn; false when none.
// A step-less (brief) spawn has no step to name, so "" matches none.
func (h *Harness) unqueueStep(step string) bool {
	if step == "" {
		return false
	}
	q := &h.spawnQ
	q.mu.Lock()
	defer q.mu.Unlock()
	for i, e := range q.waiting {
		if e.step == step {
			q.waiting = append(q.waiting[:i], q.waiting[i+1:]...)
			return true
		}
	}
	return false
}

// spawnQueueClose drops the queue: the session is ending.
// Starts under way are given up.
func (h *Harness) spawnQueueClose() {
	h.spawnQ.mu.Lock()
	if h.spawnQ.stop != nil && !h.spawnQ.closed {
		close(h.spawnQ.stop) // the queue's poller ends
	}
	h.spawnQ.closed, h.spawnQ.waiting = true, nil
	list := slices.Clone(h.spawnQ.inflight)
	h.spawnQ.mu.Unlock()
	for _, st := range list {
		h.finishStart(st, &startFailure{"the session is ending"})
	}
}

// queuedSpawns is a line per queued spawn, for the listings.
func (h *Harness) queuedSpawns() []string {
	q := &h.spawnQ
	q.mu.Lock()
	defer q.mu.Unlock()
	var out []string
	for i, e := range q.waiting {
		out = append(out, fmt.Sprintf("%s · queued (%s) · %s", e.what, ordinal(i+1), roundDur(time.Since(e.at))))
	}
	return out
}

// The /limits keys: what a person types, and the registry entry and knob.
var limitKeys = []struct{ word, key, desc string }{
	{"agents", nudgeAgents + ".max", "sub-agents running at once"},
	{"jobs", nudgeJobs + ".max", "background jobs at once"},
	{"notice", nudgeAgents + ".notice_chars", "sub-agent notice chars a turn reads"},
	{"budget", nudgeAgents + ".budget", "sub-agent tokens a session spends (0: none)"},
	{"box", nudgeBox + ".default", "a step's time box in minutes when it gives no time:, and a job's"},
}

// LimitsCmd is /limits: alone, every limit in force and its source;
// "<word> <n>" sets one for this session; "<word> default" drops that.
func (h *Harness) LimitsCmd(action string) (string, error) {
	r := h.root()
	f := strings.Fields(strings.ToLower(action))
	if len(f) == 0 {
		return r.limitsShow(), nil
	}
	if len(f) == 2 && f[0] == "deadline" {
		return h.DeadlineCmd(f[1])
	}
	if len(f) != 2 {
		return "", errors.New("usage: /limits [agents|jobs|notice|budget|box <n>|default] | deadline <45m|RFC3339|off|default>")
	}
	i := -1
	for j, k := range limitKeys {
		if k.word == f[0] {
			i = j
		}
	}
	if i < 0 {
		return "", fmt.Errorf("no limit %q: agents, jobs, notice, budget, box or deadline", f[0])
	}
	k := limitKeys[i]
	if f[1] == "default" || f[1] == "reset" {
		r.limits.unset(k.key)
		r.spawnDrain()
		return k.word + ": back to " + r.limitLine(k.key) + "\n" + r.limitsShow(), nil
	}
	n, err := strconv.Atoi(f[1])
	if err != nil || n < 0 {
		return "", fmt.Errorf("%s %q: want a whole number, or default", k.word, f[1])
	}
	if (k.word == "agents" || k.word == "jobs" || k.word == "box") && n < 1 {
		return "", fmt.Errorf("%s: at least 1", k.word)
	}
	r.limits.set(k.key, n)
	r.spawnDrain() // a higher agents.max starts what waits
	return k.word + " " + strconv.Itoa(n) + " for this session (/limits " + k.word + " default reverts)\n" + r.limitsShow(), nil
}

// limitLine is one knob's value and source, "2 (default)".
func (h *Harness) limitLine(key string) string {
	name, knob, _ := strings.Cut(key, ".")
	st := h.nudgeAt(name)
	for _, ks := range st.Knobs {
		if ks.Name == knob {
			return fmt.Sprintf("%d (%s)", ks.Value, ks.Source)
		}
	}
	return "?"
}

// limitsShow is bare /limits.
func (h *Harness) limitsShow() string {
	var b strings.Builder
	b.WriteString("limits (source: default, file = config.json, env, session = /limits):\n")
	for _, k := range limitKeys {
		fmt.Fprintf(&b, "  %-7s %-16s %s\n", k.word, h.limitLine(k.key), k.desc)
	}
	fmt.Fprintf(&b, "  %-7s %-16s %s\n", "deadline", h.deadlineLine(), "wall-time budget for the session (--deadline)")
	fmt.Fprintf(&b, "  conduct %-16s conductor sub-agents at once: conduct.max %s, clamped to agents (conduct %s)\n",
		strconv.Itoa(h.conductMax()), h.limitLine(nudgeConduct+".max"), onOff(h.conductOn()))
	running, queued := h.agentsLive(), len(h.queuedSpawns())
	fmt.Fprintf(&b, "now: %d sub-agent(s) running of %d, %d queued; %d background job(s) of %d", running, h.agentsMax(), queued,
		h.BackgroundRunning(), h.jobsMax())
	if bud := h.agentsBudget(); bud > 0 {
		fmt.Fprintf(&b, "; sub-agent tokens %s of %s", tokenCount(h.childTokens()), tokenCount(bud))
	}
	b.WriteString("\n/limits <agents|jobs|notice|budget|box> <n> or /limits deadline <45m|off> sets one for this session; <name> default reverts. " +
		"dun nudges set agents.max 4 saves it to config.json.")
	return b.String()
}

// LimitKeys is the /limits words, sorted, for the command list.
func LimitKeys() []string {
	var out []string
	for _, k := range limitKeys {
		out = append(out, k.word)
	}
	sort.Strings(out)
	return out
}

// jobHoldPoll is how often a held command looks for a free job slot.
var jobHoldPoll = 250 * time.Millisecond

// holdForJobSlot keeps a command that outlived its wait in the foreground
// while jobs.max background jobs run: until it ends, a job ends (a slot), or
// ctx ends (an interrupt). held is how long it waited here (0: not held),
// with the count and the limit when it began to wait. Holding, not refusing:
// the command has run already, and a refusal would kill its work.
func (j *bgJob) holdForJobSlot(ctx context.Context) (held time.Duration, running, limit int) {
	h := j.h
	if h == nil {
		return 0, 0, 0
	}
	running, limit = h.BackgroundRunning(), h.jobsMax()
	if running < limit {
		return 0, running, limit
	}
	start := time.Now()
	t := time.NewTicker(jobHoldPoll)
	defer t.Stop()
	for {
		select {
		case <-j.doneCh:
			return max(time.Since(start), time.Millisecond), running, limit
		case <-ctx.Done():
			return max(time.Since(start), time.Millisecond), running, limit
		case <-t.C:
			if h.BackgroundRunning() < h.jobsMax() {
				return max(time.Since(start), time.Millisecond), running, limit
			}
		}
	}
}

// jobHeldNote is the line a held command's result ends with.
func jobHeldNote(held time.Duration, running, limit int, done bool) string {
	what := "then a slot freed and it went to the background"
	if done {
		what = "it ended there"
	}
	return fmt.Sprintf("[jobs] it stayed in the foreground %s past its wait: %d background jobs were running (limit %d, jobs.max); %s. "+
		"dunctl bash ls lists them; kill one you no longer need.", roundDur(held), running, limit, what)
}
