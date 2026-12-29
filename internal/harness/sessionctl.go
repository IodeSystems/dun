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
	"github.com/iodesystems/dun/proto"
)

// `dunctl session [show] | parent` and `dunctl sessions` (docs/sessions.md
// "Session info"): what the model can find out about where it runs. Read
// only. Root sessions (dund's, one per conversation) are not sub-agents:
// `dunctl sessions` lists the user's other live roots from dund's peer list
// (the one dun_list showed), only those the user owns; sub-agents are
// `dunctl agent ls`, background jobs `dunctl bash ls`.

// sessionHandlers registers session.show, session.parent and sessions.
func (h *Harness) sessionHandlers(srv *ctl.Server) {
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
	srv.Handle("session.show", handler(func(ctx context.Context, h *Harness) (string, error) { return h.sessionShow(ctx), nil }))
	srv.Handle("session.parent", handler(func(ctx context.Context, h *Harness) (string, error) { return h.sessionParent(ctx) }))
	srv.Handle("sessions", handler(func(ctx context.Context, h *Harness) (string, error) { return h.sessions(ctx, time.Now()) }))
}

// peerRows is dund's list (ok false: no dund, or dund did not answer).
func (h *Harness) peerRows(ctx context.Context) ([]PeerSession, bool) {
	peers := h.root().cfg.Peers
	if peers == nil {
		return nil, false
	}
	rows, err := peers.List(ctx)
	if err != nil {
		return nil, false
	}
	return rows, true
}

// selfRow is this session's row in rows (You).
func selfRow(rows []PeerSession) (PeerSession, bool) {
	for _, r := range rows {
		if r.You {
			return r, true
		}
	}
	return PeerSession{}, false
}

// spawnerOf is r's spawner when it is a session ("" a root; the person's spawn is
// a root too).
func spawnerOf(r PeerSession) string {
	if r.SpawnedBy == proto.PlanOwnerOf {
		return ""
	}
	return r.SpawnedBy
}

// childRows are the rows rows names as id's children (SpawnedBy), in
// rows' order.
func childRows(rows []PeerSession, id string) []PeerSession {
	var out []PeerSession
	for _, r := range rows {
		if id != "" && r.SpawnedBy == id {
			out = append(out, r)
		}
	}
	return out
}

// rowFacts are a row's state, last activity and task, as session show
// and session parent print them.
func rowFacts(row PeerSession) []string {
	state := row.State
	if !row.LastActive.IsZero() {
		state += " · last active " + row.LastActive.Local().Format("Jan 2 15:04")
	}
	out := []string{"state: " + state}
	if row.Task != "" {
		out = append(out, "task: "+row.Task)
	}
	return out
}

// sessionShow is `dunctl session`.
func (h *Harness) sessionShow(ctx context.Context) string {
	rows, ok := h.peerRows(ctx)
	row, _ := selfRow(rows)
	line := "session " + h.SessionID()
	switch up := spawnerOf(row); {
	case h.cfg.StepOf != "":
		line += " · works step " + h.cfg.StepOf
	case up != "":
		line += " · child of " + up + " (dunctl session parent)"
	default:
		line += " · root"
	}
	if row.Name != "" {
		line += " · name " + row.Name
	}
	lines := []string{line}
	if row.ID != "" {
		lines = append(lines, rowFacts(row)...)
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
	lines = append(lines, fmt.Sprintf("profile %s · model %s · effort %s", h.profile(), model, h.Effort()))
	jobs := fmt.Sprintf("background jobs: %d running (dunctl bash ls)", len(h.RunningJobs()))
	if ok {
		// Its children are dund's rows (SpawnedBy): every one, a
		// discussion's and a brief's too.
		jobs += fmt.Sprintf(" · sub-agents: %d (dunctl agent ls)", len(childRows(rows, h.SessionID())))
	}
	lines = append(lines, jobs)
	return strings.Join(lines, "\n")
}

// sessionParent is `dunctl session parent`: the session that spawned
// this one (dund's SpawnedBy), its row, and the step or subject this one
// works.
func (h *Harness) sessionParent(ctx context.Context) (string, error) {
	rows, _ := h.peerRows(ctx)
	me, _ := selfRow(rows)
	up := spawnerOf(me)
	if up == "" {
		return "No parent: this is a root session. dunctl sessions lists the user's other root sessions.", nil
	}
	line := "parent " + up
	var p PeerSession
	for _, r := range rows {
		if r.ID == up {
			p = r
		}
	}
	if p.ID == "" {
		return line + " (dund lists it no more)", nil
	}
	if spawnerOf(p) == "" {
		line += " · root"
	}
	if p.Name != "" {
		line += " · name " + p.Name
	}
	lines := []string{line}
	lines = append(lines, rowFacts(p)...)
	lines = append(lines, "workspace "+p.Workspace)
	switch spawner, key := h.subjectParts(); {
	case h.cfg.StepOf != "":
		lines = append(lines, "you: its child on step "+h.cfg.StepOf)
	case spawner != "":
		lines = append(lines, "you: its child on "+key)
	default:
		lines = append(lines, "you: its child on a brief")
	}
	return strings.Join(lines, "\n"), nil
}

// sessions is `dunctl sessions`: the user's other live root sessions
// (dund's list, the user's own: not shared ones, not listeners).
func (h *Harness) sessions(ctx context.Context, now time.Time) (string, error) {
	peers := h.root().cfg.Peers
	if peers == nil {
		return "", errors.New("no session list: this session runs without dund")
	}
	rows, err := peers.List(ctx)
	if err != nil {
		return "", err
	}
	var lines []string
	for _, r := range rows {
		// Roots only: a spawned session is a child (dunctl agent ls).
		if r.You || r.Shared || spawnerOf(r) != "" || (r.State != "idle" && r.State != "busy") {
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
