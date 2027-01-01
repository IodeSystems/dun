package dund

import (
	"crypto/sha256"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/fsnotify/fsnotify"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/hostmodel"
	"github.com/iodesystems/dun/proto"
)

// The host's model (docs/model.md "One model per host, in dund"): each
// principal's records, derived from what dund holds (its sessions, their
// plans and asks, the closed proposals and finished plans, the person's
// asks) and from what other sources registered (model_put: the gateway's
// own tasks and its view of the sessions it holds), sequenced by a
// hostmodel.Store. Nothing is stored: a dund restart is a new epoch, and a
// reader reads a snapshot.
//
// Nothing polls it (Carl 2026-12-23: "Why not use an event system for
// that? Polling is a waste of resources."). It changes when something it
// is made of is said to change, and only that is read again:
//
//   - a session's event of the kinds that change it (modelEvents, through
//     its log's hook): that session's row and plan;
//   - a file in a session directory dund watches (fsnotify, modelFiles):
//     a plan sidecar edited on disk (that session's plan), a transcript
//     dund does not run made or written (that workspace's listing);
//   - the registry saved (a session made, forgotten or changed): every
//     row, the plans kept;
//   - a mutation dund serves (an answer, a withdrawal, a change to one of
//     the person's asks, a person's message): the record it names is
//     pending at once, then confirmed (or failed in place) as the reply
//     goes, derived then, not later (modelPending, modelSettled);
//   - a source's put (model_put): derived at once.
//
// Pokes within modelSettle are one derivation, so a turn's end and the
// plan written in it are seen together. A derivation reads from disk only
// what was marked dirty (modelReads); the rest is what it read last. A
// model with readers and no change does no work at all: no timer runs.

var (
	modelSettle = 25 * time.Millisecond
	// modelFileSettle coalesces a burst of writes to one file (an editor's
	// save is several) into one look.
	modelFileSettle = 50 * time.Millisecond
	// modelKeep is how many changes a model keeps for readers resuming.
	modelKeep = 4096
)

// modelEvents are the event types that change the model.
var modelEvents = map[string]bool{
	"turn_state": true, "plan": true, "agents": true, "engine": true, "ready": true,
	"done": true, "error": true, "turn": true, "proposal_edit": true, "session": true,
}

// modelHub is dund's models, one per principal, and what they read.
type modelHub struct {
	svc  *Service
	once sync.Once
	wake chan struct{}

	mu sync.Mutex
	of map[string]*principalModel

	reads modelReads
	files *modelFiles

	// derives and diskReads count the work done (a test's proof that an
	// idle model does none).
	derives   atomic.Int64
	diskReads atomic.Int64
}

// principalModel is one principal's model and the inputs other sources
// registered into it.
type principalModel struct {
	store   *hostmodel.Store
	mu      sync.Mutex
	sources map[string]proto.ModelInput
}

// model is principal's model, made (and derived once) on first use.
func (s *Service) model(principal string) *principalModel {
	h := &s.models
	h.once.Do(func() {
		// Under h.mu: modelOn reads of under it from the sessions' event
		// goroutines, and then wake (modelPoke).
		h.mu.Lock()
		h.svc, h.wake, h.of = s, make(chan struct{}, 1), map[string]*principalModel{}
		h.mu.Unlock()
		h.reads.init()
		h.reads.count = func() { h.diskReads.Add(1) }
		h.files = newModelFiles(h)
		go h.run()
	})
	h.mu.Lock()
	m := h.of[principal]
	made := m == nil
	if made {
		m = &principalModel{store: hostmodel.NewStore(modelKeep), sources: map[string]proto.ModelInput{}}
		h.of[principal] = m
	}
	h.mu.Unlock()
	if made {
		s.deriveModel(principal, m)
	}
	return m
}

// modelOn: a model was asked for (the hub runs).
func (s *Service) modelOn() bool {
	h := &s.models
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.of != nil
}

// modelPoke says the models may have changed: derived again after
// modelSettle. Free when no model was asked for.
func (s *Service) modelPoke() {
	if !s.modelOn() {
		return
	}
	select {
	case s.models.wake <- struct{}{}:
	default:
	}
}

