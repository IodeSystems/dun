package acp

import (
	"encoding/json"

	sdk "github.com/coder/acp-go-sdk"
	"github.com/iodesystems/agentkit/llm"

	"github.com/iodesystems/dun/proto"
)

// Usage reporting (docs/acp.md, "Usage, context and cost"). dund's usage
// event, sent before each turn's done, carries the session's context
// (window size, tokens in it now), its spend, and the turn's own totals
// (turn_stats). The editor gets:
//
//   - usage_update {size, used, cost}: after each model round (its request
//     done: the context grew; the spend event the engine sends after the
//     round: the cost grew) and at the turn's end; cost is the session's
//     cumulative spend and is left out when unknown;
//   - the prompt response's usage: the turn's totals, sent with the stop
//     reason of the turn's end (an unstable ACP field).
//
// A usage_update's _meta.dun.answeredBy is the model the gateway said
// answered the last turn when it is not the one dun asked for
// (turn_stats.answered_by): state, on every usage_update while it holds,
// absent once a turn is answered as asked.

// usageState is what the session knows of its usage: the last window and
// context, the cost, and the turn's totals so far.
type usageState struct {
	size, used int64
	cost       *sdk.Cost
	turn       *sdk.Usage // the finished turn's totals; nil until its usage event
	turnMeta   *turnMeta  // the last finished turn's totals, keyed by turn; nil until one
	answered   string     // what answered the last turn, when not the model asked for
	sent       sdk.SessionUsageUpdate
	sentAns    string // answered as last sent
	sentTurn   *turnMeta
}

// usageCost is the session's spend as an ACP cost: nil when dun has none, or
// when it is not in dollars (ACP's currency is an ISO 4217 code: dun's
// "credits" and a mix of currencies have none). The amount is the sum of the
// costs the gateway reported per response. dun's "USD estimate" (a price dun
// computed itself) goes out as "USD"; ACP has no estimate flag, so the Cost's
// `_meta` carries `estimate: true` (clients must not assume it).
func usageCost(sp *proto.Spend) *sdk.Cost {
	if sp == nil || sp.Session == nil || sp.Mixed {
		return nil
	}
	switch sp.Currency {
	case llm.CurrencyUSD:
		return &sdk.Cost{Amount: *sp.Session, Currency: "USD"}
	case llm.CurrencyUSDEstimate:
		return &sdk.Cost{Amount: *sp.Session, Currency: "USD", Meta: sdk.Meta{"estimate": json.RawMessage("true")}}
	}
	return nil
}

// turnUsage is a turn's totals as ACP's usage. Input counts the cached part,
// as dun's prompt does. dun does not split out reasoning tokens.
func turnUsage(t *proto.TurnStats) *sdk.Usage {
	if t == nil || t.Rounds == 0 && t.Prompt == 0 && t.Completion == 0 {
		return nil
	}
	u := &sdk.Usage{InputTokens: int64(t.Prompt), OutputTokens: int64(t.Completion), TotalTokens: int64(t.Prompt + t.Completion)}
	if t.Cached > 0 {
		v := int64(t.Cached)
		u.CachedReadTokens = &v
	}
	if t.CacheWrite > 0 {
		v := int64(t.CacheWrite)
		u.CachedWriteTokens = &v
	}
	return u
}

// addUsage sums two turns' totals; either may be nil.
func addUsage(a, b *sdk.Usage) *sdk.Usage {
	if a == nil || b == nil {
		if a == nil {
			return b
		}
		return a
	}
	opt := func(x, y *int64) *int64 {
		if x == nil && y == nil {
			return nil
		}
		var v int64
		if x != nil {
			v += *x
		}
		if y != nil {
			v += *y
		}
		return &v
	}
	return &sdk.Usage{
		InputTokens:       a.InputTokens + b.InputTokens,
		OutputTokens:      a.OutputTokens + b.OutputTokens,
		TotalTokens:       a.TotalTokens + b.TotalTokens,
		CachedReadTokens:  opt(a.CachedReadTokens, b.CachedReadTokens),
		CachedWriteTokens: opt(a.CachedWriteTokens, b.CachedWriteTokens),
	}
}

// setContext keeps the usage event's window, context and cost. Callers
// hold s.mu.
func (s *session) setContext(u *proto.Usage) {
	if u.Window.Window > 0 {
		s.usage.size = int64(u.Window.Window)
	}
	s.usage.used = int64(u.Active)
	if u.Spend != nil {
		s.usage.cost = usageCost(u.Spend)
	}
	if t := u.TurnStats; t != nil && t.Rounds > 0 {
		s.usage.answered = t.AnsweredBy
		if t.Turn > 0 {
			s.usage.turnMeta = turnMetaOf(t)
		}
	}
}

