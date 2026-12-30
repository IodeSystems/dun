// Package trigger is dun's one trigger engine (docs/scheduling.md "One
// engine"; Carl 2026-12-17): an entry is a when, an optional gate, and an
// action. dund and the gateway host it the same way: one Engine for their
// loops (dund's /schedule and /loop, schedule.json; the gateway's dun_loop,
// loops.json) and one inside plansvc.Live for their plans' watches and
// living artifacts. A watch is a loop with a gate, its command, whose
// action tells the step's worker; a living artifact is a watch whose
// action writes a file.
//
// The when is an interval, a cron expression, an idle trigger, a model's
// own pace (SelfPaced), one instant (a message for later), or only the
// host's word (Events: a plan's change). The gate is a command the host
// runs before the action, on the host's terms (who set it says where it
// runs); exit 0 lets the action go, anything else closes it (a loop: the
// run is held back and counted) or fails it (a watch: it backs off). The
// action is the host's: a message, a turn, a plan firing, a render.
//
// What the engine keeps for every host is the clock and the guarantees
// around it: one goroutine, one timer on the earliest entry, never trusted
// past MaxWait (the wall clock is read again, so a laptop's sleep and a DST
// change do not move "15:00"); at most one run of an entry at once, a
// trigger during a run making one more after it (a run is under way from
// its gate's start to its action's end, the wait between a pass and its
// action too, so a trigger never takes a gate's output from before it);
// every trigger's Done told exactly once, on every path, with why (Told:
// its run ran, failed or was gated; deferred, its run put back to go
// later, a forced trigger still forced; gone, its entry removed; paused;
// closed, the engine stopped), so a host waiting on it always returns
// (a second tell is dropped and logged; in the package's tests it
// panics); a waiting event is due now (or at its Busy retry, or a put
// back run's), whatever its entry's At says: At is the timer's alone, so
// no change of the entry strands an event or puts it off; a pause tells
// every waiting event not forced (paused) and drops a pass waiting, a
// forced one runs; a session in a turn
// deferring its loop (Pending), which the turn's end wakes; a burst of due
// entries staggered; a passed gate fired at the next look, through the same
// readiness check as any run, so a stale pass is never fired; a run that
// could not be delivered put back as if it never went; missed runs not
// replayed as a burst (the next is counted from the late one). Stores stay
// the hosts': each keeps its entries as it always has.
package trigger

import (
	"errors"
	"fmt"
	"time"

	"github.com/iodesystems/dun/internal/cron"
	"github.com/iodesystems/dun/proto"
)

// SelfPaced is an Every that means "a loop the model paces".
const SelfPaced = proto.SelfPaced

// Entry is an entry's trigger: its when, its gate, and its state. A host's
// entry type embeds it (Ptr). The JSON names are schedule.json's, so a
// save from before the engine loads unchanged.
type Entry struct {
	// At is when it is next due: zero while it is off the clock (a
	// self-paced loop awaiting its turn's end, an idle loop with no
	// cooldown, an entry only events fire). On an idle loop it is only a
	// cooldown, not a firing time.
	At time.Time `json:"at,omitzero"`
	// Every is an interval (> 0), or SelfPaced; 0 with no Cron, Idle or
	// Events is a one-shot, dropped once it went.
	Every time.Duration `json:"every,omitempty"`
	// Cron is a 5-field expression in the local zone: At is the next
	// minute it names, recomputed after each run from the wall clock.
	Cron string `json:"cron,omitempty"`
	// Idle is an idle trigger's after: the host's Idle predicate says
	// when.
	Idle *time.Duration `json:"idle,omitempty"`
	// Events: the host fires it (Engine.Fire), beside any Every; it is
	// kept after a run, not dropped as a one-shot. Not kept: the host
	// knows it from its spec.
	Events bool `json:"-"`

	// Iteration counts the runs that went.
	Iteration int `json:"iteration,omitempty"`
	// Awaiting: a self-paced loop that fired, waiting for its turn's end.
	Awaiting bool `json:"awaiting,omitempty"`
	// Pending: it came due while its session was busy; the turn's end
	// (Engine.Wake) makes it due at once.
	Pending bool `json:"pending,omitempty"`
	// Fired is when it last went (a watch's: when it last ran).
	Fired time.Time `json:"fired,omitzero"`
	// Pace is a self-paced loop's last pace from the model: a closed gate
	// tries again after it.
	Pace time.Duration `json:"pace,omitempty"`

	// Gate is the gate's command ("" none); GateBy who set it (the host's
	// words: dund's "person" or "model"). Gated counts the runs held back
	// since it last went, GateLast is its last run.
	Gate     string         `json:"gate,omitempty"`
	GateBy   string         `json:"gate_by,omitempty"`
	Gated    int            `json:"gated,omitempty"`
	GateLast *proto.GateRun `json:"gate_last,omitempty"`
	// Fails counts failed runs in a row (a watch's): an interval backs
	// off (Backoff). Paused: nothing but a forced Fire runs it.
	Fails  int  `json:"fails,omitempty"`
	Paused bool `json:"paused,omitempty"`
}