// modelHook is session id's log's hook: the events that change the model
// mark its row and plan to be read again, and poke it.
func (s *Service) modelHook(id string, ev proto.Event) {
	if !modelEvents[ev.Type] || !s.modelOn() {
		return
	}
	s.models.reads.dirtySession(id)
	switch ev.Type {
	case "turn_state", "done", "error": // its engine says how its turn stands
		s.models.reads.await(id, false)
	}
	if i := strings.LastIndexByte(id, '.'); i > 0 { // a hosted sub-agent's row is its parent's to take (hosted.go)
		s.models.reads.dirtySession(id[:i])
	}
	s.modelPoke()
}

// newLog is a session's log, its events poking the model.
func (s *Service) newLog(id string) *proto.Log {
	l := proto.NewLog(id, logCapacity)
	l.SetHook(func(ev proto.Event) { s.modelHook(id, ev) })
	return l
}

// modelRegistry is the registry saved: every row is read again (a session
// made, forgotten or changed), and the model poked.
func (s *Service) modelRegistry() {
	if !s.modelOn() {
		return
	}
	live := map[string]bool{}
	for _, ses := range s.all() {
		live[ses.id] = true
	}
	s.models.reads.dirtyRows(live)
	s.modelPoke()
}

func (h *modelHub) run() {
	for {
		select {
		case <-h.svc.done:
			h.mu.Lock()
			for _, m := range h.of {
				m.store.Close()
			}
			h.mu.Unlock()
			h.files.close()
			return
		case <-h.wake:
			settle := time.NewTimer(modelSettle)
			select {
			case <-settle.C:
			case <-h.svc.done:
				settle.Stop()
				continue
			}
			select { // the pokes meanwhile are this derivation's
			case <-h.wake:
			default:
			}
		}
		// A poke whose marks a derivation already read (one that ran as
		// they were made, poked by something else) has nothing to derive.
		if !h.reads.stale() {
			continue
		}
		h.deriveAll()
	}
}

func (h *modelHub) deriveAll() {
	h.reads.begin()
	h.mu.Lock()
	of := make(map[string]*principalModel, len(h.of))
	for p, m := range h.of {
		of[p] = m
	}
	h.mu.Unlock()
	for p, m := range of {
		h.svc.deriveModel(p, m)
	}
}

// deriveModel derives principal's records now and puts them into its store.
func (s *Service) deriveModel(principal string, m *principalModel) []proto.ModelDelta {
	return s.deriveMarked(principal, m, nil)
}

// deriveMarked is deriveModel with marks changed in the same batch (a
// mutation confirmed: its record as it is now, its pending mark cleared).
func (s *Service) deriveMarked(principal string, m *principalModel, marks map[string]*hostmodel.Mark) []proto.ModelDelta {
	m.mu.Lock()
	defer m.mu.Unlock() // one derivation at a time, its inputs read inside it: a later one never lands first
	s.models.derives.Add(1)
	inputs := map[string]proto.ModelInput{"dund": s.modelInput(principal)}
	for name, in := range m.sources {
		if name != "dund" {
			inputs[name] = in
		}
	}
	return m.store.Update(hostmodel.Derive(inputs, hostmodel.Options{Person: proto.PersonPrincipal(principal)}), marks)
}

// modelInput is dund's own source: principal's sessions, their plans and
// asks, and the person's asks. dund runs these sessions: their run state is
// the truth (Runs). What is read from disk is what was marked dirty since
// the last read (modelReads).
func (s *Service) modelInput(principal string) proto.ModelInput {
	h := &s.models
	h.files.watch(s.all())
	// The rows first, then the plans: a row read again marks its plan
	// (summaries), so a turn's end is never drawn with a plan read before
	// it. A plan written in a turn has no event of its own, and its file's
	// watch tells of it only after modelFileSettle.
	rows := s.list(principal, h.reads.summaries, h.reads.disk)
	in := proto.ModelInput{Listing: s.planList(principal, h.reads.plan)}
	for _, r := range rows {
		ms := proto.ModelSession{ID: r.ID, Workspace: r.Workspace, Runs: true, State: r.State, AgentState: r.AgentState,
			SpawnedBy: r.SpawnedBy, Starting: r.Running && r.LastEvent == "" && r.Engine == "", Done: r.Done}
		if r.Agent > 0 {
			ms.Title = r.Title // a sub-agent's brief's first line
		} else {
			ms.Prompt = h.reads.words(r.ID) // what the person said first, as dund passed it on
		}
		if ms.State != proto.SessionBusy && ms.State != proto.SessionAsking && h.reads.awaits(r.ID) {
			ms.State = proto.SessionBusy // the person's message is on its way to the engine: its turn is starting
		}
		if t, err := time.Parse(time.RFC3339, r.LastActive); err == nil {
			ms.Updated = t
		}
		in.Sessions = append(in.Sessions, ms)
	}
	if s.yours != nil {
		in.Yours = s.yoursShown(principal, s.yours.List(principal))
	}
	return in
}

