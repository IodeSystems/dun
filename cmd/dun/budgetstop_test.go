package main

import (
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/dun/internal/spendmeter"
)

func usdCost(amount float64) llm.Usage {
	return llm.Usage{Cost: llm.Cost{Amount: amount, Currency: "USD", Reported: true}}
}

// The budget stop: spend that reaches the model's per-model budget (set in
// /context config) stops the run once, and the budget is the reason
// reported.
func TestBudgetStop(t *testing.T) {
	m := spendmeter.NewMeter()
	m.SetModelBudget("big", "USD", 0.5)
	var reasons, halted []string
	gated := gateUsage(m.NoteAs(spendmeter.Source{Provider: "p", Key: "k", Model: "big"}),
		&budgetStop{}, m, "big",
		func(why string) { reasons = append(reasons, why) },
		func(why string) { halted = append(halted, why) })
	gated(usdCost(0.3))
	if len(halted) != 0 || len(reasons) != 0 {
		t.Fatalf("stopped below the budget: %v %v", reasons, halted)
	}
	gated(usdCost(0.2))
	if len(halted) != 1 || len(reasons) != 1 || reasons[0] != halted[0] {
		t.Fatalf("stop: reasons %v halted %v", reasons, halted)
	}
	for _, want := range []string{"big", "$0.50"} {
		if !strings.Contains(halted[0], want) {
			t.Errorf("reason %q does not say %q", halted[0], want)
		}
	}
	// Once per model: later spend on the same model does not stop again.
	gated(usdCost(1))
	if len(halted) != 1 {
		t.Fatalf("stopped again: %v", halted)
	}
}

// A model without a budget never stops the run, whatever it spends.
func TestBudgetStopUnbudgeted(t *testing.T) {
	m := spendmeter.NewMeter()
	m.SetModelBudget("big", "USD", 0.1)
	var halted []string
	gated := gateUsage(m.NoteAs(spendmeter.Source{Provider: "p", Key: "k", Model: "small"}),
		&budgetStop{}, m, "small",
		func(string) {}, func(why string) { halted = append(halted, why) })
	gated(usdCost(5))
	if len(halted) != 0 {
		t.Fatalf("unbudgeted model stopped: %v", halted)
	}
}
