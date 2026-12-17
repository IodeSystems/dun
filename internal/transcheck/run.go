package transcheck

import (
	"context"
	"fmt"
	"strings"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/dun/internal/spendmeter"
)

// The cost guard: an estimate before a run, from the prompts' sizes and a
// price, and a limit the run stops at, read from the spend meter the
// runner's client reports into (its OnUsage), so what the check spends is
// on the machine's ledger like any other call.

// ReplyTokens is what a verdict is estimated to cost in output: a short
// JSON object, and some reasoning on a model that thinks.
const ReplyTokens = 200

// replyCap bounds a verdict's reply.
const replyCap = 1024

// Price is a model's rates in USD per million tokens. Known false: no
// price list has the model, and the rates are an assumption.
type Price struct {
	Input, Output float64
	Known         bool
}

// AssumedPrice is the price of a model no list has: a small hosted model's
// rates, high enough that the guard errs on the side of stopping.
var AssumedPrice = Price{Input: 1, Output: 5}

// Cost is what in prompt and out completion tokens cost at p.
func (p Price) Cost(in, out int) float64 {
	return (float64(in)*p.Input + float64(out)*p.Output) / 1e6
}

// EstimateTokens is s's size in tokens, as dun estimates elsewhere
// (harness estimateTokens): four bytes a token.
func EstimateTokens(s string) int { return (len(s) + 3) / 4 }

// Estimate is what checking ws costs at p: the prompt tokens, the output
// tokens and the money.
func Estimate(ws []Window, p Price) (in, out int, usd float64) {
	for _, w := range ws {
		in += EstimateTokens(Prompt(w, 0))
		out += ReplyTokens
	}
	return in, out, p.Cost(in, out)
}

// Ask sends prompt to r as one user message (with system first when set)
// and reads the reply to its close: the text and the usage.
func Ask(ctx context.Context, r agent.LLMRunner, system string, msgs []llm.Message) (string, llm.Usage, error) {
	if system != "" {
		msgs = append([]llm.Message{{Role: "system", Content: system}}, msgs...)
	}
	ch, err := r.ChatStream(ctx, msgs, nil, &llm.ChatOpts{MaxTokens: replyCap})
	if err != nil {
		return "", llm.Usage{}, err
	}
	var b strings.Builder
	var u llm.Usage
	// Read to the close, not to Done: the usage can arrive after the finish.
	for c := range ch {
		if c.Error != "" {
			return "", u, fmt.Errorf("%s", c.Error)
		}
		b.WriteString(c.Content)
		if c.Usage != nil {
			u = *c.Usage
		}
	}
	return strings.TrimSpace(b.String()), u, nil
}

// Spent is what the calls the meter has seen cost, in USD: the cost the
// provider reported, and for the calls that reported none, their tokens at
// p (the meter keeps tokens for every call).
func Spent(m *spendmeter.Meter, p Price) float64 {
	if m == nil {
		return 0
	}
	s := m.Snapshot()
	if s.Calls == 0 {
		return 0
	}
	usd := 0.0
	if s.CostedCalls > 0 {
		usd = s.Session
	}
	if un := s.Calls - s.CostedCalls; un > 0 {
		share := float64(un) / float64(s.Calls)
		usd += p.Cost(s.Prompt, s.Completion) * share
	}
	return usd
}

// Checker runs the checks of a set of windows under a cost limit.
type Checker struct {
	Judge agent.LLMRunner
	// Meter is what the judge's client reports into; Price prices the calls
	// it reports no cost for, and the estimates.
	Meter *spendmeter.Meter
	Price Price
	// MaxCost is the most the run spends, USD; a window whose estimate
	// would take the spend past it is not sent.
	MaxCost float64
}

// Result is one window's check.
type Result struct {
	Window  Window
	Verdict Verdict
	Usage   llm.Usage
	Err     error
}

// Run checks each window in order, calling each with its result; it stops
// before a window that would pass MaxCost, and says why in stopped.
func (c Checker) Run(ctx context.Context, ws []Window, each func(Result)) (stopped string) {
	for i, w := range ws {
		if err := ctx.Err(); err != nil {
			return err.Error()
		}
		prompt := Prompt(w, 0)
		next := c.Price.Cost(EstimateTokens(prompt), ReplyTokens)
		if spent := Spent(c.Meter, c.Price); spent+next > c.MaxCost {
			return fmt.Sprintf("stopped before window %d of %d: %s spent, the next about %s, --max-cost %s", i+1, len(ws), USD(spent), USD(next), USD(c.MaxCost))
		}
		text, u, err := Ask(ctx, c.Judge, "", []llm.Message{{Role: "user", Content: prompt}})
		r := Result{Window: w, Usage: u, Err: err}
		if err == nil {
			r.Verdict, r.Err = ParseVerdict(text, w)
		}
		each(r)
	}
	return ""
}

// USD is an amount in dollars, to the cent from ten cents up and to a
// hundredth of a cent below.
func USD(f float64) string {
	if f >= 0.1 {
		return fmt.Sprintf("$%.2f", f)
	}
	return fmt.Sprintf("$%.4f", f)
}
