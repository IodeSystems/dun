package harness

import (
	"context"
	"errors"
	"fmt"
	"log"
	"runtime/pprof"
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
//     spawn here (agentRunWith) and on the socket
//     (parentOnly), not only by the child's tool set: "more than one level
//     is the description of work, not parallel execution".
//   - agents.max (default 4; Carl 2026-12-28): sub-agents running at once.
//     dund caps a session's spawned children by it (a step's, a brief's:
//     dund briefchild.go; past it they wait in dund's queue), discussions
//     not counted. Here it bounds the in-process children left (an artifact
//     chat's, a discussion's): one past it is refused, not queued (6d). A
//     live child is a running one or one starting; an idle (finished) one
//     is not. A tell that gives an idle child more work is not a spawn.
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
	defaultAgentsMax = 4
	// defaultDiscussionsMax: a session's open discussions (dund subject.go),
	// apart from agents.max (Carl 2026-12-28).
	defaultDiscussionsMax = 4
	defaultNoticeChars    = 4000
	defaultJobsMax        = 8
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

// childTokens is what h's children have spent, every run: the in-process
// ones' counts, and the steps' children's as their reports said.
func (h *Harness) childTokens() int {
	n := 0
	for _, sa := range h.agentList() {
		n += sa.spent()
	}
	r := h.root()
	r.control.mu.Lock()
	for _, st := range r.control.stats {
		for _, run := range st.runs {
			if run.Session != "" {
				n += run.Tokens.In + run.Tokens.Out
			}
		}
	}
	r.control.mu.Unlock()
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
	fmt.Fprintf(&b, "now: %d sub-agent(s) running of %d (steps' children %d); %d background job(s) of %d", h.runningAgents()+h.kidsRunning(), h.agentsMax(),
		h.kidsRunning(), h.BackgroundRunning(), h.jobsMax())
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

// logGoroutines writes every goroutine's stack to the engine's log, once
// per event: a Close that a start still holds says where it is stuck.
func logGoroutines(why string) {
	var b strings.Builder
	_ = pprof.Lookup("goroutine").WriteTo(&b, 1)
	s := b.String()
	if len(s) > 512<<10 {
		s = s[:512<<10] + "\n… (cut)"
	}
	log.Printf("dun: %s; the goroutines:\n%s", why, s)
}
