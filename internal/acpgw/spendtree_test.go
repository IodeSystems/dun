package acpgw

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/proto"
)

// Spend through the host's tree (docs/notes/stream-children.md, phase c):
// /usage reads the ledger as it is and rolls a stream's rounds into the
// ask that started it, by the gateway's model source, at read. The ledger
// is a dun harness's: by dund's ids, which are the model's for a dun
// session.

func spendTreeLedger(t *testing.T) (dir string, day time.Time) {
	t.Helper()
	dir = t.TempDir()
	l := harness.NewStatsLedger(dir)
	day = time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC)
	at := func(h int) time.Time { return day.Add(time.Duration(h) * time.Hour) }
	for _, r := range []harness.RoundStat{
		{Time: at(1), Session: "ask1", Prompt: 10, Cost: 1, Currency: "USD", Costed: true},
		{Time: at(2), Session: "ask1", Child: "child#1", Prompt: 20, Cost: 0.5, Currency: "USD", Costed: true},
		{Time: at(3), Session: "kid1", Prompt: 30, Cost: 2, Currency: "USD", Costed: true},
		{Time: at(4), Session: "own1", Prompt: 40, Cost: 4, Currency: "USD", Costed: true},
	} {
		if err := l.Append(r); err != nil {
			t.Fatal(err)
		}
	}
	return dir, day
}

func getUsage(t *testing.T, base, query string, into any) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, base+"/usage?"+query, nil)
	req.Header.Set("Authorization", "Bearer tok")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || json.Unmarshal(b, into) != nil {
		t.Fatalf("%s: %d %s", query, resp.StatusCode, b)
	}
}

// asksOf is kind=spend's asks, each with its chats: "ask1/ask1/ask1.1/kid1".
func asksOf(h hostSpend) map[string]string {
	out := map[string]string{}
	for _, c := range h.Contexts {
		for _, a := range c.Asks {
			row := ""
			for _, ch := range a.Chats {
				row += "/" + ch.Chat
			}
			out[a.Root] = row
		}
	}
	return out
}

// The model as the gateway last put it names kid1's starter, ask1, and
// own1's spawner as the person: the ask's spend holds its stream's, its
// own part apart; the stream is its own figure under the ask, no ask of
// its own; a plan owner the person started stays an ask.
func TestUsageReadsSpendThroughTheModelsTree(t *testing.T) {
	t.Parallel()
	s, hs := newTestServer(t)
	dir, day := spendTreeLedger(t)
	s.UsageStatsDir = dir
	put, _ := json.Marshal(proto.ModelInput{Sessions: []proto.ModelSession{
		{ID: "ask1"}, {ID: "ask1.1", SpawnedBy: "ask1"}, {ID: "kid1", SpawnedBy: "ask1"}, {ID: "own1", SpawnedBy: proto.PlanOwnerOf},
	}})
	s.model.mu.Lock()
	s.model.lastPut = string(put)
	s.model.mu.Unlock()
	win := url.Values{"since": {day.Format(time.RFC3339)}, "until": {day.Add(24 * time.Hour).Format(time.RFC3339)}}

	var ask chatSpend
	getUsage(t, hs.URL, "kind=chat&session=ask1&"+win.Encode(), &ask)
	if ask.Own.Cost != 1 || ask.All.Cost != 3.5 || len(ask.Chats) != 3 || ask.Chats[2].Chat != "kid1" || ask.Chats[2].Parent != "ask1" {
		t.Errorf("the ask: %+v", ask)
	}
	var kid chatSpend
	getUsage(t, hs.URL, "kind=chat&session=kid1&"+win.Encode(), &kid)
	if kid.Parent != "ask1" || kid.Own.Cost != 2 || kid.All.Cost != 2 || len(kid.Chats) != 1 {
		t.Errorf("the stream: %+v", kid)
	}
	var host hostSpend
	getUsage(t, hs.URL, "kind=spend&"+win.Encode(), &host)
	if got := asksOf(host); len(got) != 2 || got["ask1"] != "/ask1/ask1.1/kid1" || got["own1"] != "/own1" {
		t.Errorf("by ask: %v", got)
	}
	if host.Total.Cost != 7.5 || host.Total.Rounds != 4 {
		t.Errorf("the host's total: %+v", host.Total)
	}
}

// Rollback, and a gateway that has put no model yet with no starter in
// its logs: no tree, the figures as before, the stream an ask of its own.
// Then the source read now (no put yet): a dun session's log naming its
// starter puts its spend under the starter's.
func TestUsageWithNoTreeIsAsBeforeAndReadsTheSourceWithNoPut(t *testing.T) {
	t.Parallel()
	uh := t.TempDir()
	bin := filepath.Join(uh, ".local", "bin")
	fakeBin(t, bin, "dun", fakeDunEnv("v0.26.0", filepath.Join(t.TempDir(), "starts")))
	d := testDetector(t, t.TempDir(), uh, bin)
	rows := d.Detect(context.Background(), Config{}, LookAnswer)
	if len(rows) != 1 || !rows[0].OK() {
		t.Fatalf("detection: %+v", rows)
	}
	id := rows[0].ID
	s, hs := newTestServer(t)
	s.Home = t.TempDir()
	s.mcpx.dund, s.mcpx.dunServers = nil, nil
	s.dmu.Lock()
	s.det = &detection{d: d, stamp: "before"}
	s.dmu.Unlock()
	dir, day := spendTreeLedger(t)
	s.UsageStatsDir = dir
	win := url.Values{"since": {day.Format(time.RFC3339)}, "until": {day.Add(24 * time.Hour).Format(time.RFC3339)}}

	var host hostSpend
	getUsage(t, hs.URL, "kind=spend&"+win.Encode(), &host)
	if got := asksOf(host); len(got) != 3 || got["kid1"] != "/kid1" || got["ask1"] != "/ask1/ask1.1" {
		t.Errorf("no tree: %v", got)
	}
	var ask chatSpend
	getUsage(t, hs.URL, "kind=chat&session=ask1&"+win.Encode(), &ask)
	if ask.All.Cost != 1.5 {
		t.Errorf("no tree, the ask: %+v", ask)
	}

	logs := filepath.Join(s.Home, "logs", id)
	if err := os.MkdirAll(logs, 0o700); err != nil {
		t.Fatal(err)
	}
	line := func(sid string) string {
		return `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + sid + `","update":{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"hi"}}}}` + "\n"
	}
	_ = os.WriteFile(filepath.Join(logs, "ask1.jsonl"), []byte(`{"dunacpLog":1,"sessionId":"ask1","cwd":"/w"}`+"\n"+line("ask1")), 0o600)
	_ = os.WriteFile(filepath.Join(logs, "kid1.jsonl"), []byte(`{"dunacpLog":1,"sessionId":"kid1","cwd":"/w/sub","spawnedBy":"`+id+`:ask1"}`+"\n"+line("kid1")), 0o600)
	host = hostSpend{}
	getUsage(t, hs.URL, "kind=spend&"+win.Encode(), &host)
	if got := asksOf(host); len(got) != 2 || got["ask1"] != "/ask1/ask1.1/kid1" {
		t.Errorf("the source read now: %v", got)
	}
}
