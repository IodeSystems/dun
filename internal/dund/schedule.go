package dund

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/textfmt"
	"github.com/iodesystems/dun/internal/trigger"
	"github.com/iodesystems/dun/proto"
)

// The scheduler: messages a person set to arrive later (/schedule) and
// prompts that repeat (/loop), for their own sessions. docs/scheduling.md
// has the reasoning; this is the short form.
//
// It lives in dund, not in an engine or a client, because the two things it
// must survive are exactly the things those do not: no client attached (a
// message set for 9:00 tomorrow is set so the person can leave), and the
// engine reaped for being idle (30 minutes of nothing, which is what a
// session waiting for 9:00 tomorrow is). dund outlives both, and is what
// starts an engine again on a command, so firing is just a command: a user
// message through session.send, which resumes a stopped engine on the same
// conversation. A busy session takes a message the way it takes one typed
// mid-turn — the engine queues it into the running turn — because that is
// what a message is; dund adds no queue of its own.
//
// The clock is internal/trigger's engine, the one the gateway's dun_loop
// and every host's watches run on: one goroutine, one timer on the
// earliest entry, never trusted past schedMaxWait (the wall clock is read
// again, so "fires at 15:00" means the wall clock's 15:00 across a sleep, an
// NTP step or a DST change). What is dund's here is the store
// (schedule.json), who may do what (the person's loop and gate stand
// against the model's; one model-set loop per session), and what a firing
// says.
//
// A loop is a repeating entry, not another mechanism. Fixed loops (Every >
// 0) move At on by Every each firing; a self-paced loop (proto.SelfPaced)
// fires, then waits with no time at all (Awaiting) until its session's turn
// ends — by then the model has either called loop_ctl, which set the next
// time, or it has not, and selfPaceDefault applies and the person is told.
// An idle loop (Idle set) has no time of its own either: the minute tick
// asks the idle predicate — the session out of a turn for its after, no
// child of it running or waiting — and fires when the session is idle.
// Missed firings (dund was down) are not replayed as a burst: the next
// firing counts from when the late one actually went.
//
// While an upgrade is pending nothing fires (held; Carl 2026-11-10): a
// firing starts a turn, or adds to one, and that delays the restart the
// upgrade waits for. A held entry keeps its At, so it is due the moment the
// hold ends — in the next dund, which loads it due from schedule.json, or in
// this one when the upgrade fails — and fires once however many runs it
// missed, as after any downtime.

// Variables so tests can shorten them.
var (
	// selfPaceDefault is a self-paced loop's next run when the model ended
	// its turn without calling loop_ctl.
	selfPaceDefault = 20 * time.Minute
	// schedRetry is how long a firing waits when it cannot go now: a loop
	// whose session is in a turn (a loop prompt stacked on its own previous
	// run, still going, is the one message nobody wants; the turn's end
	// wakes it sooner), or an engine that would not start.
	schedRetry = time.Minute
	// schedMaxWait bounds one sleep of the scheduler (see above).
	schedMaxWait = time.Minute
	// schedBurst is how many entries one look fires (or gates); the rest of
	// those due are staggered schedStagger apart, schedBurst at a time.
	// After a dund that was down or wedged every loop is due at once, and
	// each firing may start an engine: they came in one burst (2026-12-11).
	// Missed runs are not caught up: a loop fires once and its next run is
	// an interval after that.
	schedBurst   = 4
	schedStagger = 15 * time.Second
	// schedHold is how long a firing waits whose session is not in dund's
	// registry (one moved aside, or lost): it waits for it, rather than be
	// dropped. A forgotten session's entries go with it (dropSession).
	schedHold = 10 * time.Minute
)

// The bounds on a loop's pace. A loop faster than a minute is a busy-wait
// that pays for a model call each spin; slower than a day is a reminder,
// which /schedule is for.
const (
	loopMin = time.Minute
	loopMax = 24 * time.Hour
)

// schedEntry is an entry as stored: its trigger (the engine's part: when,
// gate, state), what it sends and to whom, and the owner whose entries a
// principal may touch. Its JSON is schedule.json's from before the engine,
// field for field.
type schedEntry struct {
	trigger.Entry
	ID      int       `json:"id"`
	Session string    `json:"session"`
	Text    string    `json:"text"`
	By      string    `json:"by,omitempty"`
	ByName  string    `json:"by_name,omitempty"`
	Created time.Time `json:"created"`
	SetBy   string    `json:"set_by,omitempty"`
	Plan    bool      `json:"plan,omitempty"`
	Step    string    `json:"step,omitempty"`
	Owner   string    `json:"owner"`
	// gateBlock is a gated firing's gate output, as the message carries it.
	gateBlock string
}

