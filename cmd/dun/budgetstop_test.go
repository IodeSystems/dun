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
	// The reason is said once per budget; the run is stopped on every note
	// while the budget stays reached (a turn a missed stop let run).
	gated(usdCost(1))
	if len(reasons) != 1 || len(halted) != 2 {
		t.Fatalf("over the budget: reasons %v halted %v", reasons, halted)
	}
}

// A changed budget re-arms the report: raised past the spend, nothing
// stops; reached again at the new limit, the reason is said again.
func TestBudgetStopRearmsOnANewBudget(t *testing.T) {
	m := spendmeter.NewMeter()
	m.SetModelBudget("big", "USD", 0.5)
	var reasons, halted []string
	gated := gateUsage(m.NoteAs(spendmeter.Source{Provider: "p", Key: "k", Model: "big"}),
		&budgetStop{}, m, "big",
		func(why string) { reasons = append(reasons, why) },
		func(why string) { halted = append(halted, why) })
	gated(usdCost(0.6))
	if len(reasons) != 1 || len(halted) != 1 {
		t.Fatalf("first reach: reasons %v halted %v", reasons, halted)
	}
	m.SetModelBudget("big", "USD", 1)
	gated(usdCost(0.1))
	if len(reasons) != 1 || len(halted) != 1 {
		t.Fatalf("under the raised budget: reasons %v halted %v", reasons, halted)
	}
	gated(usdCost(0.3))
	if len(reasons) != 2 || len(halted) != 2 || !strings.Contains(reasons[1], "$1.00") {
		t.Fatalf("the raised budget reached: reasons %v halted %v", reasons, halted)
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

// The session's cost budget (/budget cost): every model's spend counts;
// reached, the run stops with the session's budget as the reason, said
// once; a new budget re-arms it.
func TestBudgetStopSession(t *testing.T) {
	m := spendmeter.NewMeter()
	m.SetSessionBudget(0.5)
	var reasons, halted []string
	stop := &budgetStop{}
	small := gateUsage(m.NoteAs(spendmeter.Source{Provider: "p", Key: "k", Model: "small"}), stop, m, "small",
		func(why string) { reasons = append(reasons, why) }, func(why string) { halted = append(halted, why) })
	small(usdCost(0.3))
	if len(halted) != 0 {
		t.Fatalf("stopped below: %v", halted)
	}
	small(usdCost(0.3))
	if len(reasons) != 1 || len(halted) != 1 || !strings.Contains(reasons[0], "this session") {
		t.Fatalf("reach: %v %v", reasons, halted)
	}
	small(usdCost(0.1))
	if len(reasons) != 1 || len(halted) != 2 {
		t.Fatalf("over: %v %v", reasons, halted)
	}
	m.SetSessionBudget(2)
	small(usdCost(0.1))
	if len(halted) != 2 {
		t.Fatalf("under the raised budget: %v", halted)
	}
}
