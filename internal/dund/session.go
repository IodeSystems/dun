package dund

import (
	"bufio"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/iodesystems/dun/internal/grant"
	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/proto"
)

// Engine deaths worth surviving are the ones a session can outlive: a turn
// that took the process down, an OOM, a bad build. A crash loop is not —
// restarting forever would hide the failure — so restarts are capped per
// window, then reported. The same numbers the TUI used when it supervised.
const (
	restartMax    = 3
	restartWindow = 2 * time.Minute
	subBuffer     = 4096
	// maxReplay is the longest backlog replayed event by event; past it a
	// subscriber gets a snapshot.
	maxReplay = 256
)

// Variables so tests can shorten them.
var (
	restartDelay = time.Second
	stopGrace    = 10 * time.Second
	logCapacity  = 20000
	// idleStop is how long an engine nobody follows and nothing occupies
	// keeps running. Stopping it loses nothing: the next command or
	// subscribe starts it again on the same conversation.
	idleStop = 30 * time.Minute
	// emptyStop is the idle stop for a session nothing was asked in.
	emptyStop = 10 * time.Minute
)

// session is one conversation: its engine, its event log, who may see it.
type session struct {
	svc *Service
	// host is the session whose engine hosts this one, a sub-agent's
	// (<host>.<num>, hosted.go); nil for a session with an engine of its own.
	host      *session
	num       int
	id        string
	workspace string
	owner     string
	members   []string
	// args: written under mu and actMu both; read under either (the
	// registry's save reads it under actMu, not taking mu under s.mu).
	args []string
	log  *proto.Log
	// ownWT: started with --worktree, it works in a git worktree of its
	// own, so another plan owner in its folder need not wait for it
	// (plansvc's folder lock). Set at creation.
	ownWT bool
	// flushMu orders flushQueued's runs.
	flushMu sync.Mutex

	// sum is the last summary taken (listSummaries): what a list shows
	// while the session's locks are held too long to take a new one.
	sum sessionSum

	mu      sync.Mutex
	persist bool // keeps running when its last client leaves, and past the idle stop
	eng     Engine
	ew      *engWriter // eng's input: the one writer (enginewriter.go); under mu

	engDone chan struct{} // closed when eng has exited
	// starting is the engine start under way (start): set under mu before
	// the spawn, which runs off mu, and closed under mu once the engine is
	// attached or the spawn failed. A caller that must see the engine the
	// start makes (a stop, Stop all's mark, an upgrade's detach) takes mu
	// with lockSettled; any other reads running as it is.
	starting chan struct{}
	// exitMu orders a reader's exit writes (readEvents, after Wait) against
	// a stop that gave up on it: dropFor is the engDone of the run whose
	// exit writes are dropped (stop set it), so none lands after Close.
	exitMu   sync.Mutex
	dropFor  chan struct{}
	running  bool
	stopping bool // a stop was asked for; do not restart
	// stuck: the stop gave up on an engine that did not exit after its
	// kill (stop); stuckSaid: the person was told their message waits
	// (sayStuck), once a stop. Both reset at the next start. Under mu.
	stuck, stuckSaid bool
	// personStopped: the person's Stop (`dun session <id> stop`,
	// StopEngine) stopped its engine; the next start clears it. dunctl q
	// says "stopped" for it and for Stop all's mark, "done" or "idle" for
	// an engine that ended otherwise (sessionFacts).
	personStopped bool
	gaveUp        bool
	restarts      int
	restartStart  time.Time
	// logPartial: this log does not hold the conversation from its start
	// (the engine was adopted after a dund restart, so its history went to
	// the dund before; or a restored question was shown before any engine
	// sent it, showRestored). A client following from the start gets a
	// snapshot.
	logPartial bool
	// shown: an engine of this session already sent its conversation to
	// clients (or the session outlived a dund restart), so the next engine's
	// history is a restart, not a resume; switching: the next engine is on
	// another model (Restart). They make history's reason (attach).
	shown, switching bool
	claimed          time.Time // handed out by CreateOrReuse; see reuseHold
	// asked: a user message went to an engine of this session in this
	// dund's life (send), whether or not the transcript has it yet;
	// deleting: a forget or DeleteEmpty took the session: no command
	// reaches an engine again, no item is queued, no engine starts
	// (refuseGone). asked under mu; deleting is written under mu and
	// actMu, read under either: DeleteEmpty decides under mu, send writes
	// under it, and the queue's senders append under actMu, so one wins.
	asked, deleting bool

	// What the engine is doing, from its events: the idle stop must not end
	// a turn, a question waiting for a person, a job or a sub-agent. Its own
	// lock: the event reader must never wait on mu, which send holds while
	// writing to an engine that may itself be waiting for the reader.
	actMu      sync.Mutex
	lastActive time.Time
	// lastEv and lastEvAt are the engine's last event and when it came, for
	// the session list (summary).
	lastEv   string
	lastEvAt time.Time
	// engBuild is the running engine's build (SessionSummary.Engine): its
	// link hello's at attach or adopt, then its ready's. "" when none runs.
	engBuild string
	// engCaps are the running engine's Ready.Caps (gatejobs.go); actMu.
	engCaps []string
	// clients are what each attached connection said it is (client_state),
	// by connection; dropped when it detaches, leaves or closes.
	clients map[*conn]proto.ClientState
	// origin is the client the session started from (SessionSummary.Origin):
	// the first client_state it got, or web (setOrigin). Kept in the registry.
	origin proto.ClientState
	// spawnedBy is who spawned the session to own a plan
	// (SessionSummary.SpawnedBy; planowners.go): a session id, or
	// proto.PlanOwnerOf. Kept in the registry.
	spawnedBy string
	// grant is a spawned session's grant as set at its spawn
	// (grant.Clamp; grants.go), kept in the registry; nil for a root, whose
	// grant is its own flags'. personTickets are the one-time tickets dund
	// put on the person's /plan spawn commands to its engine, from a client
	// outside any session (server.go, grants.go): a plan_spawn carrying one
	// is the person's, and uses it. Both under actMu.
	grant         *grant.Grant
	personTickets []string
	// child is a brief's child's start settings (briefchild.go), kept in
	// the registry; nil for any other session. lastReply is its turn's
	// last reply, its report at the turn's end (settleReport). Both under
	// actMu.
	child     *childRec
	lastReply string
	// lastReport is the first line of its last settle report to its
	// spawner (settleReport), for dunctl q (sessionFacts). Not kept across
	// a dund restart.
	lastReport string
	// A plan owner's run and spend (planslots.go; plansvc). planUntil is
	// its /until line, to start its run again after a budget pause; spend
	// its budget and what its engine reported (plansvc.Budget), kept in the
	// registry. act is what its events say of its work, for the idle rule
	// (plansvc.Activity); flushing: its queued commands are being sent
	// (flushQueued), so a new one queues behind them; tripping: its budget
	// tripped and its run is not yet turned off (budgetTrip), so it keeps
	// its engine until it is.
	planUntil string
	spend     plansvc.Budget
	// engineBudget is a root's engine's cost budget as last reported
	// (rootBudget); not kept: the next spend event says it again.
	engineBudget       float64
	act                plansvc.Activity
	flushing, tripping bool
	// pushing is the push cursor (actMu): the work ids at the head of
	// queued put to a writer and not yet written, each with the writer
	// it was put to. An item leaves queued when its line is written to
	// the engine's pipe (pushItem); a failure clears its mark only if the
	// mark is still its writer's (an old engine's late failure leaves the
	// next engine's mark), and it waits at the head, in order. The
	// engine's epoch: dropped at exited (planHeld off).
	pushing map[string]*engWriter
	// report is a waking peer message's (a child's settle report) unread
	// state, apart from act: written and no turn has read it (its
	// UserPending, by the same Wrote and Work). The tree-settled check
	// reads it (settleIdle); the queue's idle rule never does (Carl
	// 2026-12-29: "The slots are the queue processor, not resource locks").
	report plansvc.Activity

	inTurn bool
	asking bool
	// queuedMsgs: the person's messages queued for a turn (turn_state's
	// queued). A snapshot by record seq needs none (idleLast).
	queuedMsgs int
	// startFailed: the queue's last start of it failed; pullAnswerAll does
	// not try again until new work is queued for it (memory only: a
	// restart that forgets it costs one retry).
	startFailed bool
	// untilOwed: no engine, and its /until run was under way when the
	// last one went (read from disk at its exit and at a restart).
	untilOwed bool
	// engineOwed: no engine, and one is owed with no waking item: a crash's
	// restart (exited's timer), dund's own quiet note to read after a
	// restart, a question to ask again (wakeToStart). The plans loop
	// starts it (mayStart); the next engine's attach clears it.
	engineOwed bool
	// stopPaused: the engine's stop is the queue's yield of it paused at
	// its budget (stopEngine): its exit is the pause's, and leaves a "this
	// once" said since the yield for the next slot (planHeld). The yield
	// is decided while paused and may run after the person's answer.
	stopPaused bool
	// waitingOther: the last turn ended on the model's signal that it waits
	// on something else (proto.PhaseWaitingOther). No turn runs, so it is
	// not inTurn (not busy: a message to it wakes it, and lists say it is
	// done); it still holds the engine as a turn would (occupied, loopIdle)
	// until the next turn begins.
	waitingOther bool
	// turnEndedAt is when the session's last turn ended (noteTurnEnd): an
	// idle loop's out-of-turn clock. Zero: no turn has ended since this
	// dund started watching — the session may never have had one.
	turnEndedAt time.Time
	// turnStated: this engine sends turn_state, and inTurn, asking and ask
	// follow it alone. Until then (an engine from before turn_state) they
	// are inferred from turn, done, error, ask, mount and answered.
	turnStated bool
	// ask is the open ask_user question (nil for a mount question): a
	// restart does not wait for it, it is saved and shown again (restored).
	ask *proto.Ask
	// restored is the question the last stop cut, saved in the registry
	// and shown to clients again (restoredEvs, appended to the log) with no
	// engine asking it: the person's answer, or interrupt, goes to the
	// agent as a message (upgrade.go restoredReply).
	restored    *proto.Ask
	restoredEvs []proto.Event
	// reask: the engine keeps its open question (harness replay.go): a
	// stop does not interrupt it, and the next start starts the engine,
	// which asks it again. Not in the registry: the next dund reads it from
	// the session's files (questionPending).
	reask bool
	jobs  []proto.JobInfo // the running ones
	// jobsQuiet: its engine said its jobs are quiet (proto.Jobs.Quiet);
	// the tree check counts them as nothing left (loudJobs).
	jobsQuiet bool
	// agents are an older engine's in-process children that run (its
	// agents event; this build sends none).
	agents []proto.AgentInfo
	// resume is the message a restart left for this session's agent: it was
	// working when dund stopped, and is woken with it on the next start
	// (persisted in the registry). Guarded by actMu, a leaf lock.
	resume string
	// noticed: told that the pending upgrade waits for it (upgrade.go
	// noticeBusy), so it is told again when the upgrade is done or off.
	noticed bool
	// queued are the commands that wait to reach this session's engine:
	// the automatic messages (automatic) that came while an upgrade was
	// pending, sent after the restart or at once when the upgrade fails
	// (USER 2026-11-17); and a plan owner's deliveries while it waits for
	// a running slot (planslots.go), sent in order when it starts. Kept in
	// the registry (record.Queued, record.Held).
	queued []proto.Command
	// pull: its engine pulls its work (pull.go): set at its start. next
	// is its Next not yet answered; nextDone the Seq of the last one
	// answered or made void (a Next before it is stale). Under actMu.
	pull     bool
	next     *proto.Next
	nextDone int64
	// pullReadyOwed: an engine on stdio taken to pull until its Ready
	// says whether it can (pullReady). Under actMu.
	pullReadyOwed bool
	// handed is the work id answerNext last handed the engine (pull):
	// in ses.queued until a Next names it, the engine reads it meanwhile.
	// Under actMu.
	handed string
	// heldWake: the engine, held (proto.UpgradeHold), kept news that would
	// have started a turn (proto.WakeHeld); the session is woken for it
	// after the restart.
	heldWake bool
	// calls are the tool calls in flight, by call id, for the resume
	// message of a stop that cuts the turn.
	calls map[string]string
	// continued: the last start woke this session to go on with work a
	// stop cut, and its turn has not ended since. A stop that cuts that
	// turn again records resumeQuiet: the next start leaves a quiet note
	// and wakes nothing, so one cut turn gets one automatic continue, never
	// a loop. Both are in the registry.
	continued, resumeQuiet bool
	// worktree and branch are the worktree the engine reported working in
	// (empty: in place, in workspace), and lastUser the last message it
	// took: dun_list's worktree column and task (peer.go).
	worktree string
	branch   string
	lastUser string
	// personSeq counts the messages the person typed (user echoes that are
	// not dun's or dund's own, harness.PersonText): a peer ping-pong ends at
	// one (peer.go). notes is turn_state's notes_waiting, for dun ps.
	personSeq uint64
	notes     int
	netSince  int64 // turn_state's net_wait.since: waiting for the network

	// Engine adoption (adopt.go, docs/engine-adoption.md), under actMu.
	// stale: this engine was adopted and is to move to a new engine at its
	// next idle (an older build, or gateway grants that died with the old
	// dund), and why; live: its replay is over, so its state is current;
	// moving: the move is under way.
	stale string
	// cfgWait: a config file this engine read at start changed, and it
	// restarts at its next idle (configwatch.go), cfgWhy saying which;
	// cfgAsking: the engine was asking the person when the wait was last
	// said.
	cfgWait, cfgAsking bool
	cfgWhy             string
	// cfgSeen: the config files' parse this engine started on (nil: not
	// known, as for an adopted one), so a change it already read restarts
	// nothing (configwatch.go mark).
	cfgSeen *cfgSeen
	// staleAuto: stale is adoption's (another build), not a person's ask:
	// with nothing needing the engine it is stopped, not moved (checkStale).
	staleAuto    bool
	live, moving bool
	// blockPid is an engine from before dund's restart that was not
	// adopted and may still run on this transcript: no engine starts for
	// the session while it lives (blocked), and blockWhy says why.
	blockPid int
	blockWhy string
	// fallback is what the next start does if this session's engine is not
	// adopted after an upgrade's restart: the resume record a stop would
	// have written (registry).
	fallback *fallbackRec

	// A client-run session (clientrun.go). clientEng is how its engine
	// starts (the client's Exe and Env; nil: the spawner's way), and
	// clientOwned that it ends with the connection that created it; both
	// set at creation, never in the registry. ended: its client left, and
	// nothing starts it again (atomic: s.mu's holders read it). reporting
	// counts its settle reports on their way to its spawner (under actMu).
	// clientRun: client-owned, its engine the client's own exe
	// (clientOpts.clientRun): its args may carry proto.ClientRunFlags, at
	// its create and at each restart (checkArgsFor).
	// settleWatched is the tree-settled check's (under the Service's
	// settle.mu); settleArmed: work was written to its engine since the
	// last tree_settled (write); settlePoke: a look for it is queued
	// (treeChanged).
	clientEng               *ClientEngine
	clientOwned             bool
	clientRun               bool
	ended                   atomic.Bool
	reporting               int
	settleWatched           bool
	settleArmed, settlePoke atomic.Bool
}

