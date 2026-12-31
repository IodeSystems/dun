package acpgw

// The task layer, hosted by the gateway for ACP agents beside dund (a
// gateway with no dund is in setup mode, setup.go) (docs/dun-acp.md
// "System tools: the built-in dun MCP server, plan owners in the gateway"; decisions.md "Tasks: one package, two hosts" and
// "dun-acp gives every agent dun's system tools"). The rules are
// internal/plansvc's, the same code dund runs; this
// file is the gateway's side of their host interfaces:
//
//   - State: plansvc.DirState in <home>/tasks (owners.json, plan-asks.json);
//     the plans in <home>/tasks/plans/<id>.plan.json (dun's sidecar
//     format), the record. Each plan's file is plan.md in its session's
//     directory, <root>/<agent>-<session>/ (plansvc.SessionDir; an owner
//     not started yet: <agent>-owner-N), watched (plansvc.Watcher): the
//     agent edits it with its own tools, and each save applies or errors.
//     overview.md beside it lists the gateway's open plans and asks.
//   - A plan's id: "<agent>:<session>" for a session's own plan; "owner-N"
//     for a delegated step's owner ("task-N" before tasks went) (it exists before the agent's session does), which
//     the owner's session maps to once it has started.
//   - Engines: an owner is an ACP session of an agent of this gateway's
//     (by default the caller's), started with startPrompted on a running
//     slot, stopped (its process; the session sleeps) to give the slot
//     back.
//   - Writer: a prompt to the owner's session. The controls dun's engine
//     takes are done here instead: plan-import and plan-answer change the
//     plan in the gateway's store; until is the gateway's own turn bound
//     (owner.Turns: at a turn's end with the plan open, the owner is sent
//     one line to carry on, until the turns run out or two turns change
//     nothing); plan-owner is recorded at the create. "$DUN_PLAN" and
//     dunctl's verbs become the MCP tools' names (plansvc.ToolWords).
//   - Feed: what the gateway holds of the owner's session: its process,
//     a turn under way, held messages.
//   - Waker: a prompt to the session, woken if asleep, brought back from
//     its log if the gateway does not hold it.
//   - Approver: plansvc.Asks, which the desk's Asks show (plans.go).
//   - Runner: done-when checks with bash in the plan's folder, in a process
//     group of its own, the way a loop's gate runs (loopgate.go). Not
//     confined: sandboxes are not enforced on checks yet
//     (i_1ma0752xe41bskdabrzvcm).
//   - Spend: the session's last usage_update cost (sidebar.go); an agent
//     that reports none leaves the plan at "spend unknown", and its budget
//     cannot trip.
//
// A non-dun agent edits its plan as the file (Carl 2026-12-17: "plan read
// and write are also bad. It should be a watched file."); nothing is
// written into its folder. Its errors are in the file's contents block at
// once, and wake it at its turn's end when they remain (turnEnded).

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/agentkit/taskgraph"

	"github.com/iodesystems/dun/internal/bgwork"
	"github.com/iodesystems/dun/internal/dunconfig"
	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/internal/trigger"
	"github.com/iodesystems/dun/proto"
)

// The gateway's task host's state files, in <home>/tasks.
const (
	ownersState = "owners.json"
	// askPrefix starts the gateway's ask ids, so they never meet dund's
	// ("pa1") in the desk's merged Asks.
	askPrefix = "pag"
	// ownerPrefix starts an owner's plan id ("owner-3"; the gateway's
	// before tasks went made "task-3", which it still reads).
	ownerPrefix = "owner-"
	// ownerStalls is how many turns in a row may end with the plan as it
	// was before the turn bound stops the run.
	ownerStalls = 2
)

// gwOwner is one task owner as the gateway keeps it (owners.json).
type gwOwner struct {
	ID     string `json:"id"`
	Agent  string `json:"agent"`
	SID    string `json:"sessionId,omitempty"` // the agent's session, once started
	Folder string `json:"folder"`
	By     string `json:"by"`             // plansvc.Person, or the caller's plan id
	Root   string `json:"task,omitempty"` // its plan's root when delegated one step (the key as owners.json has it)
	Title  string `json:"title"`
	// The turn bound (until): on, the turns left, and the turns in a row
	// that changed nothing (Last is the plan's hash after the last turn).
	UntilOn bool     `json:"untilOn,omitempty"`
	Turns   int      `json:"turns,omitempty"`
	Stalls  int      `json:"stalls,omitempty"`
	Last    string   `json:"last,omitempty"`
	Queued  []string `json:"queued,omitempty"` // prompts waiting for its running slot
	Created string   `json:"created,omitempty"`
	plansvc.Budget

	// In memory: it has a running slot (started by the queue); a prompt was
	// sent and its turn's end is awaited; when its last turn ended.
	running, turning bool
	// startFailed: the queue's last start of it failed; it is not owed a
	// start again until new work is queued (memory only: lost, one retry).
	startFailed bool
	idleSince   time.Time
}

type ownersFile struct {
	Next   int        `json:"next"`
	Owners []*gwOwner `json:"owners"`
}

// taskHub is the gateway's host of the task layer.
type taskHub struct {
	s *Server

	once  sync.Once
	on    bool
	dir   string
	state plansvc.State
	store *plansvc.FileStore
	asks  *plansvc.Asks
	q     *plansvc.Queue
	stop  chan struct{}
	// knobs is plans.running and plans.budget (gwPlanKnobs); noYieldWait,
	// an idle owner yields at once. Both are read when the store opens
	// (tests set them before).
	knobs       func() (running int, budget float64)
	noYieldWait bool
	// root is the sessions' directories' root ("" plansvc.SessionRoot);
	// watch keeps their plan files; xneeds, the needs between the plans.
	root   string
	watch  *plansvc.Watcher
	xneeds *plansvc.XNeeds
	// told is the errors a session was last woken with, by plan.
	told map[string]string
	// notices wait here, by plan, for a session that is busy (its turn's
	// end) or for its next prompt (one that needs no action): one message
	// each time (Tell).
	notices plansvc.Inbox
	// live runs the plans' watches and artifacts (living.go).
	lives *plansvc.Live
	// bg is the work run off its caller's goroutine (a plan change's
	// writes and notices, a plan file's first write, a live sync): close
	// waits for it, so nothing is written after.
	bg        bgwork.Group
	closeOnce sync.Once // close's waits, once

	mu     sync.Mutex
	svcs   map[string]*plansvc.Service
	owners map[string]*gwOwner
	next   int
}

var (
	_ plansvc.Engines = (*taskHub)(nil)
	_ plansvc.Feed    = (*taskHub)(nil)
	_ plansvc.Writer  = (*taskHub)(nil)
	_ plansvc.Waker   = (*taskHub)(nil)
)

func newTaskHub(s *Server) *taskHub {
	h := &taskHub{s: s, stop: make(chan struct{}), svcs: map[string]*plansvc.Service{}, owners: map[string]*gwOwner{}, knobs: gwPlanKnobs}
	if s.mcpx != nil {
		s.mcpx.tasks = h // the mcpx socket's `ask` method (mcpxask.go)
	}
	return h
}

