package harness

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/iodesystems/dun/internal/planfile"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/iodesystems/dun/internal/bgwork"
	"github.com/iodesystems/dun/internal/datapolicy"
	"github.com/iodesystems/dun/internal/dunconfig"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/dun/internal/fsutil"
	"github.com/iodesystems/dun/internal/heartbeat"
	"github.com/iodesystems/dun/internal/sandbox"
	"github.com/iodesystems/dun/internal/textfmt"

	"github.com/iodesystems/dun/proto"
)

// Sub-agents — spending someone else's context.
//
// A sub-agent is a second Harness. The Store and the Shaper hang off a Session,
// so context isolation forces the split there: nothing short of a whole harness
// gives a child its own window.
//
// The purpose is context OFFLOADING first and parallelism second. A child does
// the expensive thing — fetch a page, read a 30k-line log — and returns two
// sentences; the tokens that produced them die with it. Every default here is
// therefore the cheap side: a child inherits its parent's worktree and MCP
// manager (no second index, no second server), runs on a configured child model,
// and gets no ask_user.
//
// Role picks the tool set (see rebuildTools), and THAT is the enforcement, not a
// convenience: a child never receives `agent`, so depth-1 holds with no counter
// to get wrong; a child never receives `ask_user`, so it structurally cannot
// reach the human; a root never receives `tell_parent`, so it is absent rather
// than a tool that errors when called.
//
// The transport is in-process for a reason that is not stylistic: agentkit's
// mcpmgr is request/response only — CallTool and nothing else, no server→client
// push — so an out-of-process agents server could not notify the parent at all.
// In-process makes tell_parent a direct Notify onto the lift path that already
// exists.

// agentState is what a child IS, as both the model and the human see it.
type agentState string

const (
	agentRunning agentState = "running"
	agentIdle    agentState = "idle" // answered and waiting; NOT gone
	// agentStopped is a child of a RESUMED session: its transcript survived,
	// its process did not. Distinguished from idle because a model that spawned
	// an agent last session must not assume it is still working.
	agentStopped   agentState = "stopped"
	agentDismissed agentState = "dismissed"
)

// subAgent is one child: its harness, what it is doing, and what it has cost.
type subAgent struct {
	num      int
	prompt   string
	model    string
	provider string         // "" is the parent session's
	tier     string         // the tier that picked its model (tiers.go); "" none did
	note     string         // why it is not on the model or tier asked for ("" it is); said once, in the spawn result
	effort   string         // "" is the saved /effort level
	data     llm.DataPolicy // its data policy (datapolicy.go): its parent's or stricter
	// effective is the level its requests send (its effort, or the saved
	// level it inherits, clamped to its model; roles.go), for the strip and
	// dun ps; why says why it is not the level asked for.
	effective, effortWhy string
	parent               *Harness
	iso                  isolation // where it works, when not in its parent's tree (subisolation.go)
	conv                 string    // the conversation that spawned it; its report goes there, not to a successor (clearwork.go)
	callID               string    // the parent's agent call that spawned it, "" for one from before (agentRecord); under mu
	// step is the plan step it works (agents.go), "" for none;
	// reply its last run's whole final message (the step's report). Under mu.
	step string
	// discuss is the step whose item it discusses with the person
	// (discuss.go), "" none; discussEnd: the person answered it, and its
	// next settle reports to the parent and dismisses it. Under mu.
	discuss    string
	discussEnd bool
	// briefSys: prompt is in its system prompt (Config.Brief, a
	// discussion's brief since 2026-12-27), not its first message. Set at
	// spawn, kept in its record (agentRecord.SystemBrief).
	briefSys bool
	// discussGone is closed once an ended discussion is dismissed (its
	// report sent, quit returned).
	discussGone chan struct{}
	// An item's discussion (discussitem.go): the step the item is under
	// ("" none), whether the ask wrote it, and the file's sum when last
	// seen ("" not yet), so its owner hears of a new version.
	itemStep     string
	itemProduced bool
	itemSum      string
	// itemRead is the file's sum as this discussion last read or wrote it
	// ("" not yet): a write over another version is refused
	// (withItemGuard). Under mu.
	itemRead string
	// discussOver: its end (the report and the dismissal) was taken, once:
	// a run that settles after it reports nothing more (discussEnding).
	discussOver bool
	// noted: the dispatch is on record (stepSpawn.noted); nil, no wait.
	noted chan struct{}
	reply string
	// askedAt is when it last ran dunctl ask (ls.go: waiting-on-ask
	// while that is in its current run). Under mu.
	askedAt time.Time
	// track is its reads, writes and usage for its step's record
	// (conduct.go).
	track track
	// jobs is its background jobs as its harness last said them (hook),
	// each with Agent and Step set, for the parent's AgentJobs. Its own
	// lock: the child's job events come from under locks of the child's.
	jobsMu sync.Mutex
	jobs   []JobInfo

	mu sync.Mutex
	h  *Harness // nil for a stopped child until it is resumed
	// cleared: its row was cleared from the UI list (ClearDoneAgents). It is
	// still in Harness.agents, so the agent tool reaches it by id and resume
	// works; Agents() hides it only while it is stopped or dismissed.
	cleared bool
	// state/status/final are what the child says about itself. status
	// OVERWRITES (it is a state, not a log); final is its answer.
	state  agentState
	status string
	final  string
	// account is what the child published on its plan nodes (plan_close done
	// with the account, or dropped with why). It is the answer: it wins over
	// final and over the prose a turn ends with.
	account string
	// started/ended bound THIS run, not the child's life. A child that is told
	// something new starts a new run, and the report has to be about that one —
	// see startRunLocked.
	started time.Time
	ended   time.Time
	tokens  int
	// cost is the child's accumulated reported cost, in currency (the
	// first currency its rounds reported; rounds in another currency do
	// not join it), and context its last round's prompt tokens. The
	// root's noteRound accumulates both from the rounds it sees, by
	// trace id. Under mu.
	cost     float64
	currency string
	context  int
	cancel   context.CancelFunc
	done     chan struct{} // closed when the current run settles
	restore  string        // transcript path, for a stopped child
	// hb is the "still there" reminder (internal/heartbeat), debounced by anything
	// this child says — which is why every notification goes through s.notify.
	hb *heartbeat.Beat
	// escalations counts the heartbeats that woke the parent (capped at
	// maxHeartbeatEscalations, asidettl.go).
	escalations atomic.Int32
	// lastActivity is the last time the child showed any sign of life inside
	// its harness: a tool call, a chat round completing, or a transcript entry.
	// This is the cheap signal that distinguishes "working" from "wedged" —
	// a child blocked in Go (compaction that never returns, a channel read
	// with no writer) will stop updating this while remaining agentRunning.
	lastActivity time.Time
	// lastTool is its last tool call in a few words ("bash: go test ./x"),
	// for the quiet reminder (heartbeat); lastToolAt when it was made.
	lastTool   string
	lastToolAt time.Time
	// sentBack counts the times its own failing done-when check sent it
	// back to its step (checkBeforeDone), this run.
	sentBack int
	// closed: the parent is shutting down. A run cut by that is not the
	// child's state, so nothing more is saved (saveState).
	closed bool
	// runs are its run goroutines (a spawn's, a tell's), to their last
	// write of its transcript: closeAgents waits for them. done closes
	// at the run's settle, which a quit (its budget) can make before the
	// cut turn's last entries are written.
	runs bgwork.Group
	// stopWhy is how its last run ended (StopDone, StopStopped, …; childid.go),
	// "" while it runs: kept in its sidecar, what its parent's restart reads
	// (restoreAgents). Under mu.
	stopWhy string
	// continued: restoreAgents already told it to go on with a run its
	// parent's end cut, so dund's continue for the same cut is not a second
	// one (AgentContinue). Under mu.
	continued bool
	// budget is its spend budget from its spawn (dunctl agent run --budget),
	// in the currency its responses report; 0 none. At it the run is
	// stopped, StopBudget (budgetCheck).
	budget float64

	// jobWait is when the run began waiting on its background jobs with no
	// turn running (waiting-job); zero when it is not. jobsLeft is the hung
	// jobs the last run settled with, for its report (childmon.go).
	jobWait  time.Time
	jobsLeft string
	// The idle-open-step monitor (childmon.go): what it did this idle
	// episode (0 nothing, 1 nudged, 2 woke the parent), its clock, and
	// whether the next tell is its own nudge.
	idlePhase   int
	idleTimer   *time.Timer
	idleNudging bool

	// tellWaits, when set (tests only), is called as a tell begins to wait
	// for the run's settle (tellInput): the moment a test settles it.
	tellWaits func()

	// A person reading this child's conversation (AgentWatch): its entries
	// are forwarded while watchers > 0, from after watchFrom (the store seq
	// the history they were sent is current to). watchMu orders the history
	// before the entries.
	watchMu   sync.Mutex
	watchers  int
	watchFrom uint64
	// watchNames names the forwarded entries' calls (clientNames): a
	// result's name is its call's, sent before it.
	watchNames *clientNames
}

// notify is every word this child says to its parent, and the ONE place the
// reminder's debounce is reset. Hooked here rather than at each call site so a
// new kind of report cannot forget to count as a sign of life. The reminder
// itself deliberately does not go through here.
func (s *subAgent) notify(text string) {
	if s.hb != nil {
		s.hb.Spoke()
	}
	s.parent.notifyAndWake(text)
}