// work notes a turn beginning or ending, for the queue's idle rule (act)
// and an unread report (report). Called with actMu held.
func (s *session) work(working bool) {
	s.act.Work(working)
	s.report.Work(working)
}

// track notes what an event says the engine is doing.
// askID is the id of the ask_user the engine's turn waits on, "" none.
// Called with actMu held.
func (s *session) askID() string {
	if !s.asking || s.ask == nil {
		return ""
	}
	return s.ask.AskID
}

func (s *session) track(ev proto.Event) {
	s.actMu.Lock()
	defer s.actMu.Unlock()
	s.lastActive = time.Now()
	s.lastEv, s.lastEvAt = ev.Type, s.lastActive
	switch p := ev.Payload.(type) {
	case *proto.Ready:
		if p.Version != "" {
			s.engBuild = p.Version
		}
		s.engCaps = p.Caps // gatejobs.go
	case *proto.TurnState:
		s.turnStated = true
		s.waitingOther = p.Phase == proto.PhaseWaitingOther
		s.inTurn = p.Phase != proto.PhaseIdle && !s.waitingOther
		s.queuedMsgs = len(p.Queued)
		s.work(s.inTurn)
		s.notes = p.NotesWaiting
		s.netSince = 0
		if p.NetWait != nil {
			s.netSince = p.NetWait.Since
		}
		s.asking = p.Ask != nil || p.Mount != nil
		s.ask = nil
		if p.Ask != nil {
			c := *p.Ask
			s.ask = &c
		}
	case *proto.Turn:
		if !s.turnStated { // fallback: an engine without turn_state
			s.inTurn = true
		}
		s.work(true)
	case *proto.Until:
		s.act.Until(p.Running, p.Paused)
	case *proto.Spend:
		s.noteSpend(p)
	case *proto.Plan:
		// The plan changed: a need on one of its steps may be met now,
		// or lost (planneeds.go); a step's child whose step left it stops
		// (briefchild.go).
		s.svc.planXSync(s.owner)
		if rows := slices.Clone(p.Rows); len(rows) > 0 { // an empty event says nothing of the steps

			s.svc.bg.Go(func() { s.svc.stepChildSync(s.id, rows) })
		}
		s.svc.bg.Go(func() { s.svc.live.Sync(s.id) }) // its watches and artifacts (live.go)
	case *proto.ControlEvent:
		if p.ID == "plan-field" { // an inline command the person edited, made (live.go)
			s.svc.bg.Go(func() { s.svc.live.Sync(s.id) })
		}
	case *proto.Message:
		s.noteReply(p) // a brief's child's report (briefchild.go)
	case *proto.Done, *proto.Error:
		if d, ok := p.(*proto.Done); ok {
			s.noteSettle(d) // a brief's child's turn end: its report to its spawner
		} else if e := p.(*proto.Error); !e.Fatal {
			s.noteFailed(e) // a brief's child's failed turn: no report, its spawner told
		}
		s.work(false)
		// A question the turn asked ends with it, however it ended (an
		// interrupted ask_user sends no answered), as the clients take it.
		if !s.turnStated { // fallback: an engine without turn_state
			s.inTurn, s.asking, s.ask = false, false, nil
		}
		s.calls = nil
		// The continued turn ended on its own, or failed: a turn end the
		// person sees. dund's own stop interrupt leaves it set; a person's
		// interrupt clears it where it comes in (personEnded).
		if d, ok := p.(*proto.Done); !ok || d.Reason != "interrupted" {
			s.continued = false
		}
	case *proto.ToolCall:
		if s.calls == nil {
			s.calls = map[string]string{}
		}
		s.calls[p.CallID] = callLine(p)
	case *proto.ToolResult:
		delete(s.calls, p.CallID)
	case *proto.WakeHeld:
		s.heldWake = true
	case *proto.Ask:
		if !s.turnStated { // fallback: an engine without turn_state
			s.asking = true
			c := *p
			s.ask = &c
		}
		// The engine asks again, or something new: that question is the
		// open one now, as a client shows it.
		s.restored, s.restoredEvs = nil, nil
	case *proto.Mount:
		if !s.turnStated { // fallback: an engine without turn_state
			s.asking, s.ask = true, nil
		}
	case *proto.Answered:
		if !s.turnStated { // fallback: an engine without turn_state
			s.asking, s.ask = false, nil
		}
	case *proto.Workspace:
		// The in-place Worktree that a session without --worktree makes reports the workspace
		// itself: that is no worktree.
		s.worktree, s.branch = "", p.Branch
		if filepath.Clean(p.Path) != filepath.Clean(s.workspace) {
			s.worktree = p.Path
		}
	case *proto.UserEcho:
		if ev.RecordSeq > 0 { // a received message's echo; an older engine's echo (an answer in chat, a queued one) has no seq: its turn_state says
			s.inTurn = true // the turn starts at its echo: CompleteAsk and Rephrase run before its turn_state says working
		}
		s.lastUser = p.Content
		if harness.PersonText(p.Content) {
			s.personSeq++
		}
	case *proto.Jobs:
		s.jobsQuiet = p.Quiet
		s.jobs = nil
		for _, j := range p.Jobs {
			if j.State == "running" {
				s.jobs = append(s.jobs, j)
			}
		}
	case *proto.Agents:
		// An older engine's in-process children (this build sends no
		// agents event): the busy ones hold the engine as a turn does, so
		// an upgrade or a move waits for them (6f keeps this read).
		s.agents = nil
		for _, a := range p.Agents {
			if proto.AgentBusy(a.State) { // waiting on its jobs is working too
				s.agents = append(s.agents, a)
			}
		}
	case *proto.EngineState:
		if p.State != "started" {
			// The next engine says again whether it sends turn_state.
			s.inTurn, s.asking, s.ask, s.jobs, s.agents, s.turnStated, s.queuedMsgs = false, false, nil, nil, nil, false, 0
			s.waitingOther = false
			s.calls = nil
			s.act.Reset()
			s.report.Reset()
		}
	}
	if s.inQueue() {
		switch ev.Payload.(type) {
		case *proto.TurnState, *proto.Turn, *proto.Done, *proto.Error, *proto.Until, *proto.Jobs, *proto.Agents, *proto.EngineState:
			s.svc.planPoke() // it may give its slot back (planslots.go)
		}
	}
}

