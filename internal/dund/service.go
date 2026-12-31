// Package dund is the session service: it runs each dun session's engine as
// a child process, numbers and keeps the session's events, and lets any
// number of clients — the TUI, a browser, a phone — attach to a session,
// send it commands and follow it live. Sessions outlive their clients.
//
// A session belongs to the principal that created it and is visible only to
// its members (the owner, for now). Each member keeps its own UI state per
// session, shared by that member's devices and by no one else.
package dund

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/iodesystems/dun/internal/datapolicy"
	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/internal/procstat"
	"github.com/iodesystems/dun/internal/yourasks"

	"github.com/iodesystems/dun/internal/bgwork"
	"github.com/iodesystems/dun/internal/fsutil"
	"github.com/iodesystems/dun/internal/grant"
	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/sandbox"
	"github.com/iodesystems/dun/proto"
)

// createTimeout bounds how long a new engine may take to name its session.
// Starting tool servers takes seconds; a docker image pull can take longer.
const createTimeout = 3 * time.Minute

var (
	ErrNoSession = errors.New("no such session")
	ErrNotMember = errors.New("not a member of that session")
)

// Service is the session registry.
type Service struct {
	// registryWriter replaces the registry's write (a test's; nil: the
	// atomic write).
	registryWriter atomic.Pointer[func(path string, b []byte) error]
	// pullRunning: a pullAnswerAll pass runs; pullAgain: one more is asked
	// for after it (pullAnswerSoon). Under pullMu.
	pullMu                 sync.Mutex
	pullRunning, pullAgain bool
	dir                    string // registry and UI state live here
	spawner                Spawner

	// bg is the work run off its caller's goroutine that writes (the
	// registry, a session's log, a plan's state): Close waits for it.
	bg bgwork.Group

	// starts are the engine starts under way (engineSlot): at most
	// maxEngineStarts at once.
	starts       chan struct{}
	startWaiting atomic.Int32

	// helloBusy is Busy as hello says it (HelloBusy).
	helloBusy struct {
		mu      sync.Mutex
		pending chan struct{}
		last    bool
	}

	// saveMu orders registry writes: two at once shared one temp file, and
	// the one that read the registry first could land last.
	saveMu sync.Mutex

	mu       sync.Mutex
	sessions map[string]*session
	// hosted are the sub-agent sessions dund has made (hosted.go), by id
	// <parent>.<n>: in no registry, their parent's.
	hosted  map[string]*session
	closing bool
	done    chan struct{} // closed by Close
	// stoppingTree counts the StopTree calls under way on each session
	// (stoptree.go): spawnOwner refuses a spawn by one. Guarded by mu.
	stoppingTree map[string]int
	// trees pairs dund's stop-all controls with their answers (stoptree.go).
	trees treeStops

	up upgrader // a pending restart into a new build (upgrade.go)
	// stopWhy is a planned stop's reason, once PrepareStop began (until it
	// fails). Guarded by mu.
	stopWhy string

	// sched holds and fires the scheduled messages and loops (schedule.go).
	sched *scheduler
	// notices wait here for a session whose engine is not running
	// (planHost.Tell), for its next message or wake.
	notices plansvc.Inbox
	// asks keeps the open asks on plan steps (plansvc; planasks.go).
	asks *plansvc.Asks
	// modelGrants are the person's answers to model asks (modelask.go).
	modelGrants *plansvc.ModelGrants
	// heard is the person's words to each session, from their own clients
	// (sendPerson): what a proposal's chat's reading is checked against
	// (planasks.go interpret).
	heard plansvc.Heard
	// yours keeps the person's asks: their questions and requests
	// (internal/yourasks; yourasks.go).
	yours *yourasks.Store
	// procs samples running jobs' process groups for job_usage (jobusage.go).
	procs procstat.Sampler

	// peerSent is when each (sender, target) pair's recent dun_msg went, for
	// the rate limit (peer.go). Guarded by mu.
	peerSent map[[2]string][]time.Time
	// peerWoke is when each pair's waking messages went, and peerHops the
	// last one's person counts (peer.go, peerWake). Guarded by mu.
	peerWoke map[[2]string][]time.Time
	peerHops map[[2]string]peerHop
	// boxes are the listeners (dun msg --name), and those a restart kept,
	// by owner and name (mailbox.go).
	boxes map[[2]string]*mailbox
	// gwh is the MCP gateway, started on first use (mcpgw.go).
	gwh gatewayHolder
	// peerDone remembers the mutating peer requests done (peerdone.go).
	peerDone *peerDone
	// resuming are the saved sessions a Create is resuming now, by id, each
	// closed when that Create ends (create). Guarded by mu.
	resuming map[string]chan struct{}
	// resumed is closed when the start's resumeFlagged has run: a test
	// waits on it before it says a session was not woken.
	resumed chan struct{}
	// plans are the plan owners' running slots and their queue
	// (plansvc.Queue; planslots.go).
	plans *plansvc.Queue
	// live runs the sessions' watches and artifacts (live.go).
	live *plansvc.Live
	// xneeds resolves and delivers the needs between its sessions' plans
	// (plansvc.XNeeds; planneeds.go), xsync coalesces its syncs.
	xneeds *plansvc.XNeeds
	xsync  coalescer
	// saves coalesces the registry saves asked off a caller's goroutine
	// (saveRegistrySoon): one in flight, one more owed.
	saves coalescer
	// cfgw watches the config files engines read at start (configwatch.go);
	// nil when not watched. Guarded by mu.
	cfgw *configWatch
	// models are the principals' models of the host (model.go).
	models modelHub
	// subj is the subject map's single flight and its subject-edit
	// answers (subject.go).
	subj subjects
	// settle is the tree-settled check's lock, and n the client-owned
	// sessions it watches (clientrun.go).
	settle struct {
		mu sync.Mutex
		n  atomic.Int32
	}
	// actRuns keeps one start of an item's acts at a time (acts.go).
	actRuns actRuns
}