// modelNow derives principal's model now, if it was asked for: a change
// dund made, in the model where it is made.
func (s *Service) modelNow(principal string) {
	if !s.modelOn() {
		return
	}
	s.deriveModel(principal, s.model(principal))
}

// ModelGet is principal's model after since in epoch, or a snapshot.
func (s *Service) ModelGet(principal string, q proto.ModelGet) proto.ModelReply {
	return s.model(principal).store.Since(q.Since, q.Epoch)
}

// ModelSubscribe is ModelGet and the batches after it.
func (s *Service) ModelSubscribe(principal string, q proto.ModelSubscribe, buffer int) (proto.ModelReply, *hostmodel.Sub) {
	return s.model(principal).store.Subscribe(q.Since, q.Epoch, buffer)
}

// ModelPut registers a source's input into principal's model (the
// gateway's), replacing what it said before, and derives it now.
func (s *Service) ModelPut(principal string, p proto.ModelPut) error {
	if p.Source == "" || p.Source == "dund" {
		return errModelSource
	}
	m := s.model(principal)
	m.mu.Lock()
	m.sources[p.Source] = p.Input
	m.mu.Unlock()
	s.deriveModel(principal, m)
	return nil
}

// ---- mutations: pending at once, then confirmed or failed in place

// modelPending marks record id of principal's model pending on what was
// asked (docs/model.md "Pending and loading"), pushed now. A model nobody
// asked for is not made for it.
func (s *Service) modelPending(principal, id, kind, what string, op any) {
	if id == "" || !s.modelOn() {
		return
	}
	b, _ := json.Marshal(op)
	p := &proto.Pending{Kind: kind, What: what, By: proto.PersonPrincipal(principal), At: time.Now().UTC(), Op: b}
	m := s.model(principal)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.store.SetMarks(map[string]*hostmodel.Mark{id: {State: proto.RecPending, Pending: p}})
}

