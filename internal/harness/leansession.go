package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/iodesystems/dun/internal/ctl"
	"github.com/iodesystems/dun/internal/leanplan"
	"github.com/iodesystems/dun/internal/textfmt"
)

// `dunctl session [show] | parent` and `dunctl sessions` (docs/lean.md
// "Session info"): what the model can find out about where it runs. Read
// only. Root sessions (dund's, one per conversation) are not sub-agents:
// `dunctl sessions` lists the user's other live roots from dund's peer list
// (the one dun_list showed), only those the user owns; sub-agents are
// `dunctl agent ls`, background jobs `dunctl bash ls`.

// leanSessionHandlers registers session.show, session.parent and sessions.
func (h *Harness) leanSessionHandlers(srv *ctl.Server) {
	handler := func(f func(ctx context.Context, h *Harness) (string, error)) ctl.Handler {
		return func(ctx context.Context, c ctl.Caller, _ json.RawMessage) (any, error) {
			ch, _ := c.Ref.(*Harness)
			if ch == nil {
				return nil, errors.New("no session for this token")
			}
			out, err := f(ctx, ch)
			if err != nil {
				return nil, err
			}
			return text(out), nil
		}
	}
	srv.Handle("session.show", handler(func(ctx context.Context, h *Harness) (string, error) { return h.leanSessionShow(ctx), nil }))
	srv.Handle("session.parent", handler(func(ctx context.Context, h *Harness) (string, error) { return h.leanSessionParent(ctx) }))
	srv.Handle("sessions", handler(func(ctx context.Context, h *Harness) (string, error) { return h.leanSessions(ctx, time.Now()) }))
}

// leanRootRow is the root session's row in dund's list (ok false: no dund,
// or dund did not answer).
func (h *Harness) leanRootRow(ctx context.Context) (PeerSession, bool) {
	peers := h.leanRoot().cfg.Peers
	if peers == nil {
		return PeerSession{}, false
	}
	rows, err := peers.List(ctx)
	if err != nil {
		return PeerSession{}, false
	}
	for _, r := range rows {
		if r.You {
			return r, true
		}
	}
	return PeerSession{}, false
}

// leanSelfAgent is the record of the sub-agent h is, in its parent; nil for
// a root.
func (h *Harness) leanSelfAgent() *subAgent {
	if h.parent == nil {
		return nil
	}
	for _, sa := range h.parent.agentList() {
		sa.mu.Lock()
		me := sa.h == h
		sa.mu.Unlock()
		if me {
			return sa
		}
	}
	return nil
}

// leanStepLine is "step 3 [>] Fix the parser", "" for no step.
func (h *Harness) leanStepLine(step string) string {
	if step == "" {
		return ""
	}
	if n := h.leanRoot().leanPlanNow().Get(step); n != nil {
		return fmt.Sprintf("step %s [%s] %s", step, leanplan.Box(n.Status), n.Title)
	}
	return "step " + step
}