// New opens the registry in dir, loading the sessions it lists. Their engines
// start on first use.
func New(dir string, spawner Spawner) (*Service, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("dund: %w", err)
	}
	s := &Service{dir: dir, spawner: spawner, sessions: map[string]*session{}, done: make(chan struct{}), resumed: make(chan struct{}),
		starts:   make(chan struct{}, maxEngineStarts),
		peerDone: loadPeerDone(dir), boxes: loadBoxes(dir, time.Now())}
	s.up.init()
	s.initPlans()
	sched, err := loadScheduler(filepath.Join(dir, "schedule.json"), time.Now)
	if err != nil {
		return nil, err
	}
	s.sched = sched
	sched.busy = func(id string) bool {
		s.mu.Lock()
		ses := s.sessions[id]
		s.mu.Unlock()
		// Loaded too: busy is read from the engine's events, and an engine
		// stopped mid-turn sent no done to clear it.
		return ses != nil && ses.loaded() && ses.busy()
	}
	// An idle loop's trigger, asked on the minute tick: the session out of
	// a turn for its after, and with no child of it running or waiting
	// (session.loopIdle).
	sched.idle = func(id string, after time.Duration, endedAfter time.Time) bool {
		s.mu.Lock()
		ses := s.sessions[id]
		s.mu.Unlock()
		return ses != nil && ses.loopIdle(after, endedAfter)
	}
	sched.deliver = s.deliverScheduled
	sched.gate = s.runGate
	// A pending upgrade holds every firing (schedule.go); failUpgrade pokes
	// the scheduler when the hold ends without a restart.
	sched.held = func() bool { return s.UpgradeStatus() != nil }
	recs, err := s.loadRegistry()
	if err != nil {
		return nil, err
	}
	dropped := 0
	for _, r := range recs {
		ses := &session{svc: s, id: r.ID, workspace: r.Workspace, owner: r.Owner,
			members: r.Members, args: r.Args, persist: r.Persist, resume: r.Resume, restored: r.Ask,
			resumeQuiet: r.ResumeQuiet, continued: r.Continued, queued: queuedIn(r.Queued, r.Held),
			fallback: r.Fallback, log: s.newLog(r.ID), shown: true}
		if r.Origin != nil {
			ses.origin = *r.Origin
		}
		ses.spawnedBy, ses.grant, ses.child = r.SpawnedBy, r.Grant, r.Child
		ses.planUntil, ses.spend = r.PlanUntil, r.Budget
		ses.ownWT = hasFlag(r.Args, "--worktree")
		// A session nothing was ever asked in is not kept (USER 2026-10-22);
		// no engine runs yet, so it can simply be left out. One with a
		// message queued for now is: that message is its first.
		if !ses.persist && !ses.hasMessages() && !sched.has(r.ID) && len(r.Queued) == 0 && len(r.Held) == 0 {
			ses.log.Close()
			dropped++
			continue
		}
		s.sessions[r.ID] = ses
	}
	// The engines an earlier dund left running (an upgrade's restart) are
	// taken back first: their sessions are mid-turn for a reason, not cut.
	adopted := map[string]bool{} // and blocked: adoptAll
	if ad, ok := spawner.(Adopter); ok {
		adopted = s.adoptAll(ad)
	}
	// A session whose transcript ended mid-turn without a recorded stop was
	// working when dund last died (a crash records nothing): woken the same
	// way, and said so.
	for _, ses := range s.sessions {
		// A question the stopped engine kept: its next engine asks it again,
		// and the turn goes on from the answer (harness replay.go).
		if !adopted[ses.id] && ses.restored == nil && questionPending(ses.workspace, ses.id) {
			ses.reask = true
			continue
		}
		if !adopted[ses.id] && ses.resume == "" && ses.restored == nil && crashedMidTurn(ses.workspace, ses.id) {
			ses.resume = resumeMessage("dund stopped unexpectedly (a crash, or it was killed)", true, nil, nil, nil)
			// The turn that crashed it was dund's own continue: not again.
			ses.resumeQuiet = ses.continued
		}
	}
	if dropped > 0 {
		if err := s.saveRegistry(); err != nil {
			return nil, err
		}
	}
	s.bg.Go(s.reapIdle)
	s.planLoad() // the plan owners that wait for a slot, oldest first
	s.bg.Go(func() { s.plans.Loop(s.done) })
	s.planXSyncAll()       // a need whose other step moved while dund was down
	s.bg.Go(s.liveLoadAll) // their watches and artifacts (live.go)
	s.reopenPending()      // the approvals whose acts were pending when dund stopped, before any answer (acts.go)
	s.bg.Go(s.replayActs)  // the acts recorded and not yet started (acts.go)
	s.bg.Go(func() {
		defer close(s.resumed)
		s.resumeFlagged()
		s.planPoke()
	})
	sched.start(s.done)
	return s, nil
}

// idleCheck is how often idle engines are looked for.
var idleCheck = time.Minute

// reapIdle stops engines that have sat idle for idleStop, until Close.
func (s *Service) reapIdle() {
	t := time.NewTicker(idleCheck)
	defer t.Stop()
	for {
		select {
		case <-s.done:
			return
		case <-t.C:
		}
		s.reapOnce()
	}
}

// reapOnce stops the engines that have sat idle long enough: idleStop for
// any session, emptyStop for one nothing was asked in (which is then
// forgotten).
func (s *Service) reapOnce() {
	type stop struct {
		ses *session
		why string
	}
	s.mu.Lock()
	var idle []stop
	for _, ses := range s.sessions {
		switch {
		case ses.persists():
		case ses.idle(idleStop):
			idle = append(idle, stop{ses, "idle for " + idleStop.String()})
		// Nothing ever asked in it and nobody watching: a dun opened and
		// left (ctrl+c only detaches). It goes sooner than the idle stop,
		// so they do not pile up (USER 2026-10-22).
		case ses.idle(emptyStop) && !ses.hasMessages():
			idle = append(idle, stop{ses, "nothing asked in " + emptyStop.String()})
		}
	}
	s.mu.Unlock()
	for _, st := range idle {
		st.ses.log.Append(proto.NewEvent(&proto.EngineState{State: "stopping", Reason: st.why}))
		st.ses.stop()
		s.dropIfEmpty(st.ses)
	}
}

func (s *Service) isClosing() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closing
}

// Create starts an engine in workspace and registers the session it names,
// owned by principal.
//
// resume, when set, adopts that existing conversation; if the service already
// has it, its id comes back (to a member) and nothing is spawned.
func (s *Service) Create(principal, workspace string, args []string, resume string) (string, error) {
	return s.create(principal, workspace, args, resume, false, nil)
}

// ErrSessionTaken refuses a CreateNamed whose id is taken.
var ErrSessionTaken = errors.New(proto.ErrSessionTaken)

// CreateNamed is Create of a new session under id, made by the client
// (proto.ValidDeviceSessionID): the engine starts under it (as a resume
// of a conversation that has no transcript yet). An id not of that shape
// is refused, and so is a taken one: a session dund has, one another
// Create is starting or resuming (waited for first, so a client that asks
// again then loads it), or a transcript in the workspace.
func (s *Service) CreateNamed(principal, workspace string, args []string, id string) (string, error) {
	return s.createNamed(principal, workspace, args, id, nil)
}

// createNamed is CreateNamed; co, a client-run session's settings
// (clientrun.go).
func (s *Service) createNamed(principal, workspace string, args []string, id string, co *clientOpts) (string, error) {
	if !proto.ValidDeviceSessionID(id) {
		return "", fmt.Errorf("session id %q is not a device-made id (YYYYMMDD-HHMMSS-xxxxxxxx)", id)
	}
	if err := checkArgsFor(args, co.clientRun()); err != nil {
		return "", err
	}
	ws, err := NormalizeWorkspace(workspace)
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	_, have := s.sessions[id]
	busy := s.resuming[id]
	if !have && busy == nil {
		if s.resuming == nil {
			s.resuming = map[string]chan struct{}{}
		}
		done := make(chan struct{})
		s.resuming[id] = done
		defer func() {
			s.mu.Lock()
			delete(s.resuming, id)
			s.mu.Unlock()
			close(done)
		}()
	}
	s.mu.Unlock()
	if busy != nil {
		select {
		case <-busy:
		case <-time.After(createTimeout + 10*time.Second):
		}
		return "", ErrSessionTaken
	}
	if have {
		return "", ErrSessionTaken
	}
	if _, err := os.Stat(harness.SessionFile(ws, id)); err == nil {
		return "", ErrSessionTaken
	}
	return s.spawnSession(principal, ws, args, "", id, false, co)
}

