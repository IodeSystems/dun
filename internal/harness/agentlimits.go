package harness

import (
	"context"
	"errors"
	"fmt"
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
	// the queue, after the call that asked for it returned.
	start func(later bool) (string, error)
	// onQueue runs once the spawn is to wait, before it is in the queue
	// (a plan step goes [>], out of the ready lists).
	onQueue func()
	at      time.Time
}

// spawnQueue is the root's: spawns starting (counted as live until the
// child is on record) and those waiting, first in first out.
type spawnQueue struct {
	mu       sync.Mutex
	starting int
	waiting  []*queuedSpawn
	closed   bool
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
	running, idle, held := h.heldLocked()
	if held >= h.agentsHeldMax() {
		q.mu.Unlock()
		return "", false, h.heldRefusal(running, idle, held)
	}
	live, lim := running+q.starting, h.agentsMax()
	if len(q.waiting) == 0 && live < lim {
		q.starting++
		q.mu.Unlock()
		out, err := e.start(false)
		h.spawnStarted()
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
	h.spawnDrain() // a slot freed meanwhile
	return fmt.Sprintf("queued: %d running (limit %d); it starts when one finishes (%s, %s in the queue). "+
		"Its start arrives as a notice. Meanwhile do other work, or end your turn.", live, lim, e.what, ordinal(pos)), true, nil
}

// spawnStarted ends a start's reservation and lets the queue move.
func (h *Harness) spawnStarted() {
	h.spawnQ.mu.Lock()
	h.spawnQ.starting--
	h.spawnQ.mu.Unlock()
	h.spawnDrain()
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
		q.starting++
		q.mu.Unlock()
		go h.startQueued(e)
	}
}

// startQueued is a queued spawn's start, said to the parent either way.
func (h *Harness) startQueued(e *queuedSpawn) {
	defer RecoverSide("spawn_queued")
	var out string
	err := h.budgetCheck()
	if err == nil {
		out, err = e.start(true)
	}
	h.spawnStarted()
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
func (h *Harness) spawnQueueClose() {
	h.spawnQ.mu.Lock()
	h.spawnQ.closed, h.spawnQ.waiting = true, nil
	h.spawnQ.mu.Unlock()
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
		return "", errors.New("usage: /limits [agents|jobs|notice|budget <n>|default] | deadline <45m|RFC3339|off|default>")
	}
	i := -1
	for j, k := range limitKeys {
		if k.word == f[0] {
			i = j
		}
	}
	if i < 0 {
		return "", fmt.Errorf("no limit %q: agents, jobs, notice, budget or deadline", f[0])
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
	if (k.word == "agents" || k.word == "jobs") && n < 1 {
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
	b.WriteString("\n/limits <agents|jobs|notice|budget> <n> or /limits deadline <45m|off> sets one for this session; <name> default reverts. " +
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
