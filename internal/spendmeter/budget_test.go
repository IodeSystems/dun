package spendmeter

import (
	"testing"
	"time"

	"github.com/iodesystems/agentkit/llm"
)

// The reached signal: spend at or over the limit flips Reached, the state
// lists only budgeted models, sorted by name.
func TestModelBudgetReached(t *testing.T) {
	m := NewMeter()
	m.SetModelBudget("big", "USD", 1.0)
	m.SetModelBudget("small", "EUR", 0.05)
	big := m.NoteAs(Source{Provider: "p", Key: "fp", Model: "big"})
	big(costed(0.40, "USD"))
	if states := m.ModelBudgets(); len(states) != 2 || states[0].Model != "big" || states[0].Reached {
		t.Fatalf("states = %+v", states)
	}
	if st := m.ModelBudgets()[0]; !near(st.Spent, 0.40) || st.Currency != "USD" || st.Limit != 1.0 {
		t.Errorf("big = %+v", st)
	}
	big(costed(0.60, "USD")) // 0.40 + 0.60 = 1.00: reached, exactly at it
	states := m.ModelBudgets()
	if !states[0].Reached || !near(states[0].Spent, 1.0) {
		t.Errorf("at the limit = %+v", states[0])
	}
	// A model with no budget is not listed even once it spends.
	m.NoteAs(Source{Provider: "p", Key: "fp", Model: "other"})(costed(9, "USD"))
	if states = m.ModelBudgets(); len(states) != 2 {
		t.Errorf("unbudgeted model listed: %+v", states)
	}
}

// Currency-aware: only the budget's currency counts against it, and a model
// that reported nothing in that currency reads unspent, never reached.
func TestModelBudgetCurrency(t *testing.T) {
	m := NewMeter()
	m.SetModelBudget("big", "USD", 1.0)
	m.NoteAs(Source{Provider: "p", Key: "fp", Model: "big"})(costed(50, "EUR"))
	st := m.ModelBudgets()[0]
	if st.Reached || st.Spent != 0 {
		t.Errorf("EUR spend counted against a USD budget: %+v", st)
	}
	m.NoteAs(Source{Provider: "p", Key: "fp", Model: "big"})(costed(0.7, "USD"))
	if st = m.ModelBudgets()[0]; st.Reached {
		t.Errorf("under the limit reads reached: %+v", st)
	}
	// 0.7 + 0.3 sums to 0.9999999999999999 in float64: drift must not keep
	// a model at its limit reading unreached.
	m.NoteAs(Source{Provider: "p", Key: "fp", Model: "big"})(costed(0.3, "USD"))
	if st = m.ModelBudgets()[0]; !st.Reached {
		t.Errorf("at the limit (float drift) reads unreached: %+v", st)
	}
}

// A budget removed (limit 0) stops gating; seeded spend counts toward it;
// a nil meter and no budgets are no-ops.
func TestModelBudgetClearedAndSeeded(t *testing.T) {
	m := NewMeter()
	m.SetModelBudget("big", "USD", 2)
	m.SetModelBudget("big", "USD", 0)
	if states := m.ModelBudgets(); len(states) != 0 {
		t.Errorf("cleared budget listed: %+v", states)
	}

	// Seeded from the ledger lines, spend that already passed the limit
	// reaches it on the next engine.
	two := NewMeter()
	two.SetModelBudget("big", "USD", 1.5)
	two.Seed([]Entry{{Time: time.Now(), Provider: "p", Key: "fp", Model: "big",
		Cost: 1.0, Currency: "USD", Session: "s1", Turn: 0},
		{Time: time.Now(), Provider: "p", Key: "fp", Model: "big",
			Cost: 0.5, Currency: "USD", Session: "s1", Turn: 0}}, nil)
	st := two.ModelBudgets()[0]
	if !st.Reached || !near(st.Spent, 1.5) {
		t.Errorf("seeded spend = %+v", st)
	}

	var nilMeter *Meter
	nilMeter.SetModelBudget("big", "USD", 1)
	if nilMeter.ModelBudgets() != nil {
		t.Error("nil meter")
	}
}

// The reached state is engine state: it rides the Snapshot, so the /provider
// view reads it without re-deriving spend.
func TestModelBudgetInSnapshot(t *testing.T) {
	m := NewMeter()
	m.SetModelBudget("big", "USD", 0.5)
	m.NoteAs(Source{Provider: "p", Key: "fp", Model: "big"})(costed(0.5, "USD"))
	s := m.Snapshot()
	if len(s.ModelBudgets) != 1 || !s.ModelBudgets[0].Reached || !near(s.ModelBudgets[0].Spent, 0.5) {
		t.Errorf("snapshot budgets = %+v", s.ModelBudgets)
	}
}

// Dollars are one currency for a budget: a model whose costs arrive as
// estimates (llm.CurrencyUSDEstimate) reaches a budget set in USD, and reported and estimated
// dollars add up.
func TestModelBudgetUSDAndEstimate(t *testing.T) {
	m := NewMeter()
	m.SetModelBudget("big", "USD", 1.0)
	big := m.NoteAs(Source{Provider: "p", Key: "fp", Model: "big"})
	big(costed(0.6, llm.CurrencyUSDEstimate))
	big(costed(0.4, llm.CurrencyUSD))
	if st := m.ModelBudgets()[0]; !st.Reached || !near(st.Spent, 1.0) {
		t.Fatalf("USD and USD~ against a USD budget = %+v", st)
	}
}
