package plansvc

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/fsutil"
	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/internal/trigger"
	"github.com/iodesystems/dun/proto"
)

// Watches and living artifacts, run (docs/sessions.md "Watches and
// artifacts"; the fields are internal/planfile's living.go). One piece for
// both hosts, dund and the gateway: Live keeps each plan's items, runs
// their commands on their triggers with the host's Runner in the plan's
// folder, keeps the outputs in the session directory and the last runs
// under .runs/<key>/, and wakes the owner when a watch's output changes.
// A run starts no model turn, but a watch's change does (a notice that
// wakes).
//
// The host gives where things are and who is told (LiveHost), and calls
// Load when it first knows a plan, Sync after each change of it, and Drop
// when it is gone; the desk's routes call the rest.

// ErrNoItem: the plan has no watch or artifact by that key.
var ErrNoItem = errors.New("no such watch or artifact")

// ErrConflict: the file changed since the version an edit was made from.
var ErrConflict = errors.New("the file changed since you opened it")

// The defaults.
const (
	DefaultLiveTimeout = 60 * time.Second
	DefaultLiveOutput  = 256 << 10
	DefaultLiveKeep    = 20
	// RunsDir is the runs' folder in a session directory.
	RunsDir = ".runs"
	// liveTail bounds a run's stderr tail and a notice's output.
	liveTail = 2000
)

// LiveHost is what Live needs of its host.
type LiveHost struct {
	// Plan is plan id as it is now: its graph and preamble; ok false when
	// the host has no such plan.
	Plan func(id string) (g *taskgraph.Graph, preamble string, ok bool)
	// Dir is plan id's session directory ("" none: nothing is kept).
	Dir func(id string) string
	// Folder is where plan id's commands run.
	Folder func(id string) string
	// Runner runs plan id's commands (nil, or nil returned: ShellRunner in
	// Folder).
	Runner func(id string) Runner
	// Tell delivers a notice for plan id (its To says who: ToSession, or
	// ToOwner+id for a delegated step). Nil: nobody is told.
	Tell func(id string, n Notice)
	// Name is plan id as notices name it (nil: the id).
	Name func(id string) string
	// SetField edits a script written inline in plan id (a watch's or a
	// render's command; planfile.SetLivingField) as by, and whether the
	// change was told to the owner already (a step's edit is, by Route).
	// Nil: an inline script cannot be edited here.
	SetField func(ctx context.Context, id, key, field, value, by string) (told bool, err error)
	// Changed is told after an item of plan id ran or was edited (the
	// desk's live view). Nil: nobody.
	Changed func(id, key string)
	// Now is the clock a watch's retarget is stamped by (retarget.go;
	// nil: time.Now).
	Now func() time.Time
	// Escalate keeps a deadline's ask for the person (DeadlineAsk; the
	// existing ask card). Nil: the owner is woken to ask (deadline.go).
	Escalate func(id string, a proto.StepAsk) error
	// Alternate asks the plan's writer to switch plan id's step to its
	// fallback (SwitchToFallback), and calls done with its answer: nil
	// made, else why it was refused or not answered. done may run later,
	// on another goroutine. Nil: the owner is woken to switch.
	Alternate func(id, step, fallback string, done func(error))
	// Timeout bounds a run (0: DefaultLiveTimeout); Output caps the output
	// kept (0: DefaultLiveOutput); Keep is how many runs are kept (0:
	// DefaultLiveKeep).
	Timeout time.Duration
	Output  int
	Keep    int
}

// Live runs the watches and artifacts of a host's plans. Their clock is
// internal/trigger's engine, the one dund's and the gateway's loops run on:
// each watch, scripted artifact and plan.mmd is an entry whose gate is its
// command (a run that exits 0 passes; anything else fails, and an interval
// backs off), and whose action is the watch's tell or the artifact's file.
// Its events are the host's: a plan's change, a watch's change, a person's
// poke.
type Live struct {
	H LiveHost

	mu     sync.Mutex
	plans  map[string]map[string]*litem // by plan, by key
	eng    *trigger.Engine[string, liveEntry, *liveEntry]
	ctx    context.Context
	cancel context.CancelFunc
	closed bool
	// late counts the host's answers in flight that write under the
	// plan's dir (an engine's answer to a deadline's switch: switchDone):
	// Close waits for them, and one that comes after Close does nothing
	// (lateBegin).
	late sync.WaitGroup
}

// liveEntry is an item as the engine runs it: its trigger, and which.
type liveEntry struct {
	trigger.Entry
	Plan, Key string
}

func (e *liveEntry) Trig() *trigger.Entry { return &e.Entry }

func ekey(plan, key string) string { return plan + "\x00" + key }

// litem is one item: its fields, and what its runs left (kept in
// .runs/<key>/state.json with the engine's Fails, Paused and Fired).
type litem struct {
	plan string
	spec planfile.Living
	st   liveState
	last LiveRun // its last run, for a poke that waits
}

// liveState is an item's state, kept between runs and restarts.
type liveState struct {
	Paused bool `json:"paused,omitempty"`
	Fails  int  `json:"fails,omitempty"`
	// Hash is the last output's: a watch's last good one, an artifact's
	// file as dun last kept or saw it.
	Hash string `json:"hash,omitempty"`
	// Command is the command the last good run ran: a changed one makes
	// a watch's next run a new baseline, not a change.
	Command string    `json:"command,omitempty"`
	Ran     time.Time `json:"ran,omitzero"`
	Checked time.Time `json:"checked,omitzero"`
	Changed time.Time `json:"changed,omitzero"`
	Seq     int       `json:"seq,omitempty"`
	// A watch's latest result as one line (statusLine), and when.
	Status   string    `json:"status,omitempty"`
	StatusAt time.Time `json:"status_at,omitzero"`
	// A deadline's: Since is when dun first saw it (a relative one counts
	// from it); WarnedFor and FiredFor the deadlines it warned and fired
	// for (a changed deadline is a new one); Did what ran at it.
	Since     time.Time `json:"since,omitzero"`
	WarnedFor time.Time `json:"warned_for,omitzero"`
	FiredFor  time.Time `json:"fired_for,omitzero"`
	Did       string    `json:"did,omitempty"`
}