// heartbeat reminds the parent that a child is still there.
//
// Not only a RUNNING one. An idle child is resident until dismissed (closing
// or dropping its step dismisses it). A session holds at most 2 × agents.max
// children (agentlimits.go), so a forgotten one costs its harness and a slot
// until it is ended — and "idle for 40 minutes" is precisely the shape of a
// leak.
func (s *subAgent) heartbeat() {
	if s.hb == nil {
		return
	}
	s.hb.Run(
		func() bool {
			state, _, _, _ := s.snapshot()
			s.mu.Lock()
			closed := s.closed // its parent closed (closeAgents): nobody to remind
			s.mu.Unlock()
			return state == agentDismissed || closed
		},
		func(quiet time.Duration) {
			state, status, _, _ := s.snapshot()
			what := "is still running"
			switch {
			case state == agentIdle:
				what = "has been idle"
			case state == agentStopped:
				return // a stopped child is not doing anything and said so once
			}
			line := fmt.Sprintf("agent #%d %s, quiet for %s — task: %s",
				s.num, what, roundDur(quiet), oneLine(s.prompt, 120))
			if status != "" {
				line += "\nlast status: " + status
			}
			if a := s.lastAction(); a != "" && s.step == "" {
				line += "\nlast action: " + a
			}
			switch {
			case s.step != "":
				// the dun CLI, by step (agents.go). Its last action and status
				// say what quiet means here: a long test, or nothing.
				line = fmt.Sprintf("step %s: child %d %s, quiet for %s.", s.step, s.num, what, roundDur(quiet))
				if a := s.lastAction(); a != "" {
					line += " Its last action: " + a + "."
				} else {
					line += " It has made no tool call yet."
				}
				if status != "" {
					line += " Its last status: " + oneLine(status, 160) + "."
				}
				line += fmt.Sprintf(" dunctl msg %s \"what are you doing?\" asks it; dunctl agent stop %s ends it.", s.address(), s.step)
			case state == agentIdle:
				line += fmt.Sprintf("\nIt is holding its context open. Give it work with "+
					"dunctl msg %s \"…\" or end it with dunctl agent stop --child %d.", s.address(), s.num)
			default:
				// Check if the child is possibly wedged: it is agentRunning but
				// has not shown any internal activity (tool call, chat round) for
				// longer than the heartbeat interval. A child blocked in Go
				// (compaction that never returns, a channel read with no writer)
				// will stop updating lastActivity while remaining agentRunning.
				s.mu.Lock()
				inactive := time.Since(s.lastActivity)
				s.mu.Unlock()
				if inactive > quiet {
					line += fmt.Sprintf("\nIt has not made progress for %s and may be wedged. "+
						"dunctl msg %s \"what are you doing?\" asks it; dunctl agent stop --child %d ends it.",
						roundDur(inactive), s.address(), s.num)
				} else {
					line += "\nNothing is necessarily wrong; this is so a wedged agent does not " +
						"look like a working one."
				}
			}
			// Not s.notify: the reminder must not reset the silence it is
			// reporting on. It is an aside, and buys a turn only by escalating:
			// a RUNNING child's, undelivered after asideEscalate, wakes the
			// parent, at most maxHeartbeatEscalations times for this child.
			// An idle child's never does: it is waiting for the parent, not
			// wedged, and a child that asked something is idle, its question
			// the report that already woke the parent (USER 2026-11-18).
			s.parent.notifyQuietlyWith(line, s.parent.heartbeatOpts(fmt.Sprintf("agent:%d:quiet", s.num),
				&s.escalations, state == agentRunning))
		},
	)
}

func (s *subAgent) stop() {
	s.mu.Lock()
	c := s.cancel
	s.mu.Unlock()
	if c != nil {
		c()
	}
}

// startRunLocked is the ONE place a run's clock starts. Caller holds mu.
//
// It exists because tell() used to restart a child without clearing `ended`,
// and snapshot measures to `ended` whenever it is set — so every later report
// gave the duration of the child's FIRST task. Measured live: three polls
// minutes apart all answered "RUNNING after 2m1s".
func (s *subAgent) startRunLocked() {
	if s.h != nil {
		// From now a tell is queued for the run (turngate.go), as a message
		// is for the session's running turn.
		s.h.Gate().Begin()
	}
	s.state = agentRunning
	s.stopWhy = ""
	s.idleOpenStopLocked()
	s.started, s.ended = time.Now(), time.Time{}
	s.lastActivity = time.Now()
	s.done = make(chan struct{})
}

// noteTool records a tool call: a sign of life, and what it was, for the
// quiet reminder (Carl 2026-12-15, i_1m9y3znfjasz3m2se7fcck: a quiet
// child's reminder said only that it was quiet).
func (s *subAgent) noteTool(tool string, args map[string]any) {
	s.mu.Lock()
	s.lastActivity = time.Now()
	s.lastTool, s.lastToolAt = toolWords(tool, args), s.lastActivity
	s.mu.Unlock()
}

// toolWords is a tool call in a few words: its name and the argument that
// says what it does (a command, a path, a query), cut to one line.
func toolWords(tool string, args map[string]any) string {
	for _, k := range []string{"command", "cmd", "path", "file", "pattern", "query", "url", "id"} {
		if v, ok := args[k].(string); ok && strings.TrimSpace(v) != "" {
			return tool + ": " + oneLine(v, 100)
		}
	}
	return tool
}

// lastAction is the child's last tool call and how long ago, "" for none.
func (s *subAgent) lastAction() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lastTool == "" {
		return ""
	}
	return fmt.Sprintf("%s, %s ago", s.lastTool, roundDur(time.Since(s.lastToolAt)))
}

// noteActivity records that the child showed a sign of life inside its harness.
// Called from OnToolCall and noteUsage callbacks so the heartbeat can distinguish
// "working" from "wedged" — a child blocked in Go stops updating this.
func (s *subAgent) noteActivity() {
	s.mu.Lock()
	s.lastActivity = time.Now()
	s.mu.Unlock()
}

// settle ends the current run.
func (s *subAgent) settle(state agentState) { s.settleThen(state, nil) }

// settleReporting ends the run and reports it to the parent BEFORE a waiter
// is released: closed first, a waiter (jobs wait, a test) could look for the
// report before it was queued (flaky 1 in 10–20; the same order as the bg
// job's doneCh, 2755d6f).
func (s *subAgent) settleReporting(state agentState) {
	s.settleThen(state, func() {
		if s.hb != nil {
			s.hb.Spoke()
		}
		// A discussion (discuss.go) talks with the person: its parent hears
		// only its report once the person answered the item, then it ends.
		if step, end := s.discussState(); step != "" {
			if !end && itemOf(step) != "" {
				s.noteItemChange(step) // its owner hears of a new version (discussitem.go)
			}
			if end && s.discussEnding() {
				if reportsToParent(step) { // a your ask's and a review's report to nobody (discussyours.go, discussreview.go)
					s.parent.notifyChildEnded(s.num, s.discussReport(step))
				}
				s.dismissDiscussion(s.waitCh()) // after this run's done is closed below
			}
			return
		}
		if s.step != "" {
			s.childDone(s.step) // recorded, joined under conduct, then the report (conduct.go)
			if state == agentIdle {
				s.idleOpenArm() // its step still open later: nudge, then the parent (childmon.go)
			}
			return
		}
		s.parent.notifyChildEnded(s.num, s.report())
	})
}

func (s *subAgent) settleThen(state agentState, before func()) {
	s.mu.Lock()
	s.state = state
	if s.ended.IsZero() {
		s.ended = time.Now()
	}
	switch {
	case s.stopWhy != "": // set by who stopped it (quit, budgetCheck)
	case state == agentDismissed:
		s.stopWhy = StopStopped
	case state == agentIdle && strings.HasPrefix(s.final, "FAILED"):
		s.stopWhy = StopFailed
	case state == agentIdle:
		s.stopWhy = StopDone
	}
	closed, final := s.closed, s.final
	s.mu.Unlock()
	if !closed && s.parent != nil { // the turn ledger (ledger.go)
		outcome := "done"
		switch {
		case state == agentDismissed:
			outcome = "dismissed"
		case strings.HasPrefix(final, "FAILED"):
			outcome = "failed"
		}
		s.parent.ledgerAgent(s.num, headLine(s.prompt, 80), "finished", outcome)
	}
	// Saved before the run is over to a waiter: one that resumes the
	// session right after reads the state this run ended in.
	s.saveState()
	if before != nil {
		before()
	}
	s.mu.Lock()
	if s.done != nil {
		select {
		case <-s.done:
		default:
			close(s.done)
		}
	}
	s.mu.Unlock()
	s.parent.agentsChanged()
	s.parent.spawnDrain() // a slot may be free (agentlimits.go)
}

func (s *subAgent) waitCh() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.done == nil {
		ch := make(chan struct{})
		close(ch)
		return ch
	}
	return s.done
}

// answerLocked is the answer the parent reads: the plan accounts when there
// are any, else final. Callers hold mu.
func (s *subAgent) answerLocked() string {
	if s.account != "" {
		return s.account
	}
	return s.final
}

func (s *subAgent) setFinal(msg string) {
	s.mu.Lock()
	s.final = msg
	s.mu.Unlock()
	s.parent.agentsChanged()
}

// snapshot reads the child's whole state under one lock. `since` is the
// duration of THIS run: to `ended` when it has one, to now while it runs.
func (s *subAgent) snapshot() (state agentState, status, final string, since time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.started.IsZero() {
		return s.state, s.status, s.answerLocked(), 0
	}
	if !s.ended.IsZero() {
		return s.state, s.status, s.answerLocked(), s.ended.Sub(s.started)
	}
	return s.state, s.status, s.answerLocked(), time.Since(s.started)
}

// line is the child as one row in a list.
func (s *subAgent) line() string {
	state, status, _, since := s.snapshot()
	out := fmt.Sprintf("#%d %s", s.num, state)
	if since > 0 {
		out += " for " + roundDur(since).String()
	}
	if n := s.spent(); n > 0 {
		out += " · " + tokenCount(n)
	}
	if c := s.ctxLine(); c != "" {
		out += " · " + c
	}
	if status != "" {
		out += " — " + status
	}
	return out
}

// ctxLine is how full the child's context is: the last prompt it built,
// against its window ("ctx 12.3k of 131.1k tokens"), so the parent can tell a
// child near its limit (USER 2026-10-28: "when it's an agent, we give ctx
// length info"). "" before its first request.
func (s *subAgent) ctxLine() string {
	s.mu.Lock()
	h := s.h
	s.mu.Unlock()
	if h == nil {
		return ""
	}
	used, win := h.meter.LastPromptTokens(), h.windowTokens()
	if used <= 0 {
		return ""
	}
	if win <= 0 {
		return "ctx " + tokenCount(used)
	}
	return fmt.Sprintf("ctx %s of %s (%d%%)", strings.TrimSuffix(tokenCount(used), " tokens"), tokenCount(win), 100*used/win)
}