// Trig is the entry's trigger, for the engine.
func (e *schedEntry) Trig() *trigger.Entry { return &e.Entry }

// wire is the entry as a client lists it, name its target's.
func (e schedEntry) wire(name string) proto.SchedEntry {
	return proto.SchedEntry{ID: e.ID, Session: e.Session, Name: name, At: e.At, Every: e.Every, Cron: e.Cron, Idle: e.Idle,
		Text: e.Text, By: e.By, ByName: e.ByName, Created: e.Created, Iteration: e.Iteration, Awaiting: e.Awaiting,
		Gate: e.Gate, Gated: e.Gated, GateLast: e.GateLast, GateBy: e.GateBy, SetBy: e.SetBy, Plan: e.Plan, Step: e.Step}
}

type schedFile struct {
	Next    int           `json:"next"`
	Entries []*schedEntry `json:"entries"`
}

// scheduler is dund's store of entries over the trigger engine. The
// engine's lock guards the entries; busy, idle, deliver and gate reach into
// sessions and are only ever called with it released.
type scheduler struct {
	path string
	now  func() time.Time
	// busy reports whether a session is in a turn; deliver sends one firing.
	// An error from deliver puts the firing back schedRetry later, or
	// schedHold later for ErrNoSession (the session is not in the registry).
	// idle reports whether a session is idle for an idle loop: out of a
	// turn for at least after, with no child of it running or waiting,
	// and (endedAfter set) a turn ended since then.
	busy    func(session string) bool
	idle    func(session string, after time.Duration, endedAfter time.Time) bool
	deliver func(e schedEntry) error
	// held reports that nothing may fire now (an upgrade is pending).
	held func() bool
	// gate runs a loop's gate (schedgate.go); spawn runs it off the
	// scheduler's goroutine (tests: inline).
	gate  func(e schedEntry, timeout time.Duration) gateResult
	spawn func(func())

	saveMu sync.Mutex // orders writes, as Service.saveMu does
	closed bool       // under saveMu: close ran; save writes nothing
	idMu   sync.Mutex
	next   int

	eng *trigger.Engine[int, schedEntry, *schedEntry]
}

func loadScheduler(path string, now func() time.Time) (*scheduler, error) {
	sc := &scheduler{path: path, now: now,
		busy: func(string) bool { return false }, idle: func(string, time.Duration, time.Time) bool { return false },
		deliver: func(schedEntry) error { return nil },
		held:    func() bool { return false },
		gate:    func(schedEntry, time.Duration) gateResult { return gateResult{} }}
	sc.eng = &trigger.Engine[int, schedEntry, *schedEntry]{
		Now:          func() time.Time { return sc.now() },
		MaxWait:      schedMaxWait,
		Burst:        schedBurst,
		Stagger:      schedStagger,
		IdleCooldown: schedRetry,
		Held:         func() bool { return sc.held() },
		Ready: func(_ int, e schedEntry) trigger.Readiness {
			// A loop run waits while its session is in a turn; a one-shot
			// goes anyway: it is news, and the engine queues it.
			if e.Loop() && sc.busy(e.Session) {
				return trigger.Busy
			}
			return trigger.Go
		},
		Idle: func(_ int, e schedEntry) bool {
			// A prompt loop's firing starts a turn: the loop waits for that
			// turn's end, not only the cooldown. A plan firing starts none.
			var endedAfter time.Time
			if !e.Plan {
				endedAfter = e.Fired
			}
			return sc.idle(e.Session, *e.Idle, endedAfter)
		},
		Gate: func(f trigger.Firing[int, schedEntry], timeout time.Duration) trigger.Result {
			r := sc.gate(f.E, timeout)
			return trigger.Result{Run: r.run, Out: r.block, Cut: r.cut}
		},
		GateTimeout: func(e *trigger.Entry) time.Duration { return trigger.HalfPace(e, gateTimeoutMax) },
		Retry:       gateRetry,
		BusyRetry:   func(*trigger.Entry) time.Duration { return schedRetry },
		Act:         sc.act,
		Changed:     sc.save,
		Logf:        log.Printf,
	}
	sc.spawn = sc.eng.Go // tests: inline
	sc.eng.Spawn = func(f func()) { sc.spawn(f) }
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return sc, nil
	}
	if err != nil {
		return nil, fmt.Errorf("dund: schedule: %w", err)
	}
	var f schedFile
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, fmt.Errorf("dund: schedule %s: %w", path, err)
	}
	sc.next = f.Next
	sort.Slice(f.Entries, func(i, j int) bool { return f.Entries[i].ID < f.Entries[j].ID })
	saved := sc.eng.Changed
	sc.eng.Changed = nil // loading is not a change
	for _, e := range f.Entries {
		// A self-paced loop that was waiting for its turn to end will not see
		// that end: the dund that started the turn is gone. Its default
		// applies, as if the turn had ended without loop_ctl.
		if e.Awaiting {
			e.Awaiting, e.At = false, now().Add(selfPaceDefault)
		}
		sc.eng.Put(e.ID, *e)
		sc.next = max(sc.next, e.ID)
	}
	sc.eng.Changed = saved
	return sc, nil
}