// callLine names a tool call for a resume message: the tool and its
// arguments, clipped.
func callLine(p *proto.ToolCall) string {
	b, _ := json.Marshal(p.Args)
	return clipLine(p.Tool+" "+string(b), 200)
}

// occupied: a turn, a question, a job or a sub-agent. Called with actMu held.
func (s *session) occupied() bool {
	return s.inTurn || s.waitingOther || s.asking || len(s.jobs) > 0 || len(s.agents) > 0
}

// holders names what occupies the engine, for a person: "a turn running",
// "1 job running", "agent #2 working". Called with actMu held.
func (s *session) holders() []string {
	var out []string
	if s.inTurn {
		out = append(out, "a turn running")
	}
	if s.asking {
		out = append(out, "a question open")
	}
	switch n := len(s.jobs); {
	case n == 1:
		out = append(out, "1 job running")
	case n > 1:
		out = append(out, fmt.Sprintf("%d jobs running", n))
	}
	for _, a := range s.agents {
		if a.State == proto.AgentWaitingJob {
			out = append(out, fmt.Sprintf("agent #%d waiting on its jobs", a.ID))
			continue
		}
		out = append(out, fmt.Sprintf("agent #%d working", a.ID))
	}
	return out
}

// idle reports whether the engine runs with no one following it and nothing
// to do, for at least d.
func (s *session) idle(d time.Duration) bool {
	if s.log.Subscribers() > 0 {
		return false
	}
	s.mu.Lock()
	running := s.running
	s.mu.Unlock()
	s.actMu.Lock()
	defer s.actMu.Unlock()
	return running && !s.occupied() && time.Since(s.lastActive) >= d
}

// noteTurnEnd records that this session's last turn ended now: an idle
// loop's out-of-turn clock starts here. Called wherever dund sees a turn
// end — loopTurnEnded, on done/error in the event reader and on the
// engine's exit (an engine gone mid-turn never sends its turn's done).
func (s *session) noteTurnEnd() {
	s.actMu.Lock()
	s.turnEndedAt = time.Now()
	s.actMu.Unlock()
}

// loopIdle reports whether an idle loop of this session may fire: the
// session is out of a turn — no turn running, no question open, and no
// child of it running or waiting on its jobs — for at least after, and,
// when endedAfter is set (a prompt loop's last firing), a turn has ended
// since then: the turn that firing started, so a slow engine start
// cannot fire the loop twice before its turn begins. The clock runs from
// the last turn's end, else from the session's last engine event. A
// session with neither — every session a restarted dund loads — starts
// the clock at the first look and is not idle at it: a restart is not a
// turn ending, and would otherwise fire every idle loop at once.
func (s *session) loopIdle(after time.Duration, endedAfter time.Time) bool {
	s.actMu.Lock()
	defer s.actMu.Unlock()
	if s.inTurn || s.waitingOther || s.asking {
		return false
	}
	for _, a := range s.agents {
		if proto.AgentBusy(a.State) { // a child running or waiting on its jobs
			return false
		}
	}
	since := s.turnEndedAt
	if since.IsZero() {
		since = s.lastActive
	}
	if since.IsZero() {
		s.turnEndedAt = time.Now() // the clock starts now
		return false
	}
	if !endedAfter.IsZero() && !s.turnEndedAt.After(endedAfter) {
		return false // the last firing's turn has not ended yet
	}
	return time.Since(since) >= after
}

// waiting is what a pending upgrade waits for in this session, one entry
// per thing, for it to name. An open ask_user question is not in it (Carl
// 2026-11-10): a stop saves it and the next dund asks it again
// (prepareStop); the turn around it waits only on the person.
func (s *session) waiting() []proto.UpgradeWait {
	s.mu.Lock()
	running := s.running
	s.mu.Unlock()
	if !running {
		return nil
	}
	s.actMu.Lock()
	defer s.actMu.Unlock()
	var out []proto.UpgradeWait
	switch {
	case s.asking && s.ask != nil:
	case s.asking: // a mount question: not saved, so it holds as a turn does
		out = append(out, proto.UpgradeWait{Session: s.id, What: "question", Hint: "answer it, or interrupt the turn"})
	case s.inTurn:
		out = append(out, proto.UpgradeWait{Session: s.id, What: "turn", Hint: "interrupt it"})
	}
	for _, j := range s.jobs {
		out = append(out, proto.UpgradeWait{Session: s.id, What: "job", ID: j.ID, Detail: j.Command,
			Hint: fmt.Sprintf("/jobs kill %d", j.ID)})
	}
	for _, a := range s.agents {
		out = append(out, proto.UpgradeWait{Session: s.id, What: "agent", ID: a.ID, Detail: a.Prompt,
			Hint: "interrupt the turn"})
	}
	return out
}

// openAsk is the open ask_user question, or nil.
func (s *session) openAsk() *proto.Ask {
	s.mu.Lock()
	running := s.running
	s.mu.Unlock()
	s.actMu.Lock()
	defer s.actMu.Unlock()
	if !running || !s.asking {
		return nil
	}
	return s.ask
}

// touch marks the session used now (a command, a subscribe).
func (s *session) touch() {
	s.actMu.Lock()
	s.lastActive = time.Now()
	s.actMu.Unlock()
}

func (s *session) isMember(principal string) bool { return slices.Contains(s.members, principal) }

// sessionSum is a session's summary as listSummaries keeps it. Its own
// lock is a leaf: nothing else is taken under it.
type sessionSum struct {
	mu      sync.Mutex
	pending chan struct{} // closed when the summary under way is in
	last    proto.SessionSummary
	have    bool
	since   time.Time // when the summary under way started
	said    bool      // the wait was logged, for the one under way
}

// listWait bounds how long a list waits for its sessions' summaries, all of
// them together. A summary takes the session's locks (actMu, then mu); one
// held for long (an engine start held mu through its spawn until start
// ran it off mu; on 2026-12-11 a session's lock was held for hours) made
// every list (the TUI's, dun sessions, doctor, the desk) wait with it. Past listWait the
// list shows that session's last summary (or its id, workspace and owner)
// and the summary goes on in the background, for the next list.
var listWait = 250 * time.Millisecond