// create is Create; claimed hands the new session out as taken (claim), set
// before it is in s.sessions where CreateOrReuse looks: claimed after, a
// second client asking in between got the same session. co is a client-run
// session's settings (clientrun.go), nil for any other.
func (s *Service) create(principal, workspace string, args []string, resume string, claimed bool, co *clientOpts) (string, error) {
	if err := checkArgsFor(args, co.clientRun()); err != nil {
		return "", err
	}
	if resume != "" {
		if _, err := s.Get(principal, resume); err == nil {
			return resume, nil
		}
		s.mu.Lock()
		ses, taken := s.sessions[resume]
		busy := s.resuming[resume]
		if !taken && busy == nil {
			// Two clients resuming one saved conversation at once (an editor
			// and the desk) would start two engines on one transcript: the
			// second waits for the first and then finds it running.
			if s.resuming == nil {
				s.resuming = map[string]chan struct{}{}
			}
			done := make(chan struct{})
			s.resuming[resume] = done
			defer func() {
				s.mu.Lock()
				delete(s.resuming, resume)
				s.mu.Unlock()
				close(done)
			}()
		}
		s.mu.Unlock()
		if taken {
			// Another Create of it registered it since the Get: this
			// principal's, it is running now; else someone else's.
			if ses.isMember(principal) {
				return resume, nil
			}
			return "", ErrNoSession
		}
		if busy != nil {
			select {
			case <-busy:
			case <-time.After(createTimeout + 10*time.Second):
				return "", fmt.Errorf("session %s is being resumed by another client", resume)
			}
			return s.create(principal, workspace, args, resume, claimed, co)
		}
	}
	workspace, err := NormalizeWorkspace(workspace)
	if err != nil {
		return "", err
	}
	return s.spawnSession(principal, workspace, args, resume, "", claimed, co)
}

// spawnSession starts an engine in workspace and registers the session it
// names: resume, an existing conversation; want, a new one under that id
// (CreateNamed); neither, a new one the engine names. co: a client-run
// session's engine start and lifetime (clientrun.go), nil for any other.
func (s *Service) spawnSession(principal, workspace string, args []string, resume, want string, claimed bool, co *clientOpts) (string, error) {
	if s.isClosing() {
		return "", errors.New(proto.ErrServiceClosing)
	}
	spawnArgs := slices.Clone(args)
	what := "a new session in " + workspace
	if resume != "" {
		spawnArgs = append(spawnArgs, "--resume", resume)
		what = "session " + resume
	}
	if want != "" {
		// The engine starts under the id: with no transcript, a resume
		// is a new conversation (cmd/dun: --resume names the session file).
		spawnArgs = append(spawnArgs, "--resume", want)
	}
	// Held until the engine has named its session: the start is the
	// handshake, not only the exec.
	release, err := s.engineSlot(what)
	if err != nil {
		return "", err
	}
	defer release()
	seen := s.cfgWatch().seen(workspace) // before the spawn: the engine reads it after
	var ce *ClientEngine
	if co != nil {
		ce = co.eng
	}
	eng, err := s.spawnEngine(workspace, spawnArgs, ce)
	if err != nil {
		return "", err
	}
	// The engine names the session; everything before that is kept and
	// replayed into the session's log once it has a name.
	type named struct {
		id      string
		early   []proto.Event
		failure string
	}
	sc := newScanner(eng.Stdout())
	got := make(chan named, 1)
	go func() {
		var n named
		for sc.Scan() {
			ev, ok := decodeEvent(sc.Bytes())
			if !ok {
				continue
			}
			n.early = append(n.early, ev)
			if p, ok := ev.Payload.(*proto.Session); ok {
				n.id = p.ID
				break
			}
			if p, ok := ev.Payload.(*proto.Error); ok && p.Fatal {
				n.failure = p.Error
			}
		}
		got <- n
	}()
	var n named
	select {
	case n = <-got:
	case <-time.After(createTimeout):
		eng.Kill()
		return "", fmt.Errorf("engine did not start a session within %s", createTimeout)
	}
	if n.id == "" {
		eng.Kill()
		_ = eng.Wait()
		if n.failure != "" {
			return "", fmt.Errorf("engine failed to start: %s", n.failure)
		}
		return "", errors.New("engine exited before naming its session")
	}
	if want != "" && n.id != want {
		eng.Kill()
		_ = eng.Wait()
		return "", fmt.Errorf("the engine named its session %s, not %s", n.id, want)
	}
	ses := &session{svc: s, id: n.id, workspace: workspace, owner: principal,
		members: []string{principal}, args: slices.Clone(args), log: s.newLog(n.id)}
	if co != nil {
		ses.clientEng, ses.clientOwned, ses.clientRun = co.eng, co.owned, co.clientRun()
	}
	ses.mu.Lock()
	for _, ev := range n.early {
		ses.log.Append(ev)
	}
	ses.attach(eng, sc, seen)
	if claimed {
		ses.claimed = time.Now()
	}
	ses.mu.Unlock()
	if claimed {
		ses.touch() // as claim does: the hold counts from now
	}

	s.mu.Lock()
	s.sessions[n.id] = ses
	s.mu.Unlock()
	if ses.clientOwned {
		s.watchSettled(ses)
	}
	return n.id, s.saveRegistry()
}

// reuseHold is how long a session handed out by CreateOrReuse counts as
// taken although nobody has subscribed to it yet: the client subscribes in
// its next command, and a second client asking in between must not get the
// same session. A subscribe ends the hold; a client that never comes ends it
// after this.
var reuseHold = 30 * time.Second

// CreateOrReuse is Create for a plain `dun`: it hands back principal's most
// recent session in workspace that no client is attached to, and creates one
// only when there is none. Reused reports which happened.
//
// A session qualifies when its workspace is the same directory (a session in
// another worktree or a subdirectory is another workspace), it was created
// with the same engine flags (a `dun --docker` does not land in a host
// session), no client is subscribed, and no other CreateOrReuse handed it out
// within reuseHold. The choice is made under the service lock, so two clients
// starting at once never get the same session. "Most recent" is by id, which
// is the creation time.
func (s *Service) CreateOrReuse(principal, workspace string, args []string) (id string, reused bool, err error) {
	if err := checkArgs(args); err != nil {
		return "", false, err
	}
	ws := filepath.Clean(workspace)
	s.mu.Lock()
	var pick *session
	for _, ses := range s.sessions {
		if ses.isMember(principal) && filepath.Clean(ses.workspace) == ws && ses.reusable(args) &&
			(pick == nil || ses.id > pick.id) {
			pick = ses
		}
	}
	if pick != nil {
		pick.claim()
	}
	s.mu.Unlock()
	if pick != nil {
		return pick.id, true, nil
	}
	// A new session is taken too, until its creator subscribes.
	id, err = s.create(principal, workspace, args, "", true, nil)
	return id, false, err
}

// Get is a session principal may use.
func (s *Service) Get(principal, id string) (*session, error) {
	if strings.ContainsAny(id, "#@:?") {
		// An address (proto.ParseAddress): this host's dun session. A step's
		// or an ask's address names no session to use (the old sub-agent
		// alias <owner>#N is a step now, never sub-agent N).
		a, err := proto.ParseAddress(id)
		if err != nil || a.Kind != "" || a.Step != "" || (a.Host != "" && a.Host != localHostName()) {
			return nil, ErrNoSession
		}
		id = a.ID
	}
	s.mu.Lock()
	ses, ok := s.sessions[id]
	s.mu.Unlock()
	if !ok {
		return s.getHosted(principal, id) // a sub-agent's (hosted.go)
	}
	if !ses.isMember(principal) {
		// Not found, not forbidden: whether a session exists is itself only
		// for its members to know.
		return nil, ErrNoSession
	}
	return ses, nil
}

// diskPerWorkspace bounds the on-disk transcripts List adds per workspace:
// the newest N by id. Each costs one stat, and a workspace holds hundreds.
const diskPerWorkspace = 20

