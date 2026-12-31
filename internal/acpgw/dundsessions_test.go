package acpgw

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/dun/proto"
)

const (
	// fakeDunSessionsEnv is the JSON rows the fake's `sessions` prints;
	// fakeDunArgsEnv where it appends its arguments.
	fakeDunSessionsEnv = "ACPGW_FAKE_DUN_SESSIONS"
	fakeDunArgsEnv     = "ACPGW_FAKE_DUN_ARGS"
)

// fakeDunSessions is `dun sessions --all --json -n N` for the fake agent:
// the rows in $ACPGW_FAKE_DUN_SESSIONS, the first N.
func fakeDunSessions() {
	if f := os.Getenv(fakeDunArgsEnv); f != "" {
		if fh, err := os.OpenFile(f, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
			fmt.Fprintln(fh, strings.Join(os.Args[1:], " "))
			fh.Close()
		}
	}
	b, err := os.ReadFile(os.Getenv(fakeDunSessionsEnv))
	if err != nil {
		fmt.Fprintln(os.Stderr, "dun sessions: no rows")
		os.Exit(1)
	}
	var rows []json.RawMessage
	_ = json.Unmarshal(b, &rows)
	n := len(rows)
	if i := slices.Index(os.Args, "-n"); i > 0 && i+1 < len(os.Args) {
		if v, err := strconv.Atoi(os.Args[i+1]); err == nil && v > 0 && v < n {
			n = v
		}
	}
	_ = json.NewEncoder(os.Stdout).Encode(map[string]any{"sessions": rows[:n], "total": len(rows), "dund": true})
}

type dundRowsT []map[string]any