// LiveRun is one entry of an item's history: a run, or an edit of its
// script or (a raw artifact) of its file.
type LiveRun struct {
	N    int    `json:"n"`
	Kind string `json:"kind"` // "run", "script" (its script edited), "edit" (the file edited)
	// By is who: "dun" (a trigger), "you" (the person: a poke, an edit),
	// "owner" (the plan's agent: an edit of a raw file seen).
	By      string    `json:"by"`
	Trigger string    `json:"trigger,omitempty"` // a run's: "plan change", "every", "watch", "poke", "start", "script"
	At      time.Time `json:"at"`
	Ms      int64     `json:"ms"`
	Exit    *int      `json:"exit,omitempty"`
	Error   string    `json:"error,omitempty"`
	Stderr  string    `json:"stderr,omitempty"` // its tail
	// Changed: the output differed from the one before (a watch's change,
	// an artifact's new content).
	Changed   bool   `json:"changed,omitempty"`
	Truncated bool   `json:"truncated,omitempty"`
	Bytes     int    `json:"bytes"`
	Hash      string `json:"hash,omitempty"`
}

// OK: a run that passed.
func (r LiveRun) OK() bool {
	return r.Kind != "run" || (r.Exit != nil && *r.Exit == 0 && r.Error == "")
}

// LiveItem is an item as the desk lists it.
type LiveItem struct {
	Key  string `json:"key"`
	Kind string `json:"kind"` // watch, artifact
	// Mode: "watch", "scripted", "raw", "derived" (dun's own).
	Mode     string   `json:"mode"`
	Step     string   `json:"step,omitempty"`
	File     string   `json:"file,omitempty"`
	Format   string   `json:"format,omitempty"` // markdown, mermaid, image, text
	Command  string   `json:"command,omitempty"`
	Script   string   `json:"script,omitempty"` // the script's file, relative to the folder ("" inline)
	Every    string   `json:"every,omitempty"`
	OnChange string   `json:"onChange,omitempty"`
	On       string   `json:"on,omitempty"`
	Fields   []string `json:"fields,omitempty"`
	Paused   bool     `json:"paused,omitempty"`
	Running  bool     `json:"running,omitempty"`
	Fails    int      `json:"fails,omitempty"`
	Checked  string   `json:"checked,omitempty"`
	Changed  string   `json:"changed,omitempty"`
	Next     string   `json:"next,omitempty"`
	// Version is the file's hash now ("" none yet): the desk reads the
	// file again when it moves.
	Version string `json:"version,omitempty"`
	// HandEdited: a scripted artifact's file differs from what its last
	// render kept: the next render overwrites it.
	HandEdited bool     `json:"handEdited,omitempty"`
	Last       *LiveRun `json:"last,omitempty"`
}

// NewLive is a Live for h, its engine started.
func NewLive(h LiveHost) *Live {
	ctx, cancel := context.WithCancel(context.Background())
	l := &Live{H: h, plans: map[string]map[string]*litem{}, ctx: ctx, cancel: cancel}
	l.eng = &trigger.Engine[string, liveEntry, *liveEntry]{
		MaxWait:     time.Minute,
		Gate:        l.gate,
		GateTimeout: func(*trigger.Entry) time.Duration { return l.timeout() },
		Act:         l.act,
		Moved:       func(_ string, e liveEntry, gone bool) { l.moved(e, gone) },
	}
	l.eng.Start()
	return l
}

// Close stops every trigger and run, and waits for the runs to end and
// for the host's answers in flight (late); an answer after it does
// nothing.
func (l *Live) Close() {
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		return
	}
	l.closed = true
	l.mu.Unlock()
	l.eng.Stop()
	l.cancel()
	l.eng.Close(0)
	l.late.Wait()
}

// lateBegin starts a host's answer that writes under the plan's dir:
// false once Close began (it does nothing then). The caller ends it with
// l.late.Done.
func (l *Live) lateBegin() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return false
	}
	l.late.Add(1)
	return true
}

// Load is plan id first known (the host's start): each item runs that
// never ran, or whose command changed since; the rest wait for their
// schedule, counted from their last run.
func (l *Live) Load(id string) { l.sync(id, "start") }

// Sync is after a kept change of plan id: plan.mmd is written again, and
// each scripted artifact with on: plan change renders.
func (l *Live) Sync(id string) { l.sync(id, "plan change") }

// Drop forgets plan id (gone): its triggers stop; its files stay.
func (l *Live) Drop(id string) {
	l.mu.Lock()
	items := l.plans[id]
	delete(l.plans, id)
	l.mu.Unlock()
	for k := range items {
		l.eng.Remove(ekey(id, k))
	}
}

func (l *Live) dir(id string) string {
	if l.H.Dir == nil {
		return ""
	}
	return l.H.Dir(id)
}

func (l *Live) now() time.Time {
	if l.H.Now != nil {
		return l.H.Now()
	}
	return time.Now()
}

