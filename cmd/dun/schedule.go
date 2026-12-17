package main

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/iodesystems/dun/internal/cron"
	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/textfmt"
	"github.com/iodesystems/dun/proto"
)

// /schedule and /loop, the engine's half (docs/scheduling.md). dund keeps
// and fires the entries (internal/dund/schedule.go); this parses what the
// person typed, asks dund over the peer link, and words the answer. Times
// are parsed HERE, in the engine, because "15:00" is the person's local
// time and the engine runs as the person; dund only ever sees instants.

// schedUsage and loopUsage are the commands' usage lines.
const (
	schedUsage = "usage: /schedule <when> [--to <session>] <text> | list | push <id> <when>|+<dur> | edit <id> [--gate '<cmd>'] [text] | cancel <id>" +
		" — when: 10m, 2h30m, 15:00, tomorrow 9:00, or an RFC3339 time"
	loopUsage = "usage: /loop [interval | cron \"<expr>\" | idle [after]] [--gate '<cmd>'] <prompt | plan [<step>]> | /loop (lists) | /loop stop [id] — no trigger: the model paces it (dunctl loop next), a prompt loop only;" +
		" cron: a 5-field expression in the local zone, firing at each minute it names;" +
		" idle: fires once the session has been out of a turn for after (default 0) and no child is running or waiting;" +
		" --gate: a bash command run first, in the workspace; the run goes only when it exits 0, with its output;" +
		" plan: the action starts ready steps with no model call — plan <step> that step's sub-agent when it is ready," +
		" plan alone every ready agent: sub step up to agents.max; a firing that cannot go is skipped and counts as gated"
)

// noDund is the answer when the engine has no dund on its stdio (dun --engine).
const noDund = "needs dund (the session service): a standalone dun --engine or dun -p has nothing to keep a schedule after it exits"

// parseWhen reads a time from the front of fields: a duration from now
// ("10m", "2h30m", "+10m"), a clock time today or, when that has passed,
// tomorrow ("15:00", "9:05"), "tomorrow 9:00", or an RFC3339 time. It
// returns the time and how many fields it took. Local time zone.
func parseWhen(fields []string, now time.Time) (time.Time, int, error) {
	if len(fields) == 0 {
		return time.Time{}, 0, errors.New("no time given")
	}
	f := fields[0]
	if d, err := time.ParseDuration(strings.TrimPrefix(f, "+")); err == nil {
		if d <= 0 {
			return time.Time{}, 0, fmt.Errorf("%q is not in the future", f)
		}
		return now.Add(d), 1, nil
	}
	if strings.EqualFold(f, "tomorrow") {
		if len(fields) < 2 {
			return time.Time{}, 0, errors.New("tomorrow needs a time: tomorrow 9:00")
		}
		h, m, ok := clockOf(fields[1])
		if !ok {
			return time.Time{}, 0, fmt.Errorf("%q is not a time of day (9:00, 15:30)", fields[1])
		}
		y, mo, d := now.AddDate(0, 0, 1).Date()
		return time.Date(y, mo, d, h, m, 0, 0, now.Location()), 2, nil
	}
	if h, m, ok := clockOf(f); ok {
		y, mo, d := now.Date()
		t := time.Date(y, mo, d, h, m, 0, 0, now.Location())
		if !t.After(now) {
			t = t.AddDate(0, 0, 1)
		}
		return t, 1, nil
	}
	if t, err := time.Parse(time.RFC3339, f); err == nil {
		return t, 1, nil
	}
	return time.Time{}, 0, fmt.Errorf("%q is not a time: 10m, 2h30m, 15:00, tomorrow 9:00, or 2026-10-28T09:00:00-07:00", f)
}

// clockOf reads "15:04" (or "9:04").
func clockOf(s string) (h, m int, ok bool) {
	hs, ms, found := strings.Cut(s, ":")
	if !found || len(ms) != 2 {
		return 0, 0, false
	}
	h, err1 := strconv.Atoi(hs)
	m, err2 := strconv.Atoi(ms)
	if err1 != nil || err2 != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return 0, 0, false
	}
	return h, m, true
}