// enabled reports whether the gateway keeps plans and tasks: it has a
// home. The first call opens the store.
func (h *taskHub) enabled() bool {
	if h == nil {
		return false
	}
	h.once.Do(h.open)
	return h.on
}

func (h *taskHub) open() {
	home := h.s.Home
	if home == "" {
		return
	}
	h.on = true
	h.dir = filepath.Join(home, "tasks")
	h.state = plansvc.DirState(h.dir)
	h.store = &plansvc.FileStore{Path: h.planFile}
	if h.root == "" {
		h.root = h.s.SessionRoot
	}
	h.told = map[string]string{}
	h.xneeds = &plansvc.XNeeds{Plans: plansvc.StorePlans{Store: h.store, IDs: h.planIDs, Names: h.planName}, Writer: h, Waker: h, State: h.state}
	h.watch = plansvc.NewWatcher(nil)
	h.watch.Errors = h.planErrors
	if err := h.watch.WatchErr(); err != nil {
		log.Printf("dun-acp: tasks: the plan files are not watched (%v): each is looked at on a timer until a watch can be made", err)
	}
	h.lives = h.newLive() // living.go
	h.asks = plansvc.OpenAsks(h.state, h.dir)
	h.asks.Prefix = askPrefix
	h.asks.Edited = h.proposalEdited // proposaledit.go
	knobs := h.knobs
	q := &plansvc.Queue{Feed: h, Engines: h, Running: func() int { r, _ := knobs(); return r }, NoYieldWait: h.noYieldWait}
	h.mu.Lock() // hold reads it under h.mu: a Close may come while the store opens
	h.q = q
	h.mu.Unlock()
	if b, err := h.state.ReadState(ownersState); err == nil && len(b) > 0 {
		var f ownersFile
		if err := json.Unmarshal(b, &f); err != nil {
			log.Printf("dun-acp: tasks: %s: %v", ownersState, err)
		}
		h.next = f.Next
		var waiting []string
		for _, o := range f.Owners {
			if o == nil || o.ID == "" {
				continue
			}
			h.owners[o.ID] = o
			if o.Paused == "" && (len(o.Queued) > 0 || o.UntilOn) {
				waiting = append(waiting, o.ID)
			}
		}
		sort.Strings(waiting)
		h.q.Load(waiting)
	}
	go h.q.Loop(h.stop)
	h.q.Poke()
	// Each plan's file, in its session's directory: an existing plan's is
	// written from its store there (the move from the gateway's home and
	// from the mirror in an owner's folder).
	h.bg.Go(func() { // off the once: ensureFile lists the plans (enabled)
		for _, id := range h.planIDs() {
			h.ensureFile(id)
		}
		h.s.syncProposals() // the proposals kept, asked of the clients (proposalperm.go)
	})
}

// hold is close's first half, before the agents stop: nothing more is
// written or started (isClosed), and the owner starts under way end, so
// none starts an agent behind the stops. It reports whether this call
// closed the hub.
func (h *taskHub) hold() bool {
	if h == nil {
		return false
	}
	h.mu.Lock()
	closing := false
	select {
	case <-h.stop:
	default:
		close(h.stop)
		closing = true
	}
	q := h.q
	h.mu.Unlock()
	if closing && q != nil {
		q.Stop()
	}
	return closing
}

// close holds the hub (hold) and waits for what it runs: the work off its
// callers' goroutines, the plan files' watcher, the live runs. Nothing is
// written after it returns.
func (h *taskHub) close() {
	if h == nil {
		return
	}
	// The store is opened on first use (enabled): one opened after this,
	// or while it closes, would keep its plan watcher (an inotify
	// instance) past the close. Done here, a later enabled is false, and
	// an open under way ends first, so its watcher is closed below.
	h.once.Do(func() {})
	h.hold()
	h.bg.Close()
	h.closeOnce.Do(func() {
		if h.watch != nil {
			h.watch.Close()
		}
		if h.lives != nil {
			h.lives.Close() // its runs killed and ended: nothing is written after (a run tells through h.mu)
		}
	})
}

// isClosed: the gateway closed; nothing more is written.
func (h *taskHub) isClosed() bool {
	select {
	case <-h.stop:
		return true
	default:
		return false
	}
}

// gwPlanKnobs is plans.running and plans.budget (USD) for the gateway's
// owners: dun's env knobs, then its config's nudges, then the defaults.
func gwPlanKnobs() (running int, budget float64) {
	running, cents := plansvc.DefaultRunning, plansvc.DefaultBudgetCents
	if st, ok := dunconfig.LoadConfig().Nudges["plans"]; ok {
		if v, ok := st.Knobs["running"]; ok {
			running = v
		}
		if v, ok := st.Knobs["budget"]; ok {
			cents = v
		}
	}
	if v, err := strconv.Atoi(os.Getenv("DUN_PLANS_RUNNING")); err == nil && v >= 0 {
		running = v
	}
	if v, err := strconv.Atoi(os.Getenv("DUN_PLANS_BUDGET")); err == nil && v >= 0 {
		cents = v
	}
	return max(running, 1), float64(cents) / 100
}

// ── plans ──────────────────────────────────────────────────────────────

// planFile is plan id's file.
func (h *taskHub) planFile(id string) string {
	return filepath.Join(h.dir, "plans", url.PathEscape(id)+".plan.json")
}

// planDir is plan id's folder: the answers' copies (plansvc.AnswerCopy).
func (h *taskHub) planDir(id string) string {
	return strings.TrimSuffix(h.planFile(id), ".json")
}

// sessionDir is plan id's session directory: <root>/<agent>-<session>, an
// owner's <agent>-<task id> (it is made before its session); "" for an
// id that names no session.
func (h *taskHub) sessionDir(id string) string {
	if o := h.owner(id); o != nil {
		return plansvc.SessionDir(h.root, o.Agent, o.ID)
	}
	agent, sid, ok := h.sessionOf(id)
	if !ok {
		return ""
	}
	return plansvc.SessionDir(h.root, agent, sid)
}

// planPath is plan id's file ("" none).
func (h *taskHub) planPath(id string) string {
	if d := h.sessionDir(id); d != "" {
		return filepath.Join(d, plansvc.PlanName)
	}
	return ""
}

// tasksPath is overview.md beside plan id's file.
func (h *taskHub) tasksPath(id string) string {
	if d := h.sessionDir(id); d != "" {
		return filepath.Join(d, plansvc.OverviewName)
	}
	return ""
}

// ensureFile watches plan id's file: written from the store when it is
// missing, applied when it is there. The path of the plan's store is
// kept beside it (plansvc.StoreName), and overview.md.
func (h *taskHub) ensureFile(id string) string {
	p := h.planPath(id)
	if p == "" || h.watch == nil || h.isClosed() {
		return p
	}
	if h.watch.Path(id) == p {
		return p
	}
	by := id
	if err := h.watch.WatchService(h.service(id), id, p, by); err != nil {
		log.Printf("dun-acp: tasks: plan %s: %v", id, err)
		return p
	}
	_ = plansvc.WriteStorePointer(filepath.Dir(p), h.planFile(id))
	h.writeTasks(id)
	if h.lives != nil {
		h.bg.Go(func() { h.lives.Load(id) })
	}
	return p
}