func (l *Live) timeout() time.Duration {
	if l.H.Timeout > 0 {
		return l.H.Timeout
	}
	return DefaultLiveTimeout
}

// runsDir is item key's runs' folder in dir.
func runsDir(dir, key string) string {
	return filepath.Join(dir, RunsDir, strings.ReplaceAll(key, "/", "_"))
}

// interval is sp's schedule (0 none).
func interval(sp planfile.Living) time.Duration {
	switch {
	case sp.Kind == planfile.KindWatch:
		return sp.Every
	case sp.Scripted() && !sp.Derived:
		return sp.On.Every
	}
	return 0
}

// trig is the engine's entry for an item of sp with state st: its command
// is its gate, its interval its clock, and events fire it besides.
func trig(sp planfile.Living, st liveState) trigger.Entry {
	if sp.Kind == planfile.KindDeadline {
		return trigger.Entry{Events: true, At: nextDue(sp, st)}
	}
	e := trigger.Entry{Gate: sp.Command, Every: interval(sp), Events: true, Fails: st.Fails, Paused: st.Paused, Fired: st.Ran}
	if e.Every > 0 {
		e.At = time.Now()
		if !st.Ran.IsZero() {
			e.At = st.Ran.Add(trigger.Backoff(e.Every, st.Fails))
		}
	}
	return e
}

func (l *Live) sync(id, why string) {
	if l.H.Plan == nil {
		return
	}
	g, pre, ok := l.H.Plan(id)
	if !ok {
		l.Drop(id)
		return
	}
	dir := l.dir(id)
	specs := planfile.Livings(g, pre)
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		return
	}
	items := l.plans[id]
	if items == nil {
		items = map[string]*litem{}
		l.plans[id] = items
	}
	seen := map[string]bool{}
	type fire struct {
		it  *litem
		why string
	}
	var fires []fire
	var puts []liveEntry
	var moves []planfile.Living
	type retarget struct {
		step string
		r    proto.Retarget
	}
	var retargets []retarget
	for _, sp := range specs {
		seen[sp.Key] = true
		it := items[sp.Key]
		fresh := it == nil
		if fresh {
			it = &litem{plan: id, spec: sp}
			it.st = readState(dir, sp.Key)
			items[sp.Key] = it
			if sp.Kind == planfile.KindDeadline && it.st.Since.IsZero() {
				it.st.Since = time.Now().UTC() // a relative deadline counts from here
				writeState(dir, sp.Key, it.st)
			}
		}
		if sp.Kind == planfile.KindWatch && sp.Step != "" {
			// A step's watch retargeted: its command before is the last
			// spec seen, or (first seen since a start) the last good run's.
			old := it.spec.Command
			if fresh {
				old = it.st.Command
			}
			if old != "" && old != sp.Command {
				body := ""
				if n := g.Get(sp.Step); n != nil {
					body = n.Details
				}
				retargets = append(retargets, retarget{sp.Step, retargetOf(old, sp.Command, body, l.now())})
			}
		}
		changed := !fresh && strings.Join(it.spec.Fields(), "\n") != strings.Join(sp.Fields(), "\n")
		it.spec = sp
		if sp.Raw() {
			continue // nothing runs; an edit of the file is seen (seeRaw)
		}
		if sp.Kind == planfile.KindDeadline {
			if fresh {
				puts = append(puts, liveEntry{Entry: trig(sp, it.st), Plan: id, Key: sp.Key})
			} else if changed {
				moves = append(moves, sp)
			}
			continue // no command: its instant fires it (deadline.go)
		}
		ran, cmd := it.st.Ran, it.st.Command
		running := !fresh && l.eng.InFlight(ekey(id, sp.Key))
		n := len(fires)
		switch {
		case sp.Derived:
			fires = append(fires, fire{it, why})
		case sp.Kind == planfile.KindArtifact && (why == "start" && !running && (ran.IsZero() || cmd != sp.Command) || changed):
			fires = append(fires, fire{it, firstNon(why, "start", "plan change")})
		case sp.Kind == planfile.KindArtifact && why == "plan change" && sp.On.Plan:
			fires = append(fires, fire{it, why})
		case sp.Kind == planfile.KindWatch && (changed || !running && (ran.IsZero() || cmd != sp.Command)):
			fires = append(fires, fire{it, firstNon(why, "start", "plan change")})
		}
		if fresh {
			e := liveEntry{Entry: trig(sp, it.st), Plan: id, Key: sp.Key}
			if len(fires) > n {
				e.At = time.Time{} // the event below is its first run, not the clock too
			}
			puts = append(puts, e)
		} else if changed {
			moves = append(moves, sp)
		}
	}
	var gone []string
	for k := range items {
		if !seen[k] {
			delete(items, k)
			gone = append(gone, k)
		}
	}
	for k, it := range items {
		if it.spec.Raw() {
			gone = append(gone, k) // a render removed: it runs no more
		}
	}
	l.mu.Unlock()
	for _, r := range retargets {
		recordRetarget(dir, r.step, r.r)
	}
	for _, e := range puts {
		l.eng.Put(ekey(id, e.Key), e)
	}
	for _, sp := range moves {
		if sp.Kind == planfile.KindDeadline {
			l.rearm(id, sp.Key)
			continue
		}
		every := interval(sp)
		l.eng.Update(ekey(id, sp.Key), func(e *liveEntry) (bool, error) {
			if e.Every != every {
				e.Every, e.At = every, time.Time{}
				if every > 0 {
					e.At = e.Fired.Add(trigger.Backoff(every, e.Fails))
				}
			}
			e.Gate = sp.Command
			return true, nil
		})
	}
	for _, k := range gone {
		l.eng.Remove(ekey(id, k))
	}
	for _, it := range l.rawItems(id) {
		l.seeRaw(it)
	}
	for _, f := range fires {
		l.fire(f.it, f.why, "dun", false)
	}
}

