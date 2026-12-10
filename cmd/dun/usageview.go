package main

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/dun/internal/dunconfig"
	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/numfmt"
	"github.com/iodesystems/dun/internal/repairs"
	"github.com/iodesystems/dun/proto"
)

// /usage for a client with no screen (an ACP editor, the web app): the
// TUI's Usage tab (internal/tui/tui_context.go usageText, spend.go
// costBlock) as one reply's text, from the harness and the tally the usage
// events carry, and the month's spend and budget (spendcmd.go). spend,
// repairs and perf likewise; the TUI keeps its tabs (Carl 2026-12-09).

// usageControl answers the engine's "usage" control.
func usageControl(ctx context.Context, h *harness.Harness, action string) string {
	now := time.Now()
	switch action {
	case "":
		var side map[string]map[string]any
		var cache map[string]any
		var sp *proto.Spend
		if h != nil {
			side, cache, sp = h.SideCalls(), h.CacheStats(), spendProto(h.Spend(), now)
		}
		return usageText(lastUsage.now(), side, cache, sp, monthSpend(ctx, now), now)
	case "spend":
		return monthSpend(ctx, now)
	case "repairs":
		return repairs.RenderRepairs(repairs.Read(harness.DefaultStatsDir(), now), repairs.Plain) +
			"\n\nfrom " + harness.DefaultStatsDir() + " · dun --usage --repairs [--json] prints it"
	case "perf":
		rep := repairs.Read(harness.DefaultStatsDir(), now)
		return "commands this month — every session: tui is keypress to frame, engine is the engine's handling to its answer\n" +
			repairs.RenderCmds(rep.Cmds, repairs.Plain) +
			"\n\nround latency by model — this month: wall clock, and llama.cpp's prefill and generation speed where reported\n" +
			repairs.RenderLatency(rep.Latency, repairs.Plain) +
			"\n\nframe times and this session's command times are a TUI's own: /usage perf in the TUI"
	}
	return "usage: /usage [spend [reconcile <usd> | budget <usd>|off | login] | repairs | perf]"
}

// monthSpend is this month's spend and the budget: the spend control's
// line, and the budget when none is set. A network read when the Console
// is logged in.
func monthSpend(ctx context.Context, now time.Time) string {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	fc := dunconfig.LoadConfig()
	line := strings.TrimPrefix(spendLine(ctx, spendSource(ctx), fc, now), "spend: ")
	if fc.SpendBudget == 0 {
		line += " · no monthly budget (/usage spend budget <usd>)"
	}
	return line
}

// now is the session's tally as the last usage event carried it.
func (t *usageTally) now() agent.TokenUsage {
	t.mu.Lock()
	defer t.mu.Unlock()
	return addUsage(t.base, t.last)
}

// anyNum is a number from a stats map (int, int64 or float64).
func anyNum(v any) float64 {
	switch n := v.(type) {
	case int:
		return float64(n)
	case int64:
		return float64(n)
	case float64:
		return n
	}
	return 0
}

// money is an amount in its currency: $1.23, or 1.23 credits.
func money(v float64, cur string) string {
	switch cur {
	case "", "USD":
		return fmt.Sprintf("$%.4f", v)
	}
	return fmt.Sprintf("%.4f %s", v, cur)
}