// sessionDirOf is session (agent, sid)'s directory, for its permission
// requests and its fs/*: where its own plan file is.
func (h *taskHub) sessionDirOf(agent, sid string) string {
	if !h.enabled() || sid == "" {
		return ""
	}
	return h.sessionDir(h.planOf(agent, sid))
}

// planName is plan id's name for a need on it: an owner's title.
func (h *taskHub) planName(id string) string {
	if o := h.owner(id); o != nil {
		return o.Title
	}
	return ""
}

// planErrors keeps a plan's errors for its turn's end (the watcher's).
func (h *taskHub) planErrors(id string, errs []plansvc.Problem) {
	if len(errs) == 0 {
		h.mu.Lock()
		delete(h.told, id)
		h.mu.Unlock()
	}
}

// writeTasks writes overview.md beside plan id's file (every watched one
// with id ""): the gateway's open plans and asks, read-only. The
// tasks.md written before it had that name goes.
func (h *taskHub) writeTasks(id string) {
	if h.isClosed() {
		return
	}
	md := plansvc.OverviewMarkdown(h.listing())
	ids := []string{id}
	if id == "" {
		ids = h.planIDs()
	}
	for _, x := range ids {
		if p := h.tasksPath(x); p != "" && h.watch != nil && h.watch.Path(x) != "" {
			_ = os.Remove(filepath.Join(filepath.Dir(p), "tasks.md"))
			if b, err := os.ReadFile(p); err == nil && string(b) == md {
				continue
			}
			_ = os.WriteFile(p, []byte(md), 0o400)
		}
	}
}

// planIDs is every plan the store has.
func (h *taskHub) planIDs() []string {
	ents, _ := os.ReadDir(filepath.Join(h.dir, "plans"))
	var out []string
	for _, e := range ents {
		name, ok := strings.CutSuffix(e.Name(), ".plan.json")
		if !ok || e.IsDir() {
			continue
		}
		if id, err := url.PathUnescape(name); err == nil {
			out = append(out, id)
		}
	}
	return out
}

// planOf is session (agent, sid)'s plan id: its task's, when it owns one.
func (h *taskHub) planOf(agent, sid string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, o := range h.owners {
		if o.Agent == agent && o.SID == sid && sid != "" {
			return o.ID
		}
	}
	return agent + ":" + sid
}

// sessionOf is plan id's session: (agent, sid); sid "" for an owner not
// started yet; ok false when id names no plan the gateway hosts.
func (h *taskHub) sessionOf(id string) (agent, sid string, ok bool) {
	h.mu.Lock()
	o := h.owners[id]
	h.mu.Unlock()
	if o != nil {
		return o.Agent, o.SID, true
	}
	agent, sid, ok = strings.Cut(id, ":")
	return agent, sid, ok && agent != "" && sid != ""
}

// owner is a copy of owner id (nil none).
func (h *taskHub) owner(id string) *gwOwner {
	h.mu.Lock()
	defer h.mu.Unlock()
	if o := h.owners[id]; o != nil {
		c := *o
		c.Queued = slices.Clone(o.Queued)
		return &c
	}
	return nil
}

// ownerBySession is the id of the owner whose session is (agent, sid).
func (h *taskHub) ownerBySession(agent, sid string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, o := range h.owners {
		if sid != "" && o.Agent == agent && o.SID == sid {
			return o.ID
		}
	}
	return ""
}

// folder is plan id's folder: its owner's, else its session's.
func (h *taskHub) folder(id string) string {
	agent, sid, ok := h.sessionOf(id)
	if o := h.owner(id); o != nil {
		return o.Folder
	}
	if !ok {
		return ""
	}
	if a := h.s.agent(agent); a != nil {
		a.mu.Lock()
		ss := a.sessions[sid]
		cwd := ""
		if ss != nil {
			cwd = ss.cwd
		}
		a.mu.Unlock()
		if cwd != "" {
			return cwd
		}
	}
	cwd, _ := scanLogHeader(h.s, agent, sid)
	return cwd
}

// rootStep is plan id's root when an owner owns it ("" not an owner's,
// or no one goal step): the step it was handed, else plansvc.RootStep.
func (h *taskHub) rootStep(id string) string {
	o := h.owner(id)
	if o == nil {
		return ""
	}
	if o.Root != "" {
		return o.Root
	}
	d, err := h.store.Load(context.Background(), id)
	if err != nil {
		return ""
	}
	return plansvc.RootStep(&d.Graph)
}

// service is plan id's planning system: the shared store and asks, its
// checks in its folder.
func (h *taskHub) service(id string) *plansvc.Service {
	h.mu.Lock()
	defer h.mu.Unlock()
	if s := h.svcs[id]; s != nil {
		return s
	}
	s := &plansvc.Service{Store: h.store, Asks: h.asks, Workspace: h.folder,
		Runner: plansvc.RunnerFunc(func(ctx context.Context, command string) plansvc.ExecResult {
			return runCheck(ctx, h.folder(id), command)
		}),
		Sink:  plansvc.SinkFunc(func(ev plansvc.Event) { h.bg.Go(func() { h.planChanged(ev) }) }),
		Guard: plansvc.Guard(h.rootStep), Refs: h.xneeds.For(""), Name: h.noticePlan, Who: h.noticeWho}
	s.Delegate = func(ctx context.Context, plan string, n taskgraph.Node) (string, string, error) {
		return h.delegate(ctx, plan, n)
	}
	s.Parent = func(plan string) string { // the one-dot rule's parent (plansvc.MayChange)
		if o := h.owner(plan); o != nil {
			return o.By
		}
		return ""
	}
	s.Changed = func(plan string, _, _ *taskgraph.Graph) { // its watches and artifacts (living.go)
		if h.lives != nil && !h.isClosed() {
			h.bg.Go(func() { h.lives.Sync(plan) })
		}
	}
	h.svcs[id] = s
	return s
}

// runCheck runs a done-when check with bash in dir (trigger.Shell, the
// runner of the loops' gates and the watches: a process group of its own
// that ctx's end kills). It is not confined (i_1ma0752xe41bskdabrzvcm:
// isolation is not enforced on checks yet).
func runCheck(ctx context.Context, dir, command string) plansvc.ExecResult {
	r := trigger.Shell(ctx, dir, command, trigger.ShellOpts{Max: cappedOut, Prep: func(c *exec.Cmd) { dieWithParent(c.SysProcAttr) }})
	return plansvc.ExecResult{Output: r.Output, Code: r.Code, Err: r.Err, Failed: !r.Passed()}
}

