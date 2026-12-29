package harness

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/dun/internal/budget"
	"github.com/iodesystems/dun/internal/spendmeter"
)

// /budget sets the three, kept beside the session: a new harness on the
// file has the same turns, cost and deadline; off clears them.
func TestSessionBudget_SetShowKeep(t *testing.T) {
	testHome(t)
	t.Cleanup(func() { applyContextConfig(ContextConfig{}) })
	file := t.TempDir() + "/s.jsonl"
	now := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	m := spendmeter.NewMeter()
	h := &Harness{cfg: Config{SessionFile: file, Spend: m, DeadlineNow: clock}}
	out, err := h.BudgetCmd("turns 5 time 30m cost $1")
	if err != nil {
		t.Fatal(err)
	}
	if got := h.Budget(); got != (budget.Limits{Turns: 5, Wall: 30 * time.Minute, Cost: 1}) {
		t.Fatalf("budget %+v", got)
	}
	if !strings.Contains(out, "turns 0 of 5") || !strings.Contains(out, "time 0s of 30m") || !strings.Contains(out, "cost unknown (no cost reported) of $1") {
		t.Errorf("status %q", out)
	}
	if st, ok := m.SessionBudget(); !ok || st.Limit != 1 {
		t.Errorf("meter %+v %v", st, ok)
	}
	// The run's cap is the budget's turns when /until names none.
	if c := h.untilCapOf([]UntilCond{{Kind: UntilPlan}}); c != 5 {
		t.Errorf("cap %d", c)
	}
	now = now.Add(10 * time.Minute)
	again := &Harness{cfg: Config{SessionFile: file, Spend: spendmeter.NewMeter(), DeadlineNow: clock}}
	again.budgetLoad()
	again.applyCostBudget()
	if got := again.Budget(); got != (budget.Limits{Turns: 5, Wall: 30 * time.Minute, Cost: 1}) {
		t.Fatalf("resumed budget %+v", got)
	}
	if l := again.deadlineLeft(); l != 20*time.Minute {
		t.Errorf("resumed deadline: %v left", l)
	}
	if _, err := again.BudgetCmd("off"); err != nil {
		t.Fatal(err)
	}
	if got := again.Budget(); !got.None() {
		t.Errorf("off: %+v", got)
	}
	if _, err := again.BudgetCmd("speed 3"); err == nil {
		t.Error("a word no budget has")
	}
	_ = os.Remove(budgetFile(file))
}

// /until's turns and the budget's turns are one limit: /budget turns
// changes an /until's own; /budget turns off drops it.
func TestSessionBudget_UntilTurnsAreTheBudgets(t *testing.T) {
	testHome(t)
	h := &Harness{cfg: Config{SessionFile: t.TempDir() + "/s.jsonl"}}
	if _, err := h.UntilCmd("plan turns 9"); err != nil {
		t.Fatal(err)
	}
	if h.Budget().Turns != 9 {
		t.Fatalf("turns %d", h.Budget().Turns)
	}
	if _, err := h.BudgetCmd("turns 12"); err != nil {
		t.Fatal(err)
	}
	if c := untilHas(h.Until().Conds, UntilTurns); c == nil || c.N != 12 || h.Until().Cap != 12 {
		t.Fatalf("until %+v", h.Until())
	}
	if _, err := h.BudgetCmd("turns off"); err != nil {
		t.Fatal(err)
	}
	if untilHas(h.Until().Conds, UntilTurns) != nil || h.Until().Cap != untilDefaultCap {
		t.Fatalf("turns off: %+v", h.Until())
	}
}

// A session's cost budget counts every model's spend: a turn over it is
// refused before its first request, with the session's budget as the
// reason; raised, the next turn runs.
func TestSessionBudget_CostRefusesATurn(t *testing.T) {
	parallel(t)
	dir := t.TempDir()
	m := spendmeter.NewMeter()
	r := &scriptRunner{}
	h, err := Start(context.Background(), Config{
		Workspace: dir, Client: r, SessionFile: testSessionFile(t, dir),
		Endpoint: Endpoint{Model: "big"}, Spend: m,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Close)
	m.NoteAs(spendmeter.Source{Provider: "p", Key: "fp", Model: "side"})(llm.Usage{Cost: llm.Cost{Amount: 2, Currency: llm.CurrencyUSD, Reported: true}})
	if _, err := h.BudgetCmd("cost $1"); err != nil {
		t.Fatal(err)
	}
	_, err = h.Ask(context.Background(), "go on")
	if !errors.Is(err, ErrBudgetReached) || !strings.Contains(err.Error(), "this session") {
		t.Fatalf("err = %v, want the session's budget", err)
	}
	if r.calls() != 0 {
		t.Fatal("the model was called over the budget")
	}
	if _, err := h.BudgetCmd("cost $5"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Ask(context.Background(), "go on"); err != nil {
		t.Fatalf("under the raised budget: %v", err)
	}
}

// treeLink is dund's tree_spend: the sessions under this one spent under.
type treeLink struct{ under float64 }

func (treeLink) List(context.Context) ([]PeerSession, error) { return nil, nil }
func (treeLink) Send(context.Context, int, string, string, bool) (PeerSent, error) {
	return PeerSent{}, nil
}
func (l treeLink) TreeSpend(context.Context) (float64, bool, error) { return l.under, true, nil }

// /budget says the cost against the tree's spend (docs/sessions.md "A
// tree's"): until 2026-12-29 a root's read "cost $0.01 of $0.10" after its
// child spent $0.25.
func TestSessionBudget_CostCountsTheTree(t *testing.T) {
	testHome(t)
	t.Cleanup(func() { applyContextConfig(ContextConfig{}) })
	h := &Harness{cfg: Config{SessionFile: t.TempDir() + "/s.jsonl", Spend: spendmeter.NewMeter(), Peers: treeLink{under: 0.25}}}
	out, err := h.BudgetCmd("cost $0.10")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "cost $0.25 of $0.10") || !strings.Contains(out, "the sessions it started $0.25 of it") {
		t.Errorf("status %q", out)
	}
}