// cutGate takes a leading `--gate <cmd>` (or --gate=<cmd>) off s: the
// command one shell word, quoted as a shell quotes it ('…' literal, "…"
// with \ escaping \ " $ `, a bare \ escaping the next character). ok
// is false when s does not start with --gate.
func cutGate(s string) (gate, rest string, ok bool, err error) {
	s = strings.TrimLeft(s, " \t\n")
	switch {
	case strings.HasPrefix(s, "--gate="):
		s = s[len("--gate="):]
	case s == "--gate" || strings.HasPrefix(s, "--gate ") || strings.HasPrefix(s, "--gate\t"):
		s = strings.TrimLeft(s[len("--gate"):], " \t")
		if s == "" || s[0] == '\n' {
			return "", "", true, errors.New("--gate needs a command: --gate 'make check'")
		}
	default:
		return "", s, false, nil
	}
	gate, rest, err = shellWord(s)
	return gate, rest, true, err
}

// shellWord reads one shell word from the front of s; rest is what follows
// it, leading blanks trimmed.
func shellWord(s string) (word, rest string, err error) {
	var b strings.Builder
	i := 0
	for i < len(s) {
		c := s[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n':
			return b.String(), strings.TrimLeft(s[i:], " \t\n"), nil
		case c == '\'':
			j := strings.IndexByte(s[i+1:], '\'')
			if j < 0 {
				return "", "", errors.New("--gate: a ' is not closed")
			}
			b.WriteString(s[i+1 : i+1+j])
			i += j + 2
		case c == '"':
			i++
			for {
				if i >= len(s) {
					return "", "", errors.New(`--gate: a " is not closed`)
				}
				if s[i] == '"' {
					i++
					break
				}
				if s[i] == '\\' && i+1 < len(s) && strings.IndexByte("\\\"$`\n", s[i+1]) >= 0 {
					i++
				}
				b.WriteByte(s[i])
				i++
			}
		case c == '\\' && i+1 < len(s):
			b.WriteByte(s[i+1])
			i += 2
		default:
			b.WriteByte(c)
			i++
		}
	}
	return b.String(), "", nil
}

// schedAsk is one scheduler operation through the link.
type schedAsk func(ctx context.Context, req proto.SchedReq) (proto.SchedReply, error)