// planChanged is after a kept change of a plan: overview.md again, the
// needs on its steps told to the plans that hold them (a close by the
// session's own agent too: XNeeds), and its notices to whoever works its
// changed steps (plansvc.Route): the plan's session agent, a delegated
// step's task.
func (h *taskHub) planChanged(ev plansvc.Event) {
	if !h.enabled() || h.isClosed() {
		return
	}
	h.writeTasks("")
	for _, err := range h.xneeds.Sync("") {
		log.Printf("dun-acp: tasks: %v", err)
	}
	for _, n := range ev.Notices {
		h.route(ev.Plan, n)
	}
	h.s.syncProposals() // a proposal's step gone takes its request with it
}

// route delivers notice n of plan to whoever its To names: the plan's
// session agent, or a delegated step's task (its contract).
func (h *taskHub) route(plan string, n plansvc.Notice) {
	to := plan
	switch {
	case n.To == plansvc.ToSession:
	case strings.HasPrefix(n.To, plansvc.ToOwner):
		to = strings.TrimPrefix(n.To, plansvc.ToOwner)
		n.Plan, n.Step = h.noticePlan(to), plansvc.DelegatedStep
		if n.Event == "contract changed" {
			n.Body = append(n.Body, "Step "+plansvc.DelegatedStep+" of your plan, its root, is that step: this is its contract now. Work to it, and bring your step in line with it.")
		}
	default:
		return // a child: dun's engine has them, this host none
	}
	if err := h.Tell("", to, plan, n); err != nil {
		log.Printf("dun-acp: tasks: plan %s: %v", to, err)
	}
}

// noticePlan is plan id as its notices name it: its owner's title, else
// the id ("<agent>:<session>"). It takes no agent's lock: a plan's event
// is made under its store's.
func (h *taskHub) noticePlan(id string) string {
	if n := h.planName(id); n != "" {
		return n
	}
	return id
}

// noticeWho is a writer as a notice says it: the person, dun, or the
// plan a session edits from.
func (h *taskHub) noticeWho(by string) string {
	switch by {
	case plansvc.Person:
		return "you"
	case "":
		return "dun"
	}
	return h.noticePlan(by)
}

// Tell delivers notice n to plan to's session (plansvc.Waker, and the
// plans' own notices): one that needs action wakes it — at once when it
// is idle, at its turn's end when it is busy; one that does not rides its
// next prompt and starts none. What waits is one message when it goes.
func (h *taskHub) Tell(_, to, _ string, n plansvc.Notice) error {
	if _, _, ok := h.sessionOf(to); !ok && h.owner(to) == nil {
		return fmt.Errorf("no session for plan %s", to)
	}
	if n.Plan == to {
		n.Plan = h.noticePlan(to)
	}
	h.notices.Put(to, n)
	if !n.Wake || h.turning(to) {
		return nil
	}
	return h.flushNotices(to)
}

// flushNotices sends what waits for plan id as one prompt.
func (h *taskHub) flushNotices(id string) error {
	text, _ := h.notices.Take(id)
	if text == "" {
		return nil
	}
	return h.deliver(context.Background(), id, []string{text})
}

// turning reports whether plan id's session is in a turn.
func (h *taskHub) turning(id string) bool {
	if o := h.owner(id); o != nil {
		return o.turning
	}
	agent, sid, ok := h.sessionOf(id)
	if !ok {
		return false
	}
	a := h.s.agent(agent)
	if a == nil {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	ss := a.sessions[sid]
	return ss != nil && (ss.prompting || ss.steerTurn != "")
}

// noticesFor is what waits for session (agent, sid)'s next prompt, as a
// block before it ("" none): its plan's notices.
func (h *taskHub) noticesFor(agent, sid string) string {
	if !h.enabled() || h.isClosed() {
		return ""
	}
	text, _ := h.notices.Take(h.planOf(agent, sid))
	return text
}

// delegate hands step n of plan to a new owner (its delegate: spawn
// line): a plan of n's title, done when and body, whose root is the step,
// owned by its agent (else the caller's) in its folder, with its budget.
func (h *taskHub) delegate(ctx context.Context, plan string, n taskgraph.Node) (string, string, error) {
	id, _, err := h.delegateSpawn(ctx, plan, plansvc.DelegateOpts{Title: n.Title, DoneWhen: n.DoneWhen, Body: plansvc.DelegatedBody(&n),
		Agent: planfile.DelegateAgent(&n), Folder: planfile.Meta(&n, planfile.MetaFolder), Budget: planfile.Meta(&n, planfile.MetaBudget)})
	if err != nil {
		return "", "", err
	}
	return id, plansvc.DelegatedRef(id), nil
}

// ── owners ─────────────────────────────────────────────────────────────

// saveLocked writes owners.json, unless the gateway has closed. h.mu is
// held.
func (h *taskHub) saveLocked() {
	if h.isClosed() {
		return
	}
	f := ownersFile{Next: h.next}
	for _, o := range h.owners {
		f.Owners = append(f.Owners, o)
	}
	sort.Slice(f.Owners, func(i, j int) bool { return f.Owners[i].ID < f.Owners[j].ID })
	b, err := json.MarshalIndent(f, "", "  ")
	if err == nil {
		err = h.state.WriteState(ownersState, b)
	}
	if err != nil {
		log.Printf("dun-acp: tasks: %v", err)
	}
}

// update changes owner id with f and saves; false when there is none.
func (h *taskHub) update(id string, f func(o *gwOwner)) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	o := h.owners[id]
	if o == nil {
		return false
	}
	f(o)
	h.saveLocked()
	return true
}

// OwnersNow is every owner as the gateway holds its session now
// (plansvc.Feed).
func (h *taskHub) OwnersNow() []plansvc.OwnerNow {
	h.mu.Lock()
	var all []gwOwner
	for _, o := range h.owners {
		all = append(all, *o)
	}
	h.mu.Unlock()
	var out []plansvc.OwnerNow
	for _, o := range all {
		n := plansvc.OwnerNow{ID: o.ID, Folder: filepath.Clean(o.Folder), Paused: o.Paused != ""}
		live, busy := false, false
		if a := h.s.agent(o.Agent); a != nil && o.SID != "" {
			a.mu.Lock()
			if ss := a.sessions[o.SID]; ss != nil {
				live = ss.proc != nil || ss.waking
				busy = ss.prompting || ss.steerTurn != "" || len(ss.held) > 0 || ss.waking || ss.restoring != nil
				// A question open on it (a live ask) is not idle: a yield
				// stopped the process, withdrew the question with it, and
				// the session slept with the turn waiting on it (Carl
				// 2026-12-17: ask_user running, nothing in Waiting on you).
				busy = busy || a.asksOpen(ss.id)
			}
			a.mu.Unlock()
		}
		n.Loaded = o.running && (live || o.SID == "")
		n.Owed = !o.running && o.Paused == "" && !o.startFailed && (len(o.Queued) > 0 || o.UntilOn)
		n.Idle = !busy && !o.turning && len(o.Queued) == 0 && (!o.UntilOn || n.Paused)
		if !o.idleSince.IsZero() {
			n.IdleFor = time.Since(o.idleSince)
		}
		out = append(out, n)
	}
	return out
}