// List is principal's sessions in proto.SessionBefore order: those in the
// registry, then, per workspace they run in, the newest transcripts on disk
// the registry does not hold (running=false: resumable from a client).
func (s *Service) List(principal string) []proto.SessionSummary {
	return s.list(principal, listSummaries, diskSessions)
}

// diskSession is a transcript on disk: its id and modification time.
type diskSession struct {
	id string
	mt time.Time
}

// diskSessions is workspace ws's newest asked-in transcripts on disk
// (List's: harness.ListAskedSessions, each one's time).
func diskSessions(ws string) []diskSession {
	var out []diskSession
	for _, id := range harness.ListAskedSessions(ws, diskPerWorkspace) {
		mt, _ := transcriptTime(ws, id)
		out = append(out, diskSession{id, mt})
	}
	return out
}

// list is List with its reads given: the registry's sessions' summaries
// and a workspace's transcripts on disk (the model's are kept, model.go).
func (s *Service) list(principal string, sums func([]*session) []proto.SessionSummary, disk func(ws string) []diskSession) []proto.SessionSummary {
	s.mu.Lock()
	var mine []*session
	have := map[string]bool{} // workspace + id, every session in the registry
	var wss []string
	seen := map[string]bool{}
	for _, ses := range s.sessions {
		have[ses.workspace+"\x00"+ses.id] = true
		if ses.isMember(principal) {
			mine = append(mine, ses)
			if !seen[ses.workspace] {
				seen[ses.workspace] = true
				wss = append(wss, ses.workspace)
			}
		}
	}
	s.mu.Unlock()
	out := sums(mine) // bounded: a session whose lock is held does not hold the list
	for _, r := range out {
		have[r.Workspace+"\x00"+r.ID] = true
	}
	for _, ws := range wss {
		// Newest id first, asked-in only (harness.SessionAsked), no sidecars.
		// Registry sessions are skipped after the limit: they count toward it.
		for _, d := range disk(ws) {
			if have[ws+"\x00"+d.id] {
				continue
			}
			out = append(out, proto.SessionSummary{ID: d.id, Workspace: ws, Owner: principal,
				Members: []string{principal}, LastActive: rfc3339(d.mt)})
		}
	}
	proto.SortSessions(out)
	return out
}

// Send routes a command to a session's engine, starting it if need be.
func (s *Service) Send(principal, id string, c proto.Command) error {
	ses, err := s.Get(principal, id)
	if err != nil {
		return err
	}
	ses.personEnded(c)
	if u, ok := c.Payload.(*proto.User); ok && automatic(u) {
		return ses.send(c) // a program's: a plan owner may queue it
	}
	said := s.personSaidOf(ses, c)
	err = ses.sendPerson(stampAnswer(c, principal))
	s.modelSaid(principal, ses.id, said, err) // in the model now (model.go)
	return err
}

// Poll returns the session's events after seq after (of epoch epoch; see
// proto.Subscribe) — waiting up to wait for
// the first one when there are none yet — at most max of them. A caller too
// far behind gets a snapshot first. For clients without a live stream.
func (s *Service) Poll(principal, id string, after uint64, epoch string, wait time.Duration, max int) (*proto.Event, []proto.Event, error) {
	ses, err := s.Get(principal, id)
	if err != nil {
		return nil, nil, err
	}
	snap, replay, sub, err := ses.subscribe(after, epoch)
	if err != nil {
		return nil, nil, err
	}
	defer sub.Close()
	// A viewer starts no session mayStart refuses: it reads its log.
	if err := ses.startIfMay(); err != nil {
		return nil, nil, err
	}
	if len(replay) == 0 && snap == nil && wait > 0 {
		t := time.NewTimer(wait)
		defer t.Stop()
		select {
		case ev, ok := <-sub.C():
			if ok {
				replay = append(replay, ev)
			}
		case <-t.C:
		}
		// What arrived with it (a turn is a burst) goes in the same answer.
	drain:
		for {
			select {
			case ev, ok := <-sub.C():
				if !ok {
					break drain
				}
				replay = append(replay, ev)
			default:
				break drain
			}
		}
	}
	if max > 0 && len(replay) > max {
		replay = replay[:max]
	}
	return snap, replay, nil
}

// Stream follows a session from after seq after (of epoch epoch; see
// proto.Subscribe): a snapshot first when the
// caller is too far behind, then the kept events, then live ones, on one
// channel that closes when ctx ends or the subscriber falls behind (resume
// from the last seq received). The engine is started if it is not running.
func (s *Service) Stream(ctx context.Context, principal, id string, after uint64, epoch string) (<-chan proto.Event, error) {
	ses, err := s.Get(principal, id)
	if err != nil {
		return nil, err
	}
	snap, replay, sub, err := ses.subscribe(after, epoch)
	if err != nil {
		return nil, err
	}
	if err := ses.startIfMay(); err != nil {
		sub.Close()
		return nil, err
	}
	out := make(chan proto.Event)
	// The upgrade status rides every stream, unsequenced: an HTTP client has
	// no service-level connection to get it on.
	upd := make(chan proto.UpgradeStatus, 16)
	unwatch := s.WatchUpgrade(func(st proto.UpgradeStatus) {
		select {
		case upd <- st:
		default:
		}
	})
	upgradeEv := func(st proto.UpgradeStatus) proto.Event {
		ev := proto.NewEvent(&st)
		ev.TS = time.Now()
		return ev
	}
	go func() {
		defer close(out)
		defer sub.Close()
		defer unwatch()
		send := func(ev proto.Event) bool {
			select {
			case out <- ev:
				return true
			case <-ctx.Done():
				return false
			}
		}
		if snap != nil && !send(*snap) {
			return
		}
		for _, ev := range replay {
			if !send(ev) {
				return
			}
		}
		if st := s.UpgradeStatus(); st != nil && !send(upgradeEv(*st)) {
			return
		}
		for {
			select {
			case st := <-upd:
				if !send(upgradeEv(st)) {
					return
				}
			case ev, ok := <-sub.C():
				if !ok || !send(ev) {
					return
				}
			case <-ctx.Done():
				return
			}
		}
	}()
	return out, nil
}

// Restart restarts a session's engine with new flags, on the same
// conversation.
func (s *Service) Restart(principal, id string, args []string) error {
	ses, err := s.Get(principal, id)
	if err != nil {
		return err
	}
	if err := checkArgsFor(args, ses.clientRun); err != nil {
		return err
	}
	ses.stop()
	ses.mu.Lock()
	// Another model or endpoint: clients replace the conversation quietly.
	if flagOf(ses.args, "--model") != flagOf(args, "--model") || flagOf(ses.args, "--url") != flagOf(args, "--url") {
		ses.switching = true
	}
	ses.actMu.Lock()
	ses.args = slices.Clone(args)
	ses.actMu.Unlock()
	ses.mu.Unlock()
	if err := s.saveRegistry(); err != nil {
		return err
	}
	ses.personRetry() // a restart is the retry: one that gave up starts too
	return ses.ensureRunning()
}

