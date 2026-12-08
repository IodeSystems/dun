package harness

import (
	"context"
	"strings"
	"testing"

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
// in the result, the result's per-model totals and `dunctl agent ls`. A
// gateway that reports none leaves the cost unknown, not $0.
func TestLean_StepRunCost(t *testing.T) {
	parallel(t)
	for _, tc := range []struct {
		name  string
		cost  llm.Cost
		line  string
		known bool
		want  float64
	}{
		{"reported", llm.Cost{Amount: 0.0123, Currency: llm.CurrencyUSD, Reported: true}, "$0.0123", true, 0.0123},
		{"estimate", llm.Cost{Amount: 0.5, Currency: llm.CurrencyUSDEstimate, Reported: true}, "~$0.5000", true, 0.5},
		{"unreported", llm.Cost{}, "cost unknown", false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, _ := leanHarness(t, func(c *Config) {
				c.Client = costRunner{tc.cost}
				c.Endpoint.Model, c.Provider = "big-model", "gw"
				c.NoPlanAdvance = true
			})
			if _, err := h.LeanPlanImport("# Plan: x\n\n## 1 [ ] a\nagent: sub\ndone when: y\n", "", false); err != nil {
				t.Fatal(err)
			}
			if _, msg := ctlCall(t, h, h.lean.token, "agent.run", map[string]any{"step": "1"}); msg != "" {
				t.Fatal(msg)
			}
			waitUntil(t, "the child's run", func() bool {
				res := h.LeanPlanResult("command")
				return len(res.Steps) == 1 && len(res.Steps[0].Runs) == 1 && res.Steps[0].Runs[0].Rounds > 0 && h.LeanChildrenRunning() == 0
			})
			res := h.LeanPlanResult("command")
			run := res.Steps[0].Runs[0]
			if run.Model != "big-model" || run.Provider != "gw" {
				t.Errorf("run on: %q %q", run.Model, run.Provider)
			}
			if tc.known != (run.Cost != nil) || (tc.known && (*run.Cost != tc.want || run.CostCurrency != tc.cost.Currency)) {
				t.Errorf("run cost: %v %q", run.Cost, run.CostCurrency)
			}
			if tc.known != (res.Totals.Cost != nil) || (!tc.known && res.Totals.CostUnknown != 1) {
				t.Errorf("totals: %+v", res.Totals)
			}
			if bm := res.Totals.ByModel; len(bm) != 1 || bm[0].Model != "gw/big-model" || bm[0].Runs != 1 || bm[0].Tokens.In == 0 {
				t.Errorf("by model: %+v", bm)
			}
			out, _ := ctlCall(t, h, h.lean.token, "agent.ls", nil)
			if !strings.Contains(out, " · big-model (gw) · "+tc.line+" · ") {
				t.Errorf("agent ls: %q", out)
			}
		})
	}
}
