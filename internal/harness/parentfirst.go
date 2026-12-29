package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/iodesystems/dun/internal/ctl"
	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/proto"
)

// Owner first (plansvc parentfirst.go; docs/notes/coordinators-and-asks.md
// increment 4): an agent launched by an agent asks and proposes to its
// launcher, not to the person. Here, the in-process sub-agent's half: it
// tells its parent session (subAgent.notify), which answers with dunctl
// agent tell or forwards it with its own ask. A session-spawned plan
// owner's ask is dund's: it goes to dund as any ask (PlanAskLink.Ask), and
// dund addresses it to the spawner (dund askup.go).

// childTarget is who this sub-agent is to its parent, and the command that
// answers it; ok false for a session that is no sub-agent.
func (h *Harness) childTarget() (who, answer string, ok bool) {
	if !h.isChild() || h.self == nil {
		return "", "", false
	}
	if h.cfg.Step != "" {
		return fmt.Sprintf("step %s: child %d", h.cfg.Step, h.self.num), "dunctl agent tell " + h.cfg.Step, true
	}
	who = fmt.Sprintf("child %d", h.self.num)
	if key, _ := h.self.discussState(); key != "" {
		who = "the discussion of " + key + ", child " + fmt.Sprint(h.self.num)
	}
	return who, fmt.Sprintf("dunctl agent tell --child %d", h.self.num), true
}

// askLauncher is a sub-agent's `dunctl ask`, to its parent; ok false for
// a session that is no sub-agent.
func (h *Harness) askLauncher(p askParams) (string, bool, error) {
	who, answer, ok := h.childTarget()
	if !ok {
		return "", false, nil
	}
	q := strings.TrimSpace(p.Question)
	if q == "" {
		return "", true, errors.New(`a question: dunctl ask "<question>"`)
	}
	h.self.asked()
	h.self.notify(plansvc.ParentAsk(who, p.withOptions(q), answer, plansvc.ChildForward(who, nil)))
	return askedParent + ": the answer arrives as your next message.", true, nil
}

// proposeLauncher is a sub-agent's `dunctl propose`, to its parent; ok
// false for a session that is no sub-agent.
func (h *Harness) proposeLauncher(o plansvc.ProposeOpts) (string, bool, error) {
	who, answer, ok := h.childTarget()
	if !ok {
		return "", false, nil
	}
	if err := o.Check(); err != nil {
		return "", true, err
	}
	h.self.asked()
	h.self.notify(plansvc.ParentPropose(who, o, answer, plansvc.ChildForward(who, &o)))
	return plansvc.ParentProposed("your parent"), true, nil
}

// answerHandler is dunctl answer: this session's answer to, or forward
// of, an ask that waits on it (owner first: StepAsk.To), by its id.
func (h *Harness) answerHandler(srv *ctl.Server) {
	srv.Handle("answer", func(ctx context.Context, c ctl.Caller, raw json.RawMessage) (any, error) {
		ch, _ := c.Ref.(*Harness)
		switch {
		case ch == nil:
			return nil, errors.New("no session for this token")
		case c.Role != ctl.RoleParent || ch.isChild():
			return nil, errors.New("dunctl answer is a session's own: an ask waits on a session, never on a sub-agent")
		}
		var a struct {
			ID      string `json:"id"`
			Choice  string `json:"choice"`
			Approve bool   `json:"approve"`
			Reject  bool   `json:"reject"`
			Note    string `json:"note"`
			Forward string `json:"forward"`
		}
		if err := json.Unmarshal(raw, &a); err != nil {
			return nil, err
		}
		p := proto.PlanAnswer{ID: strings.TrimPrefix(strings.TrimSpace(a.ID), "ask:"), Choice: a.Choice, Note: a.Note, Reject: a.Reject, Forward: a.Forward}
		if a.Approve {
			yes := true
			p.Approve = &yes
		}
		if a.Reject && p.Approve != nil {
			return nil, errors.New("answer: --approve or --reject, not both")
		}
		link, _ := ch.root().cfg.Peers.(PlanAskLink)
		if link == nil {
			return nil, errors.New("answer: this session runs without dund, so no ask waits on it")
		}
		out, err := link.AnswerAsk(ctx, p)
		if err != nil {
			return nil, err
		}
		return text(out), nil
	})
}

// askRecord is this session's asks as dund keeps them, for a close
// (plansvc.CloseRule): the zero record without dund (no asks are kept).
func (h *Harness) askRecord() (proto.AskRecord, error) {
	link, _ := h.root().cfg.Peers.(PlanAskLink)
	if link == nil {
		return proto.AskRecord{}, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), askRecordWait)
	defer cancel()
	return link.AskRecord(ctx)
}

// askRecordWait bounds a close's read of the ask record: dund answers it
// from memory.
const askRecordWait = 30 * time.Second

// withOptions is q with p's options, their details and the recommended
// ones, as the launcher reads them.
func (p askParams) withOptions(q string) string {
	if len(p.Options) == 0 {
		return q
	}
	opts := slices.Clone(p.Options)
	for i, d := range p.details() {
		if i < len(opts) && d != "" {
			opts[i] += " (" + d + ")"
		}
	}
	q += "\nOptions: " + strings.Join(opts, " | ")
	if len(p.Recommended) > 0 {
		q += "\nRecommended: " + strings.Join(p.Recommended, ", ")
	}
	return q
}

// blockOnAsked blocks step on who has its ask, as dund kept it: the
// spawner by name when it went there (owner first), so the step's blocked
// by names it and the plan's row reads "waiting on <name>". An ask for the
// person leaves the step as it was made, blocked by you.
func (r *Harness) blockOnAsked(step string, ask proto.StepAsk) {
	if ask.To == "" {
		return
	}
	if err := r.planEdit(plansvc.BlockOn(step, nameOr(ask.ToName, ask.To))); err != nil {
		r.ServiceNoticeQuiet(fmt.Sprintf("[dun] step %s was not re-blocked on %s, which has its ask (%v): it still reads blocked by you", step, nameOr(ask.ToName, ask.To), err))
		return
	}
	r.settlePlan()
}

// PlanBlockCmd is the control plan-block's action (proto.PlanBlockCtl as
// JSON): dund moved the step's ask (forwarded, or a gone hop passed over),
// and the step is now blocked by whoever has it, as the ask record says
// (c.By when it cannot be read). No open ask on the step: nothing moves.
func (h *Harness) PlanBlockCmd(action string) string {
	var c proto.PlanBlockCtl
	if err := json.Unmarshal([]byte(action), &c); err != nil {
		return "plan-block: the action is not JSON: " + err.Error()
	}
	id := strings.TrimSpace(c.Step)
	if id == "" {
		return "plan-block: a step"
	}
	if rec, err := h.askRecord(); err == nil {
		i := slices.IndexFunc(rec.Open, func(a proto.StepAsk) bool { return a.Step == id })
		if i < 0 {
			return "plan-block: step " + id + " has no open ask"
		}
		c.By = nameOr(rec.Open[i].ToName, nameOr(rec.Open[i].To, proto.PlanOwnerOf))
	}
	r := h.root()
	if err := r.planEdit(plansvc.BlockOn(id, c.By)); err != nil {
		return "plan-block: " + err.Error()
	}
	r.settlePlan()
	return "plan-block: step " + id + " blocked by " + nameOr(strings.TrimSpace(c.By), proto.PlanOwnerOf)
}

// nameOr is name, or id when it has none.
func nameOr(name, id string) string {
	if name != "" {
		return name
	}
	return id
}