func writeRows(t *testing.T, path string, rows dundRowsT) {
	t.Helper()
	b, _ := json.Marshal(rows)
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

type sessionsAnswer struct {
	Sessions []loggedSession
	Dund     *dundInfo
	Listed   map[string]*listedInfo
}

func getSessions(t *testing.T, hs *httptest.Server, q string) sessionsAnswer {
	t.Helper()
	req, _ := http.NewRequest("GET", hs.URL+"/sessions"+q, nil)
	req.Header.Set("Authorization", "Bearer tok")
	r, err := http.DefaultClient.Do(req)
	if err != nil || r.StatusCode != 200 {
		t.Fatalf("/sessions: %v %v", r, err)
	}
	defer r.Body.Close()
	var a sessionsAnswer
	if err := json.NewDecoder(r.Body).Decode(&a); err != nil {
		t.Fatal(err)
	}
	return a
}

func rowOf(a sessionsAnswer, id string) (loggedSession, bool) {
	for _, r := range a.Sessions {
		if r.SessionID == id {
			return r, true
		}
	}
	return loggedSession{}, false
}

// dund's sessions are listed beside the gateway's, marked by who started
// them, deduped with the gateway's own dun sessions, asked for N at a
// time; opening one is a session/load on the dun agent, whose replay
// reaches the desk; a load dun refuses says why.
func TestDundSessions(t *testing.T) {
	dundTTL = 0
	t.Cleanup(func() { dundTTL = 5 * time.Second })
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	rowsFile, argsFile := filepath.Join(dir, "rows.json"), filepath.Join(dir, "args")
	yes := true
	cfg := Config{Agents: map[string]AgentConfig{
		"fake": {Command: exe, Dun: &yes, Env: map[string]string{fakeAgentEnv: "1", fakeLoadEnv: "1",
			fakeDunSessionsEnv: rowsFile, fakeDunArgsEnv: argsFile}},
		"other": {Command: exe, Env: map[string]string{fakeAgentEnv: "1"}},
	}}
	s := NewServer(cfg, "tok", t.Logf)
	s.Home = t.TempDir()
	hs := httptest.NewServer(s)
	t.Cleanup(func() { hs.Close(); s.Close() })

	d := dial(t, hs)
	d.init()
	mine := d.newSessionIn(t.TempDir()) // the gateway's own dun session: dund lists it too

	now := time.Now().UTC()
	ws := t.TempDir()
	at := func(ago time.Duration) string { return now.Add(-ago).Format(time.RFC3339) }
	writeRows(t, rowsFile, dundRowsT{
		{"id": "live-1", "workspace": ws, "status": "running", "last_active": at(time.Minute), "last_request": "fix the\nbuild", "attached": 1, "state": "busy",
			"clients": []any{map[string]any{"kind": "acp", "name": "IntelliJ IDEA 2026.3"}}, "origin": map[string]any{"kind": "acp", "name": "IntelliJ IDEA 2026.3"}},
		{"id": mine, "workspace": "/tmp", "status": "running", "last_active": at(2 * time.Minute), "attached": 2, "spawned_by": "live-1",
			"clients": []any{map[string]any{"kind": "acp", "name": "dun-acp"}, map[string]any{"kind": "tui"}}},
		{"id": "idle-1", "workspace": ws, "status": "running", "last_active": at(time.Hour), "last_request": "tests", "state": "idle", "origin": map[string]any{"kind": "tui"}},
		{"id": "saved-1", "workspace": ws, "status": "saved", "last_active": at(48 * time.Hour), "last_request": "old work"},
		{"id": "busy-1", "workspace": ws, "status": "saved", "last_active": at(72 * time.Hour)},
		{"id": "live-1.2", "workspace": ws, "status": "running", "last_active": at(73 * time.Hour), "parent": "live-1", "title": "Write the\nparser"},
		{"id": "owner-1", "workspace": "/srv/site", "status": "running", "last_active": at(74 * time.Hour), "spawned_by": "live-1"},
	})

	a := getSessions(t, hs, "")
	if a.Dund == nil || !a.Dund.Up || a.Dund.Agent != "fake" || a.Dund.Total != 7 || a.Dund.Shown != 6 || a.Dund.Asked != dundListN {
		t.Fatalf("dund: %+v", a.Dund)
	}
	if r, ok := rowOf(a, "live-1"); !ok || !r.Dund || r.Agent != "fake" || r.Status != "live" || r.State != "busy" || r.Source != "IntelliJ IDEA" ||
		r.Prompt != "fix the build" || r.Cwd != ws || !slices.Equal(r.Clients, []string{"IntelliJ IDEA"}) {
		t.Errorf("live: %+v", r)
	}
	if r, _ := rowOf(a, "idle-1"); r.Status != "idle" || r.Source != "terminal" {
		t.Errorf("idle: %+v", r)
	}
	if r, _ := rowOf(a, "saved-1"); r.Status != "saved" || r.Source != "dun" || len(r.Clients) != 0 || r.SpawnedBy != "" {
		t.Errorf("saved: %+v", r)
	}
	// A sub-agent's row from an older dun ("parent", no spawned_by): the
	// loader (proto.LoadChildRow) gives its SpawnedBy from its id, and its
	// brief's first line is its title.
	if r, _ := rowOf(a, "live-1.2"); r.SpawnedBy != "live-1" || r.Title != "Write the parser" {
		t.Errorf("sub-agent: %+v", r)
	}
	// A plan owner's row says who spawned it, a dund row and a held one
	// alike (docs/asks.md "The agent chain").
	if r, _ := rowOf(a, "owner-1"); r.SpawnedBy != "live-1" || r.Cwd != "/srv/site" {
		t.Errorf("plan owner: %+v", r)
	}
	n := 0
	for _, r := range a.Sessions {
		if r.SessionID == mine && r.SpawnedBy != "live-1" {
			t.Errorf("the gateway's own row lost its spawner: %+v", r)
		}
		if r.SessionID == mine {
			n++
			if r.Dund || r.Agent != "fake" || !r.Live || !slices.Equal(r.Clients, []string{"dun-acp", "terminal"}) {
				t.Errorf("the gateway's own: %+v", r)
			}
		}
	}
	if n != 1 {
		t.Errorf("the gateway's own session listed %d times", n)
	}
	for i := 1; i < len(a.Sessions); i++ {
		if a.Sessions[i].Updated.After(a.Sessions[i-1].Updated) {
			t.Errorf("not newest first at %d", i)
		}
	}

	// Pagination: "More…" asks for more.
	a = getSessions(t, hs, "?dund=2")
	if a.Dund.Asked != 2 || a.Dund.Total != 7 || a.Dund.Shown != 1 { // live-1, and mine deduped
		t.Errorf("two: %+v", a.Dund)
	}
	if a = getSessions(t, hs, "?dund=0"); a.Dund != nil {
		t.Errorf("dund=0 still asked dund: %+v", a.Dund)
	}
	args, _ := os.ReadFile(argsFile)
	if !strings.Contains(string(args), "sessions --all --json -n 2 --workspace /") {
		t.Errorf("dun sessions was run as: %s", args)
	}

	// The origin is remembered: once dund has forgotten the session (an
	// editor closed it), its saved file is still marked.
	b, _ := os.ReadFile(filepath.Join(s.Home, "dund-origins.json"))
	if !strings.Contains(string(b), `"live-1":{"source":"IntelliJ IDEA"`) {
		t.Errorf("origins: %s", b)
	}
	writeRows(t, rowsFile, dundRowsT{
		{"id": "live-1", "workspace": ws, "status": "saved", "last_active": at(time.Minute)},
		{"id": "busy-1", "workspace": ws, "status": "saved", "last_active": at(72 * time.Hour)},
	})
	if r, _ := rowOf(getSessions(t, hs, ""), "live-1"); r.Status != "saved" || r.Source != "IntelliJ IDEA" {
		t.Errorf("forgotten by dund: %+v", r)
	}

	// Open it: a session/load of dund's id on the dun agent. Its replay
	// (dun streams the conversation before it answers) reaches the desk.
	g, seen := d.load("live-1", ws)
	if g.Error != nil {
		t.Fatalf("load: %s", g.Error)
	}
	replayed := false
	for _, x := range seen {
		if x.Method == "session/update" && strings.Contains(string(x.Params), "replayed") && sidOf(x) == "live-1" {
			replayed = true
		}
	}
	if !replayed {
		t.Errorf("the replay did not reach the desk: %v", seen)
	}
	if r, ok := rowOf(getSessions(t, hs, ""), "live-1"); !ok || r.Dund || !r.Live {
		t.Errorf("an opened dund session is the gateway's now: %+v", r)
	}
	// A second desk attaches to the same session, with the history.
	d2 := dial(t, hs)
	d2.init()
	g, seen = d2.load("live-1", ws)
	replayed = false
	for _, x := range seen {
		replayed = replayed || strings.Contains(string(x.Params), "replayed")
	}
	if g.Error != nil || !replayed {
		t.Errorf("second desk: %s %d", g.Error, len(seen))
	}

	// dun refusing the load (dund: another client is resuming it) is the
	// desk's error, and nothing is held.
	g, _ = d.load("busy-1", ws)
	if g.Error == nil || !strings.Contains(string(g.Error), "another client") {
		t.Errorf("refusal: %s %s", g.Result, g.Error)
	}
	if r, ok := rowOf(getSessions(t, hs, ""), "busy-1"); !ok || !r.Dund {
		t.Errorf("after the refusal: %+v", r)
	}
}

func TestSourceOf(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		in   *proto.ClientState
		want string
	}{
		{nil, ""},
		{&proto.ClientState{Kind: "tui"}, "terminal"},
		{&proto.ClientState{Kind: "web"}, "web"},
		{&proto.ClientState{Kind: "headless"}, ""},
		{&proto.ClientState{Kind: "acp"}, "editor"},
		{&proto.ClientState{Kind: "acp", Name: "IntelliJ IDEA 2026.3"}, "IntelliJ IDEA"},
		{&proto.ClientState{Kind: "acp", Name: "Zed v0.190.1"}, "Zed"},
		{&proto.ClientState{Kind: "acp", Name: "dun-acp"}, "dun-acp"},
		{&proto.ClientState{Kind: "acp", Name: "2026"}, "2026"},
	} {
		if got := sourceOf(c.in); got != c.want {
			t.Errorf("sourceOf(%+v) = %q, want %q", c.in, got, c.want)
		}
	}
	if got := oneLine("a\n b  c", 3); got != "a b…" {
		t.Errorf("oneLine: %q", got)
	}
}

