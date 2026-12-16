package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/iodesystems/dun/internal/ctl"
	"github.com/iodesystems/dun/internal/textfmt"
)

// `dunctl loop [ls] | stop | next <interval>` (docs/scheduling.md "dunctl
// loop"): dun's hand on a /loop, the legacy loop_ctl tool's job. Same link
// (Config.Loops, dund's scheduler), same semantics: stop and next act on the
// session's loop that fired last, and dund clamps next to 1m..24h. ls lists
// this session's loops.

// LoopInfo is one loop of this session, as dund lists it.
type LoopInfo struct {
	ID int
	// Next is the next run; zero while a self-paced loop's run is in its
	// turn (the turn's end sets it).
	Next time.Time
	// Every is the interval; negative (proto.SelfPaced) for a loop the
	// model paces; zero for a cron loop, whose pace is Cron.
	Every time.Duration
	// Cron is the 5-field expression of a cron loop, its Next already
	// the next named minute; empty otherwise.
	Cron string
	// Idle is the after of an idle loop (nil: not one), which fires once
	// its session has been out of a turn that long and no child of it is
	// running or waiting; Next is no firing time for one.
	Idle *time.Duration
	Runs int
	Text string
	// Gate is the loop's gate command (the user's or this session's own,
	// model-set; dund runs it first).
	Gate string
}

// LoopLister is a LoopLink that lists the session's loops (dund's; a link
// that cannot is told by `dunctl loop` to the model).
type LoopLister interface {
	LoopList(ctx context.Context) ([]LoopInfo, error)
}

type loopParams struct {
	Interval string `json:"interval"`
	Reason   string `json:"reason"`
	// Gate is the gate command for `dunctl loop gate`; the other verbs
	// refuse it.
	Gate *string `json:"gate"`
}

// LoopGater is a LoopLink that takes the session's own loop gate: the
// model's, recorded against its loop as such (dund's; a link that cannot
// is told by `dunctl loop gate` to the model).
type LoopGater interface {
	LoopGate(ctx context.Context, gate string, reason string) (LoopState, error)
}

// ErrLoopGate refuses a model a gate it may not set: a loop's gate is the
// user's when the user set it, and it stands.
var ErrLoopGate = errors.New("a loop's gate the user set stands: dunctl cannot change or remove it — " +
	"the user sets or clears it with /loop --gate or /schedule edit. Set this loop's own gate with `dunctl loop gate '<cmd>'`")

// errNoLoops is the loop verbs' answer with no scheduler.
var errNoLoops = errors.New("no loops here: /loop needs dund, and this session runs without it")

// loopHandlers registers loop.ls, loop.gate, loop.stop and loop.next. A
// loop fires into the root: its link is the root's. A child may list; stop,
// next and gate are the root's (as loop_ctl was). gateOK says whether the
// verb carries a gate: the others refuse one — a gate the user set stands.
func (h *Harness) loopHandlers(srv *ctl.Server) {
	handler := func(pace, gateOK bool, f func(ctx context.Context, h *Harness, link LoopLink, p loopParams) (string, error)) ctl.Handler {
		return func(ctx context.Context, c ctl.Caller, raw json.RawMessage) (any, error) {
			ch, _ := c.Ref.(*Harness)
			if ch == nil {
				return nil, errors.New("no session for this token")
			}
			if pace && c.Role != ctl.RoleParent {
				return nil, errors.New("not allowed: a loop fires into the main session, and only it paces or stops it")
			}
			link := ch.root().cfg.Loops
			if link == nil {
				return nil, errNoLoops
			}
			var p loopParams
			if len(raw) > 0 {
				if err := json.Unmarshal(raw, &p); err != nil {
					return nil, err
				}
			}
			if p.Gate != nil && !gateOK {
				return nil, ErrLoopGate
			}
			out, err := f(ctx, ch, link, p)
			if err != nil {
				return nil, err
			}
			return text(out), nil
		}
	}
	srv.Handle("loop.ls", handler(false, false, func(ctx context.Context, _ *Harness, link LoopLink, _ loopParams) (string, error) {
		return loopLs(ctx, link, time.Now())
	}))
	srv.Handle("loop.gate", handler(true, true, func(ctx context.Context, _ *Harness, link LoopLink, p loopParams) (string, error) {
		if p.Gate == nil {
			return "", errors.New("dunctl loop gate needs the command: dunctl loop gate \"make check\" (\"\" removes this loop's own gate)")
		}
		g, ok := link.(LoopGater)
		if !ok {
			return "", errors.New("this dund link cannot set a gate")
		}
		st, err := g.LoopGate(ctx, *p.Gate, p.Reason)
		if err != nil {
			return "", err
		}
		if strings.TrimSpace(*p.Gate) == "" {
			return fmt.Sprintf("Gate removed from loop %d.", st.ID), nil
		}
		return fmt.Sprintf("Gate set on loop %d: `%s` — runs before the next run, and the loop fires only when it exits 0.", st.ID, oneLine(*p.Gate, 60)), nil
	}))
	srv.Handle("loop.stop", handler(true, false, func(ctx context.Context, _ *Harness, link LoopLink, p loopParams) (string, error) {
		st, err := link.LoopCtl(ctx, 0, true, p.Reason)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("Loop %d stopped.", st.ID), nil
	}))
	srv.Handle("loop.next", handler(true, false, func(ctx context.Context, _ *Harness, link LoopLink, p loopParams) (string, error) {
		d, err := ctl.ParseWait(p.Interval)
		if err != nil {
			return "", fmt.Errorf("%v: dunctl loop next 15m", err)
		}
		st, err := link.LoopCtl(ctx, d, false, p.Reason)
		if err != nil {
			return "", err
		}
		now := time.Now()
		return fmt.Sprintf("Loop %d: next run in %s, at %s.", st.ID, st.Next.Sub(now).Round(time.Second), st.Next.Local().Format("15:04")), nil
	}))
}

