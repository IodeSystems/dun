package acpgw

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/harness"
)

// The /usage route totals a session, a run (one of its turns) and a
// period from the stats ledger: tokens and cost, as the ledger reported
// them.
func TestUsageRouteTotalsASessionARunAndAPeriod(t *testing.T) {
	t.Parallel()
	s, hs := newTestServer(t)
	dir := t.TempDir()
	s.UsageStatsDir = dir
	l := harness.NewStatsLedger(dir)
	now := time.Now()
	rows := []harness.RoundStat{
		{Time: now.Add(-time.Hour), Session: "s1", Turn: 1, Prompt: 100, Cached: 40, Completion: 10, Cost: 0.01, Currency: "USD", Costed: true},
		{Time: now.Add(-30 * time.Minute), Session: "s1", Turn: 1, Prompt: 200, Completion: 20},
		{Time: now, Session: "s1", Turn: 2, Prompt: 300, CacheWrite: 5, Completion: 30, Cost: 0.03, Currency: "USD", Costed: true},
		{Time: now, Session: "s2", Turn: 1, Prompt: 50, Completion: 5, Cost: 0.5, Currency: "USD", Costed: true},
	}
	for _, r := range rows {
		if err := l.Append(r); err != nil {
			t.Fatal(err)
		}
	}
	do := func(query string) (int, harness.UsageTotals, string) {
		t.Helper()
		req, _ := http.NewRequest(http.MethodGet, hs.URL+"/usage?"+query, nil)
		req.Header.Set("Authorization", "Bearer tok")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		var tot harness.UsageTotals
		if resp.StatusCode == http.StatusOK {
			if err := json.Unmarshal(b, &tot); err != nil {
				t.Fatalf("%s: %v (%s)", query, err, b)
			}
		}
		return resp.StatusCode, tot, string(b)
	}

	if c, tot, _ := do("kind=session&session=s1"); c != 200 || tot.Rounds != 3 || tot.Prompt != 600 || tot.Cached != 40 || tot.CacheWrite != 5 || tot.Completion != 60 || tot.Cost != 0.04 || tot.Currency != "USD" || tot.Costed != 2 {
		t.Errorf("session: %d %+v", c, tot)
	}
	if c, tot, _ := do("kind=run&session=s1&turn=1"); c != 200 || tot.Rounds != 2 || tot.Prompt != 300 || tot.Completion != 30 || tot.Cost != 0.01 || tot.Costed != 1 {
		t.Errorf("run 1: %d %+v", c, tot)
	}
	if c, tot, _ := do("kind=run&session=s1&turn=2"); c != 200 || tot.Rounds != 1 || tot.Prompt != 300 || tot.Cost != 0.03 {
		t.Errorf("run 2: %d %+v", c, tot)
	}
	// The period covers both sessions, [since, until).
	q := url.Values{"kind": {"period"}, "since": {now.Add(-2 * time.Hour).Format(time.RFC3339)}, "until": {now.Add(time.Hour).Format(time.RFC3339)}}
	if c, tot, _ := do(q.Encode()); c != 200 || tot.Rounds != 4 || tot.Prompt != 650 || tot.Completion != 65 || tot.Cost != 0.54 || tot.Costed != 3 {
		t.Errorf("period: %d %+v", c, tot)
	}
	if c, _, _ := do("kind=period&since=not-a-time"); c != http.StatusBadRequest {
		t.Errorf("bad since: %d", c)
	}
	if c, _, _ := do("kind=run&session=s1"); c != http.StatusBadRequest {
		t.Errorf("run without turn: %d", c)
	}
}