// RestartEngine stops a session's engine and starts it again at once, on
// the same flags and conversation (proto.RestartEngine): the way out of a
// wedged turn (Carl 2026-12-17). The stop is the engine's own (session.stop:
// its stop command, then a kill after stopGrace), so a question open in a
// replayable call is suspended and the new engine asks it again, with the
// same ask id (harness replay.go). Whatever else runs is ended: the person
// asked. Clients stay attached: the log is the session's, and the new
// engine's history comes with HistoryRestart. A sub-agent's session runs
// in its parent's engine and is refused.
func (s *Service) RestartEngine(principal, id string) error {
	ses, err := s.Get(principal, id)
	if err != nil {
		return fmt.Errorf("session %s: %w", id, err)
	}
	if ses.host != nil {
		return fmt.Errorf("session %s is a sub-agent of session %s and runs in its engine: restart %s", id, ses.host.id, ses.host.id)
	}
	ses.actMu.Lock()
	if ses.moving {
		ses.actMu.Unlock()
		return errors.New("this session's engine is being restarted already")
	}
	ses.moving = true
	ses.actMu.Unlock()
	ses.personEnded(proto.NewCommand("", &proto.Stop{})) // nothing continues the cut turn
	if err := ses.moveEngine("restarted (asked)"); err != nil {
		return fmt.Errorf("the engine stopped but did not start again: %w; the next message starts it", err)
	}
	return nil
}

// StopEngine stops a session's engine (proto.Stop from `dun session <id>
// stop`): the conversation is kept, an open replayable question is
// suspended and asked again when it next starts. A sub-agent's session is
// refused, as RestartEngine refuses it.
func (s *Service) StopEngine(principal, id string) error {
	ses, err := s.Get(principal, id)
	if err != nil {
		return fmt.Errorf("session %s: %w", id, err)
	}
	if ses.host != nil {
		return fmt.Errorf("session %s is a sub-agent of session %s and runs in its engine: stop %s", id, ses.host.id, ses.host.id)
	}
	ses.log.Append(proto.NewEvent(&proto.EngineState{State: "stopping", Reason: "stopped (asked)"}))
	ses.lockSettled() // an attach under way would clear it
	ses.personStopped = true
	ses.mu.Unlock()
	return s.Stop(principal, id)
}

// PruneEngines stops every engine of principal's sessions that nothing
// needs running (session.needs: no client following it, no turn, question,
// job or sub-agent, no /until run, no scheduled message, not persist; a
// spawned session's plan does not keep it: idleForPerson), and returns
// them; dry: only returns them. workspace, when
// set, limits it to that folder's sessions, ids (when any) to those. A
// busy session is never touched (`dun sessions stop --idle`).
func (s *Service) PruneEngines(principal, workspace string, ids []string, dry bool) []proto.PrunedEngine {
	var out []proto.PrunedEngine
	for _, ses := range s.all() {
		if !ses.isMember(principal) || ses.host != nil {
			continue
		}
		if len(ids) > 0 && !slices.Contains(ids, ses.id) {
			continue
		}
		if workspace != "" && filepath.Clean(ses.workspace) != filepath.Clean(workspace) {
			continue
		}
		ses.mu.Lock()
		running := ses.running
		ses.mu.Unlock()
		if !running || !ses.idleForPerson() {
			continue
		}
		ses.actMu.Lock()
		last := ses.lastActive
		ses.actMu.Unlock()
		out = append(out, proto.PrunedEngine{ID: ses.id, Workspace: ses.workspace, LastActive: rfc3339(last)})
	}
	slices.SortFunc(out, func(a, b proto.PrunedEngine) int { return strings.Compare(a.ID, b.ID) })
	if dry {
		return out
	}
	kept := out[:0]
	for _, p := range out {
		ses, err := s.Get(principal, p.ID)
		// Looked at again: a client may have come, or a turn begun, since.
		if err != nil || !ses.idleForPerson() {
			continue
		}
		ses.log.Append(proto.NewEvent(&proto.EngineState{State: "stopping", Reason: "pruned: idle, and no client follows it"}))
		ses.stop()
		s.dropIfEmpty(ses)
		kept = append(kept, p)
	}
	return kept
}

// MoveEngine restarts a session's engine on its flags and conversation so
// it runs the build dund starts engines on (proto.MoveEngine). An engine
// something holds is not moved unless force: the error names what holds it,
// and the move at idle (checkStale) takes it when that ends. A move already
// under way is that move.
func (s *Service) MoveEngine(principal, id string, force bool) error {
	ses, err := s.Get(principal, id)
	if err != nil {
		return err
	}
	if ses.clientOwned {
		return errors.New("move: this session ends with its client (a client-owned session): its engine does not move")
	}
	const why = "restarting it into dund's build (asked)"
	ses.actMu.Lock()
	if ses.moving {
		ses.actMu.Unlock()
		return nil
	}
	if held := ses.holders(); len(held) > 0 && !force {
		if ses.stale == "" {
			// Not adopted: no replay of an older dund's state to wait for
			// (live), only what holds it.
			ses.stale, ses.live = why, true
		}
		ses.staleAuto = false // asked: it moves, followed or not
		ses.actMu.Unlock()
		return fmt.Errorf("this session's engine is busy (%s): it moves when they finish; /upgrade now --force ends them and moves now",
			strings.Join(held, ", "))
	}
	ses.moving = true
	ses.actMu.Unlock()
	ses.moveEngine(why)
	return nil
}

// SetOrigin makes kind the origin of session id when it has none: the HTTP
// API's create says web, which no client_state would.
func (s *Service) SetOrigin(principal, id, kind string) {
	ses, err := s.Get(principal, id)
	if err != nil {
		return
	}
	ses.actMu.Lock()
	set := ses.setOriginLocked(proto.ClientState{Kind: kind})
	ses.actMu.Unlock()
	if set {
		_ = s.saveRegistry()
	}
}

// Forget stops a session's engine and removes the session: registry entry,
// log, every member's UI state. It cascades: every session under it by
// SpawnedBy goes first, deepest first (docs/sessions.md "The cascade";
// the person's confirmation listed them: Descendants).
func (s *Service) Forget(principal, id string) error {
	if _, err := s.Get(principal, id); err != nil {
		return err
	}
	gone := map[string]bool{id: true}
	cs := s.descendants(id)
	for _, c := range cs {
		gone[c.id] = true
	}
	for _, c := range cs {
		if err := s.forgetOne(principal, c.id, gone); err != nil {
			return fmt.Errorf("forget %s's child %s: %w", id, c.id, err)
		}
	}
	return s.forgetOne(principal, id, gone)
}

// undelivered tells the sender of each peer message in items, those of a
// session forgotten or ended (a `dun -p` run's), that it was not read; a
// sender in gone (forgotten or stopped with it) is not told. Every other item is the session's own (the person's message, a
// notice, a loop's firing) and goes with it, in dund's log.
func (s *Service) undelivered(principal, name string, items []proto.Command, handed string, gone map[string]bool) {
	for _, c := range items {
		m, ok := c.Payload.(*proto.PeerMsg)
		if !ok || m.Human || m.From == "" || gone[m.From] {
			log.Printf("dund: forget %s: item %s (%s) dropped unread", name, c.WorkItem, c.Type)
			continue
		}
		said := "Your message to " + name + " was not read: that session is gone."
		if c.WorkItem != "" && c.WorkItem == handed {
			// Its engine had it (handed, not yet committed): maybe read in part.
			said = "Your message to " + name + " was being read when the session was forgotten."
		}
		n := plansvc.Notice{Plan: name, Event: "not delivered", By: "dun", Wake: true,
			Body: []string{said, "It began: " + firstLine(m.Text)}}
		if err := (planHost{s}).Tell(principal, m.From, "", n); err != nil {
			log.Printf("dund: forget %s: tell %s its message was not read: %v", name, m.From, err)
		}
	}
}