// schedCmd carries out /schedule. action is the line after the command,
// as typed. edit, when set, is a line for the composer: /schedule edit <id>
// with no text puts the current text there to be changed.
func schedCmd(ctx context.Context, ask schedAsk, action string, now time.Time) (msg, edit string) {
	head, rest := textfmt.CutFields(action, 1)
	verb := ""
	if len(head) == 1 {
		verb = strings.ToLower(head[0])
	}
	idArg := func() (int, string, error) {
		f, r := textfmt.CutFields(rest, 1)
		if len(f) == 0 {
			return 0, "", errors.New("needs an entry id (/schedule lists them)")
		}
		id, err := strconv.Atoi(strings.TrimPrefix(f[0], "#"))
		if err != nil {
			return 0, "", fmt.Errorf("%q is not an entry id", f[0])
		}
		return id, r, nil
	}
	switch verb {
	case "", "list", "ls":
		if strings.TrimSpace(rest) != "" {
			return schedUsage, ""
		}
		rep, err := ask(ctx, proto.SchedReq{Action: "list"})
		if err != nil {
			return "schedule: " + err.Error(), ""
		}
		return schedListing(rep.Entries, now, false), ""
	case "push", "edit", "cancel", "rm":
		id, r, err := idArg()
		if err != nil {
			return "schedule " + verb + ": " + err.Error(), ""
		}
		req := proto.SchedReq{Action: verb, ID: id}
		switch verb {
		case "rm":
			req.Action = "cancel"
		case "push":
			f, _ := textfmt.CutFields(r, 3)
			if len(f) > 0 && strings.HasPrefix(f[0], "+") {
				d, err := time.ParseDuration(f[0][1:])
				if err != nil || d <= 0 {
					return fmt.Sprintf("schedule push: %q is not a duration such as +1h", f[0]), ""
				}
				req.Shift = d
				break
			}
			at, n, err := parseWhen(f, now)
			if err != nil {
				return "schedule push: " + err.Error(), ""
			}
			if n != len(f) {
				return schedUsage, ""
			}
			req.At = at
		case "edit":
			g, rr, ok, err := cutGate(r)
			if err != nil {
				return "schedule edit: " + err.Error(), ""
			}
			if ok {
				req.Gate, r = &g, rr
			}
			if strings.TrimSpace(r) == "" && req.Gate == nil {
				rep, err := ask(ctx, proto.SchedReq{Action: "get", ID: id})
				if err != nil {
					return "schedule edit: " + err.Error(), ""
				}
				return fmt.Sprintf("schedule %d: %s\n(/schedule edit %d <text> replaces it)", id, rep.Entry.Text, id),
					fmt.Sprintf("/schedule edit %d %s", id, rep.Entry.Text)
			}
			req.Text = r
		}
		rep, err := ask(ctx, req)
		if err != nil {
			return "schedule " + verb + ": " + err.Error(), ""
		}
		e := *rep.Entry
		switch req.Action {
		case "cancel":
			return fmt.Sprintf("schedule %d cancelled: %s", e.ID, schedLine(e.Text, 60)), ""
		case "edit":
			var did []string
			if req.Gate != nil {
				if e.Gate == "" {
					did = append(did, "gate cleared")
				} else {
					did = append(did, "gate `"+e.Gate+"`")
				}
			}
			if strings.TrimSpace(req.Text) != "" {
				did = append(did, "text replaced — "+schedLine(e.Text, 60))
			}
			return fmt.Sprintf("schedule %d: %s", e.ID, strings.Join(did, "; ")), ""
		}
		return fmt.Sprintf("schedule %d: now %s", e.ID, whenShown(e, now)), ""
	}
	// /schedule <when> [--to <session>] <text>
	f, _ := textfmt.CutFields(action, 2)
	at, n, err := parseWhen(f, now)
	if err != nil {
		return "schedule: " + err.Error() + "\n" + schedUsage, ""
	}
	_, text := textfmt.CutFields(action, n)
	to := ""
	if t, r := textfmt.CutFields(text, 2); len(t) == 2 && t[0] == "--to" {
		to, text = t[1], r
	}
	if strings.TrimSpace(text) == "" {
		return "schedule: what should it say?\n" + schedUsage, ""
	}
	rep, err := ask(ctx, proto.SchedReq{Action: "add", At: at, To: to, Text: text})
	if err != nil {
		return "schedule: " + err.Error(), ""
	}
	e := *rep.Entry
	where := ""
	if to != "" {
		where = " to " + e.Name
	}
	return fmt.Sprintf("schedule %d%s: %s (/schedule push|edit|cancel %d)", e.ID, where, whenShown(e, now), e.ID), ""
}

