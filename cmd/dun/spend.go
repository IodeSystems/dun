package main

import (
	"sync"
	"time"

	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/dun/internal/spendmeter"
	"github.com/iodesystems/dun/proto"
)

// spendProto is the wire shape of a meter snapshot.
func spendProto(s spendmeter.Snapshot, now time.Time) *proto.Spend {
	p := &proto.Spend{
		Currency: s.Currency, Mixed: s.Mixed,
		Calls: s.Calls, CostedCalls: s.CostedCalls,
		Prompt: s.Prompt, Cached: s.Cached, Completion: s.Completion, CacheReported: s.CacheReported,
		LastTurnCalls: s.LastTurnCalls, LastTurnCosted: s.LastTurnCosted,
		KeyUnsupported: s.BudgetUnsupported, KeyError: s.BudgetErr,
		CostBudget: ptr(s.CostBudget), // always sent: 0 says none, absent an older engine
	}
	if s.CostedCalls > 0 {
		p.Session = ptr(s.Session)
		p.SessionHour, p.SessionToday, p.SessionInterval = ptr(s.SessionHour), ptr(s.SessionToday), ptr(s.SessionInterval)
	}
	if !s.IntervalStart.IsZero() {
		p.Interval, p.IntervalOfKey = s.IntervalLen, s.IntervalOfKey
		p.IntervalStart = s.IntervalStart.UTC().Format(time.RFC3339)
	}
	if s.TurnEnded && s.LastTurnCosted > 0 {
		p.LastTurn = ptr(s.LastTurn)
	}
	if b := s.Budget; b.Reported {
		k := &proto.KeyBudget{Spend: b.Spend, Interval: b.Interval, Currency: b.Currency, Source: b.Source}
		if b.HasLimit {
			k.Limit = ptr(b.Limit)
		}
		if b.HasRemaining {
			k.Remaining = ptr(b.Remaining)
		}
		if !b.ResetAt.IsZero() {
			k.ResetAt = b.ResetAt.UTC().Format(time.RFC3339)
		}
		if !s.BudgetAt.IsZero() {
			k.AsOf = s.BudgetAt.UTC().Format(time.RFC3339)
		}
		p.Key = k
	}
	for _, w := range s.Limits.Windows() {
		r := proto.RateLimit{Name: w.Name}
		if w.Window.Limit > 0 {
			r.Limit = ptr(w.Window.Limit)
		}
		if w.Window.HasRemaining {
			r.Remaining = ptr(w.Window.Remaining)
		}
		if !w.Window.ResetAt.IsZero() {
			r.ResetAt = w.Window.ResetAt.UTC().Format(time.RFC3339)
		}
		p.Limits = append(p.Limits, r)
	}
	if !s.LimitsAt.IsZero() {
		p.LimitsAt = s.LimitsAt.UTC().Format(time.RFC3339)
	}
	if len(s.Models) > 0 {
		p.ModelSpend = s.Models
	}
	for _, b := range s.ModelBudgets {
		p.ModelBudgets = append(p.ModelBudgets, proto.ModelBudgetState{Model: b.Model, Currency: b.Currency, Limit: b.Limit, Spent: b.Spent, Reached: b.Reached})
	}
	if s.LedgerOn {
		l := s.Ledger
		p.Ledger = &proto.SpendLedger{Hour: l.Hour, Today: l.Today, Week: l.Week, Month: l.Month, Year: l.Year,
			Total: l.Total, Interval: l.Interval, ByModel: l.ByModel, Last24h: l.Last24h, Entries: l.Entries}
	}
	return p
}

func ptr[T any](v T) *T { return &v }

// The per-model budget stop: the meter owns the reached state
// (spendmeter/budget.go, set from /context config); this is the run's half
// of it. After every usage note the model's state is read, and while the
// model is at or over its budget the run is stopped, the budget the reason
// — the way the turn budget's marks do (budgetHooks in main.go,
// turnclock.go). The stop is engine-owned: an explicit event on the run,
// never something a client infers from the spend events.
//
// A stop here can miss: no turn is running (a side call between turns), or
// the crossing cost is the turn's last round and the turn ends cleanly. The
// harness refuses the next turn while the budget stays reached
// (budgetRefusal, harness/window.go), so a missed stop costs at most that
// round, and never a later turn.
type budgetStop struct {
	mu       sync.Mutex
	reported map[string]float64 // model → the limit its reaching was reported at
}

// reached is the model's budget state while it is reached; first is true
// once per budget: the reason is said once, and again only after the
// budget changes (/context config --budget re-arms it).
func (b *budgetStop) reached(m *spendmeter.Meter, model string) (st spendmeter.ModelBudgetState, ok, first bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.reported == nil {
		b.reported = map[string]float64{}
	}
	// The session's cost budget (Model ""; harness sessionbudget.go): every
	// model's spend counts.
	if st, ok := m.SessionBudget(); ok && st.Reached {
		at, said := b.reported[""]
		b.reported[""] = st.Limit
		return st, true, !said || at != st.Limit
	}
	for _, st := range m.ModelBudgets() {
		if st.Model != model || !st.Reached {
			continue
		}
		if b.reported == nil {
			b.reported = map[string]float64{}
		}
		at, said := b.reported[model]
		b.reported[model] = st.Limit
		return st, true, !said || at != st.Limit
	}
	return spendmeter.ModelBudgetState{}, false, false
}

// gateUsage wraps a usage note with the budget check: the note first (the
// spend counts), then the stop. report says the budget as the reason, once
// per budget; halt stops the run, on every note while the budget is
// reached (a turn still running after a missed stop is stopped by the
// next).
func gateUsage(note func(llm.Usage), stop *budgetStop, m *spendmeter.Meter, model string, report, halt func(string)) func(llm.Usage) {
	return func(u llm.Usage) {
		note(u)
		st, ok, first := stop.reached(m, model)
		if !ok {
			return
		}
		why := spendmeter.BudgetReason(st)
		if first {
			report(why)
		}
		halt(why)
	}
}
