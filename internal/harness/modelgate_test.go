package harness

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/llm"

	"github.com/iodesystems/dun/internal/modelperm"
)

// Model approvals (modelgate.go): a move to a costlier model, or to one
// that cannot honour zero retention, waits on the person; same price or
// cheaper goes, nothing asked; nobody to ask is a refusal.

// testPrices are the gate's price table: the session is on "picked".
var testPrices = map[string]modelperm.Price{
	"picked": {Input: 1, Output: 5},
	"same":   {Input: 1, Output: 5},
	"small":  {Input: 0.1, Output: 0.5},
	"big":    {Input: 10, Output: 50},
	"f":      {Input: 0.1, Output: 0.5},
}

func testPriceOf(_, model string) (modelperm.Price, bool) {
	p, ok := testPrices[model]
	return p, ok
}

// gateAsker answers every question with answer and keeps the questions.
type gateAsker struct {
	answer string
	asked  []string
	opts   [][]string
}

func (a *gateAsker) ask(_ context.Context, q string, opts []string, _, _ bool, _ []string) (string, error) {
	a.asked = append(a.asked, q)
	a.opts = append(a.opts, opts)
	return a.answer, nil
}

// gateParent is startZDRParent with the price table and, with a, a person.
func gateParent(t *testing.T, asked *[]askedUnder, a *gateAsker) *Harness {
	t.Helper()
	h := startZDRParent(t, &scriptRunner{rounds: []roundFn{textRound("done"), textRound("done")}}, asked, true)
	h.cfg.PriceOf = testPriceOf
	if a != nil {
		h.cfg.Ask = a.ask
	}
	return h
}

func TestModelGate_CostlierModelAsked(t *testing.T) {
	parallel(t)
	for _, c := range []struct {
		answer  string
		spawned bool
	}{{modelperm.AllowOnce, true}, {modelperm.AllowSession, true}, {modelperm.Deny, false}, {"no, use haiku", false}} {
		var built []askedUnder
		a := &gateAsker{answer: c.answer}
		h := gateParent(t, &built, a)
		sa, err := h.spawnAgent(context.Background(), "say done", "local", "big", "", "")
		if len(a.asked) != 1 {
			t.Fatalf("%s: asked %v", c.answer, a.asked)
		}
		q := a.asked[0]
		for _, want := range []string{"The main agent wants a sub-agent on big on local", "costs more", "$1 / $5 per Mtok", "$10 / $50 per Mtok",
			"one ask about this move", "A sub-agent that stays on this session's own model is never asked"} {
			if !strings.Contains(q, want) {
				t.Errorf("question %q lacks %q", q, want)
			}
		}
		if !modelperm.IsApproval(a.opts[0]) {
			t.Errorf("options %v", a.opts[0])
		}
		if !c.spawned {
			if err == nil || !errors.Is(err, errMoveRefused) || !strings.Contains(err.Error(), "the person said no") ||
				!strings.Contains(err.Error(), "costs the same or less") {
				t.Errorf("%s: %v", c.answer, err)
			}
			if c.answer != modelperm.Deny && !strings.Contains(err.Error(), "use haiku") {
				t.Errorf("the person's words are lost: %v", err)
			}
			continue
		}
		if err != nil {
			t.Fatalf("%s: %v", c.answer, err)
		}
		waitIdle(t, sa)
		// Once is once; for this session is not asked again.
		sa2, err := h.spawnAgent(context.Background(), "say done", "local", "big", "", "")
		if err != nil {
			t.Fatal(err)
		}
		waitIdle(t, sa2)
		want := 2
		if c.answer == modelperm.AllowSession {
			want = 1
		}
		if len(a.asked) != want {
			t.Errorf("%s: asked %d times, want %d", c.answer, len(a.asked), want)
		}
	}
}

