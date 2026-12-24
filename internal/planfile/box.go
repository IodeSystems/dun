package planfile

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/iodesystems/agentkit/taskgraph"
)

// Time boxes (docs/product.md "Every task is time-boxed", Carl
// 2026-12-24). A step's owner estimates how long it takes, `time: 20m`;
// a step with none gets the default box (the harness's box.default knob,
// DefaultBox where no session is there to say). The box is a check-in,
// not a kill: when it passes, the step's owner reports to its parent and
// the parent gives more time, narrows it or stops it (harness box.go).
//
// The estimate is a field line, the text's. The clock is dun's, kept in
// Node.Meta and never in the text (as MetaXState is): when the step
// started running (MetaStarted), when its box in force began (MetaBoxFrom:
// a "more time" grant; none means at the start) and when that box ends
// (MetaBoxAt). The record carries the end, so a reader (dund's model, the
// desk) needs no default and no arithmetic but now against it.
//
// A step runs while it is [>], and while it is [!] with a watch (a wait on
// a long process is a task with a box: a hang is seen, not waited on for
// good). A step waiting on the person or another step is not running.

// MetaTime is the step's estimate, a duration ("20m", "1h30m").
const MetaTime = "time"

// The box's clock, dun's: RFC3339 times in Node.Meta, kept by a text
// that leaves them out (Merge keeps what is not a field).
const (
	MetaStarted = "box started"
	MetaBoxFrom = "box from"
	MetaBoxAt   = "box at"
)

// DefaultBox is the box a step gets when it gives no estimate and no
// session says otherwise (the harness's box.default knob's default).
const DefaultBox = 30 * time.Minute

func init() { dunFields = append(dunFields, MetaTime) }

// ParseBox reads an estimate: a Go duration ("20m", "1h30m", "90s"), or
// whole minutes ("20", "20 min", "20 minutes"). It is more than zero.
func ParseBox(v string) (time.Duration, error) {
	s := strings.ToLower(strings.TrimSpace(v))
	for _, suf := range []string{" minutes", " minute", " mins", " min", "minutes", "mins", "min"} {
		if t, ok := strings.CutSuffix(s, suf); ok {
			s = strings.TrimSpace(t) + "m"
			break
		}
	}
	if n, err := strconv.Atoi(s); err == nil {
		s = strconv.Itoa(n) + "m"
	}
	d, err := time.ParseDuration(strings.ReplaceAll(s, " ", ""))
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("time %q: an estimate is a duration, such as time: 20m or time: 1h30m", strings.TrimSpace(v))
	}
	return d, nil
}

// Estimate is n's estimate (0: none, or not readable).
func Estimate(n *taskgraph.Node) time.Duration {
	d, _ := ParseBox(meta(n, MetaTime))
	return d
}

// Running reports whether n's clock runs: it is [>], or [!] with a watch.
func Running(n *taskgraph.Node) bool {
	if n == nil {
		return false
	}
	switch n.Status {
	case taskgraph.Doing:
		return true
	case taskgraph.Blocked:
		return meta(n, MetaWatch) != ""
	}
	return false
}

func metaTime(n *taskgraph.Node, k string) time.Time {
	t, _ := time.Parse(time.RFC3339, meta(n, k))
	return t
}

func setTime(n *taskgraph.Node, k string, t time.Time) {
	if t.IsZero() {
		SetMeta(n, k, "")
		return
	}
	SetMeta(n, k, t.UTC().Format(time.RFC3339))
}

// Clock is n's clock: when it started running and when its box ends. ok is
// false when it is not running or has no clock yet.
func Clock(n *taskgraph.Node) (started, at time.Time, ok bool) {
	if !Running(n) {
		return time.Time{}, time.Time{}, false
	}
	started, at = metaTime(n, MetaStarted), metaTime(n, MetaBoxAt)
	return started, at, !started.IsZero() && !at.IsZero()
}

// StampBoxes keeps next's clocks against prev's, at now: a step that
// starts running starts its clock and gets its box (its estimate, else
// def); one that runs on keeps its clock, its end moved when its estimate
// or its box's start changed; one that stops running loses its clock.
func StampBoxes(prev, next *taskgraph.Graph, now time.Time, def time.Duration) {
	if next == nil {
		return
	}
	if def <= 0 {
		def = DefaultBox
	}
	for _, n := range next.Nodes {
		var p *taskgraph.Node
		if prev != nil {
			p = prev.Get(n.ID)
		}
		if !Running(n) {
			for _, k := range []string{MetaStarted, MetaBoxFrom, MetaBoxAt} {
				SetMeta(n, k, "")
			}
			continue
		}
		d := Estimate(n)
		if d <= 0 {
			d = def
		}
		if !Running(p) || metaTime(n, MetaStarted).IsZero() {
			setTime(n, MetaStarted, now)
			SetMeta(n, MetaBoxFrom, "")
			setTime(n, MetaBoxAt, now.Add(d))
			continue
		}
		if meta(n, MetaTime) != meta(p, MetaTime) || meta(n, MetaBoxFrom) != meta(p, MetaBoxFrom) || meta(n, MetaBoxAt) == "" {
			from := metaTime(n, MetaBoxFrom)
			if from.IsZero() {
				from = metaTime(n, MetaStarted)
			}
			setTime(n, MetaBoxAt, from.Add(d))
		}
	}
}

// GrantBox gives running step n a new box of d from now (the parent's
// "more time"): its estimate becomes d, its box starts now. StampBoxes
// then moves its end.
func GrantBox(n *taskgraph.Node, d time.Duration, now time.Time) {
	SetMeta(n, MetaTime, ShortDuration(d))
	setTime(n, MetaBoxFrom, now)
	setTime(n, MetaBoxAt, now.Add(d))
}
