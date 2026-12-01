package harness

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/iodesystems/agentkit/llm"
)

// Side-call accounting — the LLM calls that are NOT the conversation turn.
//
// A session has more than one reader of the model: the turn itself, plus the
// helpers that fire around it — /suggest predictions, /rephrase rewrites,
// commit messages, rescue compactions. Each is one throwaway round-trip, but
// a session that idles with suggestions on, or rephrases every message, or
// compacts its way down a long conversation, spends real money and real
// seconds on calls that no view used to see: the turn's TokenUsage counts the
// turn, and the side calls threw their usage off the stream's final chunk
// without reading it.
//
// This is that reading, in one place. Every side-call site (commit.go,
// suggest.go, rephrase.go, rescue.go, fold.go) calls noteSideCall with the wall clock
// and whatever Usage the final chunk carried (nil when the provider did not
// report, or the call failed before one). The numbers are per-session
// running totals, per KIND: counts, latency sums (for averages), and the
// token columns a turn gets — processed, cached, generated. They ride the
// existing `usage` event, so /context shows them alongside the turn's.
//
// Each kind runs on its model tier (Config.SideCallTiers, sideRunner in
// tiers.go), else on the runner it names here.
//
// Latency: the chunk's Usage.LatencyMS is the client-measured round-trip the
// agentkit client stamps on the same call; the wall clock here is the same
// span (start just before ChatStream, stop just after the Done chunk), so the
// two agree and the wall clock is the fallback for providers that do not
// report usage at all.

// sideCallKind names a helper call. Stable strings — they are the keys in the
// stats map and show up verbatim in /context.
type sideCallKind string

// Per-call record, one row per kind after aggregation.
type sideCallRecord struct {
	Calls         int
	LatencyMS     int64
	Processed     int   // prompt tokens re-evaluated
	Cached        int   // prompt tokens served from cache
	Generated     int   // completion tokens
	LastLatencyMS int64 // the most recent call, for the "last" display
	// Cost sums the costs the endpoint reported, in Currency ("mixed" when
	// they differ); CostCalls counts the calls that reported one. A call
	// with none is left out: not reported is never $0.
	Cost      float64
	Currency  string
	CostCalls int
}

type sideCallStats struct {
	mu    sync.Mutex
	kinds map[sideCallKind]*sideCallRecord
}

// noteSideCall folds one finished side call into the per-kind totals.
// u may be nil (failed call, or a provider with no usage report) — the call
// and its latency are still counted, so a session full of FAILED suggestions
// shows up as such instead of as nothing.
func (h *Harness) noteSideCall(kind string, start time.Time, u *llm.Usage) {
	if h.sideCalls == nil {
		return
	}
	lat := time.Since(start).Milliseconds()
	proc, cached, gen := 0, 0, 0
	if u != nil {
		proc = u.NewPromptTokens()
		cached = u.CachedPromptTokens()
		gen = u.CompletionTokens
		if u.LatencyMS > 0 {
			lat = u.LatencyMS // the client's own measurement of this round-trip
		}
	}
	h.sideCalls.record(sideCallKind(kind), lat, proc, cached, gen)
	if u != nil && u.Cost.Reported {
		h.sideCalls.cost(sideCallKind(kind), u.Cost.Amount, u.Cost.Currency)
	}
}

// cost adds one call's reported cost to kind's row (record made it).
func (s *sideCallStats) cost(kind sideCallKind, amount float64, cur string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.kinds[kind]
	if r == nil {
		return
	}
	if r.Currency != "" && r.Currency != cur {
		r.Currency = "mixed"
	} else {
		r.Currency = cur
	}
	r.Cost += amount
	r.CostCalls++
}

func (s *sideCallStats) record(kind sideCallKind, latMS int64, proc, cached, gen int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.kinds == nil {
		s.kinds = make(map[sideCallKind]*sideCallRecord)
	}
	r := s.kinds[kind]
	if r == nil {
		r = &sideCallRecord{}
		s.kinds[kind] = r
	}
	r.Calls++
	r.LatencyMS += latMS
	r.LastLatencyMS = latMS
	r.Processed += proc
	r.Cached += cached
	r.Generated += gen
}

// SideCalls exposes the per-kind totals, JSON-serializable for the usage event.
func (h *Harness) SideCalls() map[string]map[string]any {
	if h.sideCalls == nil {
		return nil
	}
	return h.sideCalls.summary()
}

func (s *sideCallStats) summary() map[string]map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]map[string]any, len(s.kinds))
	for k, r := range s.kinds {
		m := map[string]any{
			"calls":      r.Calls,
			"latency_ms": r.LatencyMS,
			"last_ms":    r.LastLatencyMS,
			"processed":  r.Processed,
			"cached":     r.Cached,
			"generated":  r.Generated,
		}
		if r.Calls > 0 {
			m["avg_ms"] = r.LatencyMS / int64(r.Calls)
		}
		if r.CostCalls > 0 {
			m["cost"], m["cur"], m["cost_calls"] = r.Cost, r.Currency, r.CostCalls
		}
		if r.LatencyMS > 0 && r.Generated > 0 {
			m["tok_per_s"] = float64(r.Generated) / (float64(r.LatencyMS) / 1000.0)
		}
		out[string(k)] = m
	}
	return out
}

// askOnce is one side call of kind: prompt as the one user message to the
// session's model, outside the conversation. It takes no turn lock, so it
// neither waits for a running turn nor holds the next one back (/journal
// write, /plan summary, /journal now). The answer is trimmed; usage is the
// final chunk's, nil when the provider did not report one.
func (h *Harness) askOnce(ctx context.Context, kind, prompt string) (string, *llm.Usage, error) {
	if h.Session == nil || h.Session.Runner == nil {
		return "", nil, fmt.Errorf("no model to ask")
	}
	start := time.Now()
	ch, err := h.sideRunner(kind, untee(h.Session.Runner)).ChatStream(ctx, []llm.Message{{Role: "user", Content: prompt}}, nil, nil)
	if err != nil {
		h.noteSideCall(kind, start, nil)
		return "", nil, err
	}
	var out strings.Builder
	var usage *llm.Usage
	// Read to the close, not to Done: the usage can arrive after the finish.
	for c := range ch {
		if c.Error != "" {
			h.noteSideCall(kind, start, nil)
			return "", nil, fmt.Errorf("%s", c.Error)
		}
		out.WriteString(c.Content)
		if c.Usage != nil {
			usage = c.Usage
		}
	}
	h.noteSideCall(kind, start, usage)
	return strings.TrimSpace(out.String()), usage, nil
}