// loopCmd carries out /loop: bare lists the loops, stop [id] ends one, and
// anything else starts one — its first run now, then every interval, a
// cron expression's named minutes, or self-paced (no interval) by the
// model with loop_ctl.
func loopCmd(ctx context.Context, ask schedAsk, action string, now time.Time) string {
	f, rest := textfmt.CutFields(action, 1)
	if len(f) == 0 {
		rep, err := ask(ctx, proto.SchedReq{Action: "list"})
		if err != nil {
			return "loop: " + err.Error()
		}
		return schedListing(rep.Entries, now, true)
	}
	// "stop" and "list" are verbs only alone or before an id: "/loop stop
	// the server if it is idle" is a prompt.
	if verb := strings.ToLower(f[0]); verb == "stop" || verb == "list" {
		g, more := textfmt.CutFields(rest, 1)
		_, isID := idOf(g)
		if strings.TrimSpace(more) == "" && (len(g) == 0 || isID) {
			if verb == "list" {
				return loopCmd(ctx, ask, "", now)
			}
			return loopStop(ctx, ask, g, now)
		}
	}
	// `idle [after]` in place of the interval or a cron expression: the
	// loop fires when its session has been out of a turn for after
	// (default 0: as soon as a turn ends) and no child of it is running
	// or waiting.
	idleSet := false
	idleAfter := time.Duration(0)
	text := action
	if w, r, _ := shellWord(action); strings.EqualFold(w, "idle") {
		idleSet, text = true, r
		if f, r2 := textfmt.CutFields(text, 1); len(f) > 0 {
			if d, err := time.ParseDuration(f[0]); err == nil {
				if d < 0 {
					return "loop: an idle trigger waits a duration such as 10m, not a negative one\n" + loopUsage
				}
				idleAfter, text = d, r2
			}
		}
	}
	// `cron "<expr>"` in place of the interval, read next: the
	// expression is five fields, so it is one shell word (shellWord reads
	// it quoted, its spaces and all).
	cronExpr := ""
	if w, r, _ := shellWord(text); w == "cron" {
		expr, r2, cerr := shellWord(r)
		if cerr != nil {
			return "loop: " + cerr.Error() + "\n" + loopUsage
		}
		if _, perr := cron.Parse(expr); perr != nil {
			return "loop: " + perr.Error() + "\n" + loopUsage
		}
		cronExpr, text = expr, r2
	}
	// [interval] and --gate <cmd>, in either order, then the prompt.
	every := proto.SelfPaced
	var gate *string
	for range 2 {
		g, r, ok, err := cutGate(text)
		if err != nil {
			return "loop: " + err.Error()
		}
		if ok && gate == nil {
			gate, text = &g, r
			continue
		}
		f, r := textfmt.CutFields(text, 1)
		if len(f) == 0 || every != proto.SelfPaced {
			break
		}
		d, err := time.ParseDuration(f[0])
		if err != nil {
			break
		}
		if d < time.Minute || d > 24*time.Hour {
			return "loop: an interval is 1m to 24h\n" + loopUsage
		}
		every, text = d, r
	}
	if cronExpr != "" && every != proto.SelfPaced {
		return "loop: an interval or a cron expression, not both\n" + loopUsage
	}
	if idleSet && every != proto.SelfPaced {
		return "loop: an idle trigger or an interval, not both\n" + loopUsage
	}
	if idleSet && cronExpr != "" {
		return "loop: an idle trigger or a cron expression, not both\n" + loopUsage
	}
	// `plan [<step>]` as the action, in place of a prompt: dund delivers the
	// firing to the engine as a LoopFire, and the engine starts ready steps
	// with no model call — plan <step> that step's sub-agent when the step
	// is ready, plan alone every ready agent: sub step up to agents.max.
	// The typed action stays as the loop's text, for the list. Only the
	// whole action is a plan one — "plan", or "plan" and one step id (a step
	// id has no spaces): "plan the next release" stays a prompt.
	plan, planStep := false, ""
	if f := strings.Fields(text); (len(f) == 1 || len(f) == 2) && strings.EqualFold(f[0], "plan") {
		plan = true
		if len(f) == 2 {
			planStep = f[1]
		}
		text = "plan"
		if planStep != "" {
			text = "plan " + planStep
		}
	}
	if strings.TrimSpace(text) == "" {
		return "loop: what should it run?\n" + loopUsage
	}
	if plan && cronExpr == "" && !idleSet && every == proto.SelfPaced {
		// Self-paced waits for the model's dunctl loop next, and a plan
		// firing starts no turn: nothing would ever pace it.
		return "loop: a plan action needs a trigger — an interval, cron \"<expr>\" or idle [after] (a plan firing starts no turn, so nothing would pace it)\n" + loopUsage
	}
	req := proto.SchedReq{Action: "add", At: now, Text: text, Gate: gate, Plan: plan, Step: planStep}
	switch {
	case cronExpr != "":
		req.Cron = cronExpr
	case idleSet:
		req.Idle = &idleAfter
	default:
		req.Every = every
	}
	rep, err := ask(ctx, req)
	if err != nil {
		return "loop: " + err.Error()
	}
	e := rep.Entry
	if plan {
		pace := "every " + textfmt.ShortDur(every) // a plan loop has a trigger (refused above otherwise)
		switch {
		case cronExpr != "":
			pace = fmt.Sprintf("at each minute %q names in the local zone", cronExpr)
		case idleSet:
			pace = "as soon as a turn ends"
			if idleAfter > 0 {
				pace = "once its session has been out of a turn for " + textfmt.ShortDur(idleAfter)
			}
		}
		what := "every ready agent: sub step, up to agents.max"
		if planStep != "" {
			what = "step " + planStep + "'s sub-agent when the step is ready"
		}
		if e.Gate != "" {
			return fmt.Sprintf("loop %d: fires %s; each firing starts %s with no model call; a firing goes only when `%s` exits 0 (/loop stop %d)",
				e.ID, pace, what, e.Gate, e.ID)
		}
		return fmt.Sprintf("loop %d: fires %s; each firing starts %s with no model call (/loop stop %d)",
			e.ID, pace, what, e.ID)
	}
	if cronExpr != "" {
		// dund has computed the first instant from the expression; the
		// wording names it and the rule after it.
		if e.Gate != "" {
			return fmt.Sprintf("loop %d: fires %s, then at each minute %q names in the local zone; a run goes to the model only when `%s` exits 0 (/loop stop %d)",
				e.ID, whenShown(*e, now), cronExpr, e.Gate, e.ID)
		}
		return fmt.Sprintf("loop %d: fires %s, then at each minute %q names in the local zone (/loop stop %d)",
			e.ID, whenShown(*e, now), cronExpr, e.ID)
	}
	if idleSet {
		pace := "as soon as a turn ends"
		if idleAfter > 0 {
			pace = "once its session has been out of a turn for " + textfmt.ShortDur(idleAfter)
		}
		if e.Gate != "" {
			return fmt.Sprintf("loop %d: fires %s; a run goes to the model only when `%s` exits 0 (/loop stop %d)",
				e.ID, pace, e.Gate, e.ID)
		}
		return fmt.Sprintf("loop %d: fires %s (/loop stop %d)", e.ID, pace, e.ID)
	}
	pace := "self-paced: the model sets each next run (dunctl loop next)"
	if every > 0 {
		pace = "every " + textfmt.ShortDur(every)
	}
	if e.Gate != "" {
		return fmt.Sprintf("loop %d: its gate runs now, then %s; a run goes to the model only when `%s` exits 0 (/loop stop %d)",
			e.ID, pace, e.Gate, e.ID)
	}
	return fmt.Sprintf("loop %d: runs now, then %s (/loop stop %d)", e.ID, pace, e.ID)
}