func firstNon(why, is, then string) string {
	if why == is {
		return why
	}
	return then
}

// rawItems is plan id's raw artifacts.
func (l *Live) rawItems(id string) []*litem {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []*litem
	for _, it := range l.plans[id] {
		if it.spec.Raw() { // l.mu held
			out = append(out, it)
		}
	}
	return out
}

// Backoff is the wait before an item runs again after fails failures in
// a row (trigger.Backoff).
func Backoff(base time.Duration, fails int) time.Duration { return trigger.Backoff(base, fails) }

// fire runs it on trigger why, by who. poke: the person asked; a paused
// or backed-off item runs anyway. A run under way takes it as one more
// after it. wait: a channel told the run's entry (nil none).
func (l *Live) fire(it *litem, why, by string, poke bool, wait ...chan pokeEnd) {
	l.mu.Lock()
	closed, sp := l.closed, it.spec
	l.mu.Unlock()
	if closed {
		for _, w := range wait {
			w <- pokeEnd{told: trigger.ToldClosed}
		}
		return
	}
	k := ekey(it.plan, sp.Key)
	if !poke && why != "every" && !sp.Derived {
		if e, ok := l.eng.Get(k); ok {
			if w := e.FailWait(); w > 0 && time.Since(e.Fired) < w {
				return // backing off: its schedule, or a poke, runs it
			}
		}
	}
	ev := trigger.Event{Why: why, By: by, Force: poke}
	if len(wait) > 0 {
		ev.Done = func(t trigger.Told) { // told once (the engine's invariant): each chan's one slot
			l.mu.Lock()
			r := it.last
			l.mu.Unlock()
			for _, w := range wait {
				w <- pokeEnd{r: r, told: t}
			}
		}
	}
	l.eng.Fire(k, ev)
}

func sum(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:12])
}

// liveOut is a gate's run, as the action takes it on.
type liveOut struct {
	r     LiveRun
	out   []byte
	start time.Time
}

// itemOf is the item of e, nil when it is gone.
func (l *Live) itemOf(plan, key string) *litem {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.plans[plan][key]
}

// why is a firing's trigger and who: the clock's is "every", by dun.
func why(f trigger.Firing[string, liveEntry]) (string, string) {
	w, by := f.Why, f.By
	if w == "" {
		w = "every"
	}
	if by == "" {
		by = "dun"
	}
	return w, by
}

// gate runs an item's command (its gate) in the plan's folder: its output
// kept for the action on a pass; a failed run kept in its history here.
func (l *Live) gate(f trigger.Firing[string, liveEntry], timeout time.Duration) trigger.Result {
	w, by := why(f)
	start := time.Now()
	r := LiveRun{Kind: "run", By: by, Trigger: w, At: start.UTC()}
	var runner Runner
	if l.H.Runner != nil {
		runner = l.H.Runner(f.E.Plan)
	}
	if runner == nil {
		folder := ""
		if l.H.Folder != nil {
			folder = l.H.Folder(f.E.Plan)
		}
		runner = ShellRunner(folder)
	}
	ctx, cancel := context.WithTimeout(l.ctx, timeout)
	res := runner.Run(ctx, f.E.Gate)
	cause := ctx.Err()
	cancel()
	code := res.Code
	r.Exit = &code
	stdout := res.Output
	if res.Streams {
		stdout = res.Stdout
		r.Stderr = tail(res.Stderr, liveTail)
	}
	out := []byte(stdout)
	ok := false
	switch {
	case errors.Is(cause, context.DeadlineExceeded):
		r.Error = fmt.Sprintf("timed out after %s and was killed", timeout)
	case errors.Is(cause, context.Canceled):
		r.Error = "stopped: the host closed"
	case res.Err != "":
		r.Error = res.Err
	case res.Failed:
		r.Error = fmt.Sprintf("exited %d", code)
	default:
		ok = true
	}
	if !ok && !res.Streams {
		r.Stderr = tail(res.Output, liveTail)
	}
	if max := l.outMax(); len(out) > max {
		out, r.Truncated = out[:max], true
	}
	r.Ms = time.Since(start).Milliseconds()
	r.Bytes, r.Hash = len(out), sum(out)
	run := trigger.Result{Run: proto.GateRun{At: start, Exit: code, First: r.Error}, Fail: !ok, Data: &liveOut{r: r, out: out, start: start}}
	if ok {
		run.Run.Exit = 0
		return run
	}
	if it := l.itemOf(f.E.Plan, f.E.Key); it != nil {
		l.mu.Lock()
		it.st.Ran = start.UTC()
		it.st.Fails = f.E.Fails + 1
		if it.spec.Kind == planfile.KindWatch {
			it.st.Status, it.st.StatusAt = "check failed: "+r.Error, start.UTC()
		}
		it.st.Seq++
		r.N = it.st.Seq
		it.last = r
		st, sp := it.st, it.spec
		l.mu.Unlock()
		l.keep(l.dir(f.E.Plan), sp.Key, st, r, out)
	}
	return run
}