// report is what the parent's model reads when a child goes idle, and what
// agent({id:N}) answers with. It leads with the ANSWER, because that is the
// only reason the child was spawned.
func (s *subAgent) report() string {
	state, status, final, since := s.snapshot()
	var b strings.Builder
	fmt.Fprintf(&b, "agent #%d is %s after %s (%s)", s.num, state, roundDur(since), tokenCount(s.spent()))
	if w := s.where(); w != "" {
		fmt.Fprintf(&b, " on %s", w)
	}
	if c := s.ctxLine(); c != "" {
		b.WriteString("\n" + c)
	}
	b.WriteString("\ntask: " + oneLine(s.prompt, 200))
	if status != "" {
		b.WriteString("\nstatus: " + status)
	}
	if final != "" {
		b.WriteString("\nanswer: " + final)
	} else if state == agentIdle {
		b.WriteString("\nanswer: (none: it ended without closing a plan node or replying — plan_show has the node, or ask it with agent({id:" +
			strconv.Itoa(s.num) + ", tell:\"…\"}))")
	}
	b.WriteString(s.iso.status())
	b.WriteString(s.jobsLeftNote(fmt.Sprintf("agent({id:%d, tell:\"…\"}) can have it kill them; dismiss:true kills them.", s.num)))
	b.WriteString("\nIt is still resident and keeps its context. agent({id:" + strconv.Itoa(s.num) +
		", tell:\"…\"}) is its next message: your answer, if it asked you something, or more work. " +
		"dismiss:true ends it.")
	return b.String()
}

func (s *subAgent) spent() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.tokens
}

// setTokens records the child's cumulative spend. ASSIGNED, not added: agentkit
// reports Usage.Total as a running total, so `+=` double-counted every earlier
// turn each time a run finished.
func (s *subAgent) setTokens(n int) {
	s.mu.Lock()
	changed := n != s.tokens
	s.tokens = n
	s.mu.Unlock()
	if changed {
		s.parent.agentsChanged()
	}
}

// noteSpend folds one of the child's rounds into its cost and context,
// from the root's noteRound. Cost is added only in the first currency
// its rounds reported; context is the latest prompt's tokens.
func (s *subAgent) noteSpend(u llm.Usage) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if u.PromptTokens > 0 {
		s.context = u.PromptTokens
	}
	if !u.Cost.Reported {
		return
	}
	if s.currency != "" && u.Cost.Currency != "" && u.Cost.Currency != s.currency {
		return // a different currency does not join the first one's total
	}
	if s.currency == "" {
		s.currency = u.Cost.Currency
	}
	s.cost += u.Cost.Amount
}

// spendAndContext is the child's accumulated cost, its currency and its
// last round's prompt tokens.
func (s *subAgent) spendAndContext() (cost float64, currency string, context int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cost, s.currency, s.context
}

func tokenCount(n int) string {
	if n < 1000 {
		return fmt.Sprintf("%d tokens", n)
	}
	return fmt.Sprintf("%.1fk tokens", float64(n)/1000)
}

// transcript is where this child's conversation lives on disk.
func (s *subAgent) transcript() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.h != nil {
		return s.h.cfg.SessionFile
	}
	// A stopped child has no harness but still has its transcript, which is the
	// part worth pointing at.
	return s.restore
}

// childSessionFile puts a child's transcript beside its parent's, so the path
// in the report is real and the child is inspectable after the fact. An
// in-memory parent gets in-memory children rather than a surprise file.
func childSessionFile(parent string, num int) string {
	if parent == "" {
		return ""
	}
	return fmt.Sprintf("%s.sub%d.jsonl", strings.TrimSuffix(parent, ".jsonl"), num)
}

// where is what the child runs on: its model, its provider when that is not
// the session's, and its effort when it was given one; led by its tier when
// a tier picked the model ("low: m (gw)").
func (s *subAgent) where() string {
	w := s.model
	if s.tier != "" {
		w = s.tier + ": " + w
	}
	if s.provider != "" {
		w += " (" + s.provider + ")"
	}
	if s.effort != "" {
		if w != "" {
			w += ", "
		}
		w += "effort " + s.effort
	}
	return w
}

// tierName is the tier that picked the child's model, "" when none did.
func (s *subAgent) tierName() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.tier
}

// ChildClient is what Config.ClientFor builds: the runner, and the endpoint
// it talks to, so the child learns its own model's context window and not
// its parent's.
type ChildClient struct {
	Runner   agent.LLMRunner
	Endpoint Endpoint
}

// childConfig derives a child's Config from its parent's.
//
// Everything cheap is inherited and everything expensive is dropped: the
// parent's worktree (so no new tree and no new servers), its exec backend, its
// tool servers. ask_user is NOT inherited — interrupting the human is the root's.
func childConfig(parent *Harness, num int, cc childRun, iso isolation) Config {
	cfg := parent.cfg
	// The exception to inheriting the exec backend: a child gets its OWN shell
	// on the same directory. The persistent shell is shared by POINTER, so
	// without this a child's `export` would be visible to its parent and to
	// every sibling — and every agent's commands would queue behind each other
	// in one shell. Per-agent environment is the whole reason the shell
	// persists at all.
	if hs, ok := cfg.Exec.(*HostShell); ok {
		cfg.Exec = &HostShell{Dir: hs.Dir}
	}
	cfg.Parent = parent
	cfg.AgentID = num
	cfg.Deadline, cfg.DeadlineStart = deadlineForChild(parent) // deadline.go
	// Its spawn's time budget, when sooner (dunctl agent run --budget time).
	if cc.step != nil && cc.step.wall > 0 {
		now := parent.deadlineNow()
		if at := now.Add(cc.step.wall); cfg.Deadline.IsZero() || at.Before(cfg.Deadline) {
			cfg.Deadline, cfg.DeadlineStart = at, now
		}
	}
	cfg.Client = cc.client
	cfg.ChildModel = cc.model
	cfg.Effort = cc.effort
	// The child's data policy: its client's, never looser than its
	// parent's (datapolicy.go).
	cfg.DataPolicy = datapolicy.Stricter(parent.cfg.DataPolicy, cc.data)
	// Its sandbox: never looser than its parent's (sandbox.go).
	cfg.Sandbox = sandbox.Stricter(parent.cfg.Sandbox, cc.box)
	if cc.provider != "" {
		// A child on another provider: its grandchildren default to it too,
		// and it reports its own endpoint and provider.
		cfg.ChildProvider, cfg.Provider = cc.provider, cc.provider
	}
	if cc.endpoint != (Endpoint{}) {
		cfg.Endpoint = cc.endpoint
	}
	cfg.SessionFile = childSessionFile(parent.cfg.SessionFile, num)
	cfg.Servers = parent.specs // shared manager; nothing is spawned from these
	cfg.Ask = nil
	cfg.Peers = nil // other sessions talk to the root, not to its children
	cfg.Loops = nil // and a loop fires into the root
	// A child's tokens, retries and compactions are its own business. Forwarding
	// them to the parent's UI would interleave N children's streams into one
	// conversation, which is the context re-merge the split exists to prevent.
	cfg.OnToken = nil
	cfg.OnReasoning = nil
	cfg.OnRequest = nil
	cfg.OnRound = nil
	cfg.OnToolCall = nil
	cfg.OnToolStart = nil
	cfg.OnToolEnd = nil
	cfg.OnNotify = nil
	cfg.OnMetaNote = nil
	cfg.OnDelivered = nil
	cfg.OnDocs = nil
	cfg.OnCompaction = nil
	cfg.OnCompacting = nil
	cfg.OnAgents = nil
	cfg.OnAgentEntry = nil
	cfg.OnJobs = nil // Wire gives its own session's; hook chains the parent's
	// Its plan is its own (childPlan), emitted on its own session when
	// asked; the parent's OnPlan would send the parent's plan, parent-tagged.
	cfg.OnPlan, cfg.OnPlanNote, cfg.OnPlanStep, cfg.OnPlanAdvance = nil, nil, nil, nil
	cfg.OnAgentJobs = nil
	// The parent's worn skills are its own; a child wears what its run
	// names (dunctl agent run --skill), and its parent says so.
	cfg.WearSkills, cfg.OnSkillNote = nil, nil
	// A hosted child is a session (childid.go): its own callbacks, by its
	// id <parent>.<n>, carry its turns to its clients. One level: it hosts
	// nothing.
	host := cfg.Host
	cfg.Host = nil
	if host != nil {
		if pid := parent.SessionID(); pid != "" {
			host.Wire(proto.ChildSession(pid, num), &cfg)
		}
	}
	if cc.step != nil {
		stepChildConfig(&cfg, *cc.step)
	}
	iso.apply(&cfg) // after the shell: an isolated child's exec is on its own tree
	return cfg
}

// childRun is what a child runs on, as clientFor resolved it.
type childRun struct {
	client          agent.LLMRunner
	provider, model string
	effort          string   // "": the saved /effort level
	endpoint        Endpoint // zero: the parent's
	// fellBack is why the model asked for is not the one this runs on
	// (clientFor fell back to the parent's client); "" when it is.
	fellBack string
	// step is a step spawn's step and rules (agents.go); nil otherwise.
	step *stepSpawn
	// data is the data policy the client carries (datapolicy.go).
	data llm.DataPolicy
	// own: client is the session's own (the parent's), so the child runs
	// on the person's pick and no move is asked about (modelgate.go).
	own bool
	// box is its sandbox: the parent's or stricter (sandbox.go).
	box sandbox.Stamp
}

// stepOf is the plan step a run works, "" for none.
func stepOf(r childRun) string {
	if r.step == nil {
		return ""
	}
	return r.step.step
}

// name is the model a child runs on, in words.
func (r childRun) name() string {
	if r.model == "" {
		return "the session's model"
	}
	return r.model
}

// clientFor resolves the runner for a named model, falling back to the parent's
// own. The names are returned too, so the report can say what it actually ran
// on rather than what was asked for. A model on another provider has no
// fallback: an error is the spawn's.
func (h *Harness) clientFor(provider, model string) (childRun, error) {
	return h.clientForUnder(provider, model, h.cfg.DataPolicy)
}

