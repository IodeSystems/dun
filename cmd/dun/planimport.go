package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/proto"
)

// planTask is the task of `dun -p --plan <file>` with none given.
const planTask = "Carry out this session's plan ($DUN_PLAN, dunctl plan show): every step, then verify the goal."

// importStartPlan is --plan: the file becomes the session's plan before
// the first turn (docs/plan-format.md).
func importStartPlan(h *harness.Harness, path string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("--plan: %w", err)
	}
	out, err := h.PlanImport(string(b), path, false)
	if err != nil {
		return fmt.Errorf("--plan %s: %w", path, err)
	}
	fmt.Fprintln(os.Stderr, "dun: "+out)
	return nil
}

// planImportCmd is the control command plan-import (a dund client's hand-off
// to a running session; POST /api/v1/sessions/{id}/control with target
// plan-import): action is {"text": "<plan>", "path": "<file>", "replace":
// bool}, or a path of a file the engine reads.
func planImportCmd(h *harness.Harness, action string) string {
	var p struct {
		Text    string `json:"text"`
		Path    string `json:"path"`
		Replace bool   `json:"replace"`
	}
	action = strings.TrimSpace(action)
	if strings.HasPrefix(action, "{") {
		if err := json.Unmarshal([]byte(action), &p); err != nil {
			return "plan-import: the action is not JSON: " + err.Error()
		}
	} else {
		p.Path = action
	}
	if p.Text == "" && p.Path != "" {
		b, err := os.ReadFile(p.Path)
		if err != nil {
			return "plan-import: " + err.Error()
		}
		p.Text = string(b)
	}
	out, err := h.PlanImport(p.Text, p.Path, p.Replace)
	if err != nil {
		return err.Error()
	}
	return out
}

// planStepEvent is a plan_step event for a harness note.
func planStepEvent(n harness.PlanStepNote) *proto.PlanStep {
	return &proto.PlanStep{Kind: n.Kind, Step: n.Step, ChildSession: n.Session, Attempt: n.Attempt, Context: n.Context,
		Isolation: n.Isolation, Conduct: n.Conduct, Model: n.Who.Model, Provider: n.Who.Provider, Tier: n.Who.Tier, Effort: n.Who.Effort,
		Cost: n.Cost.Amount, CostCurrency: n.Cost.Currency, CostRounds: n.Cost.Rounds, TokensIn: n.Tokens.In, TokensCached: n.Tokens.Cached,
		TokensOut: n.Tokens.Out, Rounds: n.Rounds, Reads: n.Reads, Rereads: n.Rereads, Command: n.Command,
		Exit: n.Exit, Output: n.Output, OK: n.OK, Problems: n.Problems, FilesChanged: n.FilesChanged,
		Deviations: n.Deviations, Reason: n.Reason}
}