// act is a run that passed (or dun's own, which has no command): a
// watch's output compared, its owner told when it changed; an artifact's
// file written; the run kept in its history.
func (l *Live) act(f trigger.Firing[string, liveEntry]) trigger.Outcome {
	it := l.itemOf(f.E.Plan, f.E.Key)
	if it == nil {
		return trigger.Drop
	}
	l.mu.Lock()
	sp, st := it.spec, it.st
	l.mu.Unlock()
	if sp.Kind == planfile.KindDeadline {
		return l.actDeadline(it)
	}
	dir := l.dir(it.plan)
	var r LiveRun
	var out []byte
	start := time.Now()
	ok := true
	var lo *liveOut
	if f.Gate != nil {
		lo, _ = f.Gate.Data.(*liveOut)
	}
	if lo != nil {
		r, out, start = lo.r, lo.out, lo.start
	} else {
		w, by := why(f)
		r = LiveRun{Kind: "run", By: by, Trigger: w, At: start.UTC()}
		if !sp.Derived {
			return trigger.Ran // a command it no longer has
		}
		g, _, found := l.H.Plan(it.plan)
		if !found {
			return trigger.Ran
		}
		out = []byte(PlanMermaid(g))
		zero := 0
		r.Exit = &zero
		r.Ms = time.Since(start).Milliseconds()
		r.Bytes, r.Hash = len(out), sum(out)
	}
	// ran is the command this run ran: a run of the old one that ends
	// after a save changed it keeps the old one's, so the new command's
	// first run is still a baseline.
	ran := sp.Command
	if lo != nil {
		ran = f.E.Gate
	}
	notify := false
	switch {
	case sp.Kind == planfile.KindWatch:
		r.Changed = st.Hash != "" && st.Hash != r.Hash && st.Command == ran && ran == sp.Command
		notify = r.Changed
	default:
		path := filepath.Join(dir, sp.File)
		cur, err := os.ReadFile(path)
		if err != nil || sum(cur) != r.Hash {
			if dir != "" {
				if err := fsutil.WriteAtomic(path, out, 0o644); err != nil {
					r.Error, ok = "the file was not written: "+err.Error(), false
				}
			}
			r.Changed = ok
		}
	}
	if sp.Derived && !r.Changed {
		// plan.mmd as it was: nothing to keep in its history
		l.mu.Lock()
		it.st.Ran = start.UTC()
		it.last = r
		l.mu.Unlock()
		return trigger.Ran
	}
	l.mu.Lock()
	it.st.Ran = start.UTC()
	if ok {
		it.st.Fails = 0
		it.st.Checked = start.UTC()
		it.st.Hash, it.st.Command = r.Hash, ran
		if sp.Kind == planfile.KindWatch {
			it.st.Status, it.st.StatusAt = statusLine(string(out)), start.UTC() // no model turn: dun's line
		}
		if r.Changed {
			it.st.Changed = start.UTC()
		}
	} else {
		it.st.Fails = f.E.Fails + 1
	}
	it.st.Seq++
	r.N = it.st.Seq
	it.last = r
	st = it.st
	l.mu.Unlock()
	l.keep(dir, sp.Key, st, r, out)
	if notify {
		l.tellChange(it, sp, string(out))
		l.fireWatchers(it)
	}
	if !ok {
		return trigger.Failed
	}
	return trigger.Ran
}

// moved is told after a run: the desk's live view.
func (l *Live) moved(e liveEntry, _ bool) {
	if l.H.Changed != nil {
		l.H.Changed(e.Plan, e.Key)
	}
}

func (l *Live) outMax() int {
	if l.H.Output > 0 {
		return l.H.Output
	}
	return DefaultLiveOutput
}

func tail(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	return "… " + cutFront(s[len(s)-n:])
}

// keep writes it's state and entry r (its output out) under .runs/<key>/,
// and drops the oldest entries past Keep.
func (l *Live) keep(dir, key string, st liveState, r LiveRun, out []byte) {
	if dir == "" {
		return
	}
	rd := runsDir(dir, key)
	if err := os.MkdirAll(rd, 0o700); err != nil {
		return
	}
	n := strconv.Itoa(r.N)
	if b, err := json.MarshalIndent(r, "", "  "); err == nil {
		_ = fsutil.WriteAtomic(filepath.Join(rd, n+".json"), b, 0o600)
	}
	_ = fsutil.WriteAtomic(filepath.Join(rd, n+".out"), out, 0o600)
	writeState(dir, key, st)
	keepN := l.H.Keep
	if keepN <= 0 {
		keepN = DefaultLiveKeep
	}
	for _, old := range runNumbers(rd) {
		if old <= r.N-keepN {
			_ = os.Remove(filepath.Join(rd, strconv.Itoa(old)+".json"))
			_ = os.Remove(filepath.Join(rd, strconv.Itoa(old)+".out"))
		}
	}
}

func readState(dir, key string) liveState {
	var st liveState
	if dir == "" {
		return st
	}
	if b, err := os.ReadFile(filepath.Join(runsDir(dir, key), "state.json")); err == nil {
		_ = json.Unmarshal(b, &st)
	}
	return st
}

func writeState(dir, key string, st liveState) {
	if dir == "" {
		return
	}
	if b, err := json.MarshalIndent(st, "", "  "); err == nil {
		_ = fsutil.WriteAtomic(filepath.Join(runsDir(dir, key), "state.json"), b, 0o600)
	}
}

// runNumbers is the entries kept in rd, oldest first.
func runNumbers(rd string) []int {
	ents, _ := os.ReadDir(rd)
	var out []int
	for _, e := range ents {
		if s, ok := strings.CutSuffix(e.Name(), ".json"); ok {
			if n, err := strconv.Atoi(s); err == nil {
				out = append(out, n)
			}
		}
	}
	sort.Ints(out)
	return out
}

