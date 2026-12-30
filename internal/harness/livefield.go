package harness

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/proto"
)

// The person's edit of a watch's or a render's command written inline in
// the plan (docs/sessions.md "Watches and artifacts"): dund runs a dun
// session's watches and artifacts (plansvc.Live) and sends the edit as the
// control plan-field; the engine makes it in its plan, a step's field or
// the plan's own line in its notes (planfile.SetLivingField). dund tells
// the model.

// PlanField is the control plan-field.
func (h *Harness) PlanField(c proto.PlanFieldCtl) (string, error) {
	if strings.TrimSpace(c.Key) == "" || strings.TrimSpace(c.Field) == "" {
		return "", errors.New("plan-field: an item and a field")
	}
	r := h
	err := r.planEdit(func(g *taskgraph.Graph) error {
		// planEdit holds control.mu: the notes are read and set under it.
		pre, err := planfile.SetLivingField(g, r.control.preamble, c.Key, c.Field, c.Value)
		if err != nil {
			return err
		}
		r.setPreamble(pre)
		return nil
	})
	if err != nil {
		return "", errors.New("plan-field: " + err.Error())
	}
	r.settlePlan()
	return "plan-field: " + c.Key + "'s " + c.Field + " is " + c.Value, nil
}

// PlanFieldCmd is the control plan-field's action (proto.PlanFieldCtl as
// JSON).
func (h *Harness) PlanFieldCmd(action string) string {
	var c proto.PlanFieldCtl
	if err := json.Unmarshal([]byte(action), &c); err != nil {
		return "plan-field: the action is not JSON: " + err.Error()
	}
	out, err := h.PlanField(c)
	if err != nil {
		return err.Error()
	}
	return out
}

// PreambleOf is the plan's notes of the session in sessionFile ("" none):
// dund reads the plan's own watches and artifacts there.
func PreambleOf(sessionFile string) string {
	b, err := os.ReadFile(filepath.Join(strings.TrimSuffix(sessionFile, ".jsonl")+".plan", "preamble.md"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// PlanDeadlineCmd is the control plan-deadline's action
// (proto.PlanDeadlineCtl as JSON): a step's deadline passed with on
// deadline: alternate, or the person chose its fallback (docs/notes/
// watch-and-deadline.md). The step drops, its fallback opens, and the
// steps that needed it need the fallback (plansvc.SwitchToFallback); the
// plan event that follows runs the queue as any edit does. The answer is
// ok or refused with the reason (proto.PlanDeadlineOK, PlanDeadlineRefused):
// dund escalates a refusal.
func (h *Harness) PlanDeadlineCmd(action string) string {
	var c proto.PlanDeadlineCtl
	if err := json.Unmarshal([]byte(action), &c); err != nil {
		return proto.PlanDeadlineRefused + "the action is not JSON: " + err.Error()
	}
	step, fb := strings.TrimSpace(c.Step), strings.TrimSpace(c.Fallback)
	if step == "" || fb == "" {
		return proto.PlanDeadlineRefused + "a step and its fallback"
	}
	r := h
	if err := r.planEdit(plansvc.SwitchToFallback(step, fb)); err != nil {
		return proto.PlanDeadlineRefused + err.Error()
	}
	r.settlePlan()
	return proto.PlanDeadlineOK + "step " + step + " dropped at its deadline; step " + fb + " opened"
}