// listSummaries is each session's summary, in order, waiting at most
// listWait for all of them.
func listSummaries(sess []*session) []proto.SessionSummary {
	pend := make([]chan struct{}, len(sess))
	for i, ses := range sess {
		pend[i] = ses.startSummary()
	}
	deadline := time.NewTimer(listWait)
	defer deadline.Stop()
	late := false
	out := make([]proto.SessionSummary, len(sess))
	for i, ses := range sess {
		if !late {
			select {
			case <-pend[i]:
			case <-deadline.C:
				late = true
			}
		}
		out[i] = ses.lastSummary()
	}
	return out
}

// startSummary takes a summary in the background, unless one is under way:
// the channel closes when it is in.
func (s *session) startSummary() chan struct{} {
	s.sum.mu.Lock()
	defer s.sum.mu.Unlock()
	if s.sum.pending != nil {
		return s.sum.pending
	}
	ch := make(chan struct{})
	s.sum.pending, s.sum.since, s.sum.said = ch, time.Now(), false
	// Held this long, the lock's holder is a bug to find: its stack, in
	// the log, without a person's SIGQUIT (and without the exit the
	// watchdog takes for a dund that answers nothing).
	stuck := time.AfterFunc(stuckLockDump, func() { dumpStacks("session " + s.id + "'s locks held for " + stuckLockDump.String()) })
	go func() {
		sum := s.summary()
		stuck.Stop()
		s.sum.mu.Lock()
		if s.sum.said {
			log.Printf("dund: session %s: its summary waited %s on its locks", s.id, time.Since(s.sum.since).Round(time.Millisecond))
		}
		s.sum.last, s.sum.have, s.sum.pending = sum, true, nil
		s.sum.mu.Unlock()
		close(ch)
	}()
	return ch
}

// lastSummary is the last summary taken; with none yet, what is known
// without the session's locks. A summary still under way is logged once:
// the session whose lock is held is named in dund's log.
func (s *session) lastSummary() proto.SessionSummary {
	s.sum.mu.Lock()
	defer s.sum.mu.Unlock()
	if s.sum.pending != nil && !s.sum.said {
		s.sum.said = true
		log.Printf("dund: session %s: its locks are held (summary waiting since %s); the list shows what it last knew",
			s.id, s.sum.since.Format(time.RFC3339))
	}
	if s.sum.have {
		return s.sum.last
	}
	return proto.SessionSummary{ID: s.id, Workspace: s.workspace, Owner: s.owner}
}

// planStarting reports whether id holds a slot whose start is under way
// (plansvc.Queue.Starting): not running yet, but admitted. Its row reads
// queued until the engine starts.
func (s *Service) planStarting(id string) bool { return s.plans.Starting(id) }

