package tui

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/dun/proto"
)

func ptr[T any](v T) *T { return &v }

var spendNow = time.Date(2026, 10, 22, 12, 0, 0, 0, time.UTC)

func fullSpend() *proto.Spend {
	return &proto.Spend{
		Currency: "USD", Session: ptr(1234.5), Calls: 14, CostedCalls: 12,
		LastTurn: ptr(0.0042), LastTurnCalls: 3, LastTurnCosted: 3,
		Key: &proto.KeyBudget{Spend: 45.5, Limit: ptr(50.0), Remaining: ptr(4.5),
			ResetAt: "2026-11-01T00:00:00Z", Interval: "30d", Currency: "USD", Source: "litellm",
			AsOf: "2026-10-22T11:58:00Z"},
		Limits: []proto.RateLimit{
			{Name: "requests", Limit: ptr(int64(60)), Remaining: ptr(int64(59)), ResetAt: "2026-10-22T12:00:01Z"},
			{Name: "tokens", Limit: ptr(int64(150000)), Remaining: ptr(int64(149984)), ResetAt: "2026-10-22T11:59:00Z"},
		},
	}
}

// valueEnd is where a /context row's value column ends: indent, label, value.
const valueEnd = 2 + ctxLabelW + 9

func TestCostBlockAlignedAndGrouped(t *testing.T) {
	s := contextStats{spend: fullSpend()}
	out := stripANSI(costBlock(&s, spendNow))
	for _, want := range []string{
		"cost & limits",
		"session spend", "1,234.50 USD · 12 of 14 calls priced",
		"last turn", "0.00 USD (0.0042)",
		"key spend", "45.50 USD · this budget period · as of 2m ago",
		"key limit", "50.00 USD",
		"key remaining", "4.50 USD (9%)",
		"key resets", "in 9d 12h · 2026-11-01 00:00 UTC · every 30d",
		"requests left", "59 of 60 (98%) · resets in 1s",
		"tokens left", "149,984 of 150,000 (100%) · reset 1m ago (stale)",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	// Every row's value ends in one column, so the amounts line up on their
	// last digit.
	for _, line := range strings.Split(out, "\n") {
		if !strings.HasPrefix(line, "  ") || strings.Contains(line, "cost & limits") || strings.Contains(line, "this machine") ||
			strings.Contains(line, "reading…") || strings.Contains(line, "/usage spend") || strings.TrimSpace(line) == "" {
			continue
		}
		r := []rune(line)
		if len(r) < valueEnd || r[valueEnd-1] == ' ' || (len(r) > valueEnd && r[valueEnd] != ' ') {
			t.Errorf("value not in its column: %q", line)
		}
	}
}

// The per-model spend budgets set in /context config, and the spend against
// each: the budget named as the reason the run stops on it.
func TestCostBlockModelBudgets(t *testing.T) {
	sp := fullSpend()
	sp.ModelBudgets = []proto.ModelBudgetState{
		{Model: "gpt-5", Currency: "USD", Limit: 20, Spent: 5.5},
		{Model: "claude-opus", Currency: "USD", Limit: 1, Spent: 1.2, Reached: true},
		{Model: "local-llama", Currency: "USD", Spent: 0.002},
	}
	out := stripANSI(costBlock(&contextStats{spend: sp}, spendNow))
	flat := strings.Join(strings.Fields(out), " ")
	for _, want := range []string{
		"gpt-5 5.50 USD of 20.00",
		"claude-opus 1.20 USD of 1.00 · reached — the run stops",
		"local-llama 0.00 USD (0.0020) (no limit)",
	} {
		if !strings.Contains(flat, want) {
			t.Errorf("missing %q in:\n%s", want, flat)
		}
	}
}

// What the endpoint did not report reads "not reported", never 0.
func TestCostBlockNotReported(t *testing.T) {
	for name, sp := range map[string]*proto.Spend{
		"nothing yet":   nil,
		"unpriced":      {Calls: 4},
		"unsupported":   {Calls: 4, KeyUnsupported: true},
		"read failed":   {KeyError: "status 500"},
		"key, no limit": {Key: &proto.KeyBudget{Spend: 2, Currency: "USD"}},
	} {
		t.Run(name, func(t *testing.T) {
			out := stripANSI(costBlock(&contextStats{spend: sp}, spendNow))
			if !strings.Contains(out, "not reported") {
				t.Errorf("no 'not reported' in:\n%s", out)
			}
			for _, line := range strings.Split(out, "\n") {
				if strings.Contains(line, "session spend") || strings.Contains(line, "last turn") ||
					strings.Contains(line, "rate limits") || strings.Contains(line, "key limit") {
					if strings.Contains(line, "0.00") || !strings.Contains(line, "not reported") {
						t.Errorf("unreported value rendered as a number: %q", line)
					}
				}
			}
		})
	}
	out := stripANSI(costBlock(&contextStats{spend: &proto.Spend{KeyUnsupported: true}}, spendNow))
	if !strings.Contains(out, "the endpoint has none") {
		t.Errorf("unsupported not explained:\n%s", out)
	}
}

func TestSpendWarningThresholds(t *testing.T) {
	key := func(remaining, limit float64) *proto.Spend {
		return &proto.Spend{Key: &proto.KeyBudget{Limit: ptr(limit), Remaining: ptr(remaining)}}
	}
	rate := func(remaining, limit int64, reset string) *proto.Spend {
		return &proto.Spend{Limits: []proto.RateLimit{{Name: "requests", Limit: ptr(limit), Remaining: ptr(remaining), ResetAt: reset}}}
	}
	for _, c := range []struct {
		name string
		sp   *proto.Spend
		want string
		loud bool
	}{
		{"none", nil, "", false},
		{"key plenty", key(20, 100), "", false},
		{"key at 10%", key(10, 100), "", false},
		{"key under 10%", key(8, 100), "key budget 8% left", false},
		{"key under 2%", key(1, 100), "key budget 1% left", true},
		{"key empty", key(0, 100), "key budget 0% left", true},
		{"no limit", &proto.Spend{Key: &proto.KeyBudget{Remaining: ptr(1.0)}}, "", false},
		{"rate under 10%", rate(5, 100, "2026-10-22T12:00:30Z"), "requests 5% left", false},
		{"rate empty", rate(0, 100, ""), "requests 0% left", true},
		{"rate reset passed", rate(0, 100, "2026-10-22T11:59:00Z"), "", false},
	} {
		got, loud := spendWarning(c.sp, spendNow)
		if got != c.want || loud != c.loud {
			t.Errorf("%s: got %q loud=%v, want %q loud=%v", c.name, got, loud, c.want, c.loud)
		}
	}
	// The scarcest wins.
	sp := key(8, 100)
	sp.Limits = rate(3, 100, "").Limits
	if got, _ := spendWarning(sp, spendNow); got != "requests 3% left" {
		t.Errorf("scarcest = %q", got)
	}
}

// The wire round trip: a usage event's spend and a spend event both reach
// /context, and absent fields stay absent on the wire.
func TestSpendEventRoundTrip(t *testing.T) {
	sp := fullSpend()
	for _, payload := range []any{&proto.Usage{Spend: sp}, sp} {
		b, err := json.Marshal(proto.NewEvent(payload))
		if err != nil {
			t.Fatal(err)
		}
		var ev map[string]any
		if err := json.Unmarshal(b, &ev); err != nil {
			t.Fatal(err)
		}
		var s contextStats
		s.readSpend(ev)
		if s.spend == nil || *s.spend.Session != 1234.5 || s.spend.Key.Interval != "30d" || len(s.spend.Limits) != 2 {
			t.Errorf("%s: read %+v", ev["type"], s.spend)
		}
	}
	b, _ := json.Marshal(&proto.Spend{Calls: 2})
	for _, absent := range []string{"session_cost", "last_turn_cost", "key", "limits"} {
		if strings.Contains(string(b), `"`+absent+`"`) {
			t.Errorf("unreported %q on the wire: %s", absent, b)
		}
	}
}

// No cost on any call: the hint names the gateway's reason.
func TestCostBlock_NoCostHint(t *testing.T) {
	now := time.Now()
	for _, c := range []struct {
		key  *proto.KeyBudget
		want string
	}{
		{&proto.KeyBudget{Source: "litellm", Currency: "USD"}, "include_cost_in_streaming_usage"},
		{&proto.KeyBudget{Source: "litellm-headers", Currency: "USD"}, "include_cost_in_streaming_usage"},
		{&proto.KeyBudget{Source: "openrouter", Currency: "USD"}, "openrouter.ai"},
		{nil, "sends no cost with its responses"},
	} {
		out := stripANSI(costBlock(&contextStats{spend: &proto.Spend{Calls: 3, Key: c.key}}, now))
		if !strings.Contains(out, c.want) {
			t.Errorf("%+v: no %q in\n%s", c.key, c.want, out)
		}
	}
	// Priced, or nothing sent yet: no hint.
	one := 0.01
	for _, sp := range []*proto.Spend{{Calls: 2, CostedCalls: 2, Session: &one}, {Calls: 0}} {
		if out := stripANSI(costBlock(&contextStats{spend: sp}, now)); strings.Contains(out, "sends no cost") || strings.Contains(out, "include_cost") {
			t.Errorf("hint shown for %+v:\n%s", sp, out)
		}
	}
}

// The rollups (USER 2026-10-28): the session's hour, day and interval, and
// the machine's hour, day, week, month and interval under its all-time
// total; the interval is the key's period when stated, else the last 7 days.
// A key with no reset says its spend is all time.
func TestCostBlockRollups(t *testing.T) {
	sp := fullSpend()
	sp.SessionHour, sp.SessionToday, sp.SessionInterval = ptr(0.25), ptr(1.5), ptr(1234.5)
	sp.Interval, sp.IntervalOfKey = "30d", true
	sp.Ledger = &proto.SpendLedger{Entries: true, Hour: map[string]float64{"USD": 1}, Today: map[string]float64{"USD": 2},
		Week: map[string]float64{"USD": 3}, Month: map[string]float64{"USD": 4}, Year: map[string]float64{"USD": 10}, Interval: map[string]float64{"USD": 5},
		Total: map[string]float64{"USD": 26.43, "credits": 3}}
	out := stripANSI(costBlock(&contextStats{spend: sp}, spendNow) + ledgerBlock(&contextStats{spend: sp}))
	// Each row's label and amount, spaces collapsed.
	flat := strings.Join(strings.Fields(out), " ")
	for _, want := range []string{
		"calls priced this hour 0.25 USD today 1.50 USD key period (30d) 1,234.50 USD last turn",
		"machine spend 26.43 USD + 3 credits · all time",
		"this hour 1.00 USD today 2.00 USD this week 3.00 USD this month 4.00 USD this year 10.00 USD key period (30d) 5.00 USD",
	} {
		if !strings.Contains(flat, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	for _, line := range strings.Split(out, "\n") {
		if !strings.HasPrefix(line, "  ") || strings.Contains(line, "cost & limits") || strings.Contains(line, "this machine") ||
			strings.Contains(line, "reading…") || strings.Contains(line, "/usage spend") || strings.TrimSpace(line) == "" {
			continue
		}
		if r := []rune(line); len(r) < valueEnd || r[valueEnd-1] == ' ' {
			t.Errorf("value not in its column: %q", line)
		}
	}
	sp.IntervalOfKey, sp.Interval = false, "7d"
	sp.Key = &proto.KeyBudget{Spend: 2, Currency: "USD"}
	out = stripANSI(costBlock(&contextStats{spend: sp}, spendNow) + ledgerBlock(&contextStats{spend: sp}))
	if !strings.Contains(out, "last 7d") || !strings.Contains(out, "all time (no reset stated)") {
		t.Errorf("no 7d interval or all-time key spend:\n%s", out)
	}
}

// The Spend tab's by-model token table: a column per measure, processed is the
// prompt less the cached part, and it shows for a machine whose models report
// no cost.
func TestLedgerBlockModelTokens(t *testing.T) {
	sp := &proto.Spend{Models: []proto.ModelTokens{
		{Model: "big", Requests: 12, Prompt: 5000, Cached: 3000, Completion: 700},
		{Model: "small", Requests: 1, Prompt: 80, Completion: 9},
	}}
	out := stripANSI(ledgerBlock(&contextStats{spend: sp}))
	flat := strings.Join(strings.Fields(out), " ")
	for _, want := range []string{
		"requests cached processed generated",
		"big 12 3.0k 2.0k 700",
		"small 1 0 80 9",
	} {
		if !strings.Contains(flat, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(stripANSI(ledgerBlock(&contextStats{spend: &proto.Spend{}})), "by model, tokens") {
		t.Error("an empty table should not show")
	}
	// A Spend event without the table (a budget poll) keeps the last one.
	s := &contextStats{spend: sp}
	s.readSpend(map[string]any{"type": "spend", "calls": float64(1)})
	if len(s.spend.Models) != 2 {
		t.Errorf("models lost: %+v", s.spend)
	}
}

// The Spend tab opens on the month's spend and budget as the engine worded
// them, "reading…" until it answers.
func TestLedgerBlockSpendReport(t *testing.T) {
	s := &contextStats{}
	if out := stripANSI(ledgerBlock(s)); !strings.Contains(out, "reading…") {
		t.Errorf("no placeholder:\n%s", out)
	}
	v := newVtui(80, 24)
	v.event(map[string]any{"type": "spend_report", "text": "spend: $12.00 billed since Nov 1 · $88.00 left of your $100.00 budget"})
	out := stripANSI(ledgerBlock(&v.m.ctxStats))
	if !strings.Contains(out, "$12.00 billed since Nov 1 · $88.00 left") || strings.Contains(out, "spend: $12") {
		t.Errorf("report not shown, or its prefix kept:\n%s", out)
	}
}

// The by-model table has a closed column: plan items the model closed.
func TestModelTokensBlock_Closed(t *testing.T) {
	out := stripANSI(modelTokensBlock([]proto.ModelTokens{{Model: "big", Requests: 2, Completion: 7, Closed: 3}}))
	if !strings.Contains(out, "closed") {
		t.Fatalf("no closed column: %q", out)
	}
	if row := out[strings.LastIndex(out, "big"):]; !strings.HasSuffix(strings.TrimRight(row, " \n"), "3") {
		t.Errorf("row %q does not end in the closed count", row)
	}
}

// Values in the billions neither overflow nor run together: tokens are
// humanized and every column keeps at least two spaces of separation.
func TestModelTokensBlock_Huge(t *testing.T) {
	out := stripANSI(modelTokensBlock([]proto.ModelTokens{
		{Model: "~deepseek/deepseek-flash-long-name", Requests: 56117, Cached: 5497362718, Prompt: 5497362718 + 294047097, Completion: 37316924},
		{Model: "google/gemini-4-hydro-long-name", Requests: 1851, Cached: 201887409, Prompt: 201887409 + 35892171, Completion: 689801},
	}))
	lines := strings.Split(out, "\n")
	rows := lines[len(lines)-2:]
	if got := strings.Fields(rows[0]); strings.Join(got[1:], " ") != "56,117 5.5B 294M 37.3M 0" {
		t.Errorf("row 1: %q", rows[0])
	}
	if got := strings.Fields(rows[1]); strings.Join(got[1:], " ") != "1,851 202M 35.9M 689.8k 0" {
		t.Errorf("row 2: %q", rows[1])
	}
	for _, r := range rows {
		if strings.Contains(r, "56,1175") || len(strings.Fields(r)) != 6 {
			t.Errorf("columns ran together: %q", r)
		}
	}
	head := lines[len(lines)-3]
	if len([]rune(strings.TrimRight(head, " "))) != len([]rune(rows[0])) {
		t.Errorf("header %q and row %q differ in width", head, rows[0])
	}
}