// modelSettled ends record id's pending change: confirmed (err nil), the
// model derived now and the mark cleared in the same batch, so the record
// goes from pending to its new version with nothing between; or failed,
// the mark kept in place with why, to be asked again.
func (s *Service) modelSettled(principal, id string, err error) {
	if !s.modelOn() {
		return
	}
	m := s.model(principal)
	if err == nil || id == "" {
		marks := map[string]*hostmodel.Mark{}
		if id != "" {
			marks[id] = nil
		}
		s.deriveMarked(principal, m, marks)
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	mk, ok := m.store.MarkOf(id)
	if !ok || mk.Pending == nil {
		return
	}
	p := *mk.Pending
	p.Error = err.Error()
	m.store.SetMarks(map[string]*hostmodel.Mark{id: {State: proto.RecFailed, Pending: &p}})
}

// personSaid is what the model takes of c, a command of the person's to
// session ses, before it is sent: whether it is a message (a turn starts
// on it), and whether its words were kept as the first said in the
// session (nothing asked in it before, in this dund's life or its
// transcript): its ask's words.
type personSaid struct {
	message bool
	first   bool
}

// personSaidOf marks the session awaiting its turn, and keeps its first
// words, before c goes, in one change: its engine may answer before the
// send returns, and any derivation meanwhile draws the ask with both, never
// busy and titled by its folder. modelSaid derives once it went, or takes
// both back when it did not.
func (s *Service) personSaidOf(ses *session, c proto.Command) personSaid {
	u, ok := c.Payload.(*proto.User)
	if !ok || u.Auto || ses.host != nil {
		return personSaid{}
	}
	first := ""
	if !s.models.reads.hasWords(ses.id) && !harness.SessionAsked(ses.workspace, ses.id) {
		first = u.Content
	}
	return personSaid{message: true, first: s.models.reads.asked(ses.id, first)}
}

// modelSaid is the person's message sent to session id, in the model now
// (not when its engine's events, or a later read of its log, say so): its
// first words are its ask's words, and the session works from now until
// its engine says how its turn stands (a turn_state, a done, an error), so
// an ask just asked is never drawn done before its turn begins.
func (s *Service) modelSaid(principal, id string, p personSaid, err error) {
	if !p.message {
		return
	}
	if err != nil { // not sent: no turn starts, and its words are not the first said
		s.models.reads.unasked(id, p.first)
		return
	}
	if s.modelOn() {
		s.deriveModel(principal, s.model(principal))
	}
}

// planAnswerModeled is PlanAnswerFrom as the model sees it: the question
// pending from the moment it is asked, confirmed or failed in place as
// the answer is (the socket's plan_answer).
func (s *Service) planAnswerModeled(principal string, pid int, p proto.PlanAnswer) (proto.PlanAnswered, error) {
	id := questionOf(p.ID)
	s.modelPending(principal, id, proto.PendAnswer, answerWords(p), p)
	r, err := s.PlanAnswerFrom(principal, pid, p)
	s.modelSettled(principal, id, err)
	return r, err
}

// withdrawModeled is ProposalWithdrawFrom as the model sees it.
func (s *Service) withdrawModeled(principal string, pid int, p proto.ProposalWithdraw) (proto.PlanAnswered, error) {
	id := questionOf(p.ID)
	s.modelPending(principal, id, proto.PendWithdraw, "withdraw", p)
	r, err := s.ProposalWithdrawFrom(principal, pid, p)
	s.modelSettled(principal, id, err)
	return r, err
}

// yourAsksModeled is YourAsksFrom as the model sees it: a change to one of
// the person's asks pending, then confirmed or failed; a list changes
// nothing.
func (s *Service) yourAsksModeled(principal string, pid int, p proto.YourAsks) (proto.YourAsksDone, error) {
	if p.Op == proto.YoursList {
		return s.YourAsksFrom(principal, pid, p)
	}
	id := yoursRecord(p.Item)
	s.modelPending(principal, id, proto.PendYours, p.Op, p)
	r, err := s.YourAsksFrom(principal, pid, p)
	s.modelSettled(principal, id, err)
	return r, err
}

// questionOf is the question record an ask's answer changes.
func questionOf(ask string) string {
	if ask == "" {
		return ""
	}
	return "q:" + ask
}

// yoursRecord is the request record a change to one of the person's asks
// changes ("" none named).
func yoursRecord(item string) string {
	if item == "" {
		return ""
	}
	return "req:" + item
}

// answerWords is an answer in a word or two, as a pending mark says it.
func answerWords(a proto.PlanAnswer) string {
	switch {
	case a.Reject:
		return "reject"
	case a.Approve != nil && *a.Approve:
		return "approve"
	case a.Approve != nil:
		return "reject"
	case a.Choice != "":
		return a.Choice
	case a.Ask != "":
		return "ask " + a.Ask
	}
	return "answer"
}

// ---- what a derivation reads, kept until something says it changed

// modelReads keeps what the model read from disk and from the sessions'
// locks, each entry until it is marked dirty: a session's summary (its row:
// state, times), its plan, a workspace's transcripts on disk. A read
// started before a mark is not kept as clean (gen), so a change made
// during a read is read again next time.
type modelReads struct {
	mu    sync.Mutex
	gen   uint64
	rows  map[string]*kept[proto.SessionSummary] // by session id
	plans map[string]*kept[planRead]             // by session id
	disks map[string]*kept[[]diskSession]
	first map[string]string // a session's first words, as dund passed them on
	// awaiting: a person's message sent, its engine's turn state not in yet.
	awaiting map[string]bool
	// unseen: a change no kept entry says (a mark of an entry never read,
	// a session made, an await), since the hub's last derivation began.
	unseen bool
	count  func() // each read from disk or a session's locks
}

type kept[T any] struct {
	v     T
	clean bool
	gen   uint64 // the mark the read began after
}

func (r *modelReads) init() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.rows, r.plans, r.disks = map[string]*kept[proto.SessionSummary]{}, map[string]*kept[planRead]{}, map[string]*kept[[]diskSession]{}
	if r.first == nil {
		r.first = map[string]string{}
	}
}

