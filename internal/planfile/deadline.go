package planfile

import (
	"fmt"
	"strings"
	"time"
)

// A step's deadline (docs/notes/watch-and-deadline.md; docs/plan-format.md
// "Watches and artifacts"; Carl 2026-12-29: "watches that check, status on
// things, and escalate or alternate on deadlines"). Step fields beside the
// step's watch, read into a Living of KindDeadline:
//
//	deadline: 2026-12-30 17:00 · warn: 30m
//	on deadline: escalate, alternate · fallback: 4
//
// The host runs it (plansvc deadline.go): at the warning the owner is told,
// at the deadline what on deadline names runs. A step that closes first
// has no deadline (Livings leaves it out).

// The actions on deadline names.
const (
	DeadlineTell      = "tell"      // the owner is woken with the status
	DeadlineEscalate  = "escalate"  // the person is asked, with a recommendation
	DeadlineAlternate = "alternate" // the fallback step opens, this one drops
)

// DeadlineDo is what runs at a deadline. None set reads as Tell.
type DeadlineDo struct {
	Tell, Escalate, Alternate bool
}

// String is d as `on deadline:` writes it.
func (d DeadlineDo) String() string {
	var w []string
	if d.Tell {
		w = append(w, DeadlineTell)
	}
	if d.Escalate {
		w = append(w, DeadlineEscalate)
	}
	if d.Alternate {
		w = append(w, DeadlineAlternate)
	}
	return strings.Join(w, ", ")
}

// Due is a step's deadline as written and read.
type Due struct {
	// Written is the deadline field as the plan has it.
	Written string
	// At is an absolute deadline; In a relative one (zero At), counted
	// from when the host first saw the field on the step.
	At time.Time
	In time.Duration
	// Warn is how long before the deadline the owner is told (0 none).
	Warn time.Duration
	Do   DeadlineDo
	// Fallback is the step alternate opens ("" none).
	Fallback string
	// warnW and doW are the fields as written ("" left out).
	warnW, doW string
}

// When is the deadline: At, or since plus In.
func (d Due) When(since time.Time) time.Time {
	if !d.At.IsZero() {
		return d.At
	}
	return since.Add(d.In)
}

func (d Due) fields() []string {
	out := []string{MetaDeadline + ": " + d.Written}
	if d.warnW != "" {
		out = append(out, MetaWarn+": "+d.warnW)
	}
	if d.doW != "" {
		out = append(out, MetaOnDeadline+": "+d.doW)
	}
	if d.Fallback != "" {
		out = append(out, MetaFallback+": "+d.Fallback)
	}
	return out
}

// deadlineLayouts are the absolute forms a deadline is written in, read
// in the local zone when they name none.
var deadlineLayouts = []string{time.RFC3339, "2006-01-02T15:04", "2006-01-02 15:04", "2006-01-02"}

// ParseDeadline reads a deadline: an absolute time (2026-12-30 17:00,
// local; RFC3339; a date alone is its midnight) or a duration (4h, 90m),
// counted from when dun first sees it.
func ParseDeadline(v string, loc *time.Location) (at time.Time, in time.Duration, err error) {
	v = strings.TrimSpace(v)
	if loc == nil {
		loc = time.Local
	}
	for _, l := range deadlineLayouts {
		if t, err := time.ParseInLocation(l, v, loc); err == nil {
			return t, 0, nil
		}
	}
	if d, err := time.ParseDuration(strings.ToLower(v)); err == nil && d > 0 {
		return time.Time{}, d, nil
	}
	return time.Time{}, 0, fmt.Errorf("%q is not a deadline: write a time (2026-12-30 17:00) or a duration from now (4h)", v)
}

// ParseDeadlineDo reads `on deadline:`: a comma list of tell, escalate
// and alternate.
func ParseDeadlineDo(v string) (DeadlineDo, error) {
	var d DeadlineDo
	for _, item := range List(strings.ToLower(v)) {
		switch item {
		case DeadlineTell:
			d.Tell = true
		case DeadlineEscalate:
			d.Escalate = true
		case DeadlineAlternate:
			d.Alternate = true
		default:
			return DeadlineDo{}, fmt.Errorf("%q: the actions are tell, escalate and alternate, a comma list", item)
		}
	}
	if d == (DeadlineDo{}) {
		d.Tell = true
	}
	return d, nil
}

// deadline is it's deadline item, and the problems of its fields.
func (it *rawItem) deadline() (Living, []string) {
	f := it.fields
	var probs []string
	bad := func(msg string) { probs = append(probs, msg) }
	d := Due{Written: f[MetaDeadline], Fallback: f[MetaFallback], Do: DeadlineDo{Tell: true}}
	l := Living{Kind: KindDeadline, Step: it.step, Key: "deadline-" + it.step}
	if it.step == "" {
		bad("deadline: is a step's: put it on the step it times")
	}
	at, in, err := ParseDeadline(d.Written, nil)
	if err != nil {
		bad("deadline " + err.Error())
	}
	d.At, d.In = at, in
	if v, ok := f[MetaWarn]; ok {
		d.warnW = v
		w, err := time.ParseDuration(strings.ToLower(v))
		if err != nil || w <= 0 {
			bad(fmt.Sprintf("warn %q: how long before the deadline to tell the owner, a duration (30m, 2h)", v))
		}
		d.Warn = w
	}
	if v, ok := f[MetaOnDeadline]; ok {
		d.doW = v
		do, err := ParseDeadlineDo(v)
		if err != nil {
			bad("on deadline " + err.Error())
		}
		d.Do = do
	}
	switch {
	case d.Do.Alternate && d.Fallback == "":
		bad("on deadline: alternate opens the step's fallback: add fallback: <step id>")
	case d.Fallback != "" && d.Fallback == it.step:
		bad("fallback: a step other than this one")
	}
	l.Due = d
	return l, probs
}

// checkFallback is why deadline l's fallback is not a step it can open
// ("" it is): a step of the plan, waiting ([!] or [-]) while l's step is
// open, so it does not start on its own before the deadline.
func checkFallback(l Living, boxes map[string]string) string {
	fb := l.Due.Fallback
	if fb == "" {
		return ""
	}
	box, ok := boxes[fb]
	if !ok {
		return fmt.Sprintf("fallback: no step %s in the plan", fb)
	}
	if own := boxes[l.Step]; own == "x" || own == "-" {
		return "" // closed: its deadline is gone (a switch made it so)
	}
	switch box {
	case "!", "-":
		return ""
	case "x":
		return fmt.Sprintf("fallback: step %s is done: name a step that waits", fb)
	}
	return fmt.Sprintf("fallback: step %s starts on its own as it is: write it [!] (blocked by: step %s), and dun opens it at the deadline", fb, l.Step)
}