// act carries out one firing: the session's deliver.
func (sc *scheduler) act(f trigger.Firing[int, schedEntry]) trigger.Outcome {
	e := f.E
	if f.Gate != nil {
		e.gateBlock = f.Gate.Out
	}
	err := sc.deliver(e)
	switch {
	case err == nil:
		return trigger.Ran
	case errors.Is(err, ErrNoSession):
		// Not dropped: a session dund's registry lacks may come back (a
		// registry moved aside and restored, 2026-12-11). A person cancels
		// the entry; a forget drops it.
		log.Printf("dund: schedule: entry %d: session %s is not in dund's registry; held, again in %s (dun schedule cancel %d drops it)",
			e.ID, e.Session, schedHold, e.ID)
		return trigger.Retry(schedHold)
	default:
		log.Printf("dund: schedule: entry %d to %s: %v; again in %s", e.ID, e.Session, err, schedRetry)
		return trigger.Retry(schedRetry)
	}
}

// save writes every entry, whole file to a temp and a rename.
func (sc *scheduler) save() {
	sc.saveMu.Lock()
	defer sc.saveMu.Unlock()
	if sc.closed {
		return
	}
	sc.idMu.Lock()
	f := schedFile{Next: sc.next}
	sc.idMu.Unlock()
	for _, e := range sc.eng.All() {
		c := e
		f.Entries = append(f.Entries, &c)
	}
	if f.Entries == nil {
		f.Entries = []*schedEntry{}
	}
	sort.Slice(f.Entries, func(i, j int) bool { return f.Entries[i].ID < f.Entries[j].ID })
	b, err := json.MarshalIndent(f, "", "  ")
	if err == nil {
		err = writeFileAtomic(sc.path, b)
	}
	if err != nil {
		log.Printf("dund: schedule: %v", err)
	}
}

// start runs the scheduler until done closes; wait waits for it to stop.
func (sc *scheduler) start(done <-chan struct{}) {
	sc.eng.Start()
	go func() {
		<-done
		sc.eng.Stop()
	}()
}

// close waits for run and the gates it spawned, and their saves, at most d
// (0: no bound), then ends saving: Service.Close and Detach call it, so
// nothing writes the schedule after they return. A gate ends with them,
// cut (runGate); a firing's delivery fails, the engine start refused. One
// that ends past d saves nothing, as a cut. A change after it (a late
// request) is not saved: the schedule on disk is the one at Close.
func (sc *scheduler) close(d time.Duration) {
	sc.eng.Close(d)
	sc.saveMu.Lock()
	sc.closed = true
	sc.saveMu.Unlock()
}

// earliest is the soonest time any entry fires (engine.Earliest).
func (sc *scheduler) earliest() (time.Time, bool) { return sc.eng.Earliest() }

// fireDue fires every entry due now, earliest first (ties by id, which is
// the order they were made), and returns what it fired. Held, it fires
// nothing and moves nothing.
func (sc *scheduler) fireDue() []schedEntry {
	var out []schedEntry
	for _, f := range sc.eng.Look() {
		e := f.E
		if f.Gate != nil {
			e.gateBlock = f.Gate.Out
		}
		out = append(out, e)
	}
	return out
}

// turnEnded is a turn's end in session: a self-paced loop of it still
// waiting gets selfPaceDefault, and a loop deferred for the turn is due at
// once. It returns the self-paced ones, for the person to be told.
func (sc *scheduler) turnEnded(session string) []schedEntry {
	now := sc.now()
	var out []schedEntry
	sc.eng.Each(func(_ int, e *schedEntry) (bool, bool) {
		if e.Session == session && e.Awaiting {
			e.Awaiting, e.At = false, now.Add(selfPaceDefault)
			out = append(out, *e)
			return true, true
		}
		return true, false
	})
	sc.eng.Wake(func(_ int, e schedEntry) bool { return e.Session == session })
	return out
}

var errNoEntry = errors.New("no such scheduled entry")

func noEntry(id int) error { return fmt.Errorf("%w: %d (/schedule lists them)", errNoEntry, id) }

func (sc *scheduler) newID() int {
	sc.idMu.Lock()
	defer sc.idMu.Unlock()
	sc.next++
	return sc.next
}