// owner is who works the step of sp: its task when it is delegated and
// open, else the plan's session agent.
func (l *Live) owner(plan, step string) (to string, open bool) {
	g, _, ok := l.H.Plan(plan)
	if !ok {
		return ToSession, false
	}
	if step == "" {
		for _, n := range g.Nodes {
			if n.Status != taskgraph.Done && n.Status != taskgraph.Dropped {
				return ToSession, true
			}
		}
		return ToSession, len(g.Nodes) == 0
	}
	n := g.Get(step)
	if n == nil {
		return ToSession, false
	}
	open = n.Status != taskgraph.Done && n.Status != taskgraph.Dropped
	if t := planfile.Delegate(n); open && t != "" && !planfile.DelegateRequest(t) {
		return ToOwner + t, true
	}
	return ToSession, open
}

func (l *Live) name(id string) string {
	if l.H.Name != nil {
		if n := l.H.Name(id); n != "" {
			return n
		}
	}
	return id
}

func (l *Live) tell(id string, n Notice) {
	if l.H.Tell != nil {
		l.H.Tell(id, n)
	}
}

// tellChange wakes the owner of a watch whose output changed: its on
// change and the new output.
func (l *Live) tellChange(it *litem, sp planfile.Living, out string) {
	to, _ := l.owner(it.plan, sp.Step)
	do := sp.OnChange
	if do == "" {
		do = "its output changed: see whether it is what you wait for"
	}
	body := []string{"on change: " + do, "watch: " + sp.Command, "output now:"}
	body = append(body, strings.Split(tail(out, liveTail), "\n")...)
	l.tell(it.plan, Notice{Plan: l.name(it.plan), Step: sp.Step, Event: "watch changed", By: "dun", Body: body, Wake: true, To: to})
}

// fireWatchers renders the artifacts with on: watch in it's scope (its
// step, or the plan's own).
func (l *Live) fireWatchers(it *litem) {
	l.mu.Lock()
	var fire []*litem
	for _, x := range l.plans[it.plan] {
		if x.spec.Kind == planfile.KindArtifact && x.spec.On.Watch && x.spec.Step == it.spec.Step && x.spec.Command != "" {
			fire = append(fire, x)
		}
	}
	l.mu.Unlock()
	for _, x := range fire {
		l.fire(x, "watch", "dun", false)
	}
}

// specOf is it's fields now.
func (l *Live) specOf(it *litem) planfile.Living {
	l.mu.Lock()
	defer l.mu.Unlock()
	return it.spec
}