// leanSessionShow is `dunctl session`.
func (h *Harness) leanSessionShow(ctx context.Context) string {
	var lines []string
	if sa := h.leanSelfAgent(); sa != nil {
		sa.mu.Lock()
		step := sa.leanStep
		sa.mu.Unlock()
		line := fmt.Sprintf("session %s · sub-agent %d of %s", h.SessionID(), sa.num, h.parent.SessionID())
		if s := h.leanStepLine(step); s != "" {
			line += " · works " + s
		}
		lines = append(lines, line+" (dunctl session parent)")
	} else {
		line := "session " + h.SessionID() + " · root"
		row, ok := h.leanRootRow(ctx)
		if ok {
			line += " · name " + row.Name
		}
		lines = append(lines, line)
		if ok {
			state := row.State
			if !row.LastActive.IsZero() {
				state += " · last active " + row.LastActive.Local().Format("Jan 2 15:04")
			}
			lines = append(lines, "state: "+state)
			if row.Task != "" {
				lines = append(lines, "task: "+row.Task)
			}
		}
	}
	ws := "workspace " + h.cfg.Workspace
	if g := h.gitInfo(); g != nil && g.Branch != "" {
		ws += " · branch " + g.Branch
		if g.Worktree != "" {
			ws += " (worktree " + g.Worktree + ")"
		}
	}
	lines = append(lines, ws)
	model := h.cfg.Endpoint.Model
	if model == "" {
		model = "(default)"
	}
	lines = append(lines, fmt.Sprintf("profile %s · model %s · effort %s", ProfileName(h.cfg.Lean), model, h.Effort()))
	jobs := fmt.Sprintf("background jobs: %d running (dunctl bash ls)", len(h.RunningJobs()))
	if !h.isChild() {
		n := 0
		for _, sa := range h.agentList() {
			sa.mu.Lock()
			if sa.leanStep != "" {
				n++
			}
			sa.mu.Unlock()
		}
		jobs += fmt.Sprintf(" · sub-agents: %d (dunctl agent ls)", n)
	}
	lines = append(lines, jobs)
	return strings.Join(lines, "\n")
}

// leanSessionParent is `dunctl session parent`: for a sub-agent, the
// session that started it (one level: the root) and the step it works.
func (h *Harness) leanSessionParent(ctx context.Context) (string, error) {
	sa := h.leanSelfAgent()
	if sa == nil {
		return "No parent: this is a root session. dunctl sessions lists the user's other root sessions.", nil
	}
	p := h.parent
	line := "parent " + p.SessionID()
	if p.parent == nil {
		line += " · root"
	}
	var lines []string
	if row, ok := h.leanRootRow(ctx); ok && p.parent == nil {
		line += " · name " + row.Name + " · " + row.State
		if !row.LastActive.IsZero() {
			line += " · last active " + row.LastActive.Local().Format("Jan 2 15:04")
		}
		lines = append(lines, line)
		if row.Task != "" {
			lines = append(lines, "task: "+row.Task)
		}
	} else {
		lines = append(lines, line)
	}
	lines = append(lines, "workspace "+p.cfg.Workspace)
	sa.mu.Lock()
	step := sa.leanStep
	sa.mu.Unlock()
	if s := h.leanStepLine(step); s != "" {
		lines = append(lines, fmt.Sprintf("you: sub-agent %d, working %s", sa.num, s))
	} else {
		lines = append(lines, fmt.Sprintf("you: sub-agent %d, on no plan step", sa.num))
	}
	return strings.Join(lines, "\n"), nil
}

// leanSessions is `dunctl sessions`: the user's other live root sessions
// (dund's list, the user's own: not shared ones, not listeners).
func (h *Harness) leanSessions(ctx context.Context, now time.Time) (string, error) {
	peers := h.leanRoot().cfg.Peers
	if peers == nil {
		return "", errors.New("no session list: this session runs without dund")
	}
	rows, err := peers.List(ctx)
	if err != nil {
		return "", err
	}
	var lines []string
	for _, r := range rows {
		if r.You || r.Shared || (r.State != "idle" && r.State != "busy") {
			continue
		}
		line := fmt.Sprintf("%s · %s · %s", r.Name, r.ID, r.State)
		switch ago := now.Sub(r.LastActive).Round(time.Minute); {
		case r.LastActive.IsZero():
		case ago < time.Minute:
			line += " · active now"
		default:
			line += " · active " + textfmt.ShortDur(ago) + " ago"
		}
		line += " · " + r.Workspace
		if r.Worktree != "" {
			line += " (wt " + r.Branch + ")"
		}
		if r.Task != "" {
			line += " · " + r.Task
		}
		lines = append(lines, line)
	}
	if len(lines) == 0 {
		return "No other live root sessions.", nil
	}
	return strings.Join(lines, "\n"), nil
}
