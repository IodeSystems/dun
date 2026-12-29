package harness

import (
	"context"
	"testing"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/llm"
)

// costRunner answers every round with one reply whose usage carries cost.
type costRunner struct{ cost llm.Cost }

func (r costRunner) ChatStream(_ context.Context, _ []llm.Message, _ []llm.ToolDef, _ *llm.ChatOpts) (<-chan llm.StreamChunk, error) {
	out := make(chan llm.StreamChunk, 2)
	out <- llm.StreamChunk{Content: "ok"}
	out <- llm.StreamChunk{Done: true, Usage: &llm.Usage{PromptTokens: 10, CompletionTokens: 2, Cost: r.cost}}
	close(out)
	return out, nil
}

// A step's run records what it ran on and the cost the gateway reported:
// the child's engine counts it (stepTrack, StepRun), its report carries it,
// and the parent's result and per-model totals read it. A gateway that
// reports none leaves the cost unknown, not $0.
func Test_StepRunCost(t *testing.T) {
	parallel(t)
	for _, tc := range []struct {
		name  string
		cost  llm.Cost
		known bool
		want  float64
	}{
		{"reported", llm.Cost{Amount: 0.0123, Currency: llm.CurrencyUSD, Reported: true}, true, 0.0123},
		{"estimate", llm.Cost{Amount: 0.5, Currency: llm.CurrencyUSDEstimate, Reported: true}, true, 0.5},
		{"unreported", llm.Cost{}, false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// The child: --step-of makes its stepTrack; one round's usage and cost.
			kid, _ := harness(t, func(c *Config) { c.StepOf = "20261228-100000#1"; c.NoPlanAdvance = true })
			if kid.stepTrack == nil {
				t.Fatal("--step-of made no stepTrack")
			}
			kid.stepTrack.noteUsage(agent.TokenUsage{Processed: 10, Generated: 2})
			kid.stepTrack.noteCost(llm.Usage{PromptTokens: 10, CompletionTokens: 2, Cost: tc.cost})
			run := kid.StepRun()
			if run.Rounds != 1 || run.TokensIn != 10 || run.TokensOut != 2 || tc.known != (run.Cost != nil) {
				t.Fatalf("the child's run: %+v", run)
			}
			// The parent: the report's run is the step's.
			h, _, _ := stepHarness(t, func(c *Config) {
				c.Endpoint.Model, c.Provider = "big-model", "gw"
				c.NoPlanAdvance = true
			})
			if _, err := h.PlanImport("# Plan: x\n\n## 1 [ ] a\nagent: sub\ndone when: y\n", "", false); err != nil {
				t.Fatal(err)
			}
			if _, msg := ctlCall(t, h, h.control.token, "agent.run", map[string]any{"step": "1"}); msg != "" {
				t.Fatal(msg)
			}
			reportStep(t, h, "1", "ok", run)
			res := h.PlanResult("command")
			r := res.Steps[0].Runs[0]
			if r.Model != "big-model" || r.Provider != "gw" {
				t.Errorf("run on: %q %q", r.Model, r.Provider)
			}
			if tc.known != (r.Cost != nil) || (tc.known && (*r.Cost != tc.want || r.CostCurrency != tc.cost.Currency)) {
				t.Errorf("run cost: %v %q", r.Cost, r.CostCurrency)
			}
			if tc.known != (res.Totals.Cost != nil) || (!tc.known && res.Totals.CostUnknown != 1) {
				t.Errorf("totals: %+v", res.Totals)
			}
			if bm := res.Totals.ByModel; len(bm) != 1 || bm[0].Model != "gw/big-model" || bm[0].Runs != 1 || bm[0].Tokens.In == 0 {
				t.Errorf("by model: %+v", bm)
			}
		})
	}
}