func idOf(f []string) (int, bool) {
	if len(f) != 1 {
		return 0, false
	}
	id, err := strconv.Atoi(strings.TrimPrefix(f[0], "#"))
	return id, err == nil
}

// loopStop ends loop id, or this session's only loop.
func loopStop(ctx context.Context, ask schedAsk, f []string, now time.Time) string {
	id, ok := idOf(f)
	if !ok {
		rep, err := ask(ctx, proto.SchedReq{Action: "list"})
		if err != nil {
			return "loop stop: " + err.Error()
		}
		var mine []proto.SchedEntry
		for _, e := range rep.Entries {
			if e.Loop() && e.Session == rep.Self {
				mine = append(mine, e)
			}
		}
		switch len(mine) {
		case 0:
			return "loop stop: this session has no loop"
		case 1:
			id = mine[0].ID
		default:
			return "loop stop: which one? /loop stop <id>\n" + schedListing(mine, now, true)
		}
	}
	rep, err := ask(ctx, proto.SchedReq{Action: "cancel", ID: id})
	if err != nil {
		return "loop stop: " + err.Error()
	}
	return fmt.Sprintf("loop %d stopped after %d run(s): %s", id, rep.Entry.Iteration, schedLine(rep.Entry.Text, 60))
}

// schedListing is /schedule's (or, loops, /loop's) list.
func schedListing(es []proto.SchedEntry, now time.Time, loops bool) string {
	var lines []string
	for _, e := range es {
		if loops && !e.Loop() {
			continue
		}
		line := fmt.Sprintf("  %d  %s  → %s", e.ID, whenShown(e, now), e.Name)
		if e.Loop() {
			pace := "self-paced"
			if e.Every > 0 {
				pace = "every " + textfmt.ShortDur(e.Every)
			} else if e.Cron != "" {
				pace = "cron \"" + e.Cron + "\""
			} else if e.Idle != nil {
				pace = "idle"
				if *e.Idle > 0 {
					pace += " " + textfmt.ShortDur(*e.Idle)
				}
			}
			line += fmt.Sprintf("  loop, %s, %d run(s)", pace, e.Iteration)
			if e.Gate != "" {
				// GateBy "model" is the value dund records for a gate the
				// model set with loop_ctl; empty or "person" is the
				// person's — a save from before provenance reads as the
				// person's, the safe reading.
				label := "gate: "
				if e.GateBy == "model" {
					label = "gate, set by the model: "
				}
				line += "\n      " + label + schedLine(e.Gate, 60) + gateShown(e, now)
			}
		}
		lines = append(lines, line+"\n      "+schedLine(e.Text, 80))
	}
	if len(lines) == 0 {
		if loops {
			return "no loops — " + loopUsage
		}
		return "nothing scheduled — " + schedUsage
	}
	head := "scheduled (/schedule push|edit|cancel <id>):"
	if loops {
		head = "loops (/loop stop <id>; /schedule push|edit|cancel <id> work on them too):"
	}
	return head + "\n" + strings.Join(lines, "\n")
}