// add stores e (its ID and Created are set here) and returns it.
func (sc *scheduler) add(e schedEntry) schedEntry {
	e.ID, e.Created = sc.newID(), sc.now()
	sc.eng.Put(e.ID, e)
	return e
}

// setModelLoop stores e, the model's loop of e.Session (loop_set), in
// place of any loop the model set there before: one model-set loop per
// session, as the gateway's dun_loop keeps one per session. The person's
// loops stand beside it. It answers the new entry and the ids replaced.
func (sc *scheduler) setModelLoop(e schedEntry) (schedEntry, []int) {
	var gone []int
	sc.eng.Each(func(id int, o *schedEntry) (bool, bool) {
		if o.Owner == e.Owner && o.Session == e.Session && o.Loop() && o.SetBy == setByModel {
			gone = append(gone, id)
			return false, true
		}
		return true, false
	})
	e = sc.add(e)
	slices.Sort(gone)
	return e, gone
}

// list is owner's entries by when they fire; a waiting self-paced loop,
// which has no time yet, last.
func (sc *scheduler) list(owner string) []schedEntry {
	var out []schedEntry
	for _, e := range sc.eng.All() {
		if e.Owner == owner {
			out = append(out, e)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.At.IsZero() != b.At.IsZero() {
			return b.At.IsZero()
		}
		if !a.At.Equal(b.At) {
			return a.At.Before(b.At)
		}
		return a.ID < b.ID
	})
	return out
}

// update runs f on owner's entry id under the lock, then saves; f returning
// false removes the entry. It returns the entry as f left it.
func (sc *scheduler) update(owner string, id int, f func(e *schedEntry) (keep bool, err error)) (schedEntry, error) {
	out, found, err := sc.eng.Update(id, func(e *schedEntry) (bool, error) {
		if e.Owner != owner {
			return true, noEntry(id)
		}
		return f(e)
	})
	if !found {
		return schedEntry{}, noEntry(id)
	}
	if err != nil {
		return schedEntry{}, err
	}
	return out, nil
}

func (sc *scheduler) get(owner string, id int) (schedEntry, error) {
	e, ok := sc.eng.Get(id)
	if !ok || e.Owner != owner {
		return schedEntry{}, noEntry(id)
	}
	return e, nil
}

// push moves entry id to at, or by shift past its current time (from now
// when it has none: a self-paced loop waiting for its turn). The gate runs
// again at the new time.
func (sc *scheduler) push(owner string, id int, at time.Time, shift time.Duration) (schedEntry, error) {
	now := sc.now()
	return sc.update(owner, id, func(e *schedEntry) (bool, error) {
		if shift != 0 {
			at = e.At
			if at.IsZero() {
				at = now
			}
			at = at.Add(shift)
		}
		if at.IsZero() {
			return false, errors.New("push needs a time")
		}
		e.At, e.Awaiting = at, false
		return true, nil
	})
}

// Gate provenance (SchedEntry.GateBy): who set a loop's gate. A person's
// (/loop, /schedule edit) stands against the model's loop_ctl; loop_ctl
// (dunctl loop gate) records the asking session's own gate as the model's.
// Every check compares with gateByModel: anything else is the person's.
const (
	gateByPerson = "person"
	gateByModel  = "model"
)

// Loop provenance (SchedEntry.SetBy): who set the loop. A person's (/loop,
// /schedule add) stands against the model's loop_ctl — stop and next on it
// are refused (errLoopStands), and its gate stands against the model's gate
// change (errGateModel) — while a model-set loop (loop_set, dunctl loop
// set) is the model's to pace, stop and gate. Every check compares with
// setByModel: anything else is the person's.
const (
	setByPerson = "person"
	setByModel  = "model"
)

// errLoopStands refuses a stop or next in loop_ctl on a loop the person set:
// the person's loop stands against the model's, as the gate refusal does.
var errLoopStands = harness.ErrLoopStands

// edit replaces entry id's text, its gate (gate set; "" clears it), or both.
func (sc *scheduler) edit(owner string, id int, text string, gate *string) (schedEntry, error) {
	if strings.TrimSpace(text) == "" && gate == nil {
		return schedEntry{}, errors.New("edit needs the new text or --gate")
	}
	return sc.update(owner, id, func(e *schedEntry) (bool, error) {
		if gate != nil {
			if g := strings.TrimSpace(*gate); g != "" && !e.Loop() {
				return false, errors.New("a gate is for a loop (/loop --gate)")
			}
			if strings.TrimSpace(*gate) != e.Gate {
				e.Gate, e.Gated, e.GateLast = strings.TrimSpace(*gate), 0, nil
				e.GateBy = ""
				if e.Gate != "" {
					e.GateBy = gateByPerson // /schedule edit is a person's command
				}
			}
		}
		if strings.TrimSpace(text) != "" {
			e.Text = text
		}
		return true, nil
	})
}