// Descendants are the sessions under id by SpawnedBy, deepest first: what
// an archive, a forget or a delete of id takes with it, for the person's
// confirmation to list.
func (s *Service) Descendants(principal, id string) ([]string, error) {
	if _, err := s.Get(principal, id); err != nil {
		return nil, err
	}
	var out []string
	for _, c := range s.descendants(id) {
		out = append(out, c.id)
	}
	return out, nil
}

func (s *Service) forgetOne(principal, id string, gone map[string]bool) error {
	ses, err := s.Get(principal, id)
	if err != nil {
		return err
	}
	name := nameOr(s.sessionNames(principal)[id], id)
	ses.mu.Lock()
	ses.actMu.Lock()
	// Marked gone and out of the queue before the stop: a send in the
	// stop is refused and its sender told (refuseGone), and the engine's
	// end starts no other (startOwed).
	ses.deleting = true
	up := ses.spawnedBy
	items, handed := ses.queued, ses.handed
	ses.queued = nil
	ses.actMu.Unlock()
	ses.mu.Unlock()
	defer s.undelivered(principal, name, items, handed, gone)
	ses.stop()
	ses.log.Close()
	s.mu.Lock()
	delete(s.sessions, id)
	s.mu.Unlock()
	s.sched.dropSession(id)
	s.asks.DropSession(id)
	s.modelGrants.DropSession(id)
	s.passOverNamed(id, name, up, "deleted") // the asks that waited on it go up the chain
	s.plans.Forget(id)
	s.live.Drop(id)
	s.planXSync(principal) // a plan that needed its steps hears it is gone
	if err := os.RemoveAll(filepath.Join(s.dir, "ui", id)); err != nil {
		return err
	}
	return s.saveRegistry()
}

// DeleteEmpty deletes a session nothing was ever asked in
// (proto.DeleteEmpty): its engine stopped, the files the engine wrote for
// it removed, and the session forgotten. It returns what it removed, or
// why the session is kept.
//
// The decision is made under ses.mu, the lock every write to the engine
// takes (session.write): a user message written before it marks the
// session asked and the delete is refused; one after finds it deleting
// and is refused itself. So a prompt from another client racing the
// delete is either kept with its session or never taken, never lost with
// a used session.
func (s *Service) DeleteEmpty(principal, id string) ([]string, error) {
	ses, err := s.Get(principal, id)
	if err != nil {
		return nil, err
	}
	if s.sched.has(id) {
		return nil, errors.New("kept: a message is scheduled into it")
	}
	ses.mu.Lock()
	why := ses.notEmptyLocked()
	if why == "" {
		ses.actMu.Lock()
		ses.deleting = true
		ses.actMu.Unlock()
	}
	ses.mu.Unlock()
	if why != "" {
		return nil, errors.New("kept: " + why)
	}
	ses.stop()
	// The engine is gone, so nothing writes to the transcript now; the
	// harness checks it once more before it removes anything.
	removed, rmErr := harness.RemoveUnaskedSession(ses.workspace, id)
	if errors.Is(rmErr, harness.ErrSessionAsked) {
		// Asked before this dund's life (no send here marked it) and
		// missed by the check above only if written in between: keep it,
		// and let it start again.
		ses.mu.Lock()
		ses.actMu.Lock()
		ses.deleting = false
		ses.actMu.Unlock()
		ses.mu.Unlock()
		return nil, errors.New("kept: it has a message in it")
	}
	ses.log.Close()
	s.mu.Lock()
	if s.sessions[id] == ses {
		delete(s.sessions, id)
	}
	s.mu.Unlock()
	s.sched.dropSession(id)
	s.asks.DropSession(id)
	s.modelGrants.DropSession(id)
	s.plans.Forget(id)
	s.planXSync(principal)
	_ = os.RemoveAll(filepath.Join(s.dir, "ui", id))
	if err := s.saveRegistry(); err != nil && rmErr == nil {
		rmErr = err
	}
	log.Printf("dund: deleted empty session %s in %s (removed %s)", id, ses.workspace, strings.Join(removed, ", "))
	return removed, rmErr
}

// notEmptyLocked says why the session is not empty, "" when it is: a user
// message sent to it, one in its transcript or an archive of it, work in
// flight, a question, a persist setting, or messages waiting to be asked
// in it. Called with mu held; takes actMu, a leaf.
func (ses *session) notEmptyLocked() string {
	switch {
	case ses.deleting:
		return "it is being deleted"
	case ses.asked:
		return "a message was sent to it"
	case ses.persist:
		return "it persists"
	}
	ses.actMu.Lock()
	busy := ses.holders()
	waiting := ses.resume != "" || len(ses.queued) > 0 || ses.restored != nil || ses.heldWake
	ses.actMu.Unlock()
	if len(busy) > 0 {
		return strings.Join(busy, ", ")
	}
	if waiting {
		return "a message waits to be asked in it"
	}
	if askedIn(ses.workspace, ses.id) {
		return "it has a message in it"
	}
	return ""
}

// SwitchModel restarts a session's engine on another model and provider
// URL, keeping its other flags. data is its --data: "" zero retention, the
// default; "off" the person's confirmation for this model (proto.SwitchModel).
func (s *Service) SwitchModel(principal, id, url, model, data string) error {
	if err := dataFlagOK(data); err != nil {
		return err
	}
	ses, err := s.Get(principal, id)
	if err != nil {
		return err
	}
	ses.mu.Lock()
	args := setFlag(setFlag(setFlag(ses.args, "--model", model), "--url", url), "--data", data)
	ses.mu.Unlock()
	return s.Restart(principal, id, args)
}

// SwitchSandbox restarts a session's engine at another sandbox
// (its --sandbox: a ref, or none), keeping its other flags. An older
// start's --profile <sandbox> stays: the engine's --sandbox wins over it.
//
// pid is the asking client's (0 not known). From inside a session
// (inSession) a widening is refused: only the person widens a sandbox
// (grants.go). On a spawned session the switch changes its grant.
func (s *Service) SwitchSandbox(principal string, pid int, id, ref string) error {
	if _, err := sandbox.Lookup(ref); err != nil {
		return err
	}
	if strings.TrimSpace(ref) == "" {
		ref = sandbox.NoneName
	}
	ses, err := s.Get(principal, id)
	if err != nil {
		return err
	}
	if err := s.widenFromSession(pid, ses, ref); err != nil {
		return err
	}
	s.setGrantSandbox(ses, ref, pid <= 0 || !s.inSession(pid))
	ses.mu.Lock()
	args := setFlag(ses.args, "--sandbox", ref)
	ses.mu.Unlock()
	return s.Restart(principal, id, args)
}

// dataFlagOK checks a switch's data policy: "" (zero retention) or a
// policy dun knows.
func dataFlagOK(data string) error {
	if data == "" {
		return nil
	}
	_, err := datapolicy.Parse(data)
	return err
}

// flagOf is a --name value (either spelling) in args, "" when absent.
func flagOf(args []string, name string) string {
	v := ""
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == name && i+1 < len(args):
			v = args[i+1]
			i++
		case strings.HasPrefix(args[i], name+"="):
			v = strings.TrimPrefix(args[i], name+"=")
		}
	}
	return v
}

// setFlag replaces a --name value (either spelling) or appends it; an empty
// value removes it.
func setFlag(args []string, name, value string) []string {
	var out []string
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == name:
			i++ // and its value
		case strings.HasPrefix(args[i], name+"="):
		default:
			out = append(out, args[i])
		}
	}
	if value != "" {
		out = append(out, name, value)
	}
	return out
}