// The archive's cascade reads dund's rows: the sessions under one by
// SpawnedBy, every level, deepest first (treeUnder); a legacy `S.n` row's
// parent comes from its id (the one loader).
func TestTreeUnder(t *testing.T) {
	dundTTL = 0
	t.Cleanup(func() { dundTTL = 5 * time.Second })
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	rowsFile := filepath.Join(dir, "rows.json")
	yes := true
	s := NewServer(Config{Agents: map[string]AgentConfig{
		"fake": {Command: exe, Dun: &yes, Env: map[string]string{fakeAgentEnv: "1", fakeDunSessionsEnv: rowsFile}},
	}}, "tok", t.Logf)
	t.Cleanup(s.Close)
	writeRows(t, rowsFile, dundRowsT{
		{"id": "root", "status": "running"},
		{"id": "kid", "status": "running", "spawned_by": "root"},
		{"id": "grand", "status": "saved", "spawned_by": "kid"},
		{"id": "root.2", "status": "running"},
		{"id": "other", "status": "saved"},
	})
	ctx := context.Background()
	a := s.dunAgent(ctx)
	if a == nil {
		t.Fatal("no dun agent")
	}
	got := s.treeUnder(ctx, a, "root")
	if !slices.Equal(got, []string{"grand", "kid", "root.2"}) && !slices.Equal(got, []string{"root.2", "grand", "kid"}) {
		t.Fatalf("under root: %v", got)
	}
	if got := s.treeUnder(ctx, a, "other"); len(got) != 0 {
		t.Fatalf("under other: %v", got)
	}
}