func (sc *scheduler) cancel(owner string, id int) (schedEntry, error) {
	return sc.update(owner, id, func(*schedEntry) (bool, error) { return false, nil })
}

// loopCtl is the model's loop_ctl in session: the loop of it that fired
// last stops, fires next nextIn from now (clamped to loopMin..loopMax), or
// carries its gate (gate; dunctl loop gate). A loop the person set stands
// against the model's stop and next (errLoopStands), a self-paced one
// excepted — the person makes it for the model to pace — and the gate is
// the model's on its own loop: a gate the person set stands, and is left
// as it is (errGateModel).
func (sc *scheduler) loopCtl(owner, session string, nextIn time.Duration, stop bool, gate *string) (schedEntry, error) {
	var pick *schedEntry
	for _, e := range sc.eng.All() {
		if e.Owner == owner && e.Session == session && e.Loop() &&
			(pick == nil || e.Fired.After(pick.Fired) || e.Fired.Equal(pick.Fired) && e.ID > pick.ID) {
			c := e
			pick = &c
		}
	}
	if pick == nil {
		return schedEntry{}, errors.New("this session has no loop")
	}
	if !stop && nextIn <= 0 && gate == nil {
		return schedEntry{}, errors.New("loop_ctl needs next_in (a duration such as \"15m\"), gate, or stop:true")
	}
	if nextIn > 0 {
		nextIn = min(max(nextIn, loopMin), loopMax)
	}
	// A loop the person set stands against the model's hand: stop and next
	// on it are refused, and the loop fires on as it is. A self-paced loop
	// is the exception — the person makes it for the model to pace (its
	// trigger is "no trigger: the model paces it").
	if (stop || nextIn > 0) && pick.SetBy != setByModel && pick.Every != proto.SelfPaced {
		return schedEntry{}, errLoopStands
	}
	now := sc.now()
	return sc.update(owner, pick.ID, func(e *schedEntry) (bool, error) {
		if stop {
			return false, nil
		}
		if nextIn > 0 {
			e.At, e.Awaiting, e.Pace = now.Add(nextIn), false, nextIn
		}
		if gate != nil {
			g := strings.TrimSpace(*gate)
			if g != e.Gate {
				if e.Gate != "" && e.GateBy != gateByModel {
					return false, errGateModel
				}
				e.Gate, e.Gated, e.GateLast = g, 0, nil
				e.GateBy = ""
				if g != "" {
					e.GateBy = gateByModel
				}
			}
		}
		return true, nil
	})
}

// loops is how many loops session has.
func (sc *scheduler) loops(session string) int {
	n := 0
	for _, e := range sc.eng.All() {
		if e.Session == session && e.Loop() {
			n++
		}
	}
	return n
}

// has reports whether anything is scheduled into session: a session that
// is waiting for a message must not be forgotten for having none yet.
func (sc *scheduler) has(session string) bool {
	for _, e := range sc.eng.All() {
		if e.Session == session {
			return true
		}
	}
	return false
}

// dropSession removes every entry into session (it was forgotten).
func (sc *scheduler) dropSession(session string) {
	sc.eng.Each(func(_ int, e *schedEntry) (bool, bool) { return e.Session != session, false })
}

// --- the Service's half: who may do what, and what a firing says ---

// schedOp runs a scheduler operation for the engine of session from.
func (s *Service) schedOp(from *session, req proto.SchedReq) (proto.SchedReply, error) {
	sc, owner := s.sched, from.owner
	var e schedEntry
	var err error
	switch req.Action {
	case "add":
		e, err = s.schedAdd(from, req)
	case "list":
		return proto.SchedReply{Entries: s.schedShown(owner, sc.list(owner)), Self: from.id}, nil
	case "get":
		e, err = sc.get(owner, req.ID)
	case "push":
		e, err = sc.push(owner, req.ID, req.At, req.Shift)
	case "edit":
		e, err = sc.edit(owner, req.ID, req.Text, req.Gate)
	case "cancel":
		e, err = sc.cancel(owner, req.ID)
	case "loop_ctl":
		e, err = sc.loopCtl(owner, from.id, req.NextIn, req.Stop, req.Gate)
	case "loop_set":
		e, err = s.schedLoopSet(from, req)
	default:
		err = fmt.Errorf("unknown schedule action %q", req.Action)
	}
	if err != nil {
		return proto.SchedReply{}, err
	}
	shown := s.schedShown(owner, []schedEntry{e})[0]
	return proto.SchedReply{Entry: &shown, Self: from.id}, nil
}

