package acpgw

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/harness"
)

// The /usage route totals a session, a run (one of its turns) and a
// period from the stats ledger: tokens and cost, as the ledger reported
// them.
func TestUsageRouteTotalsASessionARunAndAPeriod(t *testing.T) {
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