// StartOwner starts owner id's session on its running slot and sends what
// waited for it (plansvc.Engines): a new session of its agent in its
// folder the first time, else its session, woken or brought back.
func (h *taskHub) StartOwner(id string) error {
	o := h.owner(id)
	if o == nil {
		return fmt.Errorf("no task owner %s", id)
	}
	a := h.s.agent(o.Agent)
	if a == nil {
		return fmt.Errorf("task owner %s: agent %s is not served here", id, o.Agent)
	}
	var texts []string
	h.update(id, func(x *gwOwner) {
		x.running, x.turning, x.startFailed = true, true, false // it is sent its queue, or the turn bound's word
		texts, x.Queued = x.Queued, nil
	})
	ctx, cancel := context.WithTimeout(context.Background(), initTimeout+time.Minute)
	defer cancel()
	if o.SID == "" {
		if len(texts) == 0 {
			texts = []string{h.continueText(id)}
		}
		_, err := a.startPrompted(ctx, o.Folder, textBlocks(texts), func(sid string) {
			h.update(id, func(x *gwOwner) { x.SID = sid })
		})
		if err != nil {
			h.update(id, func(x *gwOwner) {
				x.running, x.turning, x.Queued, x.startFailed = false, false, append(texts, x.Queued...), true
			})
			return err
		}
		h.flush(id)
		return nil
	}
	if len(texts) == 0 {
		texts = []string{h.continueText(id)}
	}
	if err := h.prompt(ctx, o.Agent, o.SID, texts); err != nil {
		h.update(id, func(x *gwOwner) {
			x.running, x.turning, x.Queued, x.startFailed = false, false, append(texts, x.Queued...), true
		})
		return err
	}
	return nil
}

// StopOwner stops owner id's session's process to give its slot back
// (plansvc.Engines): the session sleeps, and its next prompt wakes it. A
// session on a shared process cannot be stopped alone: it gives the slot
// back as it is.
func (h *taskHub) StopOwner(id, why string) {
	o := h.owner(id)
	if o == nil {
		return
	}
	stopped := false
	if a := h.s.agent(o.Agent); a != nil && o.SID != "" {
		a.mu.Lock()
		if ss := a.sessions[o.SID]; ss != nil && ss.proc != nil && ss.proc.sess == ss && !a.shared() {
			a.logf("dun-acp: task owner %s (%s %s): %s", id, o.Agent, o.SID, why)
			a.stopProc(ss.proc)
			stopped = true // its exit gives the slot back (stopped)
		}
		a.mu.Unlock()
	}
	if !stopped {
		h.released(id)
	}
}

// stopped is session (agent, sid)'s process gone: an owner's slot goes
// back.
func (h *taskHub) stopped(agent, sid string) {
	if !h.enabled() {
		return
	}
	if id := h.ownerBySession(agent, sid); id != "" {
		h.released(id)
	}
}

// released gives owner id's slot back; it waits again when work is owed
// (OwnerNow.Owed).
func (h *taskHub) released(id string) {
	h.update(id, func(o *gwOwner) {
		if !o.running {
			return
		}
		o.running, o.turning = false, false
		o.Budget.Released()
	})
	h.q.Held(id, false)
}

// ── delivery: the Writer and the Waker ────────────────────────────────

// WriteCommands delivers cmds to plan id's session (plansvc.Writer): the
// controls dun's engine takes are done here, on the gateway's plan; the
// messages go as one prompt. An owner without its running slot, or
// paused, has the prompt queued until it has one.
func (h *taskHub) WriteCommands(id string, cmds ...proto.Command) error {
	if !h.enabled() {
		return errors.New("this gateway keeps no tasks")
	}
	ctx := context.Background()
	var texts []string
	for _, c := range cmds {
		switch p := c.Payload.(type) {
		case *proto.ControlCmd:
			switch p.ID {
			case "plan-owner": // who spawned it and its task step: recorded at the create
			case "plan-import":
				var x struct {
					Text string `json:"text"`
				}
				if err := json.Unmarshal([]byte(p.Action), &x); err != nil {
					return fmt.Errorf("plan-import: %w", err)
				}
				if _, err := h.service(id).Import(ctx, id, "", x.Text, false); err != nil {
					return err
				}
				h.ensureFile(id)
			case "plan-answer":
				var x proto.PlanAnswerCtl
				if err := json.Unmarshal([]byte(p.Action), &x); err != nil {
					return fmt.Errorf("plan-answer: %w", err)
				}
				if _, err := h.service(id).AnswerCtl(ctx, id, x); err != nil {
					return err
				}
			case "plan-xneed":
				var x proto.PlanXNeedCtl
				if err := json.Unmarshal([]byte(p.Action), &x); err != nil {
					return fmt.Errorf("plan-xneed: %w", err)
				}
				err := h.service(id).Plan(id, "").Edit(ctx, func(g *taskgraph.Graph) error {
					_, err := planfile.ApplyX(g, x.Step, x.Ref, planfile.XState{Title: x.Title, StepTitle: x.StepTitle, State: x.State, Why: x.Why})
					return err
				})
				if err != nil {
					return fmt.Errorf("plan-xneed: %w", err)
				}
			case "plan-raise":
				var x proto.PlanRaiseCtl
				if err := json.Unmarshal([]byte(p.Action), &x); err != nil {
					return fmt.Errorf("plan-raise: %w", err)
				}
				err := h.service(id).Plan(id, "").Edit(ctx, func(g *taskgraph.Graph) error {
					planfile.RaiseStep(g, x.Step)
					return nil
				})
				if err != nil {
					return fmt.Errorf("plan-raise: %w", err)
				}
			case "until":
				h.setUntil(id, p.Action)
			default:
				log.Printf("dun-acp: tasks: control %s means something only to dun; not sent to %s", p.ID, id)
			}
		case *proto.User:
			texts = append(texts, h.translate(id, p.Content))
		case *proto.ServiceNotice:
			if !p.Quiet {
				texts = append(texts, p.Text)
			}
		}
	}
	if len(texts) == 0 {
		return nil
	}
	return h.deliver(ctx, id, texts)
}

// translate puts a message written for dun's engine in the MCP tools'
// words, and adds to an owner's kickoff where its plan is.
func (h *taskHub) translate(id, text string) string {
	out := plansvc.FileWords.Replace(text)
	if plansvc.IsKickoff(text) {
		p := h.ensureFile(id)
		out = strings.ReplaceAll(out, "plan.md", p)
		out += "\n\nYour plan is the file " + p + ": read its contents block first, then the sections you need by their lines, and edit it with your own tools. " +
			"Each save applies whole or not at all; read the block again after saving, it lists every error with its line. How an owner works is in the dun MCP server's instructions."
	}
	return out
}

// setUntil is an owner's turn bound: "plan turns N" (plansvc.OwnerUntil)
// on, "off" off.
func (h *taskHub) setUntil(id, action string) {
	n := 0
	f := strings.Fields(action)
	if len(f) == 3 && f[0] == "plan" && f[1] == "turns" {
		n, _ = strconv.Atoi(f[2])
	}
	h.update(id, func(o *gwOwner) {
		if action == "off" || n <= 0 {
			o.UntilOn = false
			return
		}
		o.UntilOn, o.Turns, o.Stalls, o.Last = true, n, 0, ""
	})
}