// SchedList is every entry of principal's, for a client's sched_list (the
// desk's Scheduled section, through dun-acp): never nil.
func (s *Service) SchedList(principal string) []proto.SchedEntry {
	if s.sched == nil {
		return []proto.SchedEntry{}
	}
	out := s.schedShown(principal, s.sched.list(principal))
	if out == nil {
		out = []proto.SchedEntry{}
	}
	return out
}

// schedAdd checks and stores a new entry from session from.
func (s *Service) schedAdd(from *session, req proto.SchedReq) (schedEntry, error) {
	if err := checkAdd(req); err != nil {
		return schedEntry{}, err
	}
	at, err := firstAt(req)
	if err != nil {
		return schedEntry{}, err
	}
	gate := ""
	if req.Gate != nil {
		gate = strings.TrimSpace(*req.Gate)
	}
	target := from.id
	if req.To != "" {
		id, err := s.resolveSession(from.owner, req.To)
		if err != nil {
			return schedEntry{}, err
		}
		target = id
	}
	names := s.sessionNames(from.owner)
	by := ""
	if gate != "" {
		by = gateByPerson // /loop and schedule add are a person's commands
	}
	setBy := ""
	if req.Every != 0 || req.Cron != "" || req.Idle != nil {
		setBy = setByPerson // /loop and schedule add are a person's commands
	}
	e := schedEntry{Owner: from.owner, Entry: trigger.Entry{At: at, Every: req.Every, Cron: req.Cron, Idle: req.Idle, Gate: gate, GateBy: by},
		Session: target, Text: req.Text, By: from.id, ByName: names[from.id], SetBy: setBy, Plan: req.Plan, Step: req.Step}
	return s.sched.add(e), nil
}

// schedLoopSet is loop_set: the asking session's own loop, set by the
// model (dunctl loop set), recorded against the session with SetBy the
// model's and its gate as the model's, its first run now (a cron loop's at
// the first instant the expression names). The session keeps one: a new
// loop_set replaces the model's last (setModelLoop), never a loop the
// person set, which stands beside it.
func (s *Service) schedLoopSet(from *session, req proto.SchedReq) (schedEntry, error) {
	req.At = s.sched.now() // the first run is now, as /loop's is
	if req.Every == 0 && req.Cron == "" && req.Idle == nil {
		return schedEntry{}, errors.New("loop_set makes a loop: give it an interval, a cron expression, an idle trigger, or self-paced")
	}
	if err := checkAdd(req); err != nil {
		return schedEntry{}, err
	}
	at, err := firstAt(req)
	if err != nil {
		return schedEntry{}, err
	}
	gate := ""
	if req.Gate != nil {
		gate = strings.TrimSpace(*req.Gate)
	}
	by := ""
	if gate != "" {
		by = gateByModel // dunctl loop set is the model's command
	}
	e := schedEntry{Owner: from.owner, Entry: trigger.Entry{At: at, Every: req.Every, Cron: req.Cron, Idle: req.Idle, Gate: gate, GateBy: by},
		Session: from.id, Text: req.Text, By: from.id, ByName: s.sessionNames(from.owner)[from.id], SetBy: setByModel, Plan: req.Plan, Step: req.Step}
	e, gone := s.sched.setModelLoop(e)
	for _, id := range gone {
		log.Printf("dund: schedule: session %s: the model's loop %d replaced by its new loop %d", from.id, id, e.ID)
	}
	return e, nil
}

// checkAdd is the shape both adds share: what a message or a loop may
// carry. The caller settles At: an idle loop has none of its own, a cron
// loop's is the first instant the expression names (firstAt), and any
// other entry's is the At it is given.
func checkAdd(req proto.SchedReq) error {
	w := trigger.Entry{Every: req.Every, Cron: req.Cron, Idle: req.Idle}
	switch {
	case strings.TrimSpace(req.Text) == "":
		return errors.New("nothing to send: the message is empty")
	case req.At.IsZero() && req.Idle == nil:
		return errors.New("no time to send it at")
	}
	if err := w.Check(loopMin, loopMax); err != nil {
		return err
	}
	switch {
	case req.Gate != nil && strings.TrimSpace(*req.Gate) != "" && !w.Loop():
		return errors.New("a gate is for a loop (/loop --gate)")
	case req.Step != "" && !req.Plan:
		return errors.New("a step is for a plan action (/loop ... plan <step>)")
	case req.Plan && !w.Loop():
		return errors.New("a plan action is for a loop (/loop)")
	case req.Plan && req.Every == proto.SelfPaced:
		// Self-paced waits for the model's loop next, and a plan firing
		// starts no turn: nothing would ever pace it.
		return errors.New("a plan action needs a trigger: an interval, a cron expression or idle (a plan firing starts no turn, so nothing would pace it)")
	}
	return nil
}

