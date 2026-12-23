package harness

import (
	"math"
	"testing"
)

func TestChildSpendDelta(t *testing.T) {
	parallel(t)
	ptr := func(v float64) *float64 { return &v }
	cases := []struct {
		name                      string
		before, after             map[string]float64
		costedBefore, costedAfter int
		wantAmount                *float64
		wantCurrency              string
		wantMixed                 bool
		wantCosted                int
		wantBy                    map[string]float64
	}{
		{
			name:   "single currency is a delta, not the cumulative total",
			before: map[string]float64{"USD": 0.25}, after: map[string]float64{"USD": 0.35},
			costedBefore: 1, costedAfter: 2,
			wantAmount: ptr(0.10), wantCurrency: "USD", wantCosted: 1,
			wantBy: map[string]float64{"USD": 0.10},
		},
		{
			name:   "first turn",
			before: nil, after: map[string]float64{"USD": 0.25},
			costedBefore: 0, costedAfter: 1,
			wantAmount: ptr(0.25), wantCurrency: "USD", wantCosted: 1,
			wantBy: map[string]float64{"USD": 0.25},
		},
		{
			name:   "mixed delta keeps per-currency amounts, no single amount",
			before: map[string]float64{"USD": 0.25}, after: map[string]float64{"USD": 0.35, "EUR": 0.50},
			costedBefore: 1, costedAfter: 3,
			wantCurrency: "mixed", wantMixed: true, wantCosted: 2,
			wantBy: map[string]float64{"USD": 0.10, "EUR": 0.50},
		},
		{
			name:   "a new currency alone in the turn is single, history aside",
			before: map[string]float64{"USD": 0.25}, after: map[string]float64{"USD": 0.25, "EUR": 0.40},
			costedBefore: 1, costedAfter: 2,
			wantAmount: ptr(0.40), wantCurrency: "EUR", wantCosted: 1,
			wantBy: map[string]float64{"EUR": 0.40},
		},
		{
			name:   "no costed round",
			before: map[string]float64{"USD": 0.25}, after: map[string]float64{"USD": 0.25},
			costedBefore: 1, costedAfter: 1,
			wantCosted: 0,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := childSpendDelta(c.before, c.after, c.costedBefore, c.costedAfter)
			if (got.Amount == nil) != (c.wantAmount == nil) ||
				(got.Amount != nil && math.Abs(*got.Amount-*c.wantAmount) > 1e-9) {
				t.Errorf("Amount = %v, want %v", got.Amount, c.wantAmount)
			}
			if got.Currency != c.wantCurrency || got.Mixed != c.wantMixed || got.Costed != c.wantCosted {
				t.Errorf("got currency %q mixed %v costed %d, want %q %v %d",
					got.Currency, got.Mixed, got.Costed, c.wantCurrency, c.wantMixed, c.wantCosted)
			}
			if len(got.By) != len(c.wantBy) {
				t.Fatalf("By = %v, want %v", got.By, c.wantBy)
			}
			for cur, v := range c.wantBy {
				if math.Abs(got.By[cur]-v) > 1e-9 {
					t.Errorf("By[%s] = %v, want %v (By %v)", cur, got.By[cur], v, got.By)
				}
			}
		})
	}
}