// clientForUnder is clientFor under data policy p (datapolicy.go). Under
// a policy stricter than h's the parent's client is no fallback: it would
// loosen the child's policy. A provider that cannot honour p is refused.
func (h *Harness) clientForUnder(provider, model string, p llm.DataPolicy) (childRun, error) {
	parent := childRun{client: h.cfg.Client, model: h.cfg.ChildModel, data: h.cfg.DataPolicy, own: true}
	stricter := p != h.cfg.DataPolicy
	if provider == "" {
		// The session's own client: the person's pick, under the policy
		// they confirmed it with.
		if model == "" && !stricter {
			return parent, nil
		}
		if !h.honours("", orStr(model, orStr(h.cfg.ChildModel, h.cfg.Endpoint.Model)), p) {
			return childRun{}, &datapolicy.Error{Policy: p, Model: orStr(model, orStr(h.cfg.ChildModel, h.cfg.Endpoint.Model))}
		}
		if model == "" {
			model = orStr(h.cfg.ChildModel, h.cfg.Endpoint.Model)
		}
		if !h.canBuildClients() {
			if stricter {
				return childRun{}, &datapolicy.Error{Policy: p, Model: model}
			}
			parent.fellBack = "this session builds no client for another model"
			return parent, nil
		}
		c, err := h.buildClientUnder("", model, p)
		if stricter || datapolicy.IsRefusal(err) {
			if err != nil {
				return childRun{}, err
			}
			if c.Runner == nil {
				return childRun{}, fmt.Errorf("no client for %s", model)
			}
			return childRun{client: c.Runner, model: model, endpoint: c.Endpoint, data: p}, nil
		}
		if err != nil || c.Runner == nil {
			parent.fellBack = "no client for " + model
			if err != nil {
				parent.fellBack = err.Error()
			}
			return parent, nil
		}
		return childRun{client: c.Runner, model: model, endpoint: c.Endpoint, data: p}, nil
	}
	if model == "" {
		return childRun{}, fmt.Errorf("provider %q needs a model: name one of its models", provider)
	}
	if !h.canBuildClients() {
		return childRun{}, fmt.Errorf("this session cannot run a child on another provider")
	}
	c, err := h.buildClientUnder(provider, model, p)
	if err != nil {
		return childRun{}, err
	}
	if c.Runner == nil {
		return childRun{}, fmt.Errorf("provider %q: no client for %s", provider, model)
	}
	return childRun{client: c.Runner, provider: provider, model: model, endpoint: c.Endpoint, data: p}, nil
}

// spawnAgentFor starts a child and registers it. The child is RUNNING when
// this returns; the caller decides whether to wait for it. The only way here
// is agentStart, under spawnGated (agentlimits.go).
// dir is where it works ("" is h's workspace; subisolation.go).
func (h *Harness) spawnAgentFor(ctx context.Context, prompt, tier, provider, model, effort, mode, dir string) (*subAgent, error) {
	// One level, on every path (agentlimits.go): not only because a child's
	// tool set has no agent tool.
	if h.parent != nil {
		return nil, errors.New(depthRefusal())
	}
	// The held bound too (agentlimits.go): the gate is the only way in
	// today (agentStart), and a new path must not hold children without
	// bound.
	if err := h.residentCheck(); err != nil {
		return nil, err
	}
	// The role (roles.go): child:<tier>, its model and effort by one
	// precedence; a model given overrides the tier, a tier with no model is
	// the child default.
	tier = canonTier(tier)
	if tier != "" && !isTierName(tier) {
		return nil, fmt.Errorf("tier %q: want %s", tier, strings.Join(TierNames, ", "))
	}
	// The effort is the scale (effortscale.go): its integer names the tier
	// when the call names none, its decimal the level on the model the
	// child gets, set below; a bare integer leaves the tier's default.
	scaleFrac := -1
	if effort != "" {
		if err := checkScale(effort); err != nil {
			return nil, err
		}
		t, frac, _ := parseScale(effort)
		if tier == "" {
			tier = t
		}
		scaleFrac, effort = frac, ""
	}
	spawnPhase(ctx, "choosing its model")
	rr := h.resolver(ctx)
	rr.ModelOf = nil // clamped below, to the model the child gets
	arg := RoleArg{Provider: provider, Model: model, Effort: effort}
	role := rr.Resolve(ChildRole(tier), arg)
	tierName := strings.TrimPrefix(role.Role, "child:")
	// A level from the layers below the call (--child-effort, facets.child,
	// a tier) that is no level is refused, not dropped: cmd/dun warned at
	// start, and a typo must not quietly mean the saved level.
	checkEffort := func(c RoleChoice) error {
		if w := c.Effort.Wanted; w != "" {
			if _, dec := dunconfig.TierEffortFrac(w); dec {
				return nil // a tier's decimal, on its model below
			}
			if _, ok := NormalizeEffort(w); !ok {
				return fmt.Errorf("effort %q (%s): want %s", w, c.EffortSource, EffortChoices)
			}
		}
		return nil
	}
	if err := checkEffort(role); err != nil {
		return nil, err
	}
	// A tier that cannot be served (its provider not logged in, no client
	// for its model, a model the role model knows takes no tool calls) is the
	// child default for this spawn, said in the result (note): one bad tier
	// must not stop every spawn.
	note := role.Note
	// Zero retention (datapolicy.go), for the tier and for the child
	// default alike: neither loosens it.
	policy := h.cfg.DataPolicy
	var run childRun
	var err error
	// noZDR: the model's provider cannot honour zero retention and its
	// client was built without it, which the person must approve below
	// (modelgate.go). Only when they can be asked, or did for the session:
	// else the refusal stands, and a tier falls to the child default as
	// before.
	noZDR := false
	build := func(provider, model string) (childRun, error) {
		noZDR = false
		r, err := h.clientForUnder(provider, model, policy)
		var dp *datapolicy.Error
		if errors.As(err, &dp) && h.moveAllowedOrAskable("zdr", provider, orStr(model, orStr(h.cfg.ChildModel, h.cfg.Endpoint.Model))) {
			if r2, err2 := h.clientForUnder(provider, model, llm.DataPolicyUnset); err2 == nil {
				noZDR = true
				return r2, nil
			}
		}
		return r, err
	}
	if note == "" {
		run, err = build(role.Provider, role.Model)
		switch {
		case err != nil && role.Tier == "":
			return nil, err
		case err != nil:
			note = "tier " + role.Tier + " unavailable: " + err.Error()
		case role.Tier != "" && run.fellBack == "":
			if p := h.runRoleModel(run); p.NoTools() {
				note = "tier " + role.Tier + " unavailable: " + run.name() + " takes no tool calls (" + CapToolsSupported + "=false)"
			}
		}
	}
	if note != "" {
		role = rr.ChildDefault(tierName, RoleArg{Effort: effort})
		if err := checkEffort(role); err != nil {
			return nil, err
		}
		if run, err = build(role.Provider, role.Model); err != nil {
			return nil, fmt.Errorf("%s; the child default: %w", note, err)
		}
	}
	// A move to a costlier model, or one without zero retention, waits on
	// the person (modelgate.go); the session's own client is no move.
	if !run.own {
		what := "a sub-agent"
		if ls, ok := ctx.Value(spawnKey{}).(stepSpawn); ok && ls.step != "" {
			what += " for step " + ls.step
		}
		spawnPhase(ctx, "waiting for the person to approve its model ("+run.name()+")")
		if err := h.approveMove(ctx, moveReq{who: "The main agent", what: what, why: note,
			provider: run.provider, model: run.model, noZDR: noZDR}); err != nil {
			return nil, err
		}
	}
	tier = role.Tier
	if run.fellBack != "" {
		what := role.Model
		if tier != "" {
			what = "tier " + tier
		}
		if note != "" {
			note += "; then "
		}
		note += what + " unavailable: " + run.fellBack
		tier = ""
	}
	switch {
	case run.fellBack != "":
		note += "; ran on this session's model" // the parent's own client
	case note != "":
		note += "; ran on " + run.name()
	}
	// The effort, clamped to the model the child runs on (a tier's own, not
	// the session's). Unset: the child loads the saved /effort level, as
	// before roles; shown clamped to its model.
	prof := h.runRoleModel(run)
	if scaleFrac >= 0 {
		role.Effort.Wanted, role.EffortSource = scaleLevel(prof, scaleFrac), srcCall
	}
	role.Effort.Wanted = tierLevel(prof, role.Effort.Wanted)
	eff := efforts.Clamp(prof, role.Effort.Wanted)
	if role.Effort.Wanted == "" {
		eff = efforts.Clamp(prof, rr.mainLevel(prof, LoadEffort()))
	} else {
		run.effort = eff.Effective
	}
	if ls, ok := ctx.Value(spawnKey{}).(stepSpawn); ok {
		run.step = &ls
	}
	// Its sandbox: the session's, or a stricter one the call
	// names (sandbox.go); a looser one is refused here.
	asked := ""
	if run.step != nil {
		asked = run.step.sandbox
	}
	box, err := childBox(h.cfg.Sandbox, asked)
	if err != nil {
		return nil, err
	}
	run.box = box
	spawnPhase(ctx, "making its tree")
	iso, err := h.newIsolation(mode, dir)
	if err != nil {
		return nil, err
	}
	h.agMu.Lock()
	h.agSeq++
	num := h.agSeq
	if h.agents == nil {
		h.agents = map[int]*subAgent{}
	}
	h.agMu.Unlock()

	var noted chan struct{}
	if run.step != nil {
		noted = run.step.noted
	}
	budget := 0.0
	if run.step != nil {
		budget = run.step.budget
	}
	discuss, _ := ctx.Value(discussKey{}).(string)
	sa := &subAgent{budget: budget, step: stepOf(run), discuss: discuss, briefSys: discuss != "", noted: noted, num: num, prompt: prompt, tier: tier, note: note, model: run.model, provider: run.provider, effort: run.effort, data: run.data, effective: eff.Effective, effortWhy: eff.Reason, parent: h, conv: h.ConversationID(), hb: heartbeat.New(h.agentHeartbeat()), iso: iso}

	// Start on a background context: a child outlives the TURN that spawned it
	// (that is the whole point of an async spawn), so tying it to the caller's
	// context would kill it the moment the parent's turn ended.
	runCtx, cancel := context.WithCancel(context.Background())
	spawnPhase(ctx, fmt.Sprintf("starting its session (child %d)", num))
	h.startHook(ctx)
	if err := startGivenUp(ctx); err != nil {
		cancel()
		iso.release()
		return nil, err
	}
	ccfg := childConfig(h, num, run, iso)
	if sa.briefSys {
		ccfg.Brief = prompt
	}
	child, err := Start(runCtx, ccfg)
	if err != nil {
		cancel()
		iso.release()
		return nil, err
	}
	saveIsolation(ccfg.SessionFile, iso)
	// self is how the child's own callbacks reach its record here — noteUsage
	// reads it after every chat round. Written before any turn can run.
	child.self = sa

	// OnToolCall is the liveness probe: every tool call proves the child is
	// not wedged. It does NOT forward to the parent's UI — it only updates
	// sa.lastActivity, which the heartbeat checks.
	child.cfg.OnToolCall = func(tool string, args map[string]any, _ string) {
		sa.noteTool(tool, args)
	}

	sa.mu.Lock()
	sa.h = child
	sa.cancel = cancel
	sa.startRunLocked()
	sa.mu.Unlock()

	h.agMu.Lock()
	h.agents[num] = sa
	h.agMu.Unlock()
	sa.hook(child)
	sa.saveState()
	h.agentsChanged()

	h.ledgerAgent(num, headLine(prompt, 80), "started", "") // the turn ledger (ledger.go)
	first := prompt
	if sa.briefSys {
		// A discussion's brief is its system prompt's; its session shows
		// it folded, before its first message (discuss.go).
		first = discussKickoff
		if say, _ := ctx.Value(discussSayKey{}).(string); say != "" {
			first = say // the person's first message: no kickoff turn (discuss.go)
		}
		if id := sa.hostedID(); id != "" {
			h.cfg.Host.Brief(id, prompt)
		}
	}
	sa.runs.Go(func() { sa.run(runCtx, first+iso.brief()+rulesNotice(child)) })
	go sa.heartbeat()
	// Its start may have been given up meanwhile (its deadline, agent
	// stop): nobody waits for it then, and it is dismissed.
	if !startAdopt(ctx, sa) {
		sa.quit()
		return nil, startGivenUp(ctx)
	}
	return sa, nil
}