// firstAt is the entry's first firing time (trigger.Entry.First): an idle
// loop has none of its own, a cron loop's is the first instant its
// expression names after req.At (the expression names minutes in dund's
// zone), and any other entry's is req.At.
func firstAt(req proto.SchedReq) (time.Time, error) {
	w := trigger.Entry{Cron: req.Cron, Idle: req.Idle}
	return w.First(req.At)
}

// sessionNames is every session of principal's by id → its name, as
// dun_list names them — over all of them, not only the loaded ones: a
// message may be meant for a session asleep until it arrives.
func (s *Service) sessionNames(principal string) map[string]string {
	var rows []proto.PeerSession
	for _, ses := range s.all() {
		if ses.isMember(principal) {
			rows = append(rows, proto.PeerSession{ID: ses.id, Workspace: ses.workspace})
		}
	}
	nameSessions(rows)
	out := map[string]string{}
	for _, r := range rows {
		out[r.ID] = r.Name
	}
	return out
}

// addressForms is what names an agent, for a refusal (proto.ParseAddress;
// docs/notes/coordinators-and-asks.md "The address").
const addressForms = "[<kind>:]<id>[#<step>][@<host>]: a session's id or its name (dunctl sessions lists them), a sub-agent's <session>.<n>"

// resolveSession is principal's session to (an address, an id, or a name
// as dun_list or sessionNames gives it): a scheduled message's target and
// a message's (deliver).
func (s *Service) resolveSession(principal, to string) (string, error) {
	to = strings.TrimSpace(to)
	if ses, err := s.Get(principal, to); err == nil {
		return ses.id, nil // an address (proto.ParseAddress) is its session's id
	}
	var hit []string
	names := s.sessionNames(principal)
	for id, n := range names {
		if n == to {
			hit = append(hit, id)
		}
	}
	// dun_list names only the live sessions, which can name one less
	// ambiguously than the whole list does.
	if len(hit) == 0 {
		for _, p := range s.Peers(principal, "") {
			if p.Name == to {
				hit = append(hit, p.ID)
			}
		}
	}
	switch len(hit) {
	case 1:
		return hit[0], nil
	case 0:
		return "", noAgent(to)
	}
	slices.Sort(hit)
	return "", fmt.Errorf("%q names %d sessions: use an id: %s", to, len(hit), strings.Join(hit, ", "))
}

// noAgent is the refusal of to, an address or name that names no agent
// of the asker's here: what it names instead, else the grammar.
func noAgent(to string) error {
	if a, err := proto.ParseAddress(to); err == nil {
		switch {
		case a.Host != "" && a.Host != localHostName():
			return fmt.Errorf("%s is on host %s: this dund reaches its own host's agents; the gateway routes another host's (docs/multi-host.md)", to, a.Host)
		case a.Kind == proto.KindAsk:
			return fmt.Errorf("%s is an ask, not an agent: message its session (dunctl q '%s' names it)", to, to)
		case a.Step != "":
			return fmt.Errorf("%s is a step, not an agent: message its plan's session, %s", to, a.PlanID())
		}
	}
	return fmt.Errorf("no agent %q: an address is %s", to, addressForms)
}

// schedShown is es with each target's name filled in.
func (s *Service) schedShown(owner string, es []schedEntry) []proto.SchedEntry {
	names := s.sessionNames(owner)
	out := make([]proto.SchedEntry, len(es))
	for i, e := range es {
		out[i] = e.wire(nameOr(names[e.Session], e.Session))
	}
	return out
}

// deliverScheduled sends one firing to its session, starting the engine if
// it is not running. A prompt loop's firing is a user message; a plan
// loop's is a LoopFire command: the engine dispatches ready steps with no
// model call, and answers with a LoopFireDone (a skipped run counts as a
// gated one, noteSkipped).
func (s *Service) deliverScheduled(e schedEntry) error {
	ses, err := s.Get(e.Owner, e.Session)
	if err != nil {
		return err
	}
	if e.Plan {
		return ses.send(proto.NewCommand("", &proto.LoopFire{Loop: e.ID, Step: e.Step, Gate: e.gateBlock}))
	}
	return ses.send(proto.NewCommand("", &proto.User{Content: scheduledText(e, e.Fired, e.By == e.Session)}))
}

