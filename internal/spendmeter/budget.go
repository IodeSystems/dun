package spendmeter

import (
	"fmt"
	"sort"

	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/dun/internal/numfmt"
)

// The per-model spend budget: a limit the user sets per model (/context),
// and the reached state the engine gates on. The meter knows a model's spend
// after every NoteAs (m.models), so the check lives here: it compares what
// the model has spent in the budget's currency against the limit, and cmd/dun
// reads the reached state to stop the run and report the budget as the
// reason (the stop is engine-owned, per the issue's principle).
//
// Currency-aware: the budget names a currency, and only that currency's spend
// counts against it. A model that reported nothing in the budget's currency
// reads as unspent, never as reached — "not reported" stays distinct from
// zero, the meter's rule everywhere. Dollars are one currency here: USD and
// the USD estimate (llm.CurrencyUSDEstimate) both count against a budget in either, the
// way tasksvc's plan budget counts them (usdCost there), so a model whose
// costs arrive as estimates still reaches a budget the session set in USD.

// ModelBudgetState is one model's budget and spend now.
type ModelBudgetState struct {
	Model    string
	Currency string
	Limit    float64
	// Spent is the model's session spend in Currency, seeded from the
	// ledger lines and what this process has spent.
	Spent float64
	// Reached is Spent >= Limit.
	Reached bool
}

// SetModelBudget sets the per-model spend budget: the model's spend in cur
// counts against limit. limit <= 0 (or an empty currency) clears it, so a
// budget removed in /context stops gating. Safe for concurrent use.
func (m *Meter) SetModelBudget(model, cur string, limit float64) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if model == "" || limit <= 0 || cur == "" {
		delete(m.modelBudgets, model)
		if len(m.modelBudgets) == 0 {
			m.modelBudgets = nil
		}
		return
	}
	if m.modelBudgets == nil {
		m.modelBudgets = map[string]modelBudget{}
	}
	m.modelBudgets[model] = modelBudget{currency: cur, limit: limit}
}

// ModelBudgets is the state of every budgeted model, sorted by model name:
// the spend it has in the budget's currency, the limit, and Reached. A model
// whose spend has not been reported in the budget's currency reads unspent.
func (m *Meter) ModelBudgets() []ModelBudgetState {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.budgetStates()
}

// budgetStates is ModelBudgets; the caller holds the lock.
func (m *Meter) budgetStates() []ModelBudgetState {
	if len(m.modelBudgets) == 0 {
		return nil
	}
	out := make([]ModelBudgetState, 0, len(m.modelBudgets))
	for model, b := range m.modelBudgets {
		st := ModelBudgetState{Model: model, Currency: b.currency, Limit: b.limit}
		if by := m.models[model]; by != nil {
			if isUSD(b.currency) {
				st.Spent = by[llm.CurrencyUSD] + by[llm.CurrencyUSDEstimate]
			} else {
				st.Spent = by[b.currency]
			}
		}
		st.Reached = st.Spent+1e-9 >= b.limit
		out = append(out, st)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Model < out[j].Model })
	return out
}

// BudgetReason is a reached budget, in words: the reason a run is stopped
// or a turn refused.
func BudgetReason(st ModelBudgetState) string {
	if st.Model == "" {
		return fmt.Sprintf("this session reached its spend budget: %s of %s (raise it: /budget cost <amount>)",
			numfmt.MoneyOf(st.Spent, st.Currency), numfmt.MoneyOf(st.Limit, st.Currency))
	}
	return fmt.Sprintf("model %s reached its spend budget: %s of %s (raise it: /context config --budget)",
		st.Model, numfmt.MoneyOf(st.Spent, st.Currency), numfmt.MoneyOf(st.Limit, st.Currency))
}

// isUSD is a dollar currency, reported or estimated.
func isUSD(cur string) bool { return cur == llm.CurrencyUSD || cur == llm.CurrencyUSDEstimate }

// SetSessionBudget sets the session's cost budget (internal/budget's
// cost): every model's spend in USD (reported and estimated) counts
// against limit, the session's sub-agents and side calls too. limit <= 0
// clears it. Safe for concurrent use.
func (m *Meter) SetSessionBudget(limit float64) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.sessionBudget = max(limit, 0)
	m.mu.Unlock()
}

// SessionSpendUSD is every model's spend in USD so far (seeded from the
// ledger on a resume), and whether any was reported.
func (m *Meter) SessionSpendUSD() (float64, bool) {
	if m == nil {
		return 0, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.usdLocked()
}

func (m *Meter) usdLocked() (float64, bool) {
	var v float64
	known := false
	for _, by := range m.models {
		for cur, amt := range by {
			if isUSD(cur) {
				v += amt
				known = true
			}
		}
	}
	return v, known
}

// SessionBudget is the session's cost budget and its spend (Model ""), ok
// false with none set. Reached is the spend at or over it; a session
// whose models reported no cost in USD reads unspent.
func (m *Meter) SessionBudget() (ModelBudgetState, bool) {
	if m == nil {
		return ModelBudgetState{}, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.sessionBudget <= 0 {
		return ModelBudgetState{}, false
	}
	spent, _ := m.usdLocked()
	return ModelBudgetState{Currency: llm.CurrencyUSD, Limit: m.sessionBudget, Spent: spent, Reached: spent+1e-9 >= m.sessionBudget}, true
}