// deliver sends texts as one prompt to plan id's session: an owner's
// waits in its queue while it has no slot or is paused.
func (h *taskHub) deliver(ctx context.Context, id string, texts []string) error {
	o := h.owner(id)
	if o == nil {
		agent, sid, ok := h.sessionOf(id)
		if !ok {
			return fmt.Errorf("no session for plan %s", id)
		}
		return h.prompt(ctx, agent, sid, texts)
	}
	if !o.running || o.Paused != "" || o.SID == "" {
		h.update(id, func(x *gwOwner) { x.Queued, x.startFailed = append(x.Queued, texts...), false })
		if !o.running {
			h.q.Wait(id)
		}
		h.q.Poke()
		return nil
	}
	h.update(id, func(x *gwOwner) { x.turning, texts, x.Queued = true, append(x.Queued, texts...), nil })
	if err := h.prompt(ctx, o.Agent, o.SID, texts); err != nil {
		h.update(id, func(x *gwOwner) { x.turning, x.Queued = false, append(texts, x.Queued...) })
		return err
	}
	return nil
}

// flush sends what queued for owner id while it started.
func (h *taskHub) flush(id string) {
	if o := h.owner(id); o != nil && len(o.Queued) > 0 {
		if err := h.deliver(context.Background(), id, nil); err != nil {
			log.Printf("dun-acp: task owner %s: %v", id, err)
		}
	}
}

func (h *taskHub) agentNames() []string {
	var out []string
	for _, a := range h.s.agentList() {
		out = append(out, a.Name)
	}
	return out
}

// prompt sends texts to session (agent, sid) as a prompt: at once when it
// is idle (or asleep: woken), at its turn's end when busy, brought back
// from its log when the gateway does not hold it.
func (h *taskHub) prompt(ctx context.Context, agent, sid string, texts []string) error {
	a := h.s.agent(agent)
	if a == nil {
		return fmt.Errorf("agent %s is not served here", agent)
	}
	blocks := textBlocks(texts)
	if a.promptSession(sid, blocks) {
		return nil
	}
	if a.logs == nil || !a.logs.exists(sid) {
		return fmt.Errorf("session %s of %s is gone", sid, agent)
	}
	if err := a.bringBack(ctx, sid); err != nil {
		return err
	}
	if !a.promptSession(sid, blocks) {
		return fmt.Errorf("session %s of %s did not come back", sid, agent)
	}
	return nil
}

func textBlocks(texts []string) []json.RawMessage {
	var out []json.RawMessage
	for _, t := range texts {
		out = append(out, textBlock(t)) // projectsrun.go
	}
	return out
}

// ── a turn's end: spend, the budget, the turn bound ───────────────────

// continueText is the turn bound's word to an owner whose plan is open.
func (h *taskHub) continueText(id string) string {
	d, _ := h.store.Load(context.Background(), id)
	closed := 0
	for _, n := range d.Graph.Nodes {
		if n.Status == taskgraph.Done || n.Status == taskgraph.Dropped {
			closed++
		}
	}
	return plansvc.Notice{Plan: h.noticePlan(id), Event: "still open", By: "dun", Wake: true, Body: []string{fmt.Sprintf(
		"Your plan is still open (%d of %d steps closed): carry on with it (%s, its contents block first). "+
			"Blocked on someone? [!] with blocked by: (and ask: for the person), and end the turn.", closed, len(d.Graph.Nodes), h.planPath(id))}}.Text()
}

// flushTurn sends what came in for plan p's session in its turn, as one
// message (Tell), once the session is out of it (turning is false: Tell
// puts, then reads turning; this clears turning, then takes).
func (h *taskHub) flushTurn(p string) {
	if p == "" || !h.notices.Wakes(p) {
		return
	}
	h.bg.Go(func() {
		if err := h.flushNotices(p); err != nil {
			log.Printf("dun-acp: tasks: plan %s: %v", p, err)
		}
	})
}

// turnEnded is session (agent, sid)'s turn over: for an owner, its spend
// is noted against its budget (a trip pauses it and asks the person), and
// the turn bound sends it on while its plan is open and moving.
func (h *taskHub) turnEnded(agent, sid string) {
	if !h.enabled() || h.isClosed() {
		return
	}
	h.wakeWithErrors(agent, sid)
	id := h.ownerBySession(agent, sid)
	if id == "" {
		h.flushTurn(h.planOf(agent, sid))
		return
	}
	spend := &proto.Spend{Calls: 1}
	if a := h.s.agent(agent); a != nil {
		a.mu.Lock()
		if ss := a.sessions[sid]; ss != nil && ss.side.cost != nil {
			c := *ss.side.cost
			cur := c.Currency
			switch {
			case c.Estimate:
				cur = llm.CurrencyUSDEstimate
			case strings.EqualFold(cur, "USD") || cur == "":
				cur = llm.CurrencyUSD
			}
			amt := c.Amount
			spend = &proto.Spend{Session: &amt, Currency: cur, Calls: 1, CostedCalls: 1}
		}
		a.mu.Unlock()
	}
	d, _ := h.store.Load(context.Background(), id)
	g := &d.Graph
	open := false
	for _, n := range g.Nodes {
		if n.Status == taskgraph.Todo || n.Status == taskgraph.Doing {
			open = true
		}
	}
	hash := hashOf(planfile.MarkdownWith(g, ""))
	var tripped, more bool
	var o gwOwner
	h.update(id, func(x *gwOwner) {
		x.turning, x.idleSince = false, time.Now()
		if x.Budget.Note(spend) {
			tripped, x.UntilOn = true, false
		}
		switch {
		case !x.UntilOn || x.Paused != "" || len(x.Queued) > 0:
		case !open || x.Turns <= 0:
			x.UntilOn = false
		case hash == x.Last:
			x.Stalls++
			if x.Stalls >= ownerStalls {
				x.UntilOn = false
				log.Printf("dun-acp: task owner %s: %d turns changed nothing in its plan; its run stops", id, x.Stalls)
				break
			}
			more = true
		default:
			x.Stalls, more = 0, true
		}
		if more {
			x.Turns--
		}
		x.Last = hash
		o = *x
	})
	// The owner is out of its turn now, and only now: a notice Tell put
	// while it was still turning (and so did not send) is taken here. Taken
	// before turning was cleared, one put between the two would wait for
	// a turn that may never come.
	h.flushTurn(id)
	if tripped {
		h.asks.AskPerson("", o.Budget.Ask(id, g.Goal, time.Now()))
	}
	if more {
		if err := h.deliver(context.Background(), id, []string{h.continueText(id)}); err != nil {
			log.Printf("dun-acp: task owner %s: %v", id, err)
		}
	}
	h.q.Poke()
}