// run works one task and settles. A child going idle is NEWS — it is the answer
// the parent is waiting for — so it goes onto the lift path and drives a turn.
func (s *subAgent) run(ctx context.Context, prompt string) {
	s.mu.Lock()
	h := s.h
	s.mu.Unlock()
	// A child whose harness failed to start would otherwise panic the whole
	// process from its own goroutine. Fail this one agent instead.
	if h == nil {
		s.setFinal("agent #" + strconv.Itoa(s.num) + " has no harness — it did not start")
		s.settle(agentIdle)
		return
	}

	res, err := s.work(ctx, h, UserInput{Text: prompt})
	switch {
	case ctx.Err() != nil:
		s.settle(agentDismissed)
		return
	case err != nil:
		s.setFinal("FAILED: " + err.Error())
	default:
		// A child that answered in prose, without a plan_close account, still
		// answered. Silence is distinguished from failure; an unreported answer
		// is not.
		s.setReply(res.Reply)
		s.checkBeforeDone(ctx, h)
		if reply := strings.TrimSpace(s.replyText()); reply != "" && s.finalIsEmpty() {
			s.setFinal(oneLine(reply, 2000))
		}
	}
	s.settleReporting(agentIdle)
}

// doneRetries is how many times a step child is sent back to its step by
// its own failing done-when check before its report goes anyway.
const doneRetries = 2

// checkBeforeDone runs a step child's done-when check before its report
// goes to the parent, and on a failure sends the child back to the step
// with the check's output, up to doneRetries times; the report then goes
// with the failure in it. A child reported done while its check failed
// (a package that did not exist), and another ended mid-write
// (Carl 2026-12-15, i_1m9y3zg98ayyyngwwbqx6k). Only in the parent's tree:
// a worktree's or docker's check is the join's, after the merge. Not for a
// child that asked something this run (its report is the question), nor a
// step with no command in done when.
func (s *subAgent) checkBeforeDone(ctx context.Context, h *Harness) {
	if s.step == "" || (s.iso.Mode != "" && s.iso.Mode != IsoNone) {
		return
	}
	r := s.parent.root()
	timeout := checkTimeoutDefault()
	s.mu.Lock()
	s.sentBack = 0
	s.mu.Unlock()
	for try := 0; ; try++ {
		s.mu.Lock()
		asked := !s.askedAt.IsZero() && !s.askedAt.Before(s.started)
		s.mu.Unlock()
		n := r.currentPlan().Get(s.step)
		if asked || ctx.Err() != nil || n == nil || planfile.CheckCommand(n.DoneWhen) == "" {
			return
		}
		c := r.runDoneCheck(ctx, n, timeout)
		if c.Problem == "" || ctx.Err() != nil {
			return
		}
		out := ""
		if c.Output != "" {
			out = "\n" + c.Output
		}
		if try == doneRetries {
			s.setReply(strings.TrimSpace(s.replyText()) + fmt.Sprintf("\n\n[dun] Step %s's done-when check still fails after %d tries: %s.%s", s.step, doneRetries, c.Problem, out))
			return
		}
		prompt := fmt.Sprintf("[dun] Before your report goes to your parent, dun ran step %s's done-when check: %s.%s\n\n"+
			"The step is not done. Fix what the check says and finish again; if it cannot pass, say why in your report.", s.step, c.Problem, out)
		s.mu.Lock()
		s.sentBack++
		s.mu.Unlock()
		res, err := s.work(ctx, h, UserInput{Text: prompt})
		if err != nil {
			if ctx.Err() == nil {
				s.setFinal("FAILED: " + err.Error())
			}
			return
		}
		s.setReply(res.Reply)
	}
}

// autoContinues bounds the turns one run takes for news nobody typed (a
// job's finish, a plan change told to it): a run never loops on its own
// news (2df72e1). A child has no automatic-turn budget (autoturn.go: asks
// are off for it), so this is its guard. A message from the person or the
// parent is never counted: it always gets its turn.
const autoContinues = 8

// work is one run of the child, driven as the engine's loop drives the
// main session (cmd/dun/engine.go): first's turn, then a turn for each
// message with images held meanwhile, then a turn for what is queued (a
// message from its last round, which no tool result carried), then — once
// a run — a reminder of the plan nodes it still owes a publish for. After a
// failed turn, a message that came in since that turn began is delivered
// and starts a turn, as the session's queued message does after an error.
// The run ends only through the gate (TurnGate.Settle), so a message is
// never left between its last look and its settle: it is either taken here
// or starts the next run (tell).
func (s *subAgent) work(ctx context.Context, h *Harness, first UserInput) (agent.TurnResult, error) {
	g := h.Gate()
	defer g.End() // on every way out: a tell after it starts the next run
	mark := g.News()
	res, err := s.ask(ctx, h, first)
	autos, reminded := 0, false
	// queued says whether what is queued gets a turn now.
	queued := func(news uint64) bool {
		if h.Pending() == 0 {
			return false
		}
		if err != nil { // only what came in since the failed turn began
			return news != mark
		}
		return h.wakeQueued() || autos < autoContinues
	}
	keep := func(next agent.TurnResult, nerr error) {
		if err = nerr; err == nil && strings.TrimSpace(next.Reply) != "" {
			res = next
		}
	}
	for ctx.Err() == nil {
		if m, ok := g.TakeHeld(); ok {
			mark = g.News()
			keep(s.ask(ctx, h, m))
			continue
		}
		if queued(g.News()) {
			if !h.wakeQueued() {
				autos++
			}
			mark = g.News()
			keep(s.cont(ctx, h))
			continue
		}
		if owed := s.owed(); err == nil && len(owed) > 0 && !reminded {
			reminded = true
			var next agent.TurnResult
			if next, err = s.askText(ctx, h, "[control/plan] Before you stop: you have not published plan node(s) "+
				strings.Join(owed, ", ")+". For each, plan_close it done with an account of what you found or made, "+
				"or drop it with why. If one cannot be finished, drop it with why, "+
				"or leave it and say why in your reply."); err == nil && strings.TrimSpace(next.Reply) != "" {
				res.Reply = strings.TrimSpace(res.Reply + "\n\n" + next.Reply) // the answer stays; this adds to it
			}
			continue
		}
		if g.Settle(queued) {
			break
		}
	}
	// A child with running jobs stays resident and runs a turn on its own
	// job completion, as the root driver does (drainStep). These wakes are
	// external news, not self-looping, so they bypass autoContinues. While
	// it waits it is waiting-job, not idle; it settles idle only when every
	// job it runs looks hung or is blocked on stdin, and its report names
	// them (childmon.go). A job's heartbeat that escalates wakes it.
	//
	// The gate stays open while it waits, so a tell is queued for it and
	// wakes it (userWaiting) instead of meeting a run that is neither
	// turning nor settled; it closes only through Settle, as above.
	s.setJobsLeft("")
	for ctx.Err() == nil {
		if m, ok := g.TakeHeld(); ok {
			g.Begin() // a turn runs: a tell is queued for it
			mark = g.News()
			keep(s.ask(ctx, h, m))
			continue
		}
		if h.wakeQueued() {
			g.Begin()
			mark = g.News()
			keep(s.cont(ctx, h))
			continue
		}
		if h.BackgroundRunning() == 0 {
			if g.Settle(queued) {
				break
			}
			if !h.wakeQueued() {
				autos++
			}
			g.Begin()
			mark = g.News()
			keep(s.cont(ctx, h))
			continue
		}
		if hung := h.jobsAllStuck(); hung != "" {
			if g.Settle(func(uint64) bool { return h.wakeQueued() }) {
				s.setJobsLeft(hung)
				break
			}
			continue // a message came in: its turn first
		}
		s.setJobWait(true)
		g.Begin()
		woke := false
		select {
		case <-h.Wake():
			woke = true
		case <-h.userWaiting(): // its turn is the top of the loop
		case <-g.Held():
		case <-ctx.Done():
			continue
		case <-time.After(orDefault(h.cfg.Waits.ChildJobPoll, childJobPoll)):
			continue // look at the jobs again; no turn for nothing
		}
		s.setJobWait(false)
		if !woke {
			continue
		}
		var next agent.TurnResult
		if next, err = s.cont(ctx, h); err == nil && strings.TrimSpace(next.Reply) != "" {
			res = next
		}
	}
	s.setJobWait(false)
	if owed := s.owed(); len(owed) > 0 && err == nil && ctx.Err() == nil {
		res.Reply = strings.TrimSpace(res.Reply + "\n\n(Still owes a publish for plan node(s) " + strings.Join(owed, ", ") + ".)")
	}
	return res, err
}

// ask is one message's turn, with its images as the session takes them
// (AskImages; images.go).
func (s *subAgent) ask(ctx context.Context, h *Harness, m UserInput) (agent.TurnResult, error) {
	return s.hostTurn(m.Text, func() (agent.TurnResult, error) {
		if len(m.Images) > 0 {
			return h.AskImages(ctx, m.Text, m.Images)
		}
		return h.Ask(ctx, m.Text)
	})
}

// askText is a turn on dun's own message text.
func (s *subAgent) askText(ctx context.Context, h *Harness, text string) (agent.TurnResult, error) {
	return s.hostTurn(text, func() (agent.TurnResult, error) { return h.Ask(ctx, text) })
}

// cont is a turn on what is queued for the child (its news, a tell).
func (s *subAgent) cont(ctx context.Context, h *Harness) (agent.TurnResult, error) {
	return s.hostTurn("", func() (agent.TurnResult, error) { return h.Continue(ctx) })
}