// get is k's value, read with read when it is not clean. A mark between
// the read's start and its end (k.gen moved) leaves it dirty.
func get[T any](r *modelReads, m map[string]*kept[T], key string, read func() T) T {
	r.mu.Lock()
	k := m[key]
	if k == nil {
		k = &kept[T]{}
		m[key] = k
	}
	if k.clean {
		v := k.v
		r.mu.Unlock()
		return v
	}
	g := k.gen
	r.mu.Unlock()
	if r.count != nil {
		r.count()
	}
	v := read()
	r.mu.Lock()
	if k.gen == g {
		k.v, k.clean = v, true
	}
	r.mu.Unlock()
	return v
}

func dirty[T any](r *modelReads, m map[string]*kept[T], key string) {
	k := m[key]
	if k == nil {
		r.unseen = true
		return
	}
	k.gen++
	k.clean = false
}

func (r *modelReads) dirtySession(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	dirty(r, r.rows, id)
	dirty(r, r.plans, id)
}

func (r *modelReads) dirtyPlan(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	dirty(r, r.plans, id)
}

// dirtyRows marks every row, and forgets the entries of the sessions not
// in live (forgotten).
func (r *modelReads) dirtyRows(live map[string]bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.unseen = true // a session made has no row yet
	for id := range r.rows {
		dirty(r, r.rows, id)
	}
	for _, m := range []map[string]bool{keys(r.rows), keys(r.plans)} {
		for id := range m {
			if !live[id] && !strings.Contains(id, ".") {
				delete(r.rows, id)
				delete(r.plans, id)
				delete(r.first, id)
			}
		}
	}
}

func keys[V any](m map[string]V) map[string]bool {
	out := make(map[string]bool, len(m))
	for k := range m {
		out[k] = true
	}
	return out
}

func (r *modelReads) dirtyDisk(ws string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	dirty(r, r.disks, ws)
}

// plan is session ses's plan, read when it was marked.
func (r *modelReads) plan(ses *session) planRead {
	return get(r, r.plans, ses.id, func() planRead { return readPlan(ses) })
}

// disk is a workspace's transcripts on disk, read when it was marked.
func (r *modelReads) disk(ws string) []diskSession {
	return get(r, r.disks, ws, func() []diskSession { return diskSessions(ws) })
}

// summaries is each session's summary, taken again (bounded, as List's)
// only for the ones marked; a session's sub-agents' rows come with it.
func (r *modelReads) summaries(sess []*session) []proto.SessionSummary {
	out := make([]proto.SessionSummary, len(sess))
	var stale []*session
	var at []int
	r.mu.Lock()
	gens := map[string]uint64{}
	for i, ses := range sess {
		k := r.rows[ses.id]
		if k == nil {
			k = &kept[proto.SessionSummary]{}
			r.rows[ses.id] = k
		}
		if k.clean {
			out[i] = k.v
			continue
		}
		gens[ses.id] = k.gen
		stale, at = append(stale, ses), append(at, i)
	}
	r.mu.Unlock()
	if len(stale) > 0 {
		if r.count != nil {
			for range stale {
				r.count()
			}
		}
		got := listSummaries(stale)
		r.mu.Lock()
		for j, ses := range stale {
			dirty(r, r.plans, ses.id) // read again after its row: the plan as it is by then
			out[at[j]] = got[j]
			if k := r.rows[ses.id]; k != nil && k.gen == gens[ses.id] {
				k.v, k.clean = got[j], true
			}
		}
		r.mu.Unlock()
	}
	return out[:len(out):len(out)]
}