// item is plan id's item key (nil none), the plan loaded when it is not
// yet.
func (l *Live) item(id, key string) *litem {
	l.mu.Lock()
	_, known := l.plans[id]
	l.mu.Unlock()
	if !known {
		l.Load(id)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.plans[id][key]
}

// List is plan id's items, as the desk shows them: the plan's own first,
// then the steps', dun's diagram last.
func (l *Live) List(id string) []LiveItem {
	g, pre, ok := l.H.Plan(id)
	if !ok {
		return nil
	}
	for _, it := range l.rawItems(id) {
		l.seeRaw(it)
	}
	dir := l.dir(id)
	var out []LiveItem
	for _, sp := range planfile.Livings(g, pre) {
		if sp.Kind == planfile.KindDeadline {
			continue // shown on its step and its ask (StepStatus), not as an item
		}
		it := l.item(id, sp.Key)
		if it == nil {
			continue
		}
		out = append(out, l.view(dir, it))
	}
	return out
}

// Item is plan id's item key as List shows it.
func (l *Live) Item(id, key string) (LiveItem, error) {
	it := l.item(id, key)
	if it == nil {
		return LiveItem{}, ErrNoItem
	}
	if l.specOf(it).Raw() {
		l.seeRaw(it)
	}
	return l.view(l.dir(id), it), nil
}

func stamp(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

func (l *Live) view(dir string, it *litem) LiveItem {
	l.mu.Lock()
	sp, st := it.spec, it.st
	l.mu.Unlock()
	e, _ := l.eng.Get(ekey(it.plan, sp.Key))
	running := l.eng.InFlight(ekey(it.plan, sp.Key))
	v := LiveItem{Key: sp.Key, Kind: sp.Kind, Step: sp.Step, File: sp.File, Command: sp.Command, Fields: sp.Fields(),
		Paused: e.Paused, Running: running, Fails: e.Fails, Checked: stamp(st.Checked), Changed: stamp(st.Changed)}
	switch {
	case sp.Kind == planfile.KindWatch:
		v.Mode, v.Every, v.OnChange = "watch", planfile.ShortDuration(sp.Every), sp.OnChange
	case sp.Derived:
		v.Mode, v.On = "derived", sp.On.String()
	case sp.Raw():
		v.Mode = "raw"
	default:
		v.Mode, v.On = "scripted", sp.On.String()
	}
	if sp.Command != "" {
		v.Script = planfile.ScriptFile(sp.Command)
	}
	if e.Every > 0 && !e.Paused {
		v.Next = stamp(e.At)
	}
	if sp.Kind == planfile.KindArtifact {
		v.Format = Format(sp.File)
		if b, err := os.ReadFile(filepath.Join(dir, sp.File)); err == nil {
			v.Version = sum(b)
			v.HandEdited = sp.Scripted() && st.Hash != "" && v.Version != st.Hash
		}
	}
	if dir != "" {
		rd := runsDir(dir, sp.Key)
		ns := runNumbers(rd)
		for i := len(ns) - 1; i >= 0; i-- {
			if r, ok := readRun(rd, ns[i]); ok && r.Kind == "run" {
				v.Last = &r
				break
			}
		}
	}
	return v
}

func readRun(rd string, n int) (LiveRun, bool) {
	var r LiveRun
	b, err := os.ReadFile(filepath.Join(rd, strconv.Itoa(n)+".json"))
	if err != nil || json.Unmarshal(b, &r) != nil {
		return LiveRun{}, false
	}
	return r, true
}

// Format is how the desk shows a file: markdown, mermaid, image or text.
func Format(file string) string {
	switch strings.ToLower(filepath.Ext(file)) {
	case ".md", ".markdown":
		return "markdown"
	case ".mmd", ".mermaid":
		return "mermaid"
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".svg":
		return "image"
	}
	return "text"
}

// Poke runs plan id's item key now, as the person asked (paused or
// backing off, it runs once); wait: until it ends, and its entry.
func (l *Live) Poke(ctx context.Context, id, key string, wait bool) (LiveRun, error) {
	it := l.item(id, key)
	if it == nil {
		return LiveRun{}, ErrNoItem
	}
	if l.specOf(it).Raw() {
		return LiveRun{}, fmt.Errorf("%s is a raw artifact: nothing runs; edit the file", key)
	}
	if !wait {
		l.fire(it, "poke", "you", true)
		return LiveRun{}, nil
	}
	ch := make(chan pokeEnd, 1)
	l.fire(it, "poke", "you", true, ch)
	select {
	case e := <-ch:
		if err := pokeErr(key, e.told); err != nil {
			return LiveRun{}, err
		}
		return e.r, nil
	case <-ctx.Done():
		return LiveRun{}, ctx.Err()
	}
}

// pokeEnd is how a waited poke ended: the item's last run, and why.
type pokeEnd struct {
	r    LiveRun
	told trigger.Told
}

// pokeErr is a poke that did not run, in the person's words (nil: it ran,
// failed, or its gate held it back: the run says which).
func pokeErr(key string, t trigger.Told) error {
	switch t {
	case trigger.ToldRan, trigger.ToldFailed, trigger.ToldGated:
		return nil
	case trigger.ToldDeferred:
		return fmt.Errorf("%s did not run yet: its session is in a turn, or it could not start; it runs when it can", key)
	case trigger.ToldGone:
		return fmt.Errorf("%s did not run: it was removed: %w", key, ErrNoItem)
	case trigger.ToldClosed:
		return fmt.Errorf("%s did not run: dun is stopping", key)
	}
	return fmt.Errorf("%s did not run (%s)", key, t)
}

// Pause pauses (or resumes) plan id's item key: paused, nothing runs it
// but a poke.
func (l *Live) Pause(id, key string, paused bool) error {
	it := l.item(id, key)
	if it == nil {
		return ErrNoItem
	}
	if sp := l.specOf(it); sp.Raw() || sp.Derived {
		return fmt.Errorf("%s runs nothing to pause", key)
	}
	e, _, _ := l.eng.Update(ekey(id, key), func(e *liveEntry) (bool, error) {
		e.Paused = paused
		if !paused {
			e.Fails = 0 // a resume starts the backoff again
			if e.Every > 0 {
				e.At = e.Fired.Add(e.Every)
			}
		}
		return true, nil
	})
	l.mu.Lock()
	it.st.Paused, it.st.Fails = e.Paused, e.Fails
	st := it.st
	l.mu.Unlock()
	writeState(l.dir(id), key, st)
	if l.H.Changed != nil {
		l.H.Changed(id, key)
	}
	return nil
}

// Runs is plan id's item key's history, newest first.
func (l *Live) Runs(id, key string) ([]LiveRun, error) {
	it := l.item(id, key)
	if it == nil {
		return nil, ErrNoItem
	}
	if l.specOf(it).Raw() {
		l.seeRaw(it)
	}
	dir := l.dir(id)
	if dir == "" {
		return nil, nil
	}
	rd := runsDir(dir, key)
	ns := runNumbers(rd)
	out := []LiveRun{}
	for i := len(ns) - 1; i >= 0; i-- {
		if r, ok := readRun(rd, ns[i]); ok {
			out = append(out, r)
		}
	}
	return out, nil
}

// RunOutput is entry n's output (a run's, the script or file an edit
// left).
func (l *Live) RunOutput(id, key string, n int) ([]byte, error) {
	if l.item(id, key) == nil {
		return nil, ErrNoItem
	}
	dir := l.dir(id)
	if dir == "" {
		return nil, os.ErrNotExist
	}
	return os.ReadFile(filepath.Join(runsDir(dir, key), strconv.Itoa(n)+".out"))
}

// File is plan id's artifact key's file, its path and bytes.
func (l *Live) File(id, key string) (string, []byte, error) {
	it := l.item(id, key)
	if it == nil || l.specOf(it).Kind != planfile.KindArtifact {
		return "", nil, ErrNoItem
	}
	dir := l.dir(id)
	if dir == "" {
		return "", nil, os.ErrNotExist
	}
	p := filepath.Join(dir, l.specOf(it).File)
	b, err := os.ReadFile(p)
	return p, b, err
}

// LiveScript is an item's script as the desk edits it.
type LiveScript struct {
	Key     string `json:"key"`
	Field   string `json:"field"`          // the field it is: watch or render
	Command string `json:"command"`        // the field's value
	File    string `json:"file,omitempty"` // the script's file, relative to the folder ("" inline)
	Path    string `json:"path,omitempty"` // and absolute
	Text    string `json:"text"`           // what is edited: the file's text, or the command
}

// Script is plan id's item key's script.
func (l *Live) Script(id, key string) (LiveScript, error) {
	it := l.item(id, key)
	if it == nil {
		return LiveScript{}, ErrNoItem
	}
	l.mu.Lock()
	sp := it.spec
	l.mu.Unlock()
	if sp.Command == "" {
		return LiveScript{}, fmt.Errorf("%s has no script: %s", key, map[bool]string{true: "dun renders it from the plan", false: "it is a raw artifact, edited as the file"}[sp.Derived])
	}
	s := LiveScript{Key: key, Field: planfile.MetaRender, Command: sp.Command, Text: sp.Command}
	if sp.Kind == planfile.KindWatch {
		s.Field = planfile.MetaWatch
	}
	if f := planfile.ScriptFile(sp.Command); f != "" && l.H.Folder != nil {
		if folder := l.H.Folder(id); folder != "" {
			p := filepath.Join(folder, f)
			if InSessionDir(folder, p) {
				if b, err := os.ReadFile(p); err == nil {
					s.File, s.Path, s.Text = f, p, string(b)
				}
			}
		}
	}
	return s, nil
}

// EditScript sets plan id's item key's script to text, as by: its file,
// when its command runs one in the folder, else the field in the plan
// (LiveHost.SetField). The edit is kept in the history as by's, the owner
// told, and the item run again.
func (l *Live) EditScript(ctx context.Context, id, key, text, by string) error {
	s, err := l.Script(id, key)
	if err != nil {
		return err
	}
	told := false
	if s.File != "" {
		info, err := os.Stat(s.Path)
		if err != nil {
			return err
		}
		if err := fsutil.WriteAtomic(s.Path, []byte(text), info.Mode().Perm()); err != nil {
			return err
		}
	} else {
		if l.H.SetField == nil {
			return errors.New("this host cannot edit the plan's fields: edit the plan file")
		}
		if strings.TrimSpace(text) == "" {
			return errors.New("a script: the command to run")
		}
		if told, err = l.H.SetField(ctx, id, key, s.Field, text, by); err != nil {
			return err
		}
		l.Sync(id)
	}
	l.record(id, key, "script", by, []byte(text))
	if !told {
		l.tellEdit(id, key, "script of "+key+" edited", s.Text, text, false)
	}
	if it := l.item(id, key); it != nil {
		l.fire(it, "script", by, true)
	}
	return nil
}

// WriteRaw writes plan id's raw artifact key as by. base is the version
// the edit was made from ("" none checked): a file changed since is
// ErrConflict. The edit is kept in the history and the owner told.
func (l *Live) WriteRaw(id, key, text, base, by string) error {
	it := l.item(id, key)
	if it == nil || l.specOf(it).Kind != planfile.KindArtifact {
		return ErrNoItem
	}
	sp := l.specOf(it)
	if !sp.Raw() {
		return fmt.Errorf("%s is scripted: its render writes it, and an edit would be overwritten; edit its script", key)
	}
	dir := l.dir(id)
	if dir == "" {
		return os.ErrNotExist
	}
	l.seeRaw(it)
	p := filepath.Join(dir, sp.File)
	old, _ := os.ReadFile(p)
	if base != "" && len(old) > 0 && sum(old) != base {
		return ErrConflict
	}
	if err := fsutil.WriteAtomic(p, []byte(text), 0o644); err != nil {
		return err
	}
	l.record(id, key, "edit", by, []byte(text))
	_, open := l.owner(id, sp.Step)
	l.tellEdit(id, key, "artifact "+sp.File+" edited", string(old), text, open)
	return nil
}

// seeRaw records an edit of a raw artifact's file made outside the desk
// (the owner's): its history holds every version.
func (l *Live) seeRaw(it *litem) {
	dir := l.dir(it.plan)
	if dir == "" {
		return
	}
	sp := l.specOf(it)
	b, err := os.ReadFile(filepath.Join(dir, sp.File))
	if err != nil {
		return
	}
	l.mu.Lock()
	same := it.st.Hash == sum(b)
	l.mu.Unlock()
	if !same {
		l.record(it.plan, sp.Key, "edit", "owner", b)
	}
}

// record keeps an edit in key's history.
func (l *Live) record(id, key, kind, by string, out []byte) {
	l.mu.Lock()
	it := l.plans[id][key]
	if it == nil {
		l.mu.Unlock()
		return
	}
	it.st.Seq++
	if kind == "edit" {
		it.st.Hash = sum(out)
		it.st.Changed = time.Now().UTC()
	}
	st := it.st
	l.mu.Unlock()
	r := LiveRun{N: st.Seq, Kind: kind, By: by, At: time.Now().UTC(), Bytes: len(out), Hash: sum(out), Changed: true}
	l.keep(l.dir(id), key, st, r, out)
	if l.H.Changed != nil {
		l.H.Changed(id, key)
	}
}

// tellEdit tells the owner of key's item of the person's edit: the diff.
func (l *Live) tellEdit(id, key, event, before, after string, wake bool) {
	l.mu.Lock()
	it := l.plans[id][key]
	step := ""
	if it != nil {
		step = it.spec.Step
	}
	l.mu.Unlock()
	if it == nil {
		return
	}
	to, _ := l.owner(id, step)
	cut := func(s string) string {
		ls := strings.Split(s, "\n")
		if len(ls) > 400 {
			ls = ls[:400]
		}
		return strings.Join(ls, "\n")
	}
	body := append([]string{"(- before, + now)"}, capped(planfile.LineDiff(cut(before), cut(after)))...)
	l.tell(id, Notice{Plan: l.name(id), Step: step, Event: event, By: "you", Body: body, Wake: wake, To: to})
}