// loopLs is one line per loop of this session.
func loopLs(ctx context.Context, link LoopLink, now time.Time) (string, error) {
	l, ok := link.(LoopLister)
	if !ok {
		return "", errors.New("this dund link cannot list loops")
	}
	loops, err := l.LoopList(ctx)
	if err != nil {
		return "", err
	}
	if len(loops) == 0 {
		return "No loops in this session. The user starts one with /loop.", nil
	}
	var lines []string
	for _, lp := range loops {
		pace := "self-paced"
		if lp.Every > 0 {
			pace = "every " + textfmt.ShortDur(lp.Every)
		} else if lp.Cron != "" {
			pace = "cron \"" + lp.Cron + "\""
		} else if lp.Idle != nil {
			pace = "idle"
			if *lp.Idle > 0 {
				pace += " " + textfmt.ShortDur(*lp.Idle)
			}
		}
		next := "running now; its next run is set when this turn ends (dunctl loop next <interval>, else dund's default)"
		if lp.Idle != nil {
			next = "when its session goes idle"
		} else if !lp.Next.IsZero() {
			next = "next " + lp.Next.Local().Format("15:04")
			if d := lp.Next.Sub(now); d > 0 {
				next += " (in " + textfmt.ShortDur(d.Round(time.Minute)) + ")"
			} else {
				next += " (due now)"
			}
		}
		first, _, _ := strings.Cut(strings.TrimSpace(lp.Text), "\n")
		if lp.Gate != "" {
			pace += " · gate `" + oneLine(lp.Gate, 60) + "` (runs only when it exits 0)"
		}
		lines = append(lines, fmt.Sprintf("loop %d · %s · run %d · %s · %s", lp.ID, pace, lp.Runs, next, oneLine(first, 80)))
	}
	return strings.Join(lines, "\n"), nil
}

// loopWording turns a loop firing's bracket (dund scheduledText) from
// loop_ctl's words to dunctl's: dund does not know the profile.
var loopWording = strings.NewReplacer(
	"loop_ctl sets the next run (else ", "`dunctl loop next <interval>` sets the next run (else ",
	") or stops it]", "), `dunctl loop stop` ends it]",
	"loop_ctl can stop it]", "`dunctl loop stop` ends it]")

// loopText is a [loop …] firing with its bracket in dunctl's words; any
// other text as it is.
func loopText(task string) string {
	if !strings.HasPrefix(task, "[loop ") {
		return task
	}
	end := strings.Index(task, "]")
	if end < 0 {
		return task
	}
	return loopWording.Replace(task[:end+1]) + task[end+1:]
}