// asked marks session id awaiting its turn and keeps words as its first
// words, under one lock: a derivation reads both or neither. words "" or
// id's first words already kept: only the await. True when words are kept.
func (r *modelReads) asked(id, words string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.awaiting == nil {
		r.awaiting = map[string]bool{}
	}
	r.unseen = true
	r.awaiting[id] = true
	w := strings.TrimSpace(words)
	if w == "" || r.first[id] != "" {
		return false
	}
	if r.first == nil {
		r.first = map[string]string{}
	}
	r.first[id] = w
	return true
}

// unasked takes back asked for a message not sent: the await, and the
// first words when asked kept them (words).
func (r *modelReads) unasked(id string, words bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.unseen = true
	delete(r.awaiting, id)
	if words {
		delete(r.first, id)
	}
}

func (r *modelReads) hasWords(id string) bool { return r.words(id) != "" }

// await marks session id as having a person's message its engine has not
// answered with its turn's state yet (on), or not.
func (r *modelReads) await(id string, on bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.awaiting == nil {
		r.awaiting = map[string]bool{}
	}
	r.unseen = true
	if on {
		r.awaiting[id] = true
	} else {
		delete(r.awaiting, id)
	}
}

// begin is a hub's derivation beginning: what it reads is read from now.
func (r *modelReads) begin() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.unseen = false
}

// stale reports whether a derivation would read anything again: a change
// no kept entry says, or an entry marked and not read since its mark.
func (r *modelReads) stale() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.unseen || anyDirty(r.rows) || anyDirty(r.plans) || anyDirty(r.disks)
}

func anyDirty[T any](m map[string]*kept[T]) bool {
	for _, k := range m {
		if !k.clean {
			return true
		}
	}
	return false
}

func (r *modelReads) awaits(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.awaiting[id]
}

func (r *modelReads) words(id string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.first[id]
}

// ---- the session directories, watched

// modelFiles watches the session directories of the sessions dund holds
// (one per workspace, harness.RootDir): a plan sidecar (<id>.plan.json)
// written marks its session's plan; a transcript (<id>.jsonl) made, or
// written by a session dund does not run, marks the workspace's listing.
// A burst of events on one file is one look, modelFileSettle after the
// last.
// seen holds a watched file's content hash at the last look that
// dirtied it. A second event for the same write, processed after
// that look's timer fired, carries the same hash and is no new
// change; without it, it dirties and derives again for nothing read.
// Size and modification time do not discriminate: a rewrite can
// keep both and still change the plan, so the content is hashed.

type modelFiles struct {
	h  *modelHub
	fw *fsnotify.Watcher

	mu     sync.Mutex
	dirs   map[string][]string // a watched directory: its workspaces
	roots  map[string]string   // a workspace: its directory
	timers map[string]*time.Timer
	seen   map[string][32]byte // a file: its content hash at the last look
	closed bool
}

func newModelFiles(h *modelHub) *modelFiles {
	f := &modelFiles{h: h, dirs: map[string][]string{}, roots: map[string]string{}, timers: map[string]*time.Timer{}, seen: map[string][32]byte{}}
	fw, err := fsnotify.NewWatcher()
	if err != nil {
		log.Printf("dund: the model: no file watch (%v): a session file edited on disk shows at its session's next event", err)
		return f
	}
	f.fw = fw
	go f.run()
	return f
}

// watch watches the session directories of sess, and stops watching the
// ones none of them is in. A directory watched now is read again: what
// was written in it before its watch sent no event, and a read kept from
// before (it was not watched, or its watch could not be made) may be
// stale.
func (f *modelFiles) watch(sess []*session) {
	if f.fw == nil {
		return
	}
	var fresh []string // the workspaces watched now
	defer func() {
		for _, ws := range fresh {
			f.h.reads.dirtyDisk(ws)
		}
		for _, ses := range sess {
			if slices.Contains(fresh, ses.workspace) {
				f.h.reads.dirtyPlan(ses.id)
			}
		}
	}()
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		return
	}
	want := map[string]bool{}
	for _, ses := range sess {
		ws := ses.workspace
		if want[ws] {
			continue
		}
		want[ws] = true
		if _, ok := f.roots[ws]; ok {
			continue
		}
		dir := harness.RootDir(ws)
		_ = os.MkdirAll(dir, 0o700) // the session directory dund's sessions write into, made now so it can be watched
		if err := f.fw.Add(dir); err != nil {
			continue // the next derivation tries again
		}
		f.roots[ws] = dir
		f.dirs[dir] = append(f.dirs[dir], ws)
		fresh = append(fresh, ws)
	}
	for ws, dir := range f.roots {
		if want[ws] {
			continue
		}
		delete(f.roots, ws)
		left := slicesDelete(f.dirs[dir], ws)
		if len(left) == 0 {
			delete(f.dirs, dir)
			_ = f.fw.Remove(dir)
		} else {
			f.dirs[dir] = left
		}
	}
}

