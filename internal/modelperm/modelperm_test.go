package modelperm

import (
	"strings"
	"testing"
)

func TestModelPerm_Costlier(t *testing.T) {
	p := func(i, o float64) Price { return Price{Input: i, Output: o} }
	for _, c := range []struct {
		from, to     Price
		fromOK, toOK bool
		want         bool
	}{
		{p(1, 5), p(1, 5), true, true, false},
		{p(1, 5), p(0.1, 0.5), true, true, false},
		{p(1, 5), p(2, 5), true, true, true},
		{p(1, 5), p(1, 6), true, true, true},
		{p(1, 5), p(0, 0), true, false, true},
		{p(0, 0), p(1, 5), false, true, true},
		{p(0, 0), p(0, 0), true, true, false},
	} {
		if got := Costlier(c.from, c.fromOK, c.to, c.toOK); got != c.want {
			t.Errorf("%+v: %v", c, got)
		}
	}
	if a, n := Parse(AllowSession + " — fine"); a != Session || n != "fine" {
		t.Errorf("parse: %v %q", a, n)
	}
	if a, n := Parse("sure"); a != Denied || n != "sure" {
		t.Errorf("own words: %v %q", a, n)
	}
}

// The ask's words: an unknown price is named as what it is — dun cannot
// show the move costs no more — never asserted as "costs more" beside
// "price unknown", and the same model is never printed twice. The
// question says what the answer covers (Carl 2026-12-18: "are we
// blocking all subagent runs this way?" — no).
func TestModelPerm_AskWords(t *testing.T) {
	p := func(i, o float64) Price { return Price{Input: i, Output: o} }
	known := Move{Who: "The main agent", What: "a sub-agent", From: "picked", To: "big on local",
		Costlier: true, FromPrice: p(1, 5), ToPrice: p(10, 50), FromOK: true, ToOK: true}
	if got := known.Reason(); got != "costs more (picked: $1 / $5 per Mtok in/out → big on local: $10 / $50 per Mtok in/out)" {
		t.Errorf("reason: %q", got)
	}
	q := known.Question()
	for _, want := range []string{"wants a sub-agent on big on local", "costs more",
		"picked: $1 / $5 per Mtok in/out", "big on local: $10 / $50 per Mtok in/out",
		"one ask about this move", "Allow once covers it and nothing else",
		"covers that model for this session", "A sub-agent that stays on this session's own model is never asked", "Allow it?"} {
		if !strings.Contains(q, want) {
			t.Errorf("question %q lacks %q", q, want)
		}
	}
	// One side's price unknown: not "costs more".
	one := known
	one.ToOK, one.ToPrice = false, Price{}
	if got := one.Reason(); strings.Contains(got, "costs more") || !strings.Contains(got, "cannot show") || !strings.Contains(got, "big on local: price unknown") {
		t.Errorf("one unknown: %q", got)
	}
	// Both unknown, the same model (Carl's case): the model once, no cost claim.
	carl := Move{Who: "The main agent", What: "a sub-agent",
		From: "deepseek/deepseek-flash-latest on openrouter", To: "deepseek/deepseek-flash-latest on openrouter",
		Costlier: true}
	if got := carl.Reason(); strings.Count(got, "deepseek/deepseek-flash-latest") != 1 || strings.Contains(got, "costs more") {
		t.Errorf("same model twice: %q", got)
	}
}