// gateShown is a gated loop's last gate run and the runs it held back:
// " — last 14:02 exit 1: FAIL x; 2 run(s) gated out".
func gateShown(e proto.SchedEntry, now time.Time) string {
	g := e.GateLast
	if g == nil {
		return " — not run yet"
	}
	at := g.At.Local().Format("15:04")
	if y, m, d := g.At.Local().Date(); y != now.Year() || m != now.Month() || d != now.Day() {
		at = g.At.Local().Format("Jan 2 15:04")
	}
	s := fmt.Sprintf(" — last %s exit %d", at, g.Exit)
	if g.TimedOut {
		s = fmt.Sprintf(" — last %s timed out", at)
	}
	if g.First != "" && !g.TimedOut {
		s += ": " + schedLine(g.First, 50)
	}
	if e.Gated > 0 {
		s += fmt.Sprintf("; %d run(s) gated out", e.Gated)
	}
	return s
}

// whenShown is an entry's next time, absolute and relative: "15:00 (in
// 42m)"; a self-paced loop in its turn has none yet, and an idle loop's
// next run is when its session goes idle, at no time of its own.
func whenShown(e proto.SchedEntry, now time.Time) string {
	if e.Idle != nil {
		return "when its session goes idle"
	}
	if e.At.IsZero() {
		return "running; next run when its turn ends (dunctl loop next)"
	}
	abs := e.At.Local().Format("15:04")
	if y, m, d := e.At.Local().Date(); y != now.Year() || m != now.Month() || d != now.Day() {
		abs = e.At.Local().Format("Mon Jan 2 15:04")
	}
	raw := e.At.Sub(now)
	rel := raw.Round(time.Minute)
	switch {
	case raw <= 0:
		return abs + " (due now)"
	case rel <= 0:
		return abs + " (in <1m)"
	}
	return abs + " (in " + textfmt.ShortDur(rel) + ")"
}

// schedLine is s's first line, clipped to n runes.
func schedLine(s string, n int) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

// sched asks dund for one scheduler operation; the reply's loop count is
// this session's, and lists or drops loop_ctl.
func (p *peerLink) sched(ctx context.Context, req proto.SchedReq) (proto.SchedReply, error) {
	rep, err := p.call(ctx, proto.PeerRequest{Op: "sched", Sched: &req})
	if err != nil {
		return proto.SchedReply{}, err
	}
	if rep.Sched == nil {
		return proto.SchedReply{}, errors.New("dund answered without a schedule (an older dund? restart it: /upgrade)")
	}
	return *rep.Sched, nil
}