// wakeWithErrors: errors that remain in session (agent, sid)'s plan file
// at its turn's end wake it with them, once for the same errors.
func (h *taskHub) wakeWithErrors(agent, sid string) {
	if h.watch == nil {
		return
	}
	id := h.planOf(agent, sid)
	errs := h.watch.Problems(id)
	if len(errs) == 0 {
		return
	}
	text := plansvc.ProblemsError(errs).Error()
	h.mu.Lock()
	same := h.told[id] == text
	h.told[id] = text
	h.mu.Unlock()
	if same {
		return
	}
	n := plansvc.Notice{Plan: h.noticePlan(id), Event: fmt.Sprintf("%d error(s) in the plan file", len(errs)), By: "dun", Wake: true,
		Body: []string{fmt.Sprintf("%s lists them in its contents block; your last edit of it did not apply where it was refused:", h.planPath(id)),
			text, "Fix the file, then read the block again."}}
	h.bg.Go(func() {
		if err := h.Tell("", id, "", n); err != nil {
			log.Printf("dun-acp: tasks: plan %s: %v", id, err)
		}
	})
}

// ── delegated steps' owners ─────────────────────────────────────────

// delegateSpawn makes a delegated step's owner: a new session of an agent
// of this gateway's (o.Agent, else the caller's) in o.Folder (else the
// caller's), queued for a running slot, owning the step as a plan of its
// own. caller is the delegating session's plan id ("<agent>:<session>").
// It returns the owner's id and the answer.
func (h *taskHub) delegateSpawn(ctx context.Context, caller string, o plansvc.DelegateOpts) (string, string, error) {
	if !h.enabled() {
		return "", "", errors.New("delegate: this gateway keeps no plan owners (it has no home)")
	}
	cagent, _, _ := h.sessionOf(caller)
	agent := strings.TrimSpace(o.Agent)
	if agent == "" {
		agent = cagent
	}
	a := h.s.agent(agent)
	if a == nil {
		return "", "", fmt.Errorf("delegate: agent %q is not one of this host's (%s)", agent, strings.Join(h.agentNames(), ", "))
	}
	a.mu.Lock()
	dun := a.isDun()
	a.mu.Unlock()
	if dun {
		return "", "", errors.New("delegate: a dun owner is dund's: a dun session's own plan file delegates to one")
	}
	folder := strings.TrimSpace(o.Folder)
	if folder == "" {
		folder = h.folder(caller)
	}
	if !filepath.IsAbs(folder) {
		return "", "", fmt.Errorf("delegate: folder %q: an absolute folder on this host", folder)
	}
	if st, err := os.Stat(folder); err != nil || !st.IsDir() {
		return "", "", fmt.Errorf("delegate: folder %s is not a folder on this host", folder)
	}
	folder = filepath.Clean(folder)
	if o.Worktree {
		return "", "", errors.New("delegate: worktree: a git worktree of its own is dun's (--worktree); dun-acp's owners work in their folder")
	}
	text, err := plansvc.DelegatedPlan(o.Title, o.DoneWhen, o.Body)
	if err != nil {
		return "", "", err
	}
	limit, err := plansvc.ParseBudget(o.Budget)
	if err != nil {
		return "", "", fmt.Errorf("delegate: %w", err)
	}
	_, def := h.knobs()
	budget := plansvc.NewBudget(def)
	if limit != nil {
		budget = plansvc.NewBudget(*limit)
	}
	var notes []string
	if strings.TrimSpace(o.Model) != "" {
		notes = append(notes, "The model is "+agent+"'s own: --model is dun's, and was not applied.")
	}
	if strings.TrimSpace(o.Sandbox) != "" {
		notes = append(notes, "Sandboxes are not applied to "+agent+"'s owners yet.")
	}
	title := strings.Join(strings.Fields(o.Title), " ")
	h.mu.Lock()
	h.next++
	id := ownerPrefix + strconv.Itoa(h.next)
	h.owners[id] = &gwOwner{ID: id, Agent: agent, Folder: folder, By: plansvc.Person, Root: plansvc.DelegatedStep, Title: title,
		Created: time.Now().UTC().Format(time.RFC3339), Budget: budget}
	h.saveLocked()
	h.mu.Unlock()
	cmds := plansvc.StartCommands(plansvc.OwnerControl{By: plansvc.Person, Root: plansvc.DelegatedStep}, text, plansvc.OwnerUntil(1))
	if err := h.WriteCommands(id, cmds...); err != nil {
		h.mu.Lock()
		delete(h.owners, id)
		h.saveLocked()
		h.mu.Unlock()
		return "", "", fmt.Errorf("delegate: %w", err)
	}
	h.ensureFile(id)
	h.q.Kick()
	note := strings.TrimSpace(strings.Join(append([]string{h.q.WaitNote(id, folder), plansvc.BudgetNote(budget.Limit)}, notes...), " "))
	out := fmt.Sprintf("Delegated %q (%s): a new %s session in %s owns it, and works until its plan is done. "+
		"Its root closes only when its done-when passes (with no command, the person approves the account). Its plan and asks show in the desk's Plans and Asks.",
		title, id, agent, folder)
	if note != "" {
		out += " " + note
	}
	return id, out, nil
}

// view is plan id as the asks see it.
func (h *taskHub) view(id string) plansvc.PlanView {
	v := plansvc.PlanView{Mine: true}
	if o := h.owner(id); o != nil {
		v.Known, v.Paused = true, o.Paused
	}
	d, err := h.store.Load(context.Background(), id)
	if err == nil && len(d.Graph.Nodes) > 0 {
		v.Known = true
		g := d.Graph
		v.Graph = &g
	}
	if !v.Known && h.live(id) { // held, or its log kept: a step-less ask still waits
		v.Known = true
	}
	return v
}

// prune drops the asks that no longer wait on the person (plansvc.StillOpen),
// keeping a question its asker closed as decided (plansvc.Asks.Prune).
func (h *taskHub) prune() {
	h.asks.Prune(func(r plansvc.Rec) plansvc.PlanView { return h.view(r.Session) })
}

// hasAsk reports whether ask id is the gateway's (not dund's).
func (h *taskHub) hasAsk(id string) bool {
	if !h.enabled() {
		return false
	}
	_, ok := h.asks.Get("", id)
	return ok
}

// answer delivers the person's answer to ask p.ID (plansvc.Asks.Answer);
// a budget ask's is the gateway's to act on.
func (h *taskHub) answer(p proto.PlanAnswer) (proto.PlanAnswered, error) {
	if !h.enabled() {
		return proto.PlanAnswered{}, plansvc.ErrNoAsk
	}
	h.prune()
	r, ok := h.asks.Get("", p.ID)
	if !ok {
		return proto.PlanAnswered{}, plansvc.ErrNoAsk
	}
	if r.Budget {
		return h.budgetAnswer(r, p)
	}
	return h.asks.Answer("", r, p, plansvc.AnswerTo{Writer: h, PlanDir: h.planDir})
}

// hasDecision reports whether decision id is the gateway's (not dund's).
func (h *taskHub) hasDecision(id string) bool {
	if !h.enabled() {
		return false
	}
	_, err := h.asks.Decision("", id)
	return err == nil
}