// Stop ends a session's engine; the session stays registered, unless
// nothing was ever asked in it.
func (s *Service) Stop(principal, id string) error {
	ses, err := s.Get(principal, id)
	if err != nil {
		return err
	}
	ses.personEnded(proto.NewCommand("", &proto.Stop{}))
	ses.stop()
	s.dropIfEmpty(ses)
	return nil
}

// SetPersist sets or reports whether a session keeps running when its last
// client leaves: mode "on", "off", "status", or "" (on if it is off, else
// status). It returns the setting and whether this call changed it.
func (s *Service) SetPersist(principal, id, mode string) (on, changed bool, err error) {
	ses, err := s.Get(principal, id)
	if err != nil {
		return false, false, err
	}
	if ses.clientOwned && mode != "status" && mode != "off" {
		return false, false, errors.New("persist: this session ends with its client (a client-owned session, `dun -p`'s): it cannot persist")
	}
	ses.mu.Lock()
	was := ses.persist
	switch mode {
	case "on", "":
		ses.persist = true
	case "off":
		ses.persist = false
	case "status":
	default:
		ses.mu.Unlock()
		return false, false, fmt.Errorf("persist: %q is not on, off or status", mode)
	}
	on, changed = ses.persist, ses.persist != was
	ses.mu.Unlock()
	if changed {
		if err := s.saveRegistry(); err != nil {
			return was, false, err
		}
	}
	return on, changed, nil
}

// Leave is a client exiting (/exit): the engine stops unless the session
// persists or another client is still attached, and a session nothing was
// asked in is forgotten. The caller's own subscription is already closed.
func (s *Service) Leave(principal, id string) error {
	ses, err := s.Get(principal, id)
	if err != nil {
		return err
	}
	if ses.persists() || ses.log.Subscribers() > 0 {
		return nil
	}
	ses.log.Append(proto.NewEvent(&proto.EngineState{State: "stopping", Reason: "its last client exited"}))
	ses.stop()
	s.dropIfEmpty(ses)
	return nil
}

// dropIfEmpty forgets a stopped session that holds no user message and does
// not persist: an engine started and left without anything asked in it.
// One with a message scheduled into it is kept: that message is what will be
// asked in it.
func (s *Service) dropIfEmpty(ses *session) {
	ses.actMu.Lock()
	items := len(ses.queued) > 0 // sent, not yet read: the session stays until it is
	ses.actMu.Unlock()
	if items || ses.persists() || ses.hasMessages() || s.sched.has(ses.id) {
		return
	}
	ses.log.Close()
	s.mu.Lock()
	if s.sessions[ses.id] != ses {
		s.mu.Unlock()
		return
	}
	delete(s.sessions, ses.id)
	s.mu.Unlock()
	_ = os.RemoveAll(filepath.Join(s.dir, "ui", ses.id))
	_ = s.saveRegistry()
}

// maxEngineStarts caps the engine starts under way at once. A client
// that reattached every session at once (2026-12-11: ~60 resumes in one
// second) started that many engines together, each a process loading its
// tools and its transcript, and each holding its session's lock through the
// handshake. The rest wait their turn, in dund's log; nothing else changes.
var maxEngineStarts = 4

// engineSlot waits for a turn to start an engine (what names it, for the
// log): release ends the turn.
func (s *Service) engineSlot(what string) (release func(), err error) {
	if s.starts == nil {
		return func() {}, nil
	}
	free := func() { <-s.starts }
	select {
	case s.starts <- struct{}{}:
		return free, nil
	default:
	}
	n := s.startWaiting.Add(1)
	defer s.startWaiting.Add(-1)
	log.Printf("dund: engine start for %s waits its turn: %d starting, %d waiting", what, cap(s.starts), n)
	t0 := time.Now()
	select {
	case s.starts <- struct{}{}:
		log.Printf("dund: engine start for %s: its turn, after %s", what, time.Since(t0).Round(time.Millisecond))
		return free, nil
	case <-s.done:
		return nil, errors.New(proto.ErrServiceClosing)
	}
}

// Busy reports whether any session's engine is doing something a restart
// would cut short.
func (s *Service) Busy() bool { return len(s.Waiting()) > 0 }

// HelloBusy is Busy for hello's reply, within listWait: Busy asks every
// session under its lock, and a session whose lock is held made every hello
// — the first thing each client says, and the watchdog's probe — wait with
// it. Past the wait it says busy (an upgrade waits; the truth comes with
// the next hello), and the one Busy under way is shared, not repeated.
func (s *Service) HelloBusy() bool {
	b := &s.helloBusy
	b.mu.Lock()
	ch := b.pending
	if ch == nil {
		ch = make(chan struct{})
		b.pending = ch
		go func() {
			busy := s.Busy()
			b.mu.Lock()
			b.last, b.pending = busy, nil
			b.mu.Unlock()
			close(ch)
		}()
	}
	b.mu.Unlock()
	t := time.NewTimer(listWait)
	defer t.Stop()
	select {
	case <-ch:
		b.mu.Lock()
		defer b.mu.Unlock()
		return b.last
	case <-t.C:
		return true
	}
}

// all is every session, copied out: a session's own lock is never taken
// under s.mu (session.exited takes them the other way round).
func (s *Service) all() []*session {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*session, 0, len(s.sessions))
	for _, ses := range s.sessions {
		out = append(out, ses)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].id < out[j].id })
	return out
}

// Waiting is everything a restart would cut short, every session, in
// session order. An engine the next dund adopts is cut short by nothing.
func (s *Service) Waiting() []proto.UpgradeWait {
	var out []proto.UpgradeWait
	for _, ses := range s.all() {
		out = append(out, ses.waitsUpgrade()...)
	}
	return out
}

// Close stops every engine. The registry keeps the sessions, so the next
// service picks them up.
func (s *Service) Close() {
	s.mu.Lock()
	if !s.closing {
		close(s.done)
	}
	s.closing = true
	s.mu.Unlock()
	// No plan owner starts from here; the starts under way end first, so
	// none starts an engine past the stops below.
	if s.plans != nil {
		s.plans.Stop()
	}
	all := s.all()
	var wg sync.WaitGroup
	for _, ses := range all {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ses.stop()
		}()
	}
	wg.Wait()
	// What runs off its caller's (a queued delivery, a budget's trip, a
	// peer request) ends with the engines gone; its last writes land
	// before the logs close and Close returns.
	s.bg.Close()
	for _, ses := range all {
		ses.log.Close()
	}
	// The scheduler stops at done; its last save may follow the sessions'.
	// Close waits for it, and nothing saves the schedule after.
	if s.sched != nil {
		s.sched.close(0)
	}
	if gw := s.gwh.get(false); gw != nil {
		gw.Close()
	}
	if s.live != nil {
		s.live.Close() // its runs killed and ended
	}
}

// --- the registry on disk ---