// /usage adds no figure the ledger does not report: an uncosted figure
// carries no cost, a figure the ledger has nothing for is empty, and a
// mixed-currency period does not fold currencies into one cost.
func TestUsageRouteCarriesNoFigureTheLedgerDoesNotReport(t *testing.T) {
	t.Parallel()
	s, hs := newTestServer(t)
	dir := t.TempDir()
	s.UsageStatsDir = dir
	l := harness.NewStatsLedger(dir)
	now := time.Now()
	for _, r := range []harness.RoundStat{
		{Time: now, Session: "uncosted", Turn: 1, Prompt: 100, Completion: 10},
		{Time: now, Session: "mixed", Turn: 1, Prompt: 10, Completion: 1, Cost: 1.0, Currency: "USD", Costed: true},
		{Time: now, Session: "mixed", Turn: 1, Prompt: 10, Completion: 1, Cost: 2.0, Currency: "EUR", Costed: true},
	} {
		if err := l.Append(r); err != nil {
			t.Fatal(err)
		}
	}
	get := func(query string) (int, harness.UsageTotals, string) {
		t.Helper()
		req, _ := http.NewRequest(http.MethodGet, hs.URL+"/usage?"+query, nil)
		req.Header.Set("Authorization", "Bearer tok")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		var tot harness.UsageTotals
		_ = json.Unmarshal(b, &tot)
		return resp.StatusCode, tot, string(b)
	}

	// Uncosted: tokens only. No cost, no currency, no costed rounds —
	// and the words "cost"/"currency" do not appear in the answer.
	if c, tot, raw := get("kind=session&session=uncosted"); c != 200 || tot.Prompt != 100 || tot.Cost != 0 || tot.Currency != "" || tot.Costed != 0 || strings.Contains(raw, `"cost"`) || strings.Contains(raw, `"currency"`) {
		t.Errorf("uncosted: %d %+v %s", c, tot, raw)
	}
	// Unknown session: empty, not invented.
	if c, tot, _ := get("kind=session&session=nope"); c != 200 || tot.Rounds != 0 || tot.Prompt != 0 || tot.Cost != 0 {
		t.Errorf("unknown: %d %+v", c, tot)
	}
	// Mixed: cost is the USD rounds only, flagged mixed; the EUR cost
	// is not added into it.
	if c, tot, _ := get("kind=run&session=mixed&turn=1"); c != 200 || tot.Costed != 2 || tot.Cost != 1.0 || tot.Currency != "USD" || !tot.Mixed {
		t.Errorf("mixed: %d %+v", c, tot)
	}
	// Unauthenticated: no figures at all.
	req, _ := http.NewRequest(http.MethodGet, hs.URL+"/usage?kind=session&session=uncosted", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("unauthenticated: %d", resp.StatusCode)
	}
}