func (s *session) summary() proto.SessionSummary {
	s.actMu.Lock()
	last := s.lastActive
	state := proto.SessionIdle
	switch {
	case s.asking:
		state = proto.SessionAsking
	case s.inTurn:
		state = proto.SessionBusy
	}
	lastEv, lastEvAt, engBuild, origin, spawnedBy := s.lastEv, s.lastEvAt, s.engBuild, s.origin, s.spawnedBy
	ended := s.child != nil && s.child.Ended
	reported := s.child != nil && s.lastReport != ""
	clients := make([]proto.ClientState, 0, len(s.clients))
	conns := make([]*conn, 0, len(s.clients))
	for c, st := range s.clients {
		clients, conns = append(clients, st), append(conns, c)
	}
	s.actMu.Unlock()
	// Each client's build is its connection's hello, whenever that came
	// (before or after its client_state). Read outside actMu, a leaf lock.
	for i, c := range conns {
		if b := c.helloBuild(); b != "" {
			clients[i].Version = b
		}
	}
	if mt, ok := transcriptTime(s.workspace, s.id); ok {
		last = mt
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	attached := s.log.Subscribers()
	// The map's order is random: one order, so a list refreshed does not
	// shuffle its clients.
	slices.SortFunc(clients, func(a, b proto.ClientState) int {
		return strings.Compare(a.Kind+"\x00"+a.Name+"\x00"+a.PendingSince, b.Kind+"\x00"+b.Name+"\x00"+b.PendingSince)
	})
	for range attached - len(clients) {
		clients = append(clients, proto.ClientState{Kind: proto.ClientHeadless})
	}
	sum := proto.SessionSummary{LastActive: rfc3339(last), ID: s.id, Workspace: s.workspace, Owner: s.owner,
		Members: slices.Clone(s.members), Running: s.running, LastSeq: s.log.Last(), Epoch: s.log.Epoch(), Persist: s.persist,
		Attached: attached, LastEvent: lastEv, LastEventAt: rfc3339(lastEvAt), SpawnedBy: spawnedBy,
		Done: ended || (reported && !s.running)} // sessionFacts' run "done"
	if s.running {
		sum.State, sum.Engine = state, engBuild
	} else if s.svc != nil && (s.svc.planQueued(s.id) || s.svc.planStarting(s.id)) {
		sum.State = proto.StateQueued // waiting for a slot, or admitted with its start under way (planslots.go)
	}
	if len(clients) > 0 {
		sum.Clients = clients
	}
	if origin.Kind != "" {
		sum.Origin = &origin
	}
	return sum
}

// setEngBuild resets the engine's build to what eng said in its link hello
// ("" for an engine on stdio, until its ready says), or to "" when eng has
// exited (s.eng is no longer it). Called with mu held; takes actMu, a leaf.
func (s *session) setEngBuild(eng Engine) {
	b := ""
	if le, ok := eng.(*linkEngine); ok && s.eng == eng {
		b = le.hello.Version
	}
	s.actMu.Lock()
	s.engBuild = b
	s.actMu.Unlock()
}

// setClient records what connection c said it is (client_state).
// It reports whether that made it the session's origin (its first).
func (s *session) setClient(c *conn, st proto.ClientState) (origin bool) {
	s.actMu.Lock()
	defer s.actMu.Unlock()
	if s.clients == nil {
		s.clients = map[*conn]proto.ClientState{}
	}
	s.clients[c] = st
	return s.setOriginLocked(st)
}

// setOriginLocked makes st the session's origin when it has none. Under actMu.
func (s *session) setOriginLocked(st proto.ClientState) bool {
	if s.origin.Kind != "" || st.Kind == "" || st.Kind == proto.ClientHeadless {
		return false
	}
	s.origin = proto.ClientState{Kind: st.Kind, Name: st.Name}
	return true
}

// dropClient forgets what c said: it detached, left or closed.
func (s *session) dropClient(c *conn) {
	s.actMu.Lock()
	defer s.actMu.Unlock()
	delete(s.clients, c)
}

// transcriptTime is when the session's transcript was last written: the
// activity that outlives a dund restart.
func transcriptTime(workspace, id string) (time.Time, bool) {
	st, err := os.Stat(harness.SessionFile(workspace, id))
	if err != nil {
		return time.Time{}, false
	}
	return st.ModTime(), true
}

func rfc3339(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

// reusable reports whether CreateOrReuse may hand this session to a client
// starting with args: nobody attached, not just handed to another, same
// flags.
func (s *session) reusable(args []string) bool {
	if s.log.Subscribers() > 0 {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return time.Since(s.claimed) >= reuseHold && slices.Equal(s.args, args)
}

// claim marks the session handed out, and used now: the empty-session
// reaper must not take it before its client subscribes.
func (s *session) claim() {
	s.mu.Lock()
	s.claimed = time.Now()
	s.mu.Unlock()
	s.touch()
}

func (s *session) persists() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.persist
}

// hasMessages reports whether the session's transcript, or an archive of it
// (/clear's, a recap's), holds a user message. A session without one is not
// worth keeping: nothing was asked in it.
func (s *session) hasMessages() bool { return askedIn(s.workspace, s.id) }

// askedIn is the same rule PruneSessions keeps transcripts by, so dund never
// drops a session the engine keeps (a variable: the tests' fake engine writes
// no transcript).
var askedIn = harness.SessionAsked

// readEvents appends every frame the engine writes until its stdout closes,
// then handles the exit.
func (s *session) readEvents(eng Engine, done chan struct{}, sc *bufio.Scanner, reason string) {
	for sc.Scan() {
		// The engine link's markers, in band (enginelink.go).
		switch string(sc.Bytes()) {
		case linkGapMark:
			s.reattachHistory()
			continue
		case proto.LinkLiveLine:
			s.actMu.Lock()
			s.live = true
			s.actMu.Unlock()
			s.checkStale()
			continue
		}
		if ev, ok := decodeEvent(sc.Bytes()); ok {
			if ev.Session != "" && ev.Session != s.id {
				continue // an older engine's in-process child's (legacychild.go): no child's log is fed
			}
			// Why this engine replays the conversation: dund knows, the
			// engine does not (docs/session-events.md, "History reason").
			if h, ok := ev.Payload.(*proto.History); ok && h.Reason == "" {
				h.Reason = reason
			}
			// An engine from before Ready.Version says its build only in its
			// link hello: dund puts it in the ready, which every client gets
			// (the log's state), so no client shows "unknown" for it.
			if r, ok := ev.Payload.(*proto.Ready); ok && r.Version == "" {
				if le, ok := eng.(*linkEngine); ok {
					r.Version = le.hello.Version
				}
			}
			if req, ok := ev.Payload.(*proto.PeerRequest); ok {
				if req.Op == "oauth" {
					go s.svc.handlePeer(s, eng, *req) // it waits on a person: not Close's to wait for
				} else {
					s.svc.bg.Go(func() { s.svc.handlePeer(s, eng, *req) })
				}
				continue
			}
			if ce, ok := ev.Payload.(*proto.ControlEvent); ok && ce.ID == subjectEditCtl { // dund's, not the clients' (subject.go)
				s.svc.subjectEditDone(*ce)
				continue
			}
			if ce, ok := ev.Payload.(*proto.ControlEvent); ok && isTreeStop(ce) { // dund's, not the clients' (stoptree.go)
				s.svc.treeStopDone(*ce)
				continue
			}
			if r, ok := ev.Payload.(*proto.Ready); ok {
				s.pullReady(eng, r.Caps)    // and on to the clients
				go s.svc.modelTellUntold(s) // answers its last engine did not read (modelask.go)
			}
			if n, ok := ev.Payload.(*proto.Next); ok { // dund's, not the clients' (pull.go)
				s.nextIn(*n)
				continue
			}
			if _, ok := ev.Payload.(*proto.WakeHeld); ok { // dund's, not the clients'
				s.track(ev)
				s.svc.heldAfterStop(s)
				continue
			}
			if m, ok := ev.Payload.(*proto.MoveRequest); ok { // dund's, not the clients'
				s.requestMove(*m)
				continue
			}
			if d, ok := ev.Payload.(*proto.LoopFireDone); ok {
				// The engine's answer to one of dund's plan firings: it goes
				// to the log like any event; a run the engine skipped
				// counts as a gated one of that loop, and one it carried
				// out starts that count again.
				s.track(ev)
				s.log.Append(ev)
				s.checkStale()
				if s.svc.sched != nil {
					if d.Skipped {
						s.svc.sched.noteSkipped(s.id, d.Loop)
					} else {
						s.svc.sched.noteRan(s.id, d.Loop)
					}
				}
				continue
			}
			cont := s.isContinued()
			s.track(ev)
			s.log.Append(ev)
			if settleEvent(ev) {
				s.svc.treeChanged(s) // a client-owned tree's settled check (clientrun.go)
			}
			s.checkStale()
			s.checkConfig() // a config change waiting for its idle (configwatch.go)
			switch ev.Payload.(type) {
			case *proto.Done, *proto.Error:
				s.svc.loopTurnEnded(s)
				if cont && !s.isContinued() {
					_ = s.svc.saveRegistry() // a crash now wakes it again
				}
			}
		}
	}
	err := eng.Wait()
	s.exitMu.Lock()
	defer s.exitMu.Unlock()
	if s.dropFor == done { // the stop went on without this run (stop)
		close(done)
		return
	}
	if errors.Is(err, errDetached) {
		// dund let go of it (Service.Detach): it runs on, for the next dund.
		close(done)
		return
	}
	s.svc.releaseEngine(eng) // its gateway clients (mcpgw.go)
	s.exited(eng, err)
	// What it was doing ended with it. dund's own "stopped" goes to the log,
	// not through track, so without this a turn cut by a stop stayed "in a
	// turn" until the next engine finished one (found live: a loop waited on
	// it, and busy() said so to dun_list too).
	s.track(proto.NewEvent(&proto.EngineState{State: "stopped"}))
	// Nothing of a turn outlives its engine, its queue included: the
	// engine cannot say so, dund does (proto.TurnState).
	s.log.Append(proto.NewEvent(idleTurn()))
	// An engine gone mid-turn (stopped by /exit, crashed) never sends that
	// turn's done: for a self-paced loop waiting on it, this is its end.
	s.svc.loopTurnEnded(s)
	s.svc.treeChanged(s)
	close(done)
}

// idleTurn is the turn_state of a session with no engine turn.
func idleTurn() *proto.TurnState {
	return &proto.TurnState{Phase: proto.PhaseIdle, Queued: []proto.QueuedMsg{}}
}

func decodeEvent(line []byte) (proto.Event, bool) {
	var ev proto.Event
	if json.Unmarshal(line, &ev) != nil || ev.Type == "" {
		return ev, false
	}
	return ev, true
}

func newScanner(r io.Reader) *bufio.Scanner {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	return sc
}

func (s *session) exited(eng Engine, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.eng != eng { // an engine already replaced
		return
	}
	s.eng, s.running = nil, false
	if s.ew != nil {
		// What was put and not written fails, its marks undone; the
		// EngineState this appends resets the activity too (track).
		s.ew.close(errEngineGone)
		s.ew = nil
	}
	s.setEngBuild(eng)
	reason := "engine exited"
	if err != nil {
		reason = "engine exited: " + err.Error()
		if kept, why := keepEngineExit(eng, s.workspace, s.id); kept != "" {
			if why != "" {
				reason += ": " + why
			}
			reason += "; its last output: " + kept
		}
	}
	if s.stopping || s.svc.isClosing() {
		s.log.Append(proto.NewEvent(&proto.EngineState{State: "stopped"}))
		s.svc.planHeld(s, false)
		if !s.svc.isClosing() {
			// What was sent during the stop (an item: the person's answer
			// or message, a notice) starts the next engine: the plans loop
			// does, if mayStart (kick).
			s.svc.kick(s)
		}
		return
	}
	if time.Since(s.restartStart) > restartWindow {
		s.restarts, s.restartStart = 0, time.Now()
	}
	if s.restarts >= restartMax {
		s.gaveUp = true
		s.log.Append(proto.NewEvent(&proto.EngineState{State: "gave_up", Reason: reason, Restarts: s.restarts}))
		s.sayGaveUp()
		s.svc.planHeld(s, false)
		return
	}
	// A restart keeps a plan owner's slot: it is the same run.
	s.restarts++
	s.log.Append(proto.NewEvent(&proto.EngineState{State: "restarting", Reason: reason, Restarts: s.restarts}))
	// The timer starts nothing: it owes the session an engine, and the
	// plans loop starts it if mayStart (not paused, forgotten or given up
	// since). A start that fails is start_failed (startFailedNow).
	// A stop since (the person's) owes none: stop clears it, under mu.
	time.AfterFunc(restartDelay, func() {
		s.mu.Lock()
		stopped := s.stopping
		if !stopped {
			s.actMu.Lock()
			s.engineOwed = true
			s.actMu.Unlock()
		}
		s.mu.Unlock()
		if !stopped {
			s.svc.kick(s)
		}
	})
}

// ensureRunning starts the engine, reattached to this conversation, if it is
// not running. A session that gave up is started again: a person asking for
// it is the retry.
func (s *session) ensureRunning() error {
	if s.host != nil {
		return errLegacyChild(s) // no engine runs an older engine's in-process child
	}
	err := s.start(nil)
	if err != nil {
		s.svc.startFailed(s.id, err) // the asks that wait on it go up the chain (askup.go)
	}
	return err
}

// start is ensureRunning's start of this session's own engine. gate, when
// set, is looked at under mu before the engine is spawned: its error
// refuses the start (the queue's start of a paused owner, StartOwner).
// The spawn (the process start, a link engine's handshake) runs off mu:
// one slow spawn holds no list, no queue's look and no send. A start
// under way is waited for (starting), never doubled. A stop that comes
// during the spawn waits for it (lockSettled) and stops the engine it
// started.
func (s *session) start(gate func() error) error {
	s.lockSettled()
	running := s.running
	s.mu.Unlock()
	if running {
		return nil
	}
	// The turn to start an engine is waited for without the session's
	// lock: a session queued behind others must not hold its list entry
	// and its hello (engineSlot).
	release, err := s.svc.engineSlot("session " + s.id)
	if err != nil {
		return err
	}
	defer release()
	// The config as it is before the spawn, read off the session's lock:
	// the engine reads it after (cfgSeen). So is the spawner's grant: it
	// takes the spawner's locks (grants.go). And the workspace's stat: a
	// hung mount holds no lock.
	seen := s.svc.cfgWatch().seen(s.workspace)
	spawner, clamp := s.svc.spawnerGrant(s)
	st, statErr := os.Stat(s.workspace)
	s.lockSettled()
	args, err := s.startArgs(gate, spawner, clamp)
	if err != nil || args == nil {
		s.mu.Unlock()
		return err
	}
	// A workspace deleted since the session started: an engine there has
	// no tree to work in, and its tools fail one by one. Say so once,
	// plainly.
	if statErr != nil || !st.IsDir() {
		s.mu.Unlock()
		return fmt.Errorf("the workspace %s no longer exists: this session cannot start there", s.workspace)
	}
	ch := make(chan struct{})
	s.starting = ch
	s.mu.Unlock()
	eng, err := s.svc.spawnEngine(s.workspace, args, s.clientEng)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.starting = nil
	defer close(ch) // after the attach: a waiter sees the engine
	if err != nil {
		return err
	}
	s.attach(eng, newScanner(eng.Stdout()), seen)
	s.actMu.Lock()
	s.engineOwed = false // this engine is the one owed
	s.actMu.Unlock()
	return nil
}

// startArgs is start's look under mu before the spawn: nil args and no
// error when an engine runs already; an error when the start is refused.
func (s *session) startArgs(gate func() error, spawner grant.Grant, clamp bool) ([]string, error) {
	if s.running {
		return nil, nil
	}
	if s.deleting {
		return nil, errDeleted
	}
	if s.ended.Load() {
		return nil, errClientEnded
	}
	if s.svc.isClosing() {
		return nil, errors.New(proto.ErrServiceClosing)
	}
	if gate != nil {
		if err := gate(); err != nil {
			return nil, err
		}
	}
	if err := s.blocked(); err != nil {
		return nil, err
	}
	return s.spawnArgs(spawner, clamp), nil
}

// lockSettled takes mu once no engine start is under way (starting):
// what the caller reads of the engine (eng, running) is not about to
// change by an attach, and what it sets (stopping, personStopped) is not
// reset by one.
func (s *session) lockSettled() {
	s.mu.Lock()
	for s.starting != nil {
		ch := s.starting
		s.mu.Unlock()
		<-ch
		s.mu.Lock()
	}
}

// spawnArgs is how an engine is started on this conversation. A spawned
// session's grant flags are its grant clamped again against its spawner's
// grant now (clamp; grant.Within): a spawner narrowed since narrows it.
// --persist carries the setting to the engine. Read only by an engine of
// v0.26.x or older (its in-process children restarted with it); written
// through v0.27.x for a rollback, then dropped with the engine's flag.
// Called with mu held.
func (s *session) spawnArgs(spawner grant.Grant, clamp bool) []string {
	args := slices.Clone(s.args)
	if own, spawned := s.ownGrant(args); spawned {
		if clamp {
			own = grant.Within(spawner, own)
		}
		args = append(grant.Without(args), grant.Flags(own)...)
	}
	s.actMu.Lock()
	args = append(args, s.child.flags(s.spawnedBy)...) // a brief's child's start settings (briefchild.go)
	s.actMu.Unlock()
	args = append(args, "--resume", s.id)
	if s.persist {
		args = append(args, "--persist")
	}
	return args
}

// attach makes eng this session's engine and starts reading it; seen is
// the config it starts on (cfgSeen). Called with mu held.
func (s *session) attach(eng Engine, sc *bufio.Scanner, seen *cfgSeen) {
	s.eng, s.engDone = eng, make(chan struct{})
	s.setWriter(eng)
	s.actMu.Lock()
	s.cfgSeen = seen
	s.actMu.Unlock()
	nextOn := s.setPull(eng)
	s.running, s.stopping, s.gaveUp, s.personStopped = true, false, false, false
	s.stuck, s.stuckSaid = false, false
	s.svc.planHeld(s, true) // a plan owner's engine holds a running slot
	if nextOn {
		s.pullOn()
	}
	s.setEngBuild(eng)
	s.log.Append(proto.NewEvent(&proto.EngineState{State: "started"}))
	s.svc.bg.Go(s.configStarted) // it reads the config as it is now (configwatch.go)
	go s.readEvents(eng, s.engDone, sc, s.historyReason())
	if _, linked := eng.(*linkEngine); linked {
		return // not held: an upgrade adopts it (docs/engine-adoption.md)
	}
	if on, gen := s.svc.holdGen(); on {
		// Held from its start, as the running engines are. Gen: should the
		// upgrade fail meanwhile, the failure's Off (gen+1) wins whatever
		// the order.
		_ = s.write(proto.NewCommand("", &proto.UpgradeHold{On: true, Gen: gen}))
	}
}

// writer is eng's writer, made for an engine attached without one (mu
// held, eng set).
func (s *session) writer() *engWriter {
	if s.ew == nil {
		s.ew = newEngWriter(s.eng.Stdin(), s.id)
	}
	return s.ew
}

// setWriter gives eng its writer, ending the last engine's (mu held).
func (s *session) setWriter(eng Engine) {
	if s.ew != nil {
		s.ew.close(errEngineGone)
	}
	s.ew = newEngWriter(eng.Stdin(), s.id)
}

// commandKind is c's kind for a log line ("User", "ControlCmd").
func commandKind(c proto.Command) string {
	return strings.TrimPrefix(fmt.Sprintf("%T", c.Payload), "*proto.")
}

// personEnded notes a client's interrupt or stop: the person ended the turn
// dund continued, so a later stop that cuts another turn continues it again.
func (s *session) personEnded(c proto.Command) {
	if p, ok := c.Payload.(*proto.Interrupt); ok && p.Reason == "" {
		s.svc.modelGrants.Stopped(s.id) // the person's Stop: a model ask's answer starts no turn (modelask.go)
	}
	switch c.Payload.(type) {
	case *proto.Interrupt, *proto.Stop:
		s.actMu.Lock()
		s.continued = false
		s.actMu.Unlock()
	}
}

func (s *session) isContinued() bool {
	s.actMu.Lock()
	defer s.actMu.Unlock()
	return s.continued
}

// historyReason is why the engine attached now replays the conversation,
// for its history event: the first engine resumes it; a later one restarts
// on what the clients have, or switches model (Restart). Called with mu held.
func (s *session) historyReason() string {
	reason := proto.HistoryResume
	switch {
	case s.switching:
		reason = proto.HistoryModelSwitch
	case s.shown:
		reason = proto.HistoryRestart
	}
	s.shown, s.switching = true, false
	return reason
}

// send writes a command to the engine, starting it first if need be. An
// answer or interrupt for a restored question is dund's to handle.
//
// This is dund's own delivery path (a scheduled message, a plan answer,
// a spawn's kickoff, a peer's message): a plan owner with no running slot
// has c queued instead, and it goes when the owner starts (planslots.go).
// A person's command comes through sendPerson, never queued.
func (s *session) send(c proto.Command) error {
	if done, err := s.restoredReply(c); done {
		return err
	}
	s.touch()
	if queued, err := s.svc.planGate(s, c); queued || err != nil {
		return err
	}
	return s.sendNow(c)
}

// errTellGone refuses an AgentCmd tell: no engine runs an in-process child
// since 6e. Only a dun-acp or TUI before 6f (v0.26.0-rc.2 and older) sends it.
var errTellGone = errors.New("tell is gone: a child is a session of its own; use /plan tell")

// dundControl are the controls only dund sends an engine: each carries an
// answer or a plan change dund made (the person's answer to an ask, a
// step moved), which the engine acts on as dund's word. A client's is
// refused (sendPerson): a client could forge the person's answer.
var dundControl = map[string]bool{
	modelAnswerCtl: true, "plan-answer": true, "plan-block": true, "plan-xneed": true, "plan-raise": true,
	"plan-field": true, "plan-deadline": true, "plan-owner": true, "plan-import": true,
}

// errDundControl refuses a client's control that only dund sends.
var errDundControl = errors.New("a control only dund sends its engine; a client cannot")

// sendPerson is send for a client's command: the person's word reaches a
// plan owner at once, past plans.running (they are there, and asked).
func (s *session) sendPerson(c proto.Command) error {
	if done, err := s.restoredReply(c); done {
		return err
	}
	s.touch()
	switch p := c.Payload.(type) { // the person's words, for a reading of them (planasks.go interpret)
	case *proto.User:
		if !p.Auto {
			s.svc.heard.Add(s.id, p.Content)
			s.personRetry() // their message is the retry (sayGaveUp)
		}
	case *proto.Answer:
		s.personRetry()
	case *proto.AgentCmd:
		if p.Action == "tell" {
			return errTellGone
		}
	case *proto.ControlCmd:
		if dundControl[p.ID] {
			return fmt.Errorf("%w: %s", errDundControl, p.ID)
		}
		if p.ID == "discuss" { // a discussion's first message, the person's (harness startDiscussion)
			var a struct {
				Say string `json:"say"`
			}
			if json.Unmarshal([]byte(p.Action), &a) == nil {
				s.svc.heard.Add(s.id, a.Say)
			}
		}
	}
	if _, ok := c.Payload.(*proto.Answer); ok && s.host == nil && s.answerItems() {
		// Kept before it returns: the person's item (enqueue), for an
		// engine that commits it (CapAnswerItems). Else pushed, as before.
		return s.svc.enqueue(s, c, true)
	}
	if _, ok := c.Payload.(*proto.User); ok { // notices that waited ride the person's turn
		if err := s.svc.sendNotices(s); err != nil {
			return err
		}
		if s.host == nil && s.pulls() {
			// Kept before it returns: the person's item (enqueue), handed at
			// the next Next past the cap and a pause.
			return s.svc.enqueue(s, c, personFront(c))
		}
	}
	return s.sendNow(c)
}

// sendNow writes c to the engine, starting it first if need be.
func (s *session) sendNow(c proto.Command) error {
	if s.host != nil {
		return errLegacyChild(s)
	}
	if err := s.ensureRunning(); err != nil {
		if errors.Is(err, errDeleted) {
			// Gone: enqueue refuses it and tells the sender. A start that
			// fails here is a client's engine's (dund starts no other on
			// this path: a session with no engine pulls, planGate): no
			// engine dund can start would read it.
			return s.svc.enqueue(s, c, personFront(c))
		}
		return err
	}
	s.mu.Lock()
	gone := s.deleting
	if gone || s.eng == nil && mustDeliver(c) || s.stopping && mustDeliver(c) {
		// Gone: refused there. The stop line is put (or the engine just
		// ended): a line now goes after it, and the engine that reads the
		// stop never reads it. Saved for the next engine instead, which
		// the exit kicks the plans loop for (exited, kick): an answer goes to the
		// question it asks again.
		s.mu.Unlock()
		return s.svc.enqueue(s, c, personFront(c))
	}
	if s.eng == nil {
		s.mu.Unlock()
		return errors.New("engine not running")
	}
	err := s.write(c)
	s.mu.Unlock()
	return err
}

// mustDeliver reports whether c is work a stopping engine would lose and
// the next one is sent (enqueue): a message, an answer, a loop's
// firing, a peer's message, dund's notice. A control is the running
// engine's alone.
func mustDeliver(c proto.Command) bool {
	switch c.Payload.(type) {
	case *proto.User, *proto.Answer, *proto.LoopFire, *proto.PeerMsg, *proto.ServiceNotice:
		return true
	}
	return false
}

// errDeleted refuses a command for a session a forget or DeleteEmpty
// took (deleting).
var errDeleted = errors.New("the session was deleted: not sent")

// sendIfRunning writes a command to a running engine and starts none.
// An engine spawning now is waited for (lockSettled) and is sent it: a
// budget's "until off" must reach the engine its start makes.
func (s *session) sendIfRunning(c proto.Command) error {
	if s.host != nil {
		return errLegacyChild(s)
	}
	s.lockSettled()
	defer s.mu.Unlock()
	if s.eng == nil || !s.running {
		return errors.New("engine not running")
	}
	return s.write(c)
}

// write puts one command on the engine's stdin. Called with mu held and an
// engine attached. A user message marks the session asked; a session
// forget or DeleteEmpty took (deleting) writes nothing.
func (s *session) write(c proto.Command) error { return s.writeOr(c, nil, nil) }

// writeOr is write, with failed run under mu when the writer fails c
// later (enginewriter.go); a refusal now is only its error. same: the
// engine c was put for is still the session's (a new one may have come).
func (s *session) writeOr(c proto.Command, failed func(same bool), wrote func()) error {
	if s.deleting {
		return errDeleted
	}
	c.CID, c.Session = "", "" // the engine's own frames carry neither
	s.actMu.Lock()
	if !s.pull {
		c.WorkItem = "" // a push engine reads commands, not items. Remove after v0.27.x (with planGate's push ids)
	}
	s.actMu.Unlock()
	b, err := json.Marshal(c)
	if err != nil {
		return err
	}
	_, user := c.Payload.(*proto.User)
	// A waking peer message (a child's settle report) is unread until a
	// turn reads it: for the tree-settled check only (report). A user
	// message counts in the queue's idle rule too (act).
	m, _ := c.Payload.(*proto.PeerMsg)
	pending := user || m != nil && m.Wake
	act := &s.act
	if !user {
		act = &s.report
	}
	armed := false
	if pending {
		// Before the write: the engine's turn may begin before it returns.
		s.actMu.Lock()
		act.Wrote(true)
		s.actMu.Unlock()
		if s.clientOwned {
			armed = s.settleArmed.Swap(true) // a tree_settled is owed after this work (clientrun.go)
		}
	}
	out := s.nextOut() // read before the put: pullPerson voids this one only
	marks := func() {
		if pending {
			s.actMu.Lock()
			act.Wrote(false)
			s.actMu.Unlock()
			if s.clientOwned && !armed {
				s.settleArmed.Store(false)
			}
		}
	}
	// Put, not written: the writer writes (enginewriter.go), so a full
	// pipe never blocks mu. Put is sent as a write into the pipe was:
	// neither says the engine read it. A line the writer fails later is
	// undone under mu, and only while its engine is still this session's:
	// the next engine's marks are its own.
	eng := s.eng
	late := func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		same := s.eng == eng
		if failed != nil {
			failed(same) // the command's, engine or none (pushItem clears its mark)
		}
		if same {
			marks()
		}
	}
	ew := s.writer()
	if err := ew.put(engLine{b: append(b, '\n'), kind: commandKind(c), undo: late, wrote: wrote}); err != nil {
		marks()
		if errors.Is(err, errEngineFull) {
			if !ew.full {
				ew.full = true
				log.Printf("dund: session %s: %v; commands are refused until it reads", s.id, err)
			}
		}
		return fmt.Errorf("send to engine: %w", err)
	}
	s.pullPerson(c, out) // after the put: a refused write voids nothing
	if user {
		s.asked = true
	}
	return nil
}

// sayGaveUp tells the person, once a give-up (mu held), that the work
// queued for the session waits: nothing restarts it (exited, ownerNow)
// until they send or restart. sayStuck's channel. The parent waits on.
func (s *session) sayGaveUp() {
	s.actMu.Lock()
	n := s.wakingQueued()
	s.actMu.Unlock()
	if n == 0 {
		return
	}
	s.log.Append(proto.NewEvent(&proto.Notification{Kind: "service",
		Text: fmt.Sprintf("The engine gave up after %d restarts; %d items wait. Send a message or restart to retry.", s.restarts, n)}))
}

// personRetry is the person's message, answer or restart: a session that
// gave up (its restarts ran out) or whose start failed may start again
// (mayStart), its restart count from zero.
func (s *session) personRetry() {
	s.mu.Lock()
	if s.gaveUp {
		s.gaveUp, s.restarts = false, 0
	}
	s.mu.Unlock()
	s.setStartFailed(false)
}

// stuckText is the session's line for work that waits on an engine its
// stop could not end (sayStuck).
const stuckText = "The engine did not stop; your message waits until it ends."

// sayStuck tells the person, once a stop, that what waits for the next
// engine waits on a stuck one (mu held): its end starts the next.
func (s *session) sayStuck() {
	if !s.stuck || s.stuckSaid {
		return
	}
	s.actMu.Lock()
	waiting := s.queuedWakes()
	s.actMu.Unlock()
	if !waiting {
		return
	}
	s.stuckSaid = true
	s.log.Append(proto.NewEvent(&proto.Notification{Kind: "service", Text: stuckText}))
}

// stop asks the engine to end and waits for it, killing it after a grace
// period. The session stays registered; the next command starts it again.
// It returns once the session's reader (readEvents) has ended, or, the
// killed process not exiting, after one more stopGrace: then, dund
// closing, the reader is told to drop its exit writes, so nothing of the
// engine writes past Service.Close.
func (s *session) stop() { s.stopEngine(false) }

// stopEngine is stop; paused: the queue's yield of an owner paused at its
// budget (StopOwner, plansvc.YieldPaused), decided while it was paused,
// whenever this runs (stopPaused).
func (s *session) stopEngine(paused bool) {
	s.lockSettled() // a start under way: its engine is the one stopped
	eng, done := s.eng, s.engDone
	s.stopping = true
	s.actMu.Lock()
	s.engineOwed = false // a crash's restart owed is not made after a stop
	if eng != nil && paused {
		s.stopPaused = true
	}
	s.actMu.Unlock()
	if eng != nil {
		// Put, never written here: an engine not reading its input would
		// block the stop before its timer (enginewriter.go). A full queue
		// skips it: the kill below ends the engine.
		_ = s.writer().put(engLine{b: []byte(`{"type":"stop"}` + "\n"), kind: "Stop"})
	}
	s.mu.Unlock()
	if eng == nil {
		return
	}
	select {
	case <-done:
	case <-time.After(stopGrace):
		eng.Kill()
		// A process outside the group (one that made its own) can still
		// hold stdout open. dund then closes its read side: the reader
		// ends, and the stop with it. A stop that never returns keeps the
		// pidfile and blocks the next dund from starting; one that returns
		// with the reader running lets it write after Close (the session's
		// log, the registry, the plan's records).
		select {
		case <-done:
		case <-time.After(stopGrace):
			log.Printf("dund: session %s: engine killed but its output never closed; closing it", s.id)
			if oc, ok := eng.(outputCloser); ok {
				oc.closeOutput()
			}
			// Bounded too: a killed process stuck in the kernel (a hung
			// NFS or FUSE mount) never exits, and Wait with it. The stop
			// goes on. dund closing, the reader drops its exit writes
			// (dropFor): it takes exitMu for them, so none is under way
			// past this. Else they run late, when the process exits: the
			// session's end, its plan slot given back.
			select {
			case <-done:
			case <-time.After(stopGrace):
				pid := 0
				if p, ok := eng.(pider); ok {
					pid = p.PID()
				}
				if !s.svc.isClosing() {
					log.Printf("dund: session %s: engine %d did not exit after kill; going on, its end comes when it exits", s.id, pid)
					s.mu.Lock()
					if s.eng == eng {
						s.stuck = true
						s.sayStuck()
					}
					s.mu.Unlock()
					return
				}
				log.Printf("dund: session %s: engine %d did not exit after kill; going on, its reader is told to drop writes", s.id, pid)
				s.exitMu.Lock()
				s.dropFor = done
				s.exitMu.Unlock()
			}
		}
	}
}

// subscribe returns what a client needs to catch up after seq after of
// epoch epoch — the kept events, or a snapshot when they are gone or the seq
// is another log's (the service restarted since) — and the live stream. An
// empty epoch is this log's.
func (s *session) subscribe(after uint64, epoch string) (*proto.Event, []proto.Event, *proto.Subscription, error) {
	return s.subscribeRecord(after, epoch, 0, 0)
}

// subscribeRecord is subscribe whose snapshot, when recAfter is set, has
// only the record's entries after record seq recAfter, at most recMax,
// when the record can say them (harness.HistoryAfter); the snapshot then
// says RecordAfter. Otherwise it is subscribe's.
func (s *session) subscribeRecord(after uint64, epoch string, recAfter uint64, recMax int) (*proto.Event, []proto.Event, *proto.Subscription, error) {
	s.touch()
	s.mu.Lock()
	s.claimed = time.Time{} // its client is here: the subscription holds it now
	partial := s.logPartial
	s.mu.Unlock()
	var replay []proto.Event
	var sub *proto.Subscription
	err := errEpoch
	// From the start of a log that starts mid-conversation: the kept events
	// hold no history, so the client would show none (USER 2026-11-19: an
	// empty screen after an upgrade). A snapshot carries it.
	if (epoch == "" || epoch == s.log.Epoch()) && !(after == 0 && partial) {
		replay, sub, err = s.log.Subscribe(after, subBuffer)
		if err == nil && len(replay) <= maxReplay {
			return nil, replay, sub, nil
		}
		if err == nil {
			// A long backlog (a turn streams an event per token) goes as a
			// snapshot: the conversation and the current state, not thousands
			// of deltas that only rebuild it.
			sub.Close()
			err = proto.ErrGap
		}
	}
	if err != errEpoch && !errors.Is(err, proto.ErrGap) && !errors.Is(err, proto.ErrFuture) {
		return nil, nil, nil, err
	}
	// The ordered load (docs/dun-acp.md "The incremental load", R3): the
	// log's last seq first, then the conversation (the record's tail after
	// recAfter, or the whole history) up to the record's line R. The
	// engine sends an entry's event after its write, so an entry the read
	// has (at or below R) has its event at or below last, or after it and
	// dropped from the replay by its seq (afterRecord); an entry after R
	// has its event after last.
	last, idle := s.idleLast()
	if !idle {
		recAfter = 0 // only an idle session loads by record seq: the full path
	}
	if f := afterLast; f != nil {
		f()
	}
	h := s.historyRead(recAfter, recMax)
	// Last before State: a state event newer than last is sent twice (once
	// here, once replayed); the copy here is marked replayed, so a client
	// shows no note for it. One older than the state read would otherwise
	// be lost.
	state := s.log.State()
	for i := range state {
		state[i].Replayed = true
	}
	// A restored question is no engine event a snapshot keeps: it goes with
	// the state, so a client that reconnects after the restart shows it.
	s.actMu.Lock()
	if evs := s.restoredEvs; len(evs) > 0 {
		state = append(state, evs...)
		slices.SortFunc(state, func(a, b proto.Event) int { return cmp.Compare(a.Seq, b.Seq) })
	}
	s.actMu.Unlock()
	replay, sub, err = s.log.Subscribe(last, subBuffer)
	if err != nil {
		return nil, nil, nil, err
	}
	replay = afterRecord(h.sent, replay, h.r)
	sn := &proto.Snapshot{After: last, Items: historyItems(h.sent), State: state}
	if h.recOK {
		sn.RecordAfter, sn.OpenCalls = recAfter, h.tail.Open
		for _, d := range h.tail.Dropped {
			sn.Dropped = append(sn.Dropped, proto.DroppedEntry{Seq: d.Seq})
		}
	}
	snap := proto.NewEvent(sn)
	snap.Session, snap.Epoch, snap.TS = s.id, s.log.Epoch(), time.Now()
	return &snap, replay, sub, nil
}

// snapshotHistory is what a snapshot sends of the conversation: sent,
// the record's entries after recAfter when recOK (tail), else the whole
// history; r is the record's line the read reached (R).
type snapshotHistory struct {
	sent  []harness.HistoryItem
	tail  harness.RecordTail
	recOK bool
	r     uint64
}

// idleLast is the log's last seq, and whether the session was idle then:
// no turn (one starts at its received message's echo), no question, no message
// queued (docs/dun-acp.md "The incremental load", only when idle). Both
// are read under actMu. track moves the state under actMu before the
// event's Append, so the state may be newer than last: a turn's echo the
// state has and last does not makes the load the full path, and comes in
// the replay.
func (s *session) idleLast() (uint64, bool) {
	s.actMu.Lock()
	defer s.actMu.Unlock()
	return s.log.Last(), !s.inTurn && !s.waitingOther && !s.asking && s.queuedMsgs == 0
}

// afterLast, when set, runs after the snapshot takes the log's last seq
// and before it reads the conversation (a test's: an entry written then).
var afterLast func()

// historyRead reads the conversation for a snapshot: with recAfter the
// record's tail after it (harness.HistoryAfter) when the record can say
// it, else the whole history; and R. One read: what the engine writes
// during it is dropped from the replay by seq (afterRecord).
func (s *session) historyRead(recAfter uint64, recMax int) snapshotHistory {
	file := harness.SessionFile(s.workspace, s.id)
	var h snapshotHistory
	if recAfter > 0 {
		if h.tail, h.recOK = harness.HistoryAfter(file, recAfter, recMax); h.recOK {
			h.sent, h.r = h.tail.Items, h.tail.Last
		}
	}
	if !h.recOK {
		h.sent, h.r = harness.SessionHistoryAt(file)
	}
	return h
}

// afterRecord is the replay after a snapshot whose read reached record
// line r: every event after last but the entry events the read has (a
// record seq at or below r), each with the deltas (token, reasoning)
// since the entry event before it, and a delivered's echoes, by id. The
// deltas of a turn no entry took (an interrupt's) and an echo whose
// message is not in the read (queued) stay. An entry event with no seq
// (an older engine's) and an echo with none are dropped by the items
// (sentBy). A received message's echo has its record line's seq: dropped
// by it, as an entry event.
func afterRecord(items []harness.HistoryItem, replay []proto.Event, r uint64) []proto.Event {
	drop := make([]bool, len(replay))
	var deltas []int
	echoes := map[string]int{}
	for i, ev := range replay {
		switch p := ev.Payload.(type) {
		case *proto.Token, *proto.Reasoning:
			deltas = append(deltas, i)
		case *proto.UserEcho:
			if ev.RecordSeq > 0 { // a received message's echo: an entry event (its record line)
				drop[i] = ev.RecordSeq <= r
				continue
			}
			if p.ID != "" {
				echoes[p.ID] = i
			}
		case *proto.Done:
			deltas = deltas[:0]
		case *proto.Delivered, *proto.Message, *proto.ToolCall, *proto.ToolResult:
			if ev.RecordSeq == 0 {
				continue // byItems
			}
			if ev.RecordSeq <= r {
				drop[i] = true
				for _, j := range deltas {
					drop[j] = true
				}
				if d, ok := p.(*proto.Delivered); ok {
					for _, id := range append(slices.Clone(d.IDs), d.Entry) {
						if j, ok := echoes[id]; ok {
							drop[j] = true
						}
					}
				}
			}
			deltas = deltas[:0]
		}
	}
	has := sentBy(items)
	out := replay[:0:0]
	for i, ev := range replay {
		if drop[i] || (byItems(ev) && has(ev)) {
			continue
		}
		out = append(out, ev)
	}
	return out
}

// byItems: ev is dropped by the snapshot's items when they have its
// entry (sentBy): an entry event or an echo with no seq.
func byItems(ev proto.Event) bool {
	switch ev.Payload.(type) {
	case *proto.UserEcho, *proto.Delivered, *proto.Message, *proto.ToolCall, *proto.ToolResult:
		return ev.RecordSeq == 0 // an echo with a seq is a received message's: by its seq
	}
	return false
}

// sentBy says whether the items hold ev's entry: a user message by its
// id, a tool call or result by its call_id, a reply by its id. For the
// events with no record seq: an echo, an older engine's entry event.
func sentBy(items []harness.HistoryItem) func(proto.Event) bool {
	users, calls, results, replies := map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]bool{}
	lastReply := ""
	for _, it := range items {
		switch it.Kind {
		case "user":
			users[it.ID] = it.ID != ""
		case "tool_call":
			calls[it.CallID] = it.CallID != ""
		case "tool_result":
			results[it.CallID] = it.CallID != ""
		case "assistant":
			replies[it.ID] = it.ID != ""
			lastReply = it.Content
		}
	}
	return func(ev proto.Event) bool {
		switch p := ev.Payload.(type) {
		case *proto.UserEcho:
			return users[p.ID]
		case *proto.ToolCall:
			return calls[p.CallID]
		case *proto.ToolResult:
			return results[p.CallID]
		case *proto.Message:
			// Fallback, for an engine older than reply ids: a reply equal to
			// the last one in the items is taken for it (a repeated reply
			// is dropped wrongly; ids fixed that).
			return replies[p.ID] || (p.ID == "" && lastReply != "" && p.Content == lastReply)
		}
		return false
	}
}

// errEpoch: a seq from another log than this one.
var errEpoch = errors.New("seq from another epoch")

func historyItems(items []harness.HistoryItem) []proto.HistoryItem {
	out := make([]proto.HistoryItem, 0, len(items))
	for _, it := range items {
		out = append(out, proto.HistoryItem{Kind: it.Kind, ID: it.ID, Queued: it.Queued, IsError: it.IsError, Content: it.Content, Tool: it.Tool, CallID: it.CallID, Args: it.Args, Agent: it.Agent, Edits: fileEdits(it.Edits), TitleForUser: it.TitleForUser, Tag: it.Tag, RecordSeq: it.RecordSeq})
	}
	return out
}

// fileEdits is a history item's file edits as the protocol carries them.
func fileEdits(edits []harness.FileEdit) []proto.FileEdit {
	if len(edits) == 0 {
		return nil
	}
	out := make([]proto.FileEdit, len(edits))
	for i, e := range edits {
		out[i] = proto.FileEdit(e)
	}
	return out
}
