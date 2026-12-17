package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/iodesystems/dun/internal/cron"
	"github.com/iodesystems/dun/internal/ctl"
	"github.com/iodesystems/dun/internal/textfmt"
	"github.com/iodesystems/dun/proto"
)

// `dunctl loop [ls] | stop | next <interval> | gate <cmd> | set <prompt>`
// (docs/scheduling.md "dunctl loop"): dun's hand on a /loop, the legacy
// loop_ctl tool's job. Same link (Config.Loops, dund's scheduler): stop,
// next and gate act on the session's loop that fired last (dund clamps next
// to 1m..24h), set makes a new loop of this session's own, recorded against
// it as the model's, and ls lists this session's loops. A loop the person
// set stands against the model's stop and next: dund refuses them on it
// (ErrLoopStands), and its gate stands against the model's gate change
// (ErrLoopGate); the model paces and stops only a loop it set itself.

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
	// SetBy is who set the loop: "model" (dunctl loop set); anything else
	// is the person's, as dund's SetBy.
	SetBy string
}

// LoopLister is a LoopLink that lists the session's loops (dund's; a link
// that cannot is told by `dunctl loop` to the model).
type LoopLister interface {
	LoopList(ctx context.Context) ([]LoopInfo, error)
}

type loopParams struct {
	Interval string `json:"interval"`
	Reason   string `json:"reason"`
	// Gate is the gate command: for `dunctl loop gate` the loop's own gate,
	// for `dunctl loop set` the new loop's; the other verbs refuse it.
	Gate *string `json:"gate"`
	// The set verb's trigger and action: Every, Cron and Idle are the
	// three triggers (exactly one); Text is the prompt, or with Plan the
	// plan action and Step the step it starts.
	Every string `json:"every"`
	Cron  string `json:"cron"`
	Idle  string `json:"idle"`
	Text  string `json:"text"`
	Plan  bool   `json:"plan"`
	Step  string `json:"step"`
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

// ErrLoopStands refuses a model a loop it may not stop or pace: a loop the
// person set stands against the model's dunctl loop stop and next, as its
// gate stands against the model's gate change.
var ErrLoopStands = errors.New("a loop the user set stands: dunctl cannot stop or pace it — " +
	"the user ends it with /loop stop <id> or changes it with /loop or /schedule edit <id>")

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
	srv.Handle("loop.set", handler(true, true, func(ctx context.Context, _ *Harness, link LoopLink, p loopParams) (string, error) {
		spec, err := setSpec(p)
		if err != nil {
			return "", err
		}
		l, ok := link.(LoopSetter)
		if !ok {
			return "", errors.New("this dund link cannot set loops")
		}
		st, err := l.LoopSet(ctx, spec, p.Reason)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("Loop %d set: %s — it is recorded as yours; the user's own loops stand against `dunctl loop stop`, `next`, `gate` and `set`.",
			st.ID, oneLine(spec.Text, 60)), nil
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

// setSpec reads `dunctl loop set`'s params into a LoopSpec: exactly one
// trigger — an --interval, a --cron expression or an --idle after — and the
// action, a prompt or (with --plan) a plan firing.
func setSpec(p loopParams) (LoopSpec, error) {
	var s LoopSpec
	n := 0
	if p.Every != "" {
		d, err := time.ParseDuration(p.Every)
		if err != nil || d < time.Minute || d > 24*time.Hour {
			return s, fmt.Errorf("%q is not an interval: 1m to 24h, e.g. 15m", p.Every)
		}
		s.Every, n = d, n+1
	}
	if p.Cron != "" {
		if _, err := cron.Parse(p.Cron); err != nil {
			return s, err
		}
		s.Cron, n = p.Cron, n+1
	}
	if p.Idle != "" {
		d, err := time.ParseDuration(p.Idle)
		if err != nil || d < 0 {
			return s, fmt.Errorf("%q is not an idle after: a duration such as 10m, or 0s for as soon as a turn ends", p.Idle)
		}
		s.Idle, n = &d, n+1
	}
	switch n {
	case 0:
		if p.Plan {
			// A self-paced loop waits for the model's dunctl loop next, and
			// a plan firing starts no turn: nothing would ever pace it.
			return s, errors.New("a --plan loop needs a trigger: --every, --cron or --idle (a plan firing starts no turn, so nothing would pace it)")
		}
		s.Every = proto.SelfPaced // no trigger: the model paces it with dunctl loop next
	case 1:
	default:
		return s, errors.New("one trigger: an --interval, a --cron expression or an --idle after, not several")
	}
	if strings.TrimSpace(p.Text) == "" && !p.Plan {
		return s, errors.New(`dunctl loop set needs what the loop runs: dunctl loop set --every 15m "check the deploy" (or --plan [step])`)
	}
	s.Text = strings.TrimSpace(p.Text)
	s.Gate = p.Gate
	if p.Plan {
		s.Plan, s.Step = true, strings.TrimSpace(p.Step)
		s.Text = "plan"
		if s.Step != "" {
			s.Text = "plan " + s.Step
		}
	} else if p.Step != "" {
		return s, errors.New("--step is for --plan: a step is a plan firing's, not a prompt's")
	}
	return s, nil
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
		if lp.SetBy == "model" {
			pace += " (the model's)"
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

// loopWording turns a loop firing's bracket from loop_ctl's words to
// dunctl's. dund says dunctl's itself since 2026-12-17 (scheduledText); this
// is for a dund of an earlier build, which an engine of this one may run
// under until dund's own handover (engines outlive dund's restart). It goes
// once no dund before that runs: the next stable release after it.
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