// Loop reports whether the entry repeats on a clock of its own: an
// interval, self-paced, a cron expression or an idle trigger.
func (e *Entry) Loop() bool { return e.Every != 0 || e.Cron != "" || e.Idle != nil }

// oneShot: it goes once and is dropped.
func (e *Entry) oneShot() bool { return !e.Loop() && !e.Events }

// Check is the shape every when shares: an interval within lo..hi, one
// trigger at most, no negative idle. A message (no trigger) is fine.
func (e *Entry) Check(lo, hi time.Duration) error {
	switch {
	case e.Every != 0 && e.Every != SelfPaced && (e.Every < lo || e.Every > hi):
		return fmt.Errorf("a loop's interval is %s to %s", lo, hi)
	case e.Cron != "" && e.Every != 0:
		return errors.New("a loop is an interval or a cron expression, not both (/loop)")
	case e.Idle != nil && (e.Every != 0 || e.Cron != ""):
		return errors.New("a loop is an interval, a cron expression or an idle trigger, not two (/loop)")
	case e.Idle != nil && *e.Idle < 0:
		return errors.New("an idle trigger waits a duration such as 10m, not a negative one")
	}
	return nil
}

// First is the entry's first firing time from from: an idle loop has none
// of its own, a cron loop's is the first minute its expression names after
// from in the local zone, and any other entry's is from.
func (e *Entry) First(from time.Time) (time.Time, error) {
	if e.Idle != nil {
		return time.Time{}, nil
	}
	if e.Cron == "" {
		return from, nil
	}
	s, err := cron.Parse(e.Cron)
	if err != nil {
		return time.Time{}, err
	}
	at := s.Next(from.In(time.Local))
	if at.IsZero() {
		return time.Time{}, fmt.Errorf("cron %q names no instant to fire at", e.Cron)
	}
	return at, nil
}

// CronNext is the first instant expr names strictly after t, in t's
// location: the zero time when expr is bad or names nothing within 8
// years. Reading the wall clock afresh each run is what keeps the
// expression's minutes across a sleep and a DST change: a minute the
// spring-forward gap swallows is skipped, not shifted; a fall-back minute
// is counted first.
func CronNext(expr string, t time.Time) time.Time {
	s, err := cron.Parse(expr)
	if err != nil {
		return time.Time{}
	}
	return s.Next(t)
}

// Backoff is the wait before an entry runs again after fails failures in
// a row, from base: base for up to one, then doubling, at most 6h (or
// base, when that is longer).
func Backoff(base time.Duration, fails int) time.Duration {
	if fails < 2 {
		return base
	}
	d := base << min(fails-1, 12)
	return min(d, max(base, 6*time.Hour))
}

// HalfPace is a gate's time limit: under half the pace to the next run, so
// a slow gate cannot eat it (half the interval, half the distance to a
// cron loop's next named minute), at most max.
func HalfPace(e *Entry, max time.Duration) time.Duration {
	if e.Every > 0 {
		return min(max, e.Every/2)
	}
	if e.Cron != "" && !e.At.IsZero() {
		if next := CronNext(e.Cron, e.At); !next.IsZero() {
			return min(max, next.Sub(e.At)/2)
		}
	}
	return max
}

// advance moves e on after a run at now: the next time its when names.
// idle is an idle loop's cooldown. fire: the run goes (a cron expression
// naming no next instant is dropped unfired: it came from a save nothing
// checked); keep: e stays (a one-shot that went does not).
func (e *Entry) advance(now time.Time, idle time.Duration) (fire, keep bool) {
	switch {
	case e.Cron != "":
		next := CronNext(e.Cron, now)
		if next.IsZero() {
			return false, false
		}
		e.At = next
	case e.Idle != nil:
		// An idle loop keeps no firing time: At is the cooldown, when its
		// idleness is next looked at; the turn its firing starts is what
		// keeps it from firing again at once.
		e.At = now.Add(idle)
	case e.Every == SelfPaced:
		e.At, e.Awaiting = time.Time{}, true
	case e.Every > 0:
		e.At = now.Add(e.Every)
	case e.Events:
		e.At = time.Time{}
	default:
		return true, false
	}
	e.Iteration++
	e.Fired = now
	return true, true
}

// failed is a failed run at now: it backs off by its interval, and an
// entry only events fire waits for the next.
func (e *Entry) failed(now time.Time) {
	e.Fails++
	e.Fired = now
	switch {
	case e.Every > 0:
		e.At = now.Add(Backoff(e.Every, e.Fails))
	default:
		e.At = time.Time{}
	}
}

// FailWait is how long after a failed run an event waits before it may
// run the entry again (a backoff from a minute), 0 none.
func (e *Entry) FailWait() time.Duration {
	if e.Fails < 2 {
		return 0
	}
	return Backoff(time.Minute, e.Fails)
}
