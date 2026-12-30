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
// i_1ma0ssd3ea1nmnc05gctdc). An ask is written in the plan file: a step
// [!] blocked by: you with ask: (and its options:, doc: or picks:), or a
// proposal (propose.go). Once the save is kept, dund keeps the ask (peer op
// plan_ask, keyed by session and step, durable, so the person can answer
// it while the engine sleeps; planFileAsk). The session goes on with its
// other ready steps. The person answers in a client (the desk's Needs you or the chat);
// dund then sends the control plan-answer (PlanAnswered: the answer
// recorded in the step's body, the step unblocked) and a message that
// wakes the session.
//
// An ask lives while its step is blocked: closed, dropped, unblocked by the
// model, or the session forgotten, it is gone (dund drops it as it lists).
//
// A sub-agent writes none: it edits only its own step's details, and a
// child's question goes to its parent (dunctl ask).

// PlanAskLink is a PeerLink that hands an ask to dund (cmd/dun's
// peerLink). A link without it (no dund) has no plan asks.
type PlanAskLink interface {
	// Ask hands ask to dund, which keeps it and addresses it (owner
	// first): the ask as kept, its To the session it waits on ("" the
	// person).
	Ask(ctx context.Context, ask proto.StepAsk) (proto.StepAsk, error)
	// AnswerAsk is this session's answer to, or forward of, an ask that
	// waits on it (dunctl answer): what dund sent.
	AnswerAsk(ctx context.Context, p proto.PlanAnswer) (string, error)
	// AskRecord is this session's asks as dund keeps them (a close's
	// check, plansvc.CloseRule).
	AskRecord(ctx context.Context) (proto.AskRecord, error)
}

// planAskRoots are where an ask's files may be: the session's folder and
// its plan dir. The gateway serves the images from these only.
func (h *Harness) planAskRoots() []string {
	return plansvc.AskRoots(h.cfg.Workspace, h.planDir(), h.sessionDir())
}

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
	err := h.planEdit(plansvc.AnswerStepCtl(c, &unblocked))
	if err != nil {
		// The answer stands in dund's record; the model hears that its
		// words did not reach the plan file, not only the log.
		h.ServiceNoticeQuiet(fmt.Sprintf("[dun] step %s's answer was not written into your plan (%v): the answer stands; read it in the message that follows.", id, err))
		return "", fmt.Errorf("plan-answer: %w", err)
	}
	h.settlePlan()
	h.askRewriteAnswered(id, line)         // the rewrite of the person's ask: the brief work starts on (completeask.go)
	h.intakeAnswered(c)                    // a meeting's list: approved, its lines start (intake.go)
	h.findingsAnswered(c)                  // an investigation's picks: approved, their fixes start (findings.go)
	h.endDiscussions(id, answeredWords(c)) // its discussion reports and ends (discuss.go)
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