// hostTurn runs one turn, said to the child's session when it is hosted
// (Config.Host): its clients see the turn begin and end, as a session's.
func (s *subAgent) hostTurn(text string, turn func() (agent.TurnResult, error)) (agent.TurnResult, error) {
	id := s.hostedID()
	if id == "" {
		return turn()
	}
	host := s.parent.cfg.Host
	host.TurnBegan(id, text)
	h := s.harness()
	if h != nil {
		h.BeginTurnStats()
	}
	beforeCost, beforeCosted := s.track.snapshotCost()
	res, err := turn()
	afterCost, afterCosted := s.track.snapshotCost()
	host.TurnEnded(id, h, res, err, childSpendDelta(beforeCost, afterCost, beforeCosted, afterCosted))
	return res, err
}

// owed is the ids and titles of the plan nodes this child has not published.
func (s *subAgent) owed() []string {
	if s.parent == nil {
		return nil
	}
	var out []string
	for _, n := range s.parent.planOwed(planOwner(s.num)) {
		out = append(out, fmt.Sprintf("%s (%s)", n.ID, n.Title))
	}
	return out
}

func (s *subAgent) isDismissed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state == agentDismissed
}

func (s *subAgent) finalIsEmpty() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.final == ""
}

// tell is the child's next message: more work, or the answer to the question
// its last turn ended with. Those are one gesture — a question is a reply that
// ends a turn, and the answer starts the next turn with the child's context
// intact — so one argument covers both. Nothing blocks on either side: a
// child never waits inside a tool for its parent (docs/decisions.md,
// "Sub-agents ask by ending their turn").
//
// A child mid-run takes it the way the main session takes a message typed
// mid-turn, through the same gate (turngate.go): text is queued on its
// harness and read at its next round boundary — inside the next tool
// result, or in a turn of its own after its last round (work); a message
// with images is held and starts the turn after the running one. Its one
// report covers it (docs/decisions.md, "Telling a working sub-agent").
func (s *subAgent) tell(msg string) string { return s.tellInput(UserInput{Text: msg}) }

// tellInput is tell for a message with images.
func (s *subAgent) tellInput(in UserInput) string {
	s.mu.Lock()
	h := s.h
	s.idleOpenResetLocked() // a tell from anyone but the monitor ends its idle episode (childmon.go)
	s.mu.Unlock()
	if h != nil {
		var onQueue func()
		if s.parent != nil && s.parent.cfg.Host != nil {
			// Echo a queued tell live on its child's session, before the
			// queue takes it (Offer's onQueue), under the id the queue
			// carries it by. Held (images) and idle tells echo at their
			// turn start, via hostTurn; Offer does not fire onQueue for
			// either, so neither is echoed twice.
			if in.ID == "" {
				in.ID = NewMessageID()
			}
			mid, text, id := in.ID, in.Text, s.hostedID()
			if id != "" {
				onQueue = func() { s.parent.cfg.Host.QueuedEcho(id, mid, text) }
			}
		}
		switch h.Gate().Offer(h, in, onQueue) {
		case OfferQueued:
			return fmt.Sprintf("Queued for agent #%d: it reads it at its next step, and its report covers it.", s.num)
		case OfferHeld:
			return fmt.Sprintf("Queued for agent #%d: its images wait for its current turn to end, and its report covers it.", s.num)
		}
	}
	s.mu.Lock()
	if s.state == agentRunning {
		h, done := s.h, s.done
		s.mu.Unlock()
		if h != nil && h.Gate().Active() {
			return s.tellInput(in) // a run started since the offer: it takes it
		}
		// Between the run's settle at the gate and its settle here: the next
		// run takes it.
		s.mu.Lock()
		waits := s.tellWaits
		s.mu.Unlock()
		if waits != nil {
			waits()
		}
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			return fmt.Sprintf("agent #%d is ending its turn — tell it again in a moment.", s.num)
		}
		return s.tellInput(in)
	}
	if s.h == nil {
		s.mu.Unlock()
		return fmt.Sprintf("agent #%d is stopped. Restart it with agent({id:%d, resume:true}) first.", s.num, s.num)
	}
	// A new task is a new RUN: the clock and the answer both reset, or the next
	// report describes the previous task.
	s.final, s.account = "", ""
	s.startRunLocked() // a tell right behind this one joins the run it starts
	h, ctx := s.h, context.Background()
	if s.cancel != nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithCancel(context.Background())
		s.cancel = cancel
	}
	s.mu.Unlock()
	s.saveState()
	s.parent.agentsChanged()

	s.runs.Go(func() {
		res, err := s.work(ctx, h, in)
		if err != nil {
			s.setFinal("FAILED: " + err.Error())
		} else if s.setReply(res.Reply); strings.TrimSpace(res.Reply) != "" && s.finalIsEmpty() {
			s.setFinal(oneLine(strings.TrimSpace(res.Reply), 2000))
		}
		s.settleReporting(agentIdle)
	})
	return fmt.Sprintf("Told agent #%d. It is working; you will hear when it is done.", s.num)
}

// quit dismisses a child for good. Children are resident until this is called,
// which is what makes a leaked one a choice rather than an accident.
func (s *subAgent) quit() string {
	s.mu.Lock()
	h := s.h
	// The transcript path lives on the HARNESS, so it has to be salvaged before
	// the harness is dropped — and kept, because after dismissal the transcript
	// is the only thing left of this child. Found live: the dismissal notice
	// said "Its transcript is at ." while the file sat there perfectly well.
	if h != nil && s.restore == "" {
		s.restore = h.cfg.SessionFile
	}
	s.h = nil
	s.idleOpenStopLocked()
	if s.stopWhy != StopBudget {
		s.stopWhy = StopStopped // the person's or the parent's decision; budgetCheck sets its own first
	}
	s.mu.Unlock()
	s.stop()
	killed := ""
	if h != nil {
		killed = h.killJobsOnQuit() // a job does not outlive its child (childmon.go)
		h.Close()
	}
	s.settle(agentDismissed)
	if s.parent != nil {
		s.parent.planRelease(s.num)
	}
	rel := s.iso.release() + killed
	if path := s.transcript(); path != "" {
		return fmt.Sprintf("Dismissed agent #%d. Its transcript is at %s.%s", s.num, path, rel)
	}
	return fmt.Sprintf("Dismissed agent #%d.%s", s.num, rel)
}

// oneLine flattens whitespace and clips, so a 30k-line answer cannot become the
// parent's context window by accident.
func oneLine(s string, max int) string {
	return textfmt.ClipRune(textfmt.OneLine(s), max)
}

// restoreAgents registers the children of a RESUMED session. Their processes
// are gone; their transcripts are not. A dismissed child stays dismissed. In
// a session that persists (Config.Persist) the ones that were running or idle
// are restarted from their transcripts and isolation, idle; otherwise, and
// for one that was already stopped, they come back stopped. It returns the
// restarted ones, and which of those were cut off mid-task.
func (h *Harness) restoreAgents() (resumed []*subAgent, cut map[int]bool) {
	base := h.cfg.SessionFile
	if base == "" {
		return nil, nil
	}
	matches, _ := filepath.Glob(strings.TrimSuffix(base, ".jsonl") + ".sub*.jsonl")
	sort.Strings(matches)
	cut = map[int]bool{}
	var wake, carry []*subAgent
	live := false
	h.agMu.Lock()
	if h.agents == nil {
		h.agents = map[int]*subAgent{}
	}
	for _, path := range matches {
		num, ok := subNumFromPath(base, path)
		if !ok || h.agents[num] != nil {
			continue
		}
		rec := loadAgentState(path)
		sa := &subAgent{
			num: num, parent: h, state: agentStopped, restore: path,
			prompt: rec.Prompt, iso: loadIsolation(path), tier: rec.Tier, model: rec.Model, provider: rec.Provider, effort: loadedEffort(rec.Effort), data: llm.DataPolicy(rec.Data),
			callID: rec.CallID, cleared: rec.Cleared, stopWhy: rec.Stop, discuss: rec.Discuss, discussEnd: rec.DiscussEnd, briefSys: rec.SystemBrief,
		}
		if sa.prompt == "" {
			sa.prompt = firstUserEntry(path)
		}
		switch agentState(rec.State) {
		case agentDismissed:
			sa.state = agentDismissed
		case agentRunning, agentIdle:
			switch {
			case h.cfg.Host != nil && agentState(rec.State) == agentRunning && rec.Stop == "":
				// A hosted sub-agent's life follows its session (Carl
				// 2026-12-17): one its parent's end cut (a restart, a
				// crash, a resume) restarts with it, and goes on with its
				// task. Done, failed, stopped and budget-stopped stay.
				wake = append(wake, sa)
				cut[num] = true
				carry = append(carry, sa)
			case h.cfg.Persist:
				wake = append(wake, sa)
				cut[num] = agentState(rec.State) == agentRunning
			}
		}
		h.agents[num] = sa
		live = live || sa.state != agentDismissed
		if num > h.agSeq {
			h.agSeq = num
		}
	}
	h.agMu.Unlock()
	for _, sa := range wake {
		h.resumeAgent(sa)
		if sa.harness() != nil {
			resumed = append(resumed, sa)
		}
	}
	for _, sa := range carry {
		if sa.harness() == nil {
			continue
		}
		sa.mu.Lock()
		sa.continued = true
		sa.mu.Unlock()
		sa.tell(childCarryOn)
	}
	if !h.isChild() {
		h.planReleaseOrphans()
	}
	return resumed, cut
}

// agentRecord is what a child's sidecar (<sub>.agent.json) keeps of it for a
// resume: its state when last settled, its model and its task.
type agentRecord struct {
	State    string `json:"state"`
	Model    string `json:"model,omitempty"`
	Provider string `json:"provider,omitempty"` // "" is the parent session's
	Tier     string `json:"tier,omitempty"`     // "" no tier picked its model
	Effort   string `json:"effort,omitempty"`   // "" is the saved /effort level
	Data     string `json:"data,omitempty"`     // its data policy; "" its parent's
	Prompt   string `json:"prompt,omitempty"`   // as asked: the transcript's first message has the isolation brief too
	// CallID is the parent's agent tool call that spawned the child: what
	// lets a replayed history name the child on that call (agentSpawns).
	CallID string `json:"call_id,omitempty"`
	// Cleared: its row was cleared from the UI list (ClearDoneAgents); a
	// resume of the session keeps it hidden. Resuming the child resets it.
	Cleared bool `json:"cleared,omitempty"`
	// Stop is how its last run ended (childid.go: done, failed, stopped,
	// budget); "" a run its parent's end cut, or a record from before stop
	// reasons. A restart of its parent restarts the cut ones (restoreAgents).
	Stop string `json:"stop,omitempty"`
	// Discuss is the step whose item it discusses (discuss.go), and
	// DiscussEnd that the person answered it: a restart keeps one
	// discussion per item.
	Discuss    string `json:"discuss,omitempty"`
	DiscussEnd bool   `json:"discuss_end,omitempty"`
	// SystemBrief: Prompt is its system prompt's brief (Config.Brief),
	// not its first message: a discussion spawned since 2026-12-27.
	SystemBrief bool `json:"system_brief,omitempty"`
}

