package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/ctl"
	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/proto"
)

// `dunctl propose` (plansvc propose.go; docs/plan-format.md "Proposals"):
// the approval of artifacts for a use, in one call that does not wait.
// The proposal is a step of its own on the session's plan ($DUN_PLAN, the
// first step of a plan with none; a planned session's too: docs/asks.md
// "The main chat never blocks itself"), [!] blocked by you, which dund keeps
// as an approve ask with the artifacts (PlanAskLink); the call prints
// {"id", "status": "pending"} at once. The answer arrives as a message:
// approved (the step done), rejected (the step dropped), or the person
// opens this chat to discuss it. `dunctl propose --status <id>` asks dund,
// which keeps the person's answer, for the proposal's status: the
// message can be imitated, dund's record cannot be written from here.
//
// A sub-agent's propose, and a plan owner's that a session spawned, go to
// that launcher first (owner first, parentfirst.go): it forwards the
// proposal to the person with its own propose, sends it back, or refuses
// it; it never approves it. A discussion's propose (discuss.go) is
// refused for the item it discusses: it revises it in place (revise.go).

// ProposalLink is a PeerLink that answers for a proposal's status from
// dund's record (cmd/dun's peerLink).
type ProposalLink interface {
	ProposalStatus(ctx context.Context, q proto.ProposalQuery) (proto.ProposalStatus, error)
}

// proposeParams are `dunctl propose`'s params (ctl.Verbs "propose"): the
// artifacts as JSON ([{link, version} | {text, name?, mime?}, …]), or one of
// each kind by its flags; or --status with the proposal's id (and the
// artifacts as they are now, to check they are the ones approved).
type proposeParams struct {
	Artifacts string `json:"artifacts"`
	Link      string `json:"link"`
	Version   string `json:"version"`
	Text      string `json:"text"`
	Name      string `json:"name"`
	Mime      string `json:"mime"`
	Use       string `json:"use"`
	Why       string `json:"why"`
	Status    string `json:"status"`
	TLDR      string `json:"tldr"`
	Risks     string `json:"risks"`
}

// artifacts are p's artifacts: --artifacts' JSON list, then --link and
// --version, then --text (with --name and --mime).
func (p proposeParams) artifacts() ([]proto.Artifact, error) {
	var out []proto.Artifact
	if s := strings.TrimSpace(p.Artifacts); s != "" {
		if err := json.Unmarshal([]byte(s), &out); err != nil {
			return nil, fmt.Errorf("--artifacts is a JSON list of {link, version} or {text, name, mime}: %w", err)
		}
	}
	if strings.TrimSpace(p.Link) != "" || strings.TrimSpace(p.Version) != "" {
		out = append(out, proto.Artifact{Link: strings.TrimSpace(p.Link), Version: strings.TrimSpace(p.Version)})
	}
	if strings.TrimSpace(p.Text) != "" {
		out = append(out, proto.Artifact{Name: strings.TrimSpace(p.Name), Text: p.Text, Mime: strings.TrimSpace(p.Mime)})
	} else if strings.TrimSpace(p.Mime) != "" {
		return nil, errors.New("--mime is the type of --text: give the text too")
	}
	return out, nil
}

