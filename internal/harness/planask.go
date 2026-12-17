package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/iodesystems/agentkit/taskgraph"

	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/proto"
)

// Asks on plan steps (docs/sessions.md "Asks on plan steps"; aw4
// i_1ma0ssd3ea1nmnc05gctdc). `dunctl plan ask <step> "<question>"` is a
// question for the person that does NOT hold the turn, unlike `dunctl ask`:
// the step goes [!] blocked by you, dund keeps the ask (peer op plan_ask,
// keyed by session and step, durable, so the person can answer it while
// the engine sleeps), and the call returns at once. The session goes on
// with its other ready steps. The person answers in a client (the desk's
// Asks); dund then sends the control plan-answer (PlanAnswered: the answer
// recorded in the step's body, the step unblocked) and a message that
// wakes the session.
//
// An ask lives while its step is blocked: closed, dropped, unblocked by the
// model, or the session forgotten, it is gone (dund drops it as it lists).
//
// A sub-agent's is refused: its step is the parent's plan, worked by the
// parent's word, and a child's question goes to its parent (dunctl ask).

// PlanAskLink is a PeerLink that hands an ask to dund (cmd/dun's
// peerLink). A link without it (no dund) has no plan asks.
type PlanAskLink interface {
	AskPerson(ctx context.Context, ask proto.StepAsk) (id string, err error)
}

// PlanAskOpts is one `dunctl plan ask` (plansvc.AskOpts).
type PlanAskOpts = plansvc.AskOpts

// planAskReadyWhen is a blocked-by-you step's ready when while its ask is
// open (plansvc.AskReadyWhen).
const planAskReadyWhen = plansvc.AskReadyWhen

// errPlanAskChild refuses a sub-agent's plan ask (Carl's brief,
// 2026-12-16: allow or refuse, and say which): refused. The plan is the
// parent's, a child changes only its own step's details, and the person's
// answer would wake the parent, not the child. The child asks its parent.
var errPlanAskChild = errors.New("a sub-agent does not ask the person on a plan step: the plan is your parent's, and the answer would go to your parent. " +
	"Ask your parent: dunctl ask \"<question>\" (then end your turn); it answers, or asks the person with dunctl plan ask")

// PlanAsk asks the person, on step o.Step, without holding the turn.
func (h *Harness) PlanAsk(ctx context.Context, o PlanAskOpts) (string, error) {
	if h.isChild() {
		return "", errPlanAskChild
	}
	link, _ := h.cfg.Peers.(PlanAskLink)
	if link == nil {
		return "", errors.New("plan ask needs dund: this session runs without it, so nothing would keep the ask. " +
			"Ask with dunctl ask (it waits for the answer), or block the step: dunctl plan block N --reason \"<question>\" --blocked-by you")
	}
	id := strings.TrimSpace(o.Step)
	q := strings.Join(strings.Fields(o.Question), " ")
	if q == "" {
		return "", errors.New(`a question: dunctl plan ask N "<question>"`)
	}
	ask, err := plansvc.BuildAsk(o, q, h.cfg.Workspace, h.planAskRoots())
	if err != nil {
		return "", err
	}
	cur := h.currentPlan()
	n, err := plansvc.AskStep(cur, id)
	if err != nil {
		return "", err
	}
	if childOwned(n) || h.stepHasChild(id) {
		return "", fmt.Errorf("step %s is a sub-agent's: it asks you with dunctl ask, and you decide or ask the person", id)
	}
	ask.Step, ask.StepTitle, ask.Goal = id, n.Title, cur.Goal
	prev := *n
	if err := h.planAskBlock(id, q); err != nil {
		return "", err
	}
	if _, err := link.AskPerson(ctx, ask); err != nil {
		h.planAskUnblock(prev) // nothing keeps the ask: the step is as it was
		return "", fmt.Errorf("plan ask: dund did not keep the ask, the step is as it was: %w", err)
	}
	return plansvc.AskedText(ask, id) + h.readyLine(), nil
}

// planAskRoots are where an ask's files may be: the session's folder and
// its plan dir. The gateway serves the images from these only.
func (h *Harness) planAskRoots() []string { return plansvc.AskRoots(h.cfg.Workspace, h.planDir()) }

// planAskBlock blocks step id on the person with q, its ready when the
// answer. A step blocked already keeps its status and takes q.
func (h *Harness) planAskBlock(id, q string) error { return h.planEdit(plansvc.AskBlock(id, q)) }

// planAskUnblock puts step prev.ID back as prev was (dund refused the ask).
func (h *Harness) planAskUnblock(prev taskgraph.Node) { _ = h.planEdit(plansvc.AskUnblock(prev)) }

// PlanAnswered is dund's control plan-answer: the person answered the
// ask on c.Step. The answer goes into the step's body as dun's paragraph
// (planfile.AnswerPrefix, append-only as a join's notes are), and a step
// still blocked is unblocked ([ ] todo). The message that tells the model
// follows the control.
func (h *Harness) PlanAnswered(c proto.PlanAnswerCtl) (string, error) {
	id, line := strings.TrimSpace(c.Step), strings.TrimSpace(c.Line)
	if id == "" || line == "" {
		return "", errors.New("plan-answer: a step and the answer")
	}
	unblocked := false
	c.Step, c.Line = id, line
	err := h.root().planEdit(plansvc.AnswerStepCtl(c, &unblocked))
	if err != nil {
		return "", fmt.Errorf("plan-answer: %w", err)
	}
	h.root().settlePlan()
	if unblocked {
		return "plan-answer: step " + id + " answered and unblocked", nil
	}
	return "plan-answer: step " + id + " answered", nil
}

// PlanAnswerCmd is the control plan-answer's action (proto.PlanAnswerCtl as JSON).
func (h *Harness) PlanAnswerCmd(action string) string {
	var c proto.PlanAnswerCtl
	if err := json.Unmarshal([]byte(action), &c); err != nil {
		return "plan-answer: the action is not JSON: " + err.Error()
	}
	out, err := h.PlanAnswered(c)
	if err != nil {
		return err.Error()
	}
	return out
}

// PlanOf is a session's plan read from its sidecar, the archived steps and
// the fold's ask node left out (dund: the Plans list); ok false with none.
func PlanOf(sessionFile string) (taskgraph.Graph, bool) {
	d, ok := plansvc.ReadFile(PlanFile(sessionFile))
	if !ok {
		return taskgraph.Graph{}, false
	}
	g := d.Visible()
	g.Nodes = slices.DeleteFunc(g.Nodes, func(n *taskgraph.Node) bool { return n == nil || proto.IsAskNode(n.Details) })
	return g, true
}