func agentFile(sessionFile string) string {
	if sessionFile == "" {
		return ""
	}
	return strings.TrimSuffix(sessionFile, ".jsonl") + ".agent.json"
}

// saveState writes the child's state beside its transcript. Skipped once the
// parent is closing: a run cut by the shutdown is not the child's state, and
// a child that was running then must resume as one that was.
func (s *subAgent) saveState() {
	s.mu.Lock()
	rec, closed := agentRecord{State: string(s.state), Model: s.model, Provider: s.provider, Tier: s.tier, Effort: s.effort, Data: string(s.data), Prompt: s.prompt, CallID: s.callID, Cleared: s.cleared, Stop: s.stopWhy,
		Discuss: s.discuss, DiscussEnd: s.discussEnd, SystemBrief: s.briefSys}, s.closed
	path := s.restore
	if s.h != nil {
		path = s.h.cfg.SessionFile
	}
	s.mu.Unlock()
	if closed || path == "" {
		return
	}
	if b, err := json.Marshal(rec); err == nil {
		_ = fsutil.WriteAtomic(agentFile(path), b, 0o600)
	}
}

// agentSpawns maps each spawning agent call of the session in sessionFile to
// the child it started, from the children's sidecars: a history read with no
// harness (SessionHistory) names them as History does.
func agentSpawns(sessionFile string) map[string]int {
	if sessionFile == "" {
		return nil
	}
	matches, _ := filepath.Glob(strings.TrimSuffix(sessionFile, ".jsonl") + ".sub*.jsonl")
	out := map[string]int{}
	for _, path := range matches {
		num, ok := subNumFromPath(sessionFile, path)
		if !ok {
			continue
		}
		if rec := loadAgentState(path); rec.CallID != "" {
			out[rec.CallID] = num
		}
	}
	return out
}

// childCarryOn is what a hosted sub-agent is told when its parent's
// restart restarts it (restoreAgents): its run was cut, not finished.
const childCarryOn = "[dun] Your session was restarted while you were working, and your run was cut off at the point above. " +
	"Continue your task from there; check what a cut tool call did before you run it again."

// noticeAgentRe is the head every notice from or about a child starts with,
// as this file and plan.go write them: its message ("agent #N: …"), its
// report ("agent #N is idle after …"), its reminder ("agent #N is still
// running, quiet for …") and its plan publish ("[control/plan] agent #N
// published …"). The writers are here, so the reading is too.
var noticeAgentRe = regexp.MustCompile(`^(?:\[control/plan\] )?agent #(\d+)[: ]`)

// NoticeAgent is the child a notice is from or about, or 0: what the
// notification event and its history item carry as agent, so a client
// opens the child without reading the text. A session entry keeps no field
// for it, so the replay reads it from the same head the live event does.
func NoticeAgent(text string) int {
	m := noticeAgentRe.FindStringSubmatch(text)
	if m == nil {
		return 0
	}
	n, _ := strconv.Atoi(m[1])
	return n
}

// loadAgentState reads a child's sidecar. A transcript from before the
// sidecar existed has none: it comes back stopped, as it always did.
func loadAgentState(sessionFile string) agentRecord {
	var rec agentRecord
	if b, err := os.ReadFile(agentFile(sessionFile)); err == nil {
		_ = json.Unmarshal(b, &rec)
	}
	return rec
}

func (s *subAgent) harness() *Harness {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.h
}

// subNumFromPath recovers a child's id from its transcript filename.
func subNumFromPath(base, path string) (int, bool) {
	prefix := strings.TrimSuffix(base, ".jsonl") + ".sub"
	if !strings.HasPrefix(path, prefix) {
		return 0, false
	}
	n, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(path, prefix), ".jsonl"))
	if err != nil {
		return 0, false
	}
	return n, true
}

// firstUserEntry is the prompt a child was spawned with — the first user
// message in its transcript.
func firstUserEntry(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 8*1024*1024)
	for sc.Scan() {
		var e struct {
			Kind    string `json:"kind"`
			Content string `json:"content"`
		}
		if json.Unmarshal(sc.Bytes(), &e) != nil {
			continue
		}
		if e.Kind == string(agent.KindUser) {
			return oneLine(e.Content, 200)
		}
	}
	return ""
}

// resumeAgent restarts a stopped child from its transcript.
func (h *Harness) resumeAgent(sa *subAgent) string {
	sa.mu.Lock()
	if sa.h != nil {
		sa.mu.Unlock()
		return fmt.Sprintf("agent #%d is already running.", sa.num)
	}
	provider, model, effort, data := sa.provider, sa.model, sa.effort, sa.data
	brief := ""
	if sa.briefSys {
		brief = sa.prompt
	}
	sa.mu.Unlock()

	run, err := h.clientForUnder(provider, model, datapolicy.Stricter(h.cfg.DataPolicy, data))
	if err != nil {
		return fmt.Sprintf("agent #%d could not be resumed: %v", sa.num, err)
	}
	run.effort = effort
	ctx, cancel := context.WithCancel(context.Background())
	ccfg := childConfig(h, sa.num, run, sa.iso)
	ccfg.Brief = brief // the same system prompt as at its spawn
	child, err := Start(ctx, ccfg)
	if err != nil {
		cancel()
		return fmt.Sprintf("agent #%d could not be resumed: %v", sa.num, err)
	}
	child.self = sa
	child.cfg.OnToolCall = func(tool string, args map[string]any, _ string) {
		sa.noteTool(tool, args)
	}

	sa.mu.Lock()
	note := ""
	if run.fellBack != "" {
		sa.tier = "" // clientFor fell back to the parent's client
		note = model + " unavailable: " + run.fellBack + "; it runs on this session's model. "
	}
	sa.h, sa.cancel, sa.model, sa.provider = child, cancel, run.model, run.provider
	// IDLE, not running, and with a ZEROED clock: a restored child has not been
	// asked anything yet, and leaving `started` set made it show a growing age
	// in the field that means "how long its last run took".
	sa.state = agentIdle
	sa.cleared = false
	sa.started, sa.ended = time.Time{}, time.Time{}
	sa.mu.Unlock()
	sa.hook(child)
	sa.saveState()
	h.agentsChanged()
	return note + fmt.Sprintf("agent #%d is back, idle, with its transcript loaded. "+
		"Give it work with agent({id:%d, tell:\"…\"}).", sa.num, sa.num)
}

// closeAgents stops every child. Called before the parent's servers go, because
// a child left running against closed tools is worse than a stopped one.
// agentCloseGrace bounds how long Close waits for a cancelled child to
// settle, and for the sub-agents' starts (h.spawnWork). A var: the tests wait longer (TestMain), since past the
// grace a child still writing lands a file in a TempDir already being
// removed (seen at a load average of 40-95: TestLimits_SessionSetAndDefault).
var agentCloseGrace = 5 * time.Second

func (h *Harness) closeAgents() {
	h.agMu.Lock()
	agents := make([]*subAgent, 0, len(h.agents))
	for _, sa := range h.agents {
		agents = append(agents, sa)
	}
	h.agMu.Unlock()

	for _, sa := range agents {
		sa.mu.Lock()
		sa.closed = true
		sa.idleOpenStopLocked()
		sa.mu.Unlock()
		sa.stop()
		// The run goroutine writes the child's transcript and sidecars until
		// it settles. Closing without waiting let it write after the caller
		// returned (a TempDir removed under it). Bounded: a wedged child
		// must not hang Close.
		by := time.Now().Add(agentCloseGrace)
		select {
		case <-sa.waitCh():
		case <-time.After(time.Until(by)):
		}
		sa.runs.CloseWithin(time.Until(by)) // true: its runs' last writes are in
		sa.mu.Lock()
		child := sa.h
		sa.h = nil
		sa.mu.Unlock()
		if child != nil {
			child.Close()
		}
	}
}

// agentList is every child of this session, oldest first.
func (h *Harness) agentList() []*subAgent {
	h.agMu.Lock()
	defer h.agMu.Unlock()
	out := make([]*subAgent, 0, len(h.agents))
	for _, sa := range h.agents {
		out = append(out, sa)
	}
	sort.Slice(out, func(a, b int) bool { return out[a].num < out[b].num })
	return out
}

func (h *Harness) agentByID(id int) *subAgent {
	h.agMu.Lock()
	defer h.agMu.Unlock()
	return h.agents[id]
}

// isChild is what rebuildTools switches the tool set on.
func (h *Harness) isChild() bool { return h != nil && h.parent != nil }

// restoredAgentsNote tells a resumed session which children it used to have:
// the ones restarted with it, and the ones that are stopped. Dismissed ones
// are not mentioned.
func (h *Harness) restoredAgentsNote(resumed []*subAgent, cut map[int]bool) string {
	var parts []string
	if len(resumed) > 0 {
		names := make([]string, 0, len(resumed))
		for _, sa := range resumed {
			n := fmt.Sprintf("#%d (%s)", sa.num, oneLine(sa.prompt, 80))
			if cut[sa.num] {
				n += " — it was working when the session stopped and its run was cut off"
			}
			names = append(names, n)
		}
		parts = append(parts, "Sub-agents resumed with this session (it persists), idle, with their transcripts: "+
			strings.Join(names, ", ")+". Give one work, or tell it to carry on, with agent({id:N, tell:\"…\"}).")
	}
	var stopped []string
	for _, sa := range h.agentList() {
		if state, _, _, _ := sa.snapshot(); state == agentStopped {
			stopped = append(stopped, fmt.Sprintf("#%d (%s)", sa.num, oneLine(sa.prompt, 80)))
		}
	}
	if len(stopped) > 0 {
		parts = append(parts, "Sub-agents from the resumed session are STOPPED — their transcripts survived, their processes did not: "+
			strings.Join(stopped, ", ")+". Restart one with agent({id:N, resume:true}) if you still need it.")
	}
	return strings.Join(parts, "\n")
}

// ── the tools ───────────────────────────────────────────────────────

// ── the human's view ────────────────────────────────────────────────