// usageDunMeta is a usage_update's _meta.dun: what answered the last turn,
// and the last finished turn's own totals, keyed by its turn.
type usageDunMeta struct {
	AnsweredBy string    `json:"answeredBy,omitempty"`
	Turn       *turnMeta `json:"turn,omitempty"`
}

// turnMeta is one turn's totals as _meta.dun.turn: the turn's own prompt,
// cached and completion tokens, and its cost when a round reported one.
// Cost is the sum of the costed rounds' costs (TurnStats.Cost), in Currency
// (TurnStats.Currency); a mixed-currency turn says so in Mixed.
type turnMeta struct {
	Turn       int     `json:"turn"`
	Prompt     int     `json:"prompt"`
	Cached     int     `json:"cached,omitempty"`
	CacheWrite int     `json:"cache_write,omitempty"`
	Completion int     `json:"completion"`
	Cost       float64 `json:"cost,omitempty"`
	Currency   string  `json:"cur,omitempty"`
	Costed     int     `json:"costed,omitempty"`
	Mixed      bool    `json:"mixed,omitempty"`
}

func turnMetaOf(t *proto.TurnStats) *turnMeta {
	return &turnMeta{Turn: t.Turn, Prompt: t.Prompt, Cached: t.Cached, CacheWrite: t.CacheWrite,
		Completion: t.Completion, Cost: t.Cost, Currency: t.Currency, Costed: t.Costed, Mixed: t.Mixed}
}

func turnMetaEqual(a, b *turnMeta) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// onUsage: the turn's accounting. Sends the context and cost, and keeps the
// turn's totals for the prompt response. Totals not yet taken add up: a
// /until run answers its prompts once, at the run's end, with every turn's.
func (s *session) onUsage(u *proto.Usage) {
	s.mu.Lock()
	s.usage.turn = addUsage(s.usage.turn, turnUsage(u.TurnStats))
	s.setContext(u)
	s.mu.Unlock()
	s.sendUsage()
}

// onSpend: the engine's spend after a model round (or a budget poll between
// turns). Sends the new cumulative cost. A spend with no session cost keeps
// the last one.
func (s *session) onSpend(sp *proto.Spend) {
	s.mu.Lock()
	if sp.Session != nil {
		s.usage.cost = usageCost(sp)
	}
	s.mu.Unlock()
	s.sendUsage()
}

// onRound: a model round finished; the context is its prompt and reply.
func (s *session) onRound(r *proto.Request) {
	if r.Phase != "done" || r.Prompt == 0 {
		return
	}
	s.mu.Lock()
	if r.Window > 0 {
		s.usage.size = int64(r.Window)
	}
	s.usage.used = int64(r.Prompt + r.Gen)
	s.mu.Unlock()
	s.sendUsage()
}

// loadUsage applies the snapshot's last usage; session/load also sends it.
func (s *session) loadUsage(u *proto.Usage, send bool) {
	s.mu.Lock()
	s.setContext(u)
	s.mu.Unlock()
	if send {
		s.sendUsage()
	}
}

// sendUsage sends a usage_update when it differs from the last one sent and
// the window is known.
func (s *session) sendUsage() {
	s.mu.Lock()
	u := sdk.SessionUsageUpdate{Size: s.usage.size, Used: s.usage.used, Cost: s.usage.cost}
	if a, tm := s.usage.answered, s.usage.turnMeta; a != "" || tm != nil {
		b, _ := json.Marshal(usageDunMeta{AnsweredBy: a, Turn: tm})
		u.Meta = sdk.Meta{"dun": json.RawMessage(b)}
	}
	skip := u.Size == 0 || sameUsage(u, s.usage.sent) && s.usage.answered == s.usage.sentAns && turnMetaEqual(s.usage.turnMeta, s.usage.sentTurn)
	if !skip {
		s.usage.sent, s.usage.sentAns, s.usage.sentTurn = u, s.usage.answered, s.usage.turnMeta
	}
	s.mu.Unlock()
	if !skip {
		s.update(sdk.SessionUpdate{UsageUpdate: &u})
	}
}

func sameUsage(a, b sdk.SessionUsageUpdate) bool {
	if a.Size != b.Size || a.Used != b.Used || (a.Cost == nil) != (b.Cost == nil) {
		return false
	}
	return a.Cost == nil || a.Cost.Amount == b.Cost.Amount && a.Cost.Currency == b.Cost.Currency
}

// takeTurnUsage returns the finished turn's totals and clears them.
func (s *session) takeTurnUsage() *sdk.Usage {
	s.mu.Lock()
	defer s.mu.Unlock()
	u := s.usage.turn
	s.usage.turn = nil
	return u
}
