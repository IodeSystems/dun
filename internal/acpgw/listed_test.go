package acpgw

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// fakeListEnv is a JSON file of session/list rows: with it the fake agent
// offers session/list (two rows a page) and session/fork, and loads the
// listed sessions and its forks with a replay.
const fakeListEnv = "ACPGW_FAKE_LIST"

func fakeListCaps(caps map[string]any) map[string]any {
	if os.Getenv(fakeListEnv) == "" {
		return caps
	}
	caps["loadSession"] = true
	sc, _ := caps["sessionCapabilities"].(map[string]any)
	if sc == nil {
		sc = map[string]any{}
	}
	sc["list"], sc["fork"] = map[string]any{}, map[string]any{}
	caps["sessionCapabilities"] = sc
	return caps
}

func fakeListRows() []map[string]any {
	var rows []map[string]any
	b, _ := os.ReadFile(os.Getenv(fakeListEnv))
	_ = json.Unmarshal(b, &rows)
	return rows
}

// fakeListed answers session/list and session/fork.
func fakeListed(send func(map[string]any), update func(string, string), id json.RawMessage, method string, params json.RawMessage) {
	var p struct {
		Cursor    string `json:"cursor"`
		SessionID string `json:"sessionId"`
	}
	_ = json.Unmarshal(params, &p)
	if os.Getenv(fakeListEnv) == "" {
		send(map[string]any{"id": id, "error": map[string]any{"code": -32601, "message": "Method not found: " + method}})
		return
	}
	if method == "session/fork" {
		send(map[string]any{"id": id, "result": map[string]any{"sessionId": "fork-" + p.SessionID}})
		return
	}
	rows := fakeListRows()
	off, _ := strconv.Atoi(strings.TrimPrefix(p.Cursor, "offset:"))
	end := min(off+2, len(rows))
	res := map[string]any{"sessions": rows[min(off, len(rows)):end]}
	if end < len(rows) {
		res["nextCursor"] = fmt.Sprintf("offset:%d", end)
	}
	send(map[string]any{"id": id, "result": res})
}

// fakeListedLoad loads a listed session or a fork, with a replay.
func fakeListedLoad(send func(map[string]any), update func(string, string), id json.RawMessage, sid string) bool {
	if os.Getenv(fakeListEnv) == "" {
		return false
	}
	known := strings.HasPrefix(sid, "fork-")
	for _, r := range fakeListRows() {
		known = known || r["sessionId"] == sid
	}
	if !known {
		return false
	}
	if src, ok := strings.CutPrefix(sid, "fork-"); ok {
		update(sid, "history of "+src+" (forked)")
	} else {
		update(sid, "history of "+sid)
	}
	send(map[string]any{"id": id, "result": map[string]any{"modes": map[string]any{"currentModeId": "code", "availableModes": []any{map[string]any{"id": "code", "name": "Code"}}}}})
	return true
}