// reverse is the person's reversal of the gateway's decision p.ID: the
// record is claimed (a second reversal refused before anything goes),
// their words go to its session (deliver), then the record is marked
// reversed; when they do not go, the claim is given back and nothing is
// marked.
func (h *taskHub) reverse(ctx context.Context, p proto.DecisionReverse) (proto.PlanAnswered, error) {
	words := strings.TrimSpace(p.Words)
	if words == "" {
		return proto.PlanAnswered{}, errors.New("a reversal needs your words: what to do instead, or why")
	}
	d, err := h.asks.ClaimReversal("", p.ID) // a second reversal is refused before anything goes
	if err != nil {
		return proto.PlanAnswered{}, err
	}
	defer h.asks.ReleaseReversal(d.ID) // on every way out, a panic too; after Reverse confirmed it, a no-op
	text := plansvc.ReversalText(proto.DecisionRef{ID: d.ID, Step: d.Step, Question: d.Question, Choice: d.Choice, Words: words})
	if err := h.deliver(ctx, d.Session, []string{text}); err != nil {
		return proto.PlanAnswered{}, fmt.Errorf("decision %s: the reversal did not reach its session: %w", d.ID, err)
	}
	if _, err := h.asks.Reverse("", d.ID, "", words); err != nil {
		return proto.PlanAnswered{}, err
	}
	first, _, _ := strings.Cut(text, "\n")
	return proto.PlanAnswered{Sent: first}, nil
}

// withdraw is the person's withdrawal of pending proposal p.ID
// (plansvc.Asks.PersonWithdraw).
func (h *taskHub) withdraw(p proto.ProposalWithdraw) (proto.PlanAnswered, error) {
	if !h.enabled() {
		return proto.PlanAnswered{}, plansvc.ErrNoAsk
	}
	h.prune()
	return h.asks.PersonWithdraw("", p.ID, p.Reason, plansvc.AnswerTo{Writer: h})
}

// budgetAnswer applies the person's choice on a paused plan: stopped, it
// does no more work; else it goes on, told so.
func (h *taskHub) budgetAnswer(r plansvc.Rec, p proto.PlanAnswer) (proto.PlanAnswered, error) {
	o := h.owner(r.Session)
	if o == nil {
		return proto.PlanAnswered{}, plansvc.ErrNoAsk
	}
	if err := o.Budget.CheckChoice(p.Choice); err != nil {
		return proto.PlanAnswered{}, err
	}
	if _, ok := h.asks.Take("", r.ID); !ok {
		return proto.PlanAnswered{}, plansvc.ErrNoAsk
	}
	var out plansvc.BudgetOutcome
	h.update(o.ID, func(x *gwOwner) {
		out, _ = x.Budget.Answer(p.Choice)
		if out.Stop {
			x.UntilOn, x.Queued = false, nil
		}
	})
	if out.Stop {
		h.q.Poke()
		return proto.PlanAnswered{Sent: out.Sent}, nil
	}
	steps := 1
	if g := h.view(o.ID).Graph; g != nil {
		steps = len(g.Nodes)
	}
	h.setUntil(o.ID, plansvc.OwnerUntil(steps))
	if err := h.deliver(context.Background(), o.ID, []string{out.Message}); err != nil {
		h.asks.Restore(r)
		return proto.PlanAnswered{}, fmt.Errorf("the answer did not reach %s (kept, answer again): %w", o.ID, err)
	}
	return proto.PlanAnswered{Sent: out.Sent}, nil
}

// listing is every open plan the gateway keeps, and the open asks
// (proto.PlanListing, as dund's plan_list): plansvc.Listing over the
// gateway's side (gwListing).
func (h *taskHub) listing() proto.PlanListing {
	if !h.enabled() {
		return proto.PlanListing{Plans: []proto.OpenPlan{}, Asks: []proto.StepAsk{}}
	}
	h.prune()
	l := plansvc.Listing(gwListing{h})
	for _, r := range h.asks.Closed() {
		if v := h.view(r.Session); v.Known {
			r.Outcome = plansvc.Outcome(r.StepAsk, v.Graph) // what happened after: its step now
			l.Closed = append(l.Closed, r.StepAsk)
		}
	}
	for _, d := range h.asks.Decisions() {
		if h.view(d.Session).Known {
			l.Decisions = append(l.Decisions, proto.ListedDecision{Decision: d.Decision}) // its session's name and folder: tasks.opener
		}
	}
	return l
}

// gwListing is the gateway's side of a listing (plansvc.ListingSource):
// the plans its store keeps whose sessions can still be opened, their
// owners' runs, its asks, and its sessions' loops.
type gwListing struct{ h *taskHub }

var _ plansvc.ListingSource = (*gwListing)(nil)

func (l gwListing) ListedPlans() []plansvc.ListedPlan {
	h := l.h
	var out []plansvc.ListedPlan
	for _, id := range h.planIDs() {
		d, err := h.store.Load(context.Background(), id)
		if err != nil || len(d.Graph.Nodes) == 0 || !h.live(id) {
			continue // its session is closed, or its log pruned
		}
		lp := plansvc.ListedPlan{Session: id, Workspace: h.folder(id), Graph: d.Graph, Dir: h.sessionDir(id)}
		if st, err := os.Stat(h.planFile(id)); err == nil {
			lp.At = st.ModTime()
		}
		if o := h.owner(id); o != nil {
			lp.Name, lp.SpawnedBy = o.Title, o.By
			lp.Owner, lp.Budget, lp.Queued = true, o.Budget, h.q.Queued(id)
		}
		out = append(out, lp)
	}
	return out
}

func (l gwListing) ListedAsks() []proto.StepAsk {
	var out []proto.StepAsk
	for _, r := range l.h.asks.All() {
		out = append(out, r.StepAsk)
	}
	return out
}

func (l gwListing) ScheduledIdle(id string) bool { return l.h.scheduledIdle(id) }

// scheduledIdle reports whether plan id's session has a loop (dun_loop)
// and is not in a turn: a tracked step it works waits on the loop then.
func (h *taskHub) scheduledIdle(id string) bool {
	agent, sid, ok := h.sessionOf(id)
	if !ok || h.s.loops == nil || h.s.loops.info(agent, sid) == nil {
		return false
	}
	return !h.turning(id)
}

// live reports whether plan id's session can still be opened: an owner's
// always (its session starts on its slot), a session's while the gateway
// holds it or keeps its log.
func (h *taskHub) live(id string) bool {
	if h.owner(id) != nil {
		return true
	}
	agent, sid, ok := h.sessionOf(id)
	a := h.s.agent(agent)
	return ok && a != nil && (a.holds(sid) || a.logs != nil && a.logs.exists(sid))
}

// opener is plan id's session as the desk opens it: the owner's agent and
// session (its task id until it has started).
func (h *taskHub) opener(id string) planSession {
	agent, sid, _ := h.sessionOf(id)
	p := planSession{Agent: agent, SessionID: sid, Cwd: h.folder(id)}
	if o := h.owner(id); o != nil {
		p.Name = o.Title
		if sid == "" {
			p.SessionID = id
		}
	}
	return p
}