// propose keeps proposal o on the root's plan and with dund for the
// person: its id and pending. A launcher's child goes through
// proposeLauncher first.
func (h *Harness) propose(ctx context.Context, o plansvc.ProposeOpts) (proto.Proposed, error) {
	r := h.root()
	if err := o.Check(); err != nil {
		return proto.Proposed{}, err
	}
	link, _ := r.cfg.Peers.(PlanAskLink)
	if link == nil {
		return proto.Proposed{}, errors.New("propose reaches nobody: this session runs without dund, so nothing keeps the proposal for the person")
	}
	var step string
	edit := plansvc.ProposalStep(o, &step)
	if err := r.planEdit(func(g *taskgraph.Graph) error {
		if g.Goal == "" {
			g.Goal = plansvc.ProposalsGoal
		}
		return edit(g)
	}); err != nil {
		return proto.Proposed{}, plansvc.NameDup(err, r.proposalID)
	}
	r.settlePlan()
	cur := r.currentPlan()
	n := cur.Get(step)
	if n == nil {
		return proto.Proposed{}, fmt.Errorf("propose: step %s went before it was kept", step)
	}
	ask, err := plansvc.StepAsk(n, r.cfg.Workspace, r.planAskRoots())
	if err == nil {
		ask.Goal = cur.Goal
		ask, err = link.Ask(ctx, ask)
	}
	if err != nil {
		_ = r.planEdit(func(g *taskgraph.Graph) error {
			return planfile.SetStatus(g, step, taskgraph.Dropped, "the proposal was not kept")
		})
		r.settlePlan()
		return proto.Proposed{}, fmt.Errorf("propose: the proposal was not kept (step %s dropped): %w", step, err)
	}
	r.proposals.Store(step, ask.ID)
	r.blockOnAsked(step, ask)
	return proto.Proposed{ID: ask.ID, Status: proto.ProposalPending, Step: step, To: ask.ToName}, nil
}

// proposalID is the id of the proposal on step, as this engine proposed
// it ("" not known).
func (h *Harness) proposalID(step string) string {
	id, _ := h.root().proposals.Load(step)
	s, _ := id.(string)
	return s
}

// proposalStatus is proposal id's status as dund keeps it (a sub-agent
// asks its root session's).
func (h *Harness) proposalStatus(ctx context.Context, id string, now []proto.Artifact) (proto.ProposalStatus, error) {
	link, _ := h.root().cfg.Peers.(ProposalLink)
	if link == nil {
		return proto.ProposalStatus{}, errors.New("this session runs without dund, so no proposal of it is kept")
	}
	return link.ProposalStatus(ctx, proto.ProposalQuery{ID: strings.TrimSpace(id), Artifacts: now})
}

// proposeHandler is `dunctl propose`.
func (h *Harness) proposeHandler(srv *ctl.Server) {
	srv.Handle("propose", func(ctx context.Context, c ctl.Caller, raw json.RawMessage) (any, error) {
		ch, _ := c.Ref.(*Harness)
		if ch == nil {
			return nil, errors.New("no session for this token")
		}
		var p proposeParams
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, err
		}
		as, err := p.artifacts()
		if err != nil {
			return nil, err
		}
		if id := strings.TrimSpace(p.Status); id != "" {
			st, err := ch.proposalStatus(ctx, id, as)
			if err != nil {
				return nil, err
			}
			b, _ := json.Marshal(map[string]any{"id": st.ID, "status": st.Status, "uncovered": st.Uncovered})
			return text(string(b) + "\n" + plansvc.StatusText(st)), nil
		}
		if ch.isChild() && ch.self != nil {
			if step, _ := ch.self.discussState(); step != "" { // a discussion's revision goes to its parent (discuss.go)
				out, err := ch.reviseToParent(plansvc.ProposeOpts{Artifacts: as, Use: p.Use, Why: p.Why, TLDR: p.TLDR, Risks: p.Risks})
				if err != nil {
					return nil, err
				}
				return text(out), nil
			}
		}
		o := plansvc.ProposeOpts{Artifacts: as, Use: p.Use, Why: p.Why, TLDR: p.TLDR, Risks: p.Risks}
		if out, ok, err := ch.proposeLauncher(o); ok {
			if err != nil {
				return nil, err
			}
			return text(out), nil
		}
		got, err := ch.propose(ctx, o)
		if err != nil {
			return nil, err
		}
		b, _ := json.Marshal(got)
		if got.To != "" { // owner first: dund sent it to the spawner
			return text(string(b) + "\n" + plansvc.ParentProposed(got.To)), nil
		}
		return text(string(b) + "\n" + plansvc.NodeAdded(got.Step, "proposal", proto.StepAsk{}) + " The person approves or rejects it. Before using it, check `dunctl propose --status " + got.ID + "`."), nil
	})
}