// AgentInfo is one child as the UI sees it.
type AgentInfo struct {
	ID    int    `json:"id"`
	Model string `json:"model,omitempty"`
	Tier  string `json:"tier,omitempty"` // the tier that picked Model; "" none did
	// Effort is the level its requests send (roles.go: clamped to its model).
	Effort  string `json:"effort,omitempty"`
	State   string `json:"state"`
	Status  string `json:"status,omitempty"`
	Prompt  string `json:"prompt"`
	Tokens  int    `json:"tokens"`
	Seconds int    `json:"seconds"`
	// Cost is the child's accumulated reported cost, in Currency (its
	// first currency; 0 when no round reported one), and Context its
	// last round's prompt tokens (0 before its first round).
	Cost     float64 `json:"cost,omitempty"`
	Currency string  `json:"currency,omitempty"`
	Context  int     `json:"context,omitempty"`
	// Dir is the tree an isolated child works in, or the spawn's dir; ""
	// is its parent's tree. dun ps matches processes against it.
	Dir string `json:"dir,omitempty"`
	// Blocked is why the child is stuck: the reason on a plan node it owns
	// that it closed as blocked (plan_close outcome block). "" none is.
	Blocked string `json:"blocked,omitempty"`
	// WaitSince is when a waiting-job child began waiting on its jobs (unix
	// seconds); 0 in any other state.
	WaitSince int64 `json:"wait_since,omitempty"`
}

// unixOrZero is t in unix seconds, 0 for the zero time.
func unixOrZero(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.Unix()
}

// Agents is every child of this session, oldest first.
func (h *Harness) Agents() []AgentInfo {
	list := h.agentList()
	out := make([]AgentInfo, 0, len(list))
	blocked := h.planBlockedByAgent(len(list))
	for _, sa := range list {
		state, status, _, since := sa.snapshot()
		sa.mu.Lock()
		hide := sa.cleared && (state == agentStopped || state == agentDismissed)
		sa.mu.Unlock()
		if hide {
			continue
		}
		st, wait := string(state), sa.waitingJob()
		if !wait.IsZero() {
			st = agentStateWaitingJob
		}
		cost, currency, context := sa.spendAndContext()
		out = append(out, AgentInfo{
			ID: sa.num, Model: sa.where(), Tier: sa.tierName(), Effort: sa.effective, State: st, Status: status,
			Prompt: sa.prompt, Tokens: sa.spent(), Seconds: int(since.Seconds()),
			Cost: cost, Currency: currency, Context: context,
			Dir: sa.iso.workspace(), Blocked: blocked[sa.num], WaitSince: unixOrZero(wait),
		})
	}
	return out
}

// ClearDoneAgents hides every stopped and dismissed child from the list the
// UI shows and pushes the list. Idle and running children stay. Nothing is
// deleted: the child stays in the registry (reachable by id for the agent
// tool and resume) and its transcript stays on disk. A cleared child that is
// resumed shows again. It returns how many rows it hid.
func (h *Harness) ClearDoneAgents() int {
	n := 0
	for _, sa := range h.agentList() {
		state, _, _, _ := sa.snapshot()
		sa.mu.Lock()
		hide := !sa.cleared && (state == agentStopped || state == agentDismissed)
		if hide {
			sa.cleared = true
			n++
		}
		sa.mu.Unlock()
		if hide {
			sa.saveState() // a session resume keeps it hidden
		}
	}
	if n > 0 {
		h.agentsChanged()
	}
	return n
}

// agentsChanged pushes the current child list to the UI. Called on every
// transition a human would want to see — spawn, status, settle, dismiss — since
// a pane that only updates when the model happens to look is not a monitor.
func (h *Harness) agentsChanged() {
	if h == nil || h.cfg.OnAgents == nil {
		return
	}
	h.cfg.OnAgents(h.Agents())
}

// childNames names a child's calls; a sub-agent writes its parent's
// plan file.
func (h *Harness) childNames() *clientNames {
	return newClientNames(h.planPath())
}

// AgentHistory returns a child's conversation as replayable items — the same
// neutral shape the resuming client already knows how to render, so the TUI
// gets a child's scrollback without a second protocol.
//
// PULL, not push. A child's callbacks are deliberately nil (childConfig), and
// un-nil'ing them would mean tagging and forwarding N streams nobody is looking
// at. Reading on demand also works unchanged for a STOPPED child, whose process
// is gone but whose transcript is not — which push could not do at all.
func (h *Harness) AgentHistory(id int) ([]HistoryItem, bool) {
	sa := h.agentByID(id)
	if sa == nil {
		return nil, false
	}
	sa.mu.Lock()
	child := sa.h
	sa.mu.Unlock()
	if child != nil {
		return child.History(), true
	}
	path := sa.transcript()
	if path == "" {
		return nil, true
	}
	st, err := openSessionStore(path)
	if err != nil {
		return nil, true
	}
	return (&Harness{store: st}).History(), true
}

// hook forwards the child's new transcript entries to whoever watches it.
// A new harness's store counts from zero, so the watch starts over with it.
//
// It also hooks the child's job list to the parent's OnAgentJobs: each
// change of it is kept here, marked with the child and its step, and the
// parent pushes every child's jobs. The child's own OnJobs (its hosted
// session's, set by Wire) is chained first, with the list unmarked: the
// child session carries its jobs as its own, and the parent view is
// preserved alongside.
func (s *subAgent) hook(child *Harness) {
	s.mu.Lock()
	step := s.step
	s.mu.Unlock()
	own := child.cfg.OnJobs
	child.cfg.OnJobs = func(js []JobInfo) {
		if own != nil {
			own(js)
		}
		mine := make([]JobInfo, len(js))
		for i, j := range js {
			j.Agent, j.Step = s.num, step
			mine[i] = j
		}
		s.jobsMu.Lock()
		s.jobs = mine
		s.jobsMu.Unlock()
		s.parent.agentJobsChanged()
	}
	s.watchMu.Lock()
	s.watchFrom = 0
	s.watchNames = s.parent.childNames()
	s.watchMu.Unlock()
	child.store.setOnEntry(func(e agent.Entry, seq uint64) {
		s.watchMu.Lock()
		defer s.watchMu.Unlock()
		if s.watchers == 0 || seq <= s.watchFrom {
			return
		}
		cb := s.parent.cfg.OnAgentEntry
		if items := historyItems([]agent.Entry{e}, s.watchNames); cb != nil && len(items) > 0 {
			cb(s.num, items)
		}
	})
}

// AgentWatch is a person opening a child's conversation: send gets its
// history now, and OnAgentEntry gets each entry after it until AgentUnwatch.
// One call each way per viewer; the watch is a count, so two viewers do not
// end each other's. A stopped child's history is its transcript; it has no
// entries to follow until it is resumed.
//
// PUSH only while watched: a child's callbacks stay nil (childConfig), so N
// children nobody looks at cost nothing.
func (h *Harness) AgentWatch(id int, send func([]HistoryItem)) bool {
	sa := h.agentByID(id)
	if sa == nil {
		return false
	}
	sa.watchMu.Lock()
	defer sa.watchMu.Unlock()
	if child := sa.harness(); child != nil {
		entries, seq := child.store.contextAt()
		sa.watchFrom = seq
		sa.watchNames = h.childNames()
		send(historyItems(entries, sa.watchNames))
	} else {
		items, _ := h.AgentHistory(id)
		send(items)
	}
	sa.watchers++
	return true
}

// AgentUnwatch is a viewer leaving a child's conversation.
func (h *Harness) AgentUnwatch(id int) {
	sa := h.agentByID(id)
	if sa == nil {
		return
	}
	sa.watchMu.Lock()
	if sa.watchers > 0 {
		sa.watchers--
	}
	sa.watchMu.Unlock()
}

// AgentTell is the human steering a child directly, which is the same gesture
// the parent's agent({id:N, tell:}) makes — deliberately the same code path, so
// there is one definition of what telling a child means.
func (h *Harness) AgentTell(id int, text string) string { return h.AgentTellImages(id, text, nil) }

// AgentTellImages is AgentTell for a message with images: the child takes
// them as the session does (tell).
func (h *Harness) AgentTellImages(id int, text string, imgs []ImageInput) string {
	sa := h.agentByID(id)
	if sa == nil {
		return fmt.Sprintf("no agent #%d", id)
	}
	out := sa.tellInput(UserInput{Text: text, Images: imgs})
	if strings.HasPrefix(out, "Told agent") || strings.HasPrefix(out, "Queued for agent") {
		// The parent reads the child's next report, and without this it
		// is an answer to something it never asked (live: "a leftover
		// instruction from its pre-restart transcript"). An aside: news
		// for the turn that report starts, not a turn of its own.
		h.Aside(fmt.Sprintf("The user told agent #%d directly: %q. Its next report answers that.", id, oneLine(text, 300)))
	}
	return out
}

// AgentImagesRefused is the child's ImagesRefused: "" when a message with
// images may go to it, or there is no such child (AgentTell says so).
func (h *Harness) AgentImagesRefused(id int) string {
	if sa := h.agentByID(id); sa != nil {
		if ch := sa.harness(); ch != nil {
			return ch.ImagesRefused()
		}
	}
	return ""
}

// AgentContinue is dund's resume of a child that a restart cut mid-run
// (USER 2026-11-17): restarted from its transcript if it came back stopped,
// then told text, so it carries on with its task rather than wait idle.
// The parent is told, in an aside, that the child was resumed.
func (h *Harness) AgentContinue(id int, text string) string {
	sa := h.agentByID(id)
	if sa == nil {
		return fmt.Sprintf("no agent #%d", id)
	}
	if state, _, _, _ := sa.snapshot(); state == agentDismissed {
		return fmt.Sprintf("agent #%d was dismissed", id)
	}
	sa.mu.Lock()
	again := sa.continued
	sa.continued = false
	sa.mu.Unlock()
	if again {
		// Its parent's start already restarted it with its task
		// (restoreAgents): one continue per cut.
		return fmt.Sprintf("agent #%d was restarted with its session and goes on with its task.", id)
	}
	if sa.harness() == nil {
		if out := h.resumeAgent(sa); sa.harness() == nil {
			return out
		}
	}
	out := sa.tell(text)
	if strings.HasPrefix(out, "Told agent") {
		h.Aside(fmt.Sprintf("Agent #%d (%s) was working when dund restarted; dund resumed it with its task. "+
			"Its next report comes as usual.", id, oneLine(sa.prompt, 80)))
	}
	return out
}

// AgentPrompt is what a child was asked to do, for the UI's task line.
func (h *Harness) AgentPrompt(id int) string {
	if sa := h.agentByID(id); sa != nil {
		return sa.prompt
	}
	return ""
}
