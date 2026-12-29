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