// A Claude agent's own sessions are listed (paged), marked Claude, in use
// when Claude Code's live registry holds one or it changed just now;
// opening one is session/load with its history; forking one is a new
// session with the conversation so far, the original left alone.
func TestListedSessions(t *testing.T) {
	listedTTL = 0
	t.Cleanup(func() { listedTTL = 10 * time.Second })
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	rowsFile, config := filepath.Join(dir, "rows.json"), filepath.Join(dir, "claude")
	now := time.Now().UTC()
	rows := []map[string]any{
		{"sessionId": "c-recent", "cwd": "/w/a", "title": "Fix the\nflaky test", "updatedAt": now.Add(-30 * time.Second).Format(time.RFC3339)},
		{"sessionId": "c-held", "cwd": "/w/a", "title": "Held by IntelliJ", "updatedAt": now.Add(-time.Hour).Format(time.RFC3339)},
		{"sessionId": "c-old", "cwd": "/w/b", "title": "An old one", "updatedAt": now.Add(-48 * time.Hour).Format(time.RFC3339)},
		{"sessionId": "c-stale", "cwd": "/w/b", "title": "Its process is gone", "updatedAt": now.Add(-50 * time.Hour).Format(time.RFC3339)},
		{"sessionId": "c-5", "cwd": "/w/c", "updatedAt": now.Add(-60 * time.Hour).Format(time.RFC3339)},
	}
	b, _ := json.Marshal(rows)
	if err := os.WriteFile(rowsFile, b, 0o600); err != nil {
		t.Fatal(err)
	}
	// Claude Code's live registry: this test's own process holds c-held; a
	// dead pid "holds" c-stale; a wrong pid and a stranger file are skipped.
	reg := filepath.Join(config, "sessions")
	_ = os.MkdirAll(reg, 0o700)
	me := os.Getpid()
	write := func(name string, v map[string]any) {
		b, _ := json.Marshal(v)
		_ = os.WriteFile(filepath.Join(reg, name), b, 0o600)
	}
	write(fmt.Sprintf("%d.json", me), map[string]any{"pid": me, "sessionId": "c-held", "status": "busy", "entrypoint": "sdk-ts",
		"procStart": procStart(me), "pidDomain": pidDomain(), "updatedAt": now.UnixMilli()})
	write("999999999.json", map[string]any{"pid": 999999999, "sessionId": "c-stale", "status": "idle"})
	write("1.json", map[string]any{"pid": 2, "sessionId": "c-old"})
	write("x.json", map[string]any{"pid": me, "sessionId": "c-old"})

	cfg := Config{Agents: map[string]AgentConfig{"claude": {Command: exe, Env: map[string]string{fakeAgentEnv: "1", fakeListEnv: rowsFile,
		fakeNameEnv: "@agentclientprotocol/claude-agent-acp", "CLAUDE_CONFIG_DIR": config}}}}
	s := NewServer(cfg, "tok", t.Logf)
	s.Home = t.TempDir()
	hs := httptest.NewServer(s)
	t.Cleanup(func() { hs.Close(); s.Close() })
	d := dialAgent(t, hs, "claude")
	d.init()

	a := getSessions(t, hs, "?agents=3")
	if i := a.Listed["claude"]; i == nil || i.Asked != 3 || !i.More || i.Shown != 3 {
		t.Fatalf("listed: %+v", a.Listed)
	}
	a = getSessions(t, hs, "")
	if r, ok := rowOf(a, "c-recent"); !ok || !r.Listed || r.Source != "Claude" || r.Status != "recent" || !r.InUse || r.Title != "Fix the flaky test" || r.Agent != "claude" {
		t.Errorf("recent: %+v", r)
	}
	if r, _ := rowOf(a, "c-held"); r.Status != "live" || !r.InUse || r.State != "busy" || len(r.Clients) != 1 || r.Clients[0] != "sdk-ts" {
		t.Errorf("held: %+v", r)
	}
	if r, _ := rowOf(a, "c-old"); r.Status != "saved" || r.InUse {
		t.Errorf("old: %+v", r)
	}
	if r, _ := rowOf(a, "c-stale"); r.Status != "saved" || r.InUse {
		t.Errorf("stale: %+v", r)
	}
	if _, ok := rowOf(a, "c-5"); !ok {
		t.Error("the last page was not read")
	}

	// Opening a saved one: session/load, its history.
	g, seen := d.load("c-old", "/tmp")
	if g.Error != nil || !strings.Contains(paramsText(seen), "history of c-old") {
		t.Fatalf("load: %s %s", g.Error, paramsText(seen))
	}
	if r, _ := rowOf(getSessions(t, hs, ""), "c-old"); r.Listed || !r.Live {
		t.Errorf("opened, it is the gateway's: %+v", r)
	}

	// Forking one in use: a new session, with the conversation so far.
	id := d.request("session/fork", map[string]any{"sessionId": "c-held", "cwd": "/tmp", "mcpServers": []any{}})
	g, seen = d.until("fork answer", isResponse(id))
	var res struct {
		SessionID string `json:"sessionId"`
	}
	_ = json.Unmarshal(g.Result, &res)
	if g.Error != nil || res.SessionID != "fork-c-held" || !strings.Contains(paramsText(seen), "history of c-held (forked)") {
		t.Fatalf("fork: %s %s %s", g.Result, g.Error, paramsText(seen))
	}
	if !strings.Contains(paramsText(d.promptAll("fork-c-held", "hello")), "hi") {
		t.Error("the fork does not answer")
	}
	a = getSessions(t, hs, "")
	if r, _ := rowOf(a, "c-held"); !r.Listed || !r.InUse {
		t.Errorf("the original is left alone: %+v", r)
	}
	if r, ok := rowOf(a, "fork-c-held"); !ok || r.Listed || !r.Live {
		t.Errorf("the fork: %+v", r)
	}
	// A desk that loads the fork again gets its history from the log.
	d2 := dialAgent(t, hs, "claude")
	d2.init()
	if g, seen := d2.load("fork-c-held", "/tmp"); g.Error != nil || !strings.Contains(paramsText(seen), "history of c-held (forked)") {
		t.Errorf("second desk: %s %s", g.Error, paramsText(seen))
	}
}

func paramsText(gs []got) string {
	var b strings.Builder
	for _, g := range gs {
		b.Write(g.Params)
	}
	return b.String()
}