// /usage kind=chat and kind=spend: spend partitioned by chat, in a
// window. A chat's figure is its own and, rolled up, its sub-chats'; the
// host's is by context (the folder its log names), then ask, then chat.
// Nothing the ledger did not report: an uncosted round has no cost, and
// currencies are kept apart.
func TestUsageRouteSpendsByChatInAWindow(t *testing.T) {
	t.Parallel()
	s, hs := newTestServer(t)
	dir := t.TempDir()
	s.UsageStatsDir = dir
	s.Home = t.TempDir()
	logs := filepath.Join(s.Home, "logs", "fake")
	if err := os.MkdirAll(logs, 0o700); err != nil {
		t.Fatal(err)
	}
	for sid, cwd := range map[string]string{"a": "/w/one", "b": "/w/one", "c": "/w/two"} {
		h, _ := json.Marshal(logHeader{Version: 1, SessionID: sid, Cwd: cwd})
		if err := os.WriteFile(filepath.Join(logs, logFileName(sid)), append(h, '\n'), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	l := harness.NewStatsLedger(dir)
	day := time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC)
	at := func(h int) time.Time { return day.Add(time.Duration(h) * time.Hour) }
	for _, r := range []harness.RoundStat{
		{Time: at(-2), Session: "a", Prompt: 1, Completion: 1, Cost: 9, Currency: "USD", Costed: true},
		{Time: at(1), Session: "a", Prompt: 10, Completion: 1, Cost: 0.5, Currency: "USD", Costed: true},
		{Time: at(2), Session: "a", Child: "child#1", Prompt: 20, Completion: 2, Cost: 0.25, Currency: "USD", Costed: true},
		{Time: at(3), Session: "b", Prompt: 30, Completion: 3}, // uncosted
		{Time: at(4), Session: "c", Prompt: 40, Completion: 4, Cost: 3, Currency: "EUR", Costed: true},
		{Time: at(5), Session: "z", Prompt: 5, Completion: 1, Cost: 0.125, Currency: "USD", Costed: true}, // no log here
	} {
		if err := l.Append(r); err != nil {
			t.Fatal(err)
		}
	}
	get := func(query string, into any) int {
		t.Helper()
		req, _ := http.NewRequest(http.MethodGet, hs.URL+"/usage?"+query, nil)
		req.Header.Set("Authorization", "Bearer tok")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		if resp.StatusCode == http.StatusOK && into != nil {
			if err := json.Unmarshal(b, into); err != nil {
				t.Fatalf("%s: %v (%s)", query, err, b)
			}
		}
		return resp.StatusCode
	}
	win := url.Values{"since": {day.Format(time.RFC3339)}, "until": {day.Add(24 * time.Hour).Format(time.RFC3339)}}

	q := url.Values{"kind": {"chat"}, "session": {"a"}, "since": win["since"], "until": win["until"]}
	var chat chatSpend
	if c := get(q.Encode(), &chat); c != 200 || chat.Chat != "a" || chat.Own.Cost != 0.5 || chat.All.Cost != 0.75 || chat.All.Rounds != 2 || len(chat.Chats) != 2 || chat.Chats[1].Chat != "a.1" || chat.Chats[1].Parent != "a" {
		t.Errorf("chat a today: %d %+v", c, chat)
	}
	var allTime chatSpend
	if c := get("kind=chat&session=a", &allTime); c != 200 || allTime.All.Cost != 9.75 || !allTime.Since.IsZero() {
		t.Errorf("chat a, all time: %d %+v", c, allTime)
	}
	var sub chatSpend
	if c := get("kind=chat&session=a.1", &sub); c != 200 || sub.Parent != "a" || sub.Own.Cost != 0.25 || sub.All.Cost != 0.25 || len(sub.Chats) != 1 {
		t.Errorf("chat a.1: %d %+v", c, sub)
	}

	q = url.Values{"kind": {"spend"}, "since": win["since"], "until": win["until"]}
	var host hostSpend
	if c := get(q.Encode(), &host); c != 200 {
		t.Fatalf("spend: %d", c)
	}
	if host.Total.Rounds != 5 || !host.Total.Mixed || host.Total.Costs["USD"] != 0.875 || host.Total.Costs["EUR"] != 3 {
		t.Errorf("host total: %+v", host.Total)
	}
	var got []string
	for _, c := range host.Contexts {
		row := c.Context + ":"
		for _, a := range c.Asks {
			row += " " + a.Root + "@" + a.Agent
			for _, ch := range a.Chats {
				row += "/" + ch.Chat
			}
		}
		got = append(got, row)
	}
	want := []string{"/w/two: c@fake/c", "/w/one: a@fake/a/a.1 b@fake/b", ": z@/z"}
	if strings.Join(got, " | ") != strings.Join(want, " | ") {
		t.Errorf("partition:\n got %v\nwant %v", got, want)
	}
	one := host.Contexts[1]
	if one.Total.Cost != 0.75 || one.Total.Currency != "USD" || one.Total.Rounds != 3 || one.Total.Costed != 2 {
		t.Errorf("/w/one: %+v", one.Total)
	}
	if b := one.Asks[1]; b.Total.Costed != 0 || b.Total.Currency != "" || b.Total.Cost != 0 || b.Total.Rounds != 1 {
		t.Errorf("b, uncosted: %+v", b.Total)
	}

	for _, bad := range []string{"kind=chat", "kind=chat&session=a&since=nope", "kind=spend&since=2026-12-23T00:00:00Z&until=2026-12-22T00:00:00Z"} {
		if c := get(bad, nil); c != http.StatusBadRequest {
			t.Errorf("%s: %d", bad, c)
		}
	}
}