// noteSkipped counts one of the session's plan firings the engine skipped
// (a LoopFireDone saying so) as a gated run of that loop: nothing ready,
// the step already running. A loop id this dund does not hold, or one that
// is not a plan firing of this session, is ignored (the engine may be from
// before plan loops, or the entry cancelled since the firing went).
func (sc *scheduler) noteSkipped(session string, loop int) {
	_, _, _ = sc.eng.Update(loop, func(e *schedEntry) (bool, error) {
		if e.Session == session && e.Plan {
			e.Gated++
		}
		return true, nil
	})
}

// noteRan is a plan firing the engine carried out (a LoopFireDone with
// steps started): the run went, so the loop's count of runs held back
// since it last went starts again, as a passed gate's does.
func (sc *scheduler) noteRan(session string, loop int) {
	_, _, _ = sc.eng.Update(loop, func(e *schedEntry) (bool, error) {
		if e.Session == session && e.Plan {
			e.Gated = 0
		}
		return true, nil
	})
}

// scheduledPrefix starts every message the scheduler delivers; clients
// show such a message as scheduled, not typed (cmd/dun userRowAt), the way
// resumePrefix marks dund's own.
const scheduledPrefix = "[scheduled"

// loopPrefix starts a loop's firing.
const loopPrefix = "[loop"

// scheduledText is what a firing says. One short bracket ahead of the
// person's text, because every first request is measured and a loop pays
// it each run: that it was set earlier (when, and from where if not here),
// and for a loop which run this is and that dunctl loop paces it. A firing
// more than a minute late says when it was due: the model should not take
// "the deploy at 15:00" to be now. A gated loop's says the gate passed and
// how many runs it held back, and its output follows the prompt.
func scheduledText(e schedEntry, sent time.Time, here bool) string {
	var b strings.Builder
	if e.Loop() {
		fmt.Fprintf(&b, "%s %d, run %d", loopPrefix, e.ID, e.Iteration)
		pace := ", self-paced"
		switch {
		case e.Cron != "":
			pace = fmt.Sprintf(", cron %q", e.Cron)
		case e.Idle != nil:
			pace = ", idle"
			if *e.Idle > 0 {
				pace += " " + textfmt.ShortDur(*e.Idle)
			}
		case e.Every != proto.SelfPaced:
			pace = ", every " + textfmt.ShortDur(e.Every)
		}
		b.WriteString(pace)
		if e.gateBlock != "" {
			b.WriteString(", gate passed (exit 0")
			if e.Gated == 1 {
				b.WriteString("; 1 run gated out")
			} else if e.Gated > 1 {
				fmt.Fprintf(&b, "; %d runs gated out", e.Gated)
			}
			b.WriteString(")")
		}
		if e.Every == proto.SelfPaced {
			fmt.Fprintf(&b, ": `dunctl loop next <interval>` sets the next run (else %s), `dunctl loop stop` ends it]", textfmt.ShortDur(selfPaceDefault))
		} else {
			b.WriteString(": `dunctl loop stop` ends it]")
		}
		b.WriteString(" " + e.Text)
		if e.gateBlock != "" {
			b.WriteString("\n\n" + e.gateBlock)
		}
		return b.String()
	} else {
		fmt.Fprintf(&b, "%s %s", scheduledPrefix, clock(e.Created, sent))
		if !here {
			b.WriteString(" from session " + nameOr(e.ByName, e.By))
		}
		if late := sent.Sub(e.At); late > time.Minute {
			fmt.Fprintf(&b, ", due %s, sent %s", clock(e.At, sent), clock(sent, sent))
		} else {
			b.WriteString(" for " + clock(e.At, sent))
		}
		b.WriteString("]")
	}
	return b.String() + " " + e.Text
}

func nameOr(name, id string) string {
	if name != "" {
		return name
	}
	return id
}

// clock is t as a person reads it beside now: "15:04", or with the date
// when it is another day.
func clock(t, now time.Time) string {
	t, now = t.Local(), now.Local()
	if y, m, d := t.Date(); y == now.Year() && m == now.Month() && d == now.Day() {
		return t.Format("15:04")
	}
	return t.Format("Jan 2 15:04")
}

// loopTurnEnded is a turn's end in ses: the session records it (an idle
// loop's out-of-turn clock starts here), and a self-paced loop that fired
// into it and was not given a next time by loop_ctl gets the default, and
// the person is told in the session, since the model chose nothing.
func (s *Service) loopTurnEnded(ses *session) {
	ses.noteTurnEnd()
	if s.sched == nil {
		return
	}
	for _, e := range s.sched.turnEnded(ses.id) {
		ev := proto.NewEvent(&proto.Notification{Kind: "schedule", Text: fmt.Sprintf(
			"loop %d: loop_ctl was not called; next run in %s (%s)", e.ID, textfmt.ShortDur(selfPaceDefault), clock(e.At, time.Now()))})
		ev.TS = time.Now()
		ses.log.Append(ev)
	}
}