func TestModelGate_LateralAndCheaperPassSilently(t *testing.T) {
	parallel(t)
	for _, model := range []string{"same", "small", "picked"} {
		var built []askedUnder
		a := &gateAsker{answer: modelperm.Deny}
		h := gateParent(t, &built, a)
		sa, err := h.spawnAgent(context.Background(), "say done", "local", model, "", "")
		if err != nil {
			t.Fatalf("%s: %v", model, err)
		}
		waitIdle(t, sa)
		if len(a.asked) != 0 {
			t.Errorf("%s: asked %v", model, a.asked)
		}
	}
	// The child default on the session's own model is no move.
	var built []askedUnder
	a := &gateAsker{answer: modelperm.Deny}
	h := gateParent(t, &built, a)
	sa, err := h.spawnAgent(context.Background(), "say done", "", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	waitIdle(t, sa)
	if len(a.asked) != 0 || len(built) != 0 {
		t.Errorf("asked %v, built %v", a.asked, built)
	}
	// Carl's case (i_1ma5b2txn30c8thrqvbbw5, the ask that named one model
	// twice): a child on the session's own model, named as such, is no
	// move either — never asked, whatever the price table says.
	sa, err = h.spawnAgent(context.Background(), "say done", "", "picked", "", "")
	if err != nil {
		t.Fatal(err)
	}
	waitIdle(t, sa)
	if len(a.asked) != 0 {
		t.Errorf("asked %v", a.asked)
	}
}

func TestModelGate_UnknownPriceCountsAsHigher(t *testing.T) {
	parallel(t)
	var built []askedUnder
	a := &gateAsker{answer: modelperm.AllowOnce}
	h := gateParent(t, &built, a)
	sa, err := h.spawnAgent(context.Background(), "say done", "local", "mystery", "", "")
	if err != nil {
		t.Fatal(err)
	}
	waitIdle(t, sa)
	// Asked, and the ask names the unknown price as what it is: dun
	// cannot show the move costs no more — never "costs more" beside
	// "price unknown" (Carl 2026-12-18).
	q := a.asked[0]
	if len(a.asked) != 1 || !strings.Contains(q, "price unknown") || !strings.Contains(q, "cannot show") ||
		strings.Contains(q, "costs more") {
		t.Errorf("asked %v", a.asked)
	}
}

// Nobody to ask: refused, never allowed; nothing is asked or built past
// the client the check needs.
func TestModelGate_UnattendedRefused(t *testing.T) {
	parallel(t)
	var built []askedUnder
	h := gateParent(t, &built, nil)
	_, err := h.spawnAgent(context.Background(), "x", "local", "big", "", "")
	if err == nil || !errors.Is(err, errMoveRefused) || !strings.Contains(err.Error(), "without a person to ask") {
		t.Fatalf("unattended: %v", err)
	}
	if h.agentByID(1) != nil {
		t.Error("a child started")
	}
}

// The other upward paths: --tier high, a step's effort of 3 (the high
// tier), and the child default a tier that cannot be served falls to.
func TestModelGate_TierEffortAndFallbackAsked(t *testing.T) {
	parallel(t)
	for _, c := range []struct {
		name, tier, effort, why string
		tiers                   []Tier
		childProvider, child    string
	}{
		{name: "tier", tier: TierHigh, tiers: []Tier{{Name: TierHigh, Provider: "local", Model: "big"}}},
		{name: "effort", effort: "3", tiers: []Tier{{Name: TierHigh, Provider: "local", Model: "big"}}},
		{name: "fallback", tier: TierLow, why: "tier low unavailable", tiers: []Tier{{Name: TierLow, Provider: "gone", Model: "small", Off: "no saved provider gone"}},
			childProvider: "local", child: "big"},
	} {
		var built []askedUnder
		a := &gateAsker{answer: modelperm.Deny}
		h := gateParent(t, &built, a)
		h.cfg.Tiers, h.cfg.ChildProvider, h.cfg.ChildModel = c.tiers, c.childProvider, c.child
		_, err := h.spawnAgentFor(context.Background(), "x", c.tier, "", "", c.effort, "", "")
		if !errors.Is(err, errMoveRefused) {
			t.Errorf("%s: %v", c.name, err)
		}
		if len(a.asked) != 1 || !strings.Contains(a.asked[0], "big on local") || !strings.Contains(a.asked[0], c.why) {
			t.Errorf("%s: asked %v", c.name, a.asked)
		}
	}
}

// A sub-agent on a model without ZDR is asked about (ZDR: asked as a pick
// is), and its yes builds the client without the policy; the child's own
// clients still ask for it.
func TestModelGate_NoZDRSpawnAsked(t *testing.T) {
	parallel(t)
	var built []askedUnder
	a := &gateAsker{answer: modelperm.AllowOnce}
	h := gateParent(t, &built, a)
	sa, err := h.spawnAgent(context.Background(), "say done", "free", "f", "", "")
	if err != nil {
		t.Fatal(err)
	}
	waitIdle(t, sa)
	if len(a.asked) != 1 || !strings.Contains(a.asked[0], "can't honour zero data retention: free may keep this work's data") ||
		strings.Contains(a.asked[0], "costs more") {
		t.Errorf("asked %v", a.asked)
	}
	if len(built) != 1 || built[0] != (askedUnder{"free", "f", llm.DataPolicyUnset}) {
		t.Errorf("built %v", built)
	}
	if got := sa.h.DataPolicy(); got != llm.DataPolicyZDR {
		t.Errorf("the child's own clients ask %q", got)
	}

	// Denied: refused with the words, nothing built.
	built = nil
	a.answer = modelperm.Deny
	if _, err := h.spawnAgent(context.Background(), "x", "free", "f", "", ""); !errors.Is(err, errMoveRefused) ||
		!strings.Contains(err.Error(), "keeps zero data retention") {
		t.Errorf("denied: %v", err)
	}
}

// A side call's retry on the session's model after its cheap tier failed
// is a move up: asked; a no fails the call and is not asked again.
func TestModelGate_TierRetryAsked(t *testing.T) {
	parallel(t)
	for _, answer := range []string{modelperm.AllowOnce, modelperm.Deny} {
		tierR := &errRunner{}
		session := &scriptRunner{rounds: []roundFn{textRound("from the session"), textRound("again")}}
		a := &gateAsker{answer: answer}
		h := &Harness{cfg: Config{
			Endpoint:      Endpoint{Model: "picked"},
			Tiers:         []Tier{{Name: TierLow, Provider: "local", Model: "small"}},
			SideCallTiers: map[string]string{"journal": TierLow},
			ClientFor:     func(string, string) (ChildClient, error) { return ChildClient{Runner: tierR}, nil },
			PriceOf:       testPriceOf,
			Ask:           a.ask,
		}}
		for i := 0; i < 2; i++ {
			text, _, _, err := collectText(context.Background(), h.sideRunner("journal", session), []llm.Message{{Role: "user", Content: "x"}}, nil, nil)
			switch answer {
			case modelperm.AllowOnce:
				if err != nil || text == "" {
					t.Errorf("allowed: %q %v", text, err)
				}
			default:
				if !errors.Is(err, errMoveRefused) || len(session.sent) != 0 {
					t.Errorf("denied: %v, session asked %d times", err, len(session.sent))
				}
			}
		}
		if len(a.asked) != 2 && answer == modelperm.AllowOnce || len(a.asked) != 1 && answer == modelperm.Deny {
			t.Errorf("%s: asked %v", answer, a.asked)
		}
		if !strings.Contains(a.asked[0], "The journal side call wants a retry on picked (tier low (small) failed: 401 bad key)") {
			t.Errorf("question %q", a.asked[0])
		}
	}
}