func slicesDelete(l []string, v string) []string {
	out := l[:0]
	for _, x := range l {
		if x != v {
			out = append(out, x)
		}
	}
	return out
}

func (f *modelFiles) run() {
	for {
		select {
		case ev, ok := <-f.fw.Events:
			if !ok {
				return
			}
			f.event(ev)
		case _, ok := <-f.fw.Errors:
			if !ok {
				return
			}
		}
	}
}

// event looks at one file event: a plan sidecar's or a transcript's, after
// the burst it is part of.
func (f *modelFiles) event(ev fsnotify.Event) {
	base := filepath.Base(ev.Name)
	var look func()
	switch {
	case strings.HasSuffix(base, ".plan.json"):
		id := strings.TrimSuffix(base, ".plan.json")
		look = func() { f.h.reads.dirtyPlan(id) }
	case strings.HasSuffix(base, ".jsonl") && !strings.Contains(strings.TrimSuffix(base, ".jsonl"), "."):
		id := strings.TrimSuffix(base, ".jsonl")
		if ev.Op&(fsnotify.Write|fsnotify.Chmod) != 0 && ev.Op&(fsnotify.Create|fsnotify.Remove|fsnotify.Rename) == 0 && f.h.svc.byID(id) != nil {
			return // a session dund runs: its events say what changed
		}
		f.mu.Lock()
		wss := append([]string(nil), f.dirs[filepath.Dir(ev.Name)]...)
		f.mu.Unlock()
		look = func() {
			for _, ws := range wss {
				f.h.reads.dirtyDisk(ws)
			}
		}
	default:
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		return
	}
	if t := f.timers[ev.Name]; t != nil {
		t.Stop()
	}
	name := ev.Name
	// Hash before dropping the timer entry: while the look is in
	// flight the timer still lists the file, so a caller waiting
	// for no pending timers also waits for this look's mark.
	var tm *time.Timer
	tm = time.AfterFunc(modelFileSettle, func() {
		b, err := os.ReadFile(name)
		same := false
		f.mu.Lock()
		if err == nil {
			sum := sha256.Sum256(b)
			if f.seen == nil {
				f.seen = map[string][32]byte{}
			}
			if f.seen[name] == sum {
				same = true
			} else {
				f.seen[name] = sum
			}
		}
		if f.timers[name] == tm {
			delete(f.timers, name)
		}
		f.mu.Unlock()
		if same {
			return // the same write, seen again: nothing new to read
		}
		// A file that cannot be read (removed, renamed) has no hash to
		// compare: look anyway, as before, so its removal is drawn.
		look()
		f.h.svc.modelPoke()
	})
	f.timers[name] = tm
}

func (f *modelFiles) close() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed = true
	for _, t := range f.timers {
		t.Stop()
	}
	if f.fw != nil {
		_ = f.fw.Close()
	}
}

// followModel serves model_subscribe on c: the reply, then each batch,
// until c closes or falls behind (an ack with ErrSlow; it subscribes again
// after its last seq).
func (c *conn) followModel(cmd proto.Command, q proto.ModelSubscribe) {
	first, sub := c.srv.svc.ModelSubscribe(c.who, q, 64)
	defer sub.Close()
	c.reply(cmd, "", &first)
	for {
		select {
		case <-c.done:
			return
		case b, ok := <-sub.C():
			if !ok {
				if err := sub.Err(); err != nil {
					c.ack(proto.Command{CID: cmd.CID + ".end"}, "", err)
				}
				return
			}
			c.reply(proto.Command{}, "", &b)
		}
	}
}

var errModelSource = errorString("model_put: a source names itself, and not dund")

type errorString string

func (e errorString) Error() string { return string(e) }
