package harness

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/dun/internal/mcpserver"
	"github.com/iodesystems/dun/internal/spendmeter"
)

// A turn on a model at or over its spend budget is refused before its first
// request, with the budget as the reason: the usage gate's stop can miss (no
// turn running, or the crossing round was the turn's last), and no later
// turn may run past the budget. Raising the budget lets the next turn run.
func TestBudgetRefusal_TurnOverBudgetSendsNothing(t *testing.T) {
	parallel(t)
	dir := t.TempDir()
	m := spendmeter.NewMeter()
	r := &scriptRunner{}
	h, err := Start(context.Background(), Config{
		Workspace: dir, Servers: []mcpserver.Server{}, Client: r,
		SessionFile: testSessionFile(t, dir),
		Endpoint:    Endpoint{Model: "big"}, Spend: m,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Close)
	m.NoteAs(spendmeter.Source{Provider: "p", Key: "fp", Model: "big"})(llm.Usage{Cost: llm.Cost{Amount: 2, Currency: llm.CurrencyUSD, Reported: true}})
	m.SetModelBudget("big", llm.CurrencyUSD, 1)

	_, err = h.Ask(context.Background(), "go on")
	if !errors.Is(err, ErrBudgetReached) || !strings.Contains(err.Error(), "big") {
		t.Fatalf("err = %v, want ErrBudgetReached naming the model", err)
	}
	if n := r.calls(); n != 0 {
		t.Fatalf("the model was called %d times over its budget", n)
	}
	if _, err := h.Continue(context.Background()); !errors.Is(err, ErrBudgetReached) {
		t.Fatalf("Continue err = %v, want ErrBudgetReached", err)
	}

	m.SetModelBudget("big", llm.CurrencyUSD, 5)
	if _, err := h.Ask(context.Background(), "go on"); err != nil {
		t.Fatalf("under the raised budget: %v", err)
	}
	if n := r.calls(); n != 1 {
		t.Fatalf("calls under the raised budget = %d, want 1", n)
	}
}