type record struct {
	ID        string   `json:"id"`
	Workspace string   `json:"workspace"`
	Owner     string   `json:"owner"`
	Members   []string `json:"members"`
	Args      []string `json:"args,omitempty"`
	Persist   bool     `json:"persist,omitempty"`
	// Resume is the message the session's agent is woken with on the next
	// start: it was working when dund stopped. Sent once, then cleared.
	// With Ask set it waits for that question's answer instead.
	Resume string `json:"resume,omitempty"`
	// Ask is the ask_user question the stop cut: shown again on the next
	// start, and its answer wakes the session (upgrade.go restoredReply).
	Ask *proto.Ask `json:"ask,omitempty"`
	// ResumeQuiet: Resume goes as a quiet note, waking nothing: the stop
	// cut a turn that was itself an automatic continue (upgrade.go).
	ResumeQuiet bool `json:"resume_quiet,omitempty"`
	// Continued: the last start woke the session to go on with cut work,
	// and that turn has not ended yet.
	Continued bool `json:"continued,omitempty"`
	// Queued are automatic messages held while an upgrade was pending: sent
	// on the next start (USER 2026-11-17). Held is the same queue when it
	// holds more than such messages (a plan owner's controls, its kickoff:
	// planslots.go), in order; then Queued is empty. Two fields so that an
	// older dund still reads the registry: it reads Held as nothing.
	Queued []string        `json:"queued,omitempty"`
	Held   []proto.Command `json:"held,omitempty"`
	// Fallback is the resume record of a working session whose engine an
	// upgrade's restart left running: used when the next dund cannot adopt
	// that engine (adopt.go).
	Fallback *fallbackRec `json:"fallback,omitempty"`
	// Origin is the client the session started from (session.origin).
	Origin *proto.ClientState `json:"origin,omitempty"`
	// SpawnedBy is who spawned the session to own a plan (session.spawnedBy).
	SpawnedBy string `json:"spawned_by,omitempty"`
	// Grant is a spawned session's grant (session.grant; grants.go). Its
	// Args carry the same confinement as flags, so an older dund, which
	// reads no Grant, starts it the same way.
	Grant *grant.Grant `json:"grant,omitempty"`
	// Child is a brief's child's start settings (session.child;
	// briefchild.go): flags added at each start, so an older dund starts it
	// without them.
	Child *childRec `json:"child,omitempty"`
	// A plan owner's run and spend (session.planUntil, session.spend;
	// planslots.go): the budget's fields are flat in the record.
	PlanUntil string `json:"plan_until,omitempty"`
	plansvc.Budget
}

func (s *Service) registryPath() string { return filepath.Join(s.dir, "sessions.json") }

// CheckRegistry reports whether the registry in dir loads, and changes
// nothing: New drops empty sessions, marks crashed ones and wakes them,
// which a check run beside a live dund must not do.
func CheckRegistry(dir string) error {
	_, err := (&Service{dir: dir}).loadRegistry()
	return err
}

// NoSpawner is a Spawner that starts no engine: it lets New run so the
// registry loads and its side effects run (the drop of empty sessions, the
// crash-marking, the save) without spawning, adopting or waking anything. A
// check run beside a live dund uses it (dundcli's serve --check); it is not
// an Adopter, so New's adoptAll is skipped too.
type NoSpawner struct{}

func (NoSpawner) Spawn(workspace string, args []string) (Engine, error) {
	return nil, errors.New("dund: check spawner starts no engine")
}

func (s *Service) loadRegistry() ([]record, error) {
	b, err := os.ReadFile(s.registryPath())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("dund: registry: %w", err)
	}
	var recs []record
	if err := json.Unmarshal(b, &recs); err != nil {
		return nil, fmt.Errorf("dund: registry %s: %w", s.registryPath(), err)
	}
	return recs, nil
}

// saveRegistrySoon saves the registry off the caller's goroutine,
// coalesced (saves): a burst of asks (a flush's written items) is one
// save in flight and one after it. A failure is logged.
func (s *Service) saveRegistrySoon() {
	s.saves.run("", s.bg.Go, func() {
		if err := s.saveRegistry(); err != nil {
			log.Printf("dund: registry: %v", err)
		}
	})
}

func (s *Service) saveRegistry() error {
	defer s.modelRegistry() // a session made, forgotten or changed: the model's too
	s.saveMu.Lock()
	defer s.saveMu.Unlock()
	s.mu.Lock()
	recs := make([]record, 0, len(s.sessions))
	for _, ses := range s.sessions {
		if ses.clientOwned {
			continue // it ends with its client: no record (clientrun.go)
		}
		r := record{ID: ses.id, Workspace: ses.workspace, Owner: ses.owner,
			Members: ses.members, Persist: ses.persist}
		ses.actMu.Lock()
		r.Args = slices.Clone(ses.args) // written under mu and actMu: Restart, a model move; marshalled after the unlock
		r.Resume, r.Ask, r.ResumeQuiet, r.Continued = ses.resume, ses.restored, ses.resumeQuiet, ses.continued
		r.Queued, r.Held = queuedOut(ses.queued)
		r.Fallback = ses.fallback
		r.SpawnedBy, r.Grant = ses.spawnedBy, ses.grant
		if ses.child != nil { // a copy: endSubject writes Ended under actMu while this marshals after it
			c := *ses.child
			r.Child = &c
		}
		r.PlanUntil, r.Budget = ses.planUntil, ses.spend
		if ses.origin.Kind != "" {
			o := ses.origin
			r.Origin = &o
		}
		if fb := ses.fallback; fb != nil && r.Resume == "" && r.Ask == nil {
			// Also where an older dund reads it (a downgrade): it resumes
			// the session as before. This dund drops it when it adopts.
			r.Resume, r.Ask, r.ResumeQuiet = fb.Resume, fb.Ask, fb.Quiet
		}
		ses.actMu.Unlock()
		recs = append(recs, r)
	}
	s.mu.Unlock()
	sort.Slice(recs, func(i, j int) bool { return recs[i].ID < recs[j].ID })
	b, err := json.MarshalIndent(recs, "", "  ")
	if err != nil {
		return err
	}
	if w := s.registryWriter.Load(); w != nil { // a test's
		return (*w)(s.registryPath(), b)
	}
	return writeFileAtomic(s.registryPath(), b)
}

// --- per-member UI state ---

func (s *Service) uiPath(id, principal string) string {
	sum := sha256.Sum256([]byte(principal))
	return filepath.Join(s.dir, "ui", id, hex.EncodeToString(sum[:8])+".json")
}

// UI is principal's UI state in session id; empty when none was saved.
func (s *Service) UI(principal, id string) (map[string]any, error) {
	if _, err := s.Get(principal, id); err != nil {
		return nil, err
	}
	b, err := os.ReadFile(s.uiPath(id, principal))
	if errors.Is(err, os.ErrNotExist) {
		return map[string]any{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("dund: ui state: %w", err)
	}
	var st map[string]any
	if err := json.Unmarshal(b, &st); err != nil {
		return nil, fmt.Errorf("dund: ui state: %w", err)
	}
	return st, nil
}

// PutUI replaces principal's UI state in session id.
func (s *Service) PutUI(principal, id string, state map[string]any) error {
	if _, err := s.Get(principal, id); err != nil {
		return err
	}
	b, err := json.Marshal(state)
	if err != nil {
		return err
	}
	p := s.uiPath(id, principal)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	return writeFileAtomic(p, b)
}

// writeFileAtomic is the registry and UI-state writes' atomic write, a
// package var so a test can make it fail. fsutil.WriteAtomic's unique temp
// name means a test cannot block one the way the old fixed .tmp name allowed.
var writeFileAtomic = func(path string, b []byte) error {
	return fsutil.WriteAtomic(path, b, 0o600)
}

// stampAnswer sets an answer's By to the principal that sent it: answered
// says who answered, and a client cannot speak for another.
func stampAnswer(c proto.Command, principal string) proto.Command {
	if a, ok := c.Payload.(*proto.Answer); ok {
		cp := *a
		cp.By = principal
		c.Payload = &cp
	}
	return c
}