// usageText renders the bare /usage: the session's tokens, side calls,
// cache, cost and limits, then the month's spend.
func usageText(u agent.TokenUsage, side map[string]map[string]any, cache map[string]any, sp *proto.Spend, month string, now time.Time) string {
	var b strings.Builder
	row := func(label, value string) { fmt.Fprintf(&b, "\n  %-14s %s", label+":", value) }

	b.WriteString("tokens (this session)")
	row("processed", numfmt.Commaf("%d", u.Processed))
	row("generated", numfmt.Commaf("%d", u.Generated))
	row("cached", numfmt.Commaf("%d", u.Cached))
	row("total", numfmt.Commaf("%d", u.Total))
	row("active", numfmt.Commaf("%d (the last turn's window)", u.Active))
	row("turns", numfmt.Commaf("%d", u.Turns))

	if len(side) > 0 {
		b.WriteString("\n\nside calls (LLM calls that are not the turn)")
		kinds := make([]string, 0, len(side))
		for k := range side {
			kinds = append(kinds, k)
		}
		sort.Strings(kinds)
		for _, k := range kinds {
			r := side[k]
			v := numfmt.Commaf("%d ", int(anyNum(r["calls"]))) + numfmt.Noun(int(anyNum(r["calls"])), "call", "calls") +
				numfmt.Commaf(" · %d proc / %d cached / %d gen", int(anyNum(r["processed"])), int(anyNum(r["cached"])), int(anyNum(r["generated"])))
			if anyNum(r["cost_calls"]) > 0 {
				cur, _ := r["cur"].(string)
				v += " · " + money(anyNum(r["cost"]), cur)
			}
			row(k, v)
		}
	}

	if cache != nil && anyNum(cache["rounds"]) > 0 {
		b.WriteString("\n\ncache (what the server re-read)")
		row("rounds", numfmt.Commaf("%d · %.0f%% hit · %d cached / %d processed", int(anyNum(cache["rounds"])), anyNum(cache["hit_pct"]),
			int(anyNum(cache["cached"])), int(anyNum(cache["processed"]))))
		row("builds", numfmt.Commaf("%d · %d append-only", int(anyNum(cache["builds"])), int(anyNum(cache["append_only"]))))
	}

	b.WriteString("\n\ncost & limits (what the gateway reported)")
	if sp == nil {
		sp = &proto.Spend{}
	}
	if sp.Session != nil {
		v := money(*sp.Session, sp.Currency)
		if sp.CostedCalls < sp.Calls {
			v += numfmt.Commaf(" · %d of %d calls priced", sp.CostedCalls, sp.Calls)
		}
		row("session spend", v)
		if sp.SessionToday != nil {
			row("  today", money(*sp.SessionToday, sp.Currency))
		}
	} else {
		row("session spend", numfmt.Commaf("not reported (%d calls, none priced)", sp.Calls))
	}
	if sp.LastTurn != nil {
		row("last turn", money(*sp.LastTurn, sp.Currency))
	}
	switch k := sp.Key; {
	case k != nil:
		v := money(k.Spend, k.Currency)
		if k.Limit != nil {
			v += " of " + money(*k.Limit, k.Currency)
		}
		if k.Remaining != nil {
			v += " · " + money(*k.Remaining, k.Currency) + " left"
		}
		if t, err := time.Parse(time.RFC3339, k.ResetAt); err == nil {
			v += " · resets " + t.UTC().Format("2006-01-02 15:04 UTC")
		} else if k.Interval != "" {
			v += " · every " + k.Interval
		}
		row("key budget", v)
	case sp.KeyUnsupported:
		row("key budget", "none (the endpoint has none)")
	case sp.KeyError != "":
		row("key budget", "not read: "+sp.KeyError)
	default:
		row("key budget", "not reported")
	}
	if len(sp.Limits) == 0 {
		row("rate limits", "not reported")
	}
	for _, r := range sp.Limits {
		if r.Remaining == nil {
			row(r.Name+" left", "not reported")
			continue
		}
		v := numfmt.Grouped(*r.Remaining)
		if r.Limit != nil {
			v += " of " + numfmt.Grouped(*r.Limit)
		}
		if t, err := time.Parse(time.RFC3339, r.ResetAt); err == nil {
			if t.Before(now) {
				v += " · reset " + t.UTC().Format("15:04 UTC") + " (stale)"
			} else {
				v += " · resets in " + t.Sub(now).Round(time.Second).String()
			}
		}
		row(r.Name+" left", v)
	}

	b.WriteString("\n\nthis month\n  " + month)
	b.WriteString("\n\nmore: /usage spend [budget <usd>|off | reconcile <usd>] · /usage repairs · /usage perf")
	return b.String()
}