// LoopList is this session's loops, for `dunctl loop`.
func (p *peerLink) LoopList(ctx context.Context) ([]harness.LoopInfo, error) {
	rep, err := p.sched(ctx, proto.SchedReq{Action: "list"})
	if err != nil {
		return nil, err
	}
	var out []harness.LoopInfo
	for _, e := range rep.Entries {
		if e.Session == rep.Self && e.Loop() {
			out = append(out, harness.LoopInfo{ID: e.ID, Next: e.At, Every: e.Every, Cron: e.Cron, Idle: e.Idle, Runs: e.Iteration, Text: e.Text, Gate: e.Gate, SetBy: e.SetBy})
		}
	}
	return out, nil
}

// LoopCtl is loop_ctl through dund. The reason is the person's to read: it
// goes out as a line in the session, beside the tool call.
func (p *peerLink) LoopCtl(ctx context.Context, nextIn time.Duration, stop bool, reason string) (harness.LoopState, error) {
	rep, err := p.sched(ctx, proto.SchedReq{Action: "loop_ctl", NextIn: nextIn, Stop: stop, Reason: reason})
	if err != nil {
		return harness.LoopState{}, err
	}
	e := rep.Entry
	st := harness.LoopState{ID: e.ID, Next: e.At, Stopped: stop}
	what := fmt.Sprintf("loop %d: next run %s", e.ID, whenShown(*e, time.Now()))
	if stop {
		what = fmt.Sprintf("loop %d stopped by the model", e.ID)
	}
	if r := strings.TrimSpace(reason); r != "" {
		what += " — " + r
	}
	p.em.emit(&proto.Notification{Kind: "schedule", Text: what})
	return st, nil
}

// peerLink is the real production link — cmd/dun/main.go sets it as the
// harness's cfg.Loops — so `dunctl loop gate` and `dunctl loop set` reach
// it: the assertions fail to compile if the methods below go away.
var (
	_ harness.LoopGater  = (*peerLink)(nil)
	_ harness.LoopSetter = (*peerLink)(nil)
)

// LoopGate is loop_ctl carrying a gate: the asking session's own gate on
// its last-fired loop, which dund records against it as the model's (a
// gate the person set stands, and dund refuses the change). The reason is
// the model's to read: it goes out as a line in the session, beside the
// tool call.
func (p *peerLink) LoopGate(ctx context.Context, gate string, reason string) (harness.LoopState, error) {
	rep, err := p.sched(ctx, proto.SchedReq{Action: "loop_ctl", Gate: &gate, Reason: reason})
	if err != nil {
		return harness.LoopState{}, err
	}
	e := rep.Entry
	what := fmt.Sprintf("loop %d: gate set by the model: `%s` — the run goes only when it exits 0", e.ID, schedLine(gate, 60))
	if strings.TrimSpace(gate) == "" {
		what = fmt.Sprintf("loop %d: gate cleared by the model", e.ID)
	}
	if r := strings.TrimSpace(reason); r != "" {
		what += " — " + r
	}
	p.em.emit(&proto.Notification{Kind: "schedule", Text: what})
	return harness.LoopState{ID: e.ID, Next: e.At}, nil
}

// LoopSet is loop_set through dund: a new loop of the asking session's own,
// recorded against it as the model's (SchedEntry.SetBy). It is an add — it
// never replaces a loop the person set, and the person's loops stand against
// the model's stop, next, gate and set. The reason is the model's to read:
// it goes out as a line in the session, beside the tool call.
func (p *peerLink) LoopSet(ctx context.Context, spec harness.LoopSpec, reason string) (harness.LoopState, error) {
	rep, err := p.sched(ctx, proto.SchedReq{Action: "loop_set", Every: spec.Every, Cron: spec.Cron, Idle: spec.Idle,
		Text: spec.Text, Gate: spec.Gate, Plan: spec.Plan, Step: spec.Step, Reason: reason})
	if err != nil {
		return harness.LoopState{}, err
	}
	e := rep.Entry
	what := fmt.Sprintf("loop %d: set by the model: %s", e.ID, schedLine(e.Text, 60))
	if r := strings.TrimSpace(reason); r != "" {
		what += " — " + r
	}
	p.em.emit(&proto.Notification{Kind: "schedule", Text: what})
	return harness.LoopState{ID: e.ID, Next: e.At}, nil
}
