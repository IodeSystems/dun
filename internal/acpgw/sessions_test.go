package acpgw

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeTestLog(t *testing.T, home, agent, sid, cwd string, lines []string, mod time.Time) {
	t.Helper()
	dir := filepath.Join(home, "logs", agent)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	hdr, _ := json.Marshal(logHeader{Version: 1, SessionID: sid, Cwd: cwd})
	p := filepath.Join(dir, logFileName(sid))
	if err := os.WriteFile(p, []byte(string(hdr)+"\n"+strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(p, mod, mod); err != nil {
		t.Fatal(err)
	}
}

func chunk(kind, text string) string {
	b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": "x", "update": map[string]any{"sessionUpdate": kind, "content": map[string]any{"type": "text", "text": text}}}})
	return string(b)
}

func TestLoggedSessions(t *testing.T) {
	s := NewServer(Config{Agents: map[string]AgentConfig{"fake": {Command: "/bin/false"}}}, "tok", t.Logf)
	s.Home = t.TempDir()
	now := time.Now()
	title, _ := json.Marshal(map[string]any{"method": "session/update", "params": map[string]any{"update": map[string]any{"sessionUpdate": "session_info_update", "title": "Hint bar"}}})
	writeTestLog(t, s.Home, "fake", "old", "/w/a", []string{chunk("user_message_chunk", "first"), chunk("agent_message_chunk", "hi")}, now.Add(-2*time.Hour))
	writeTestLog(t, s.Home, "fake", "new", "/w/b", []string{
		chunk("user_message_chunk", "add a hint "), chunk("user_message_chunk", "bar\n toggle"), chunk("agent_message_chunk", "ok"),
		chunk("user_message_chunk", "second prompt"), string(title), "{cut sho",
	}, now.Add(-time.Minute))
	writeTestLog(t, s.Home, "other", "skip", "/w/c", nil, now) // not one of this gateway's agents
	if err := os.WriteFile(filepath.Join(s.Home, "logs", "fake", "junk.jsonl"), []byte("nope\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s.agents["fake"].sessions["new"] = &session{id: "new"}

	got := s.loggedSessions()
	if len(got) != 2 {
		t.Fatalf("got %+v", got)
	}
	if got[0].SessionID != "new" || got[0].Cwd != "/w/b" || got[0].Prompt != "add a hint bar toggle" || got[0].Title != "Hint bar" || !got[0].Live || got[0].Agent != "fake" {
		t.Errorf("newest: %+v", got[0])
	}
	if got[1].SessionID != "old" || got[1].Live || got[1].Prompt != "first" || got[1].Size == 0 {
		t.Errorf("older: %+v", got[1])
	}

	maxListed = 1
	defer func() { maxListed = 200 }()
	if n := len(s.loggedSessions()); n != 1 {
		t.Errorf("bounded: %d", n)
	}

	hs := httptest.NewServer(s)
	defer hs.Close()
	if r, err := http.Get(hs.URL + "/sessions"); err != nil || r.StatusCode != http.StatusUnauthorized {
		t.Errorf("ungated: %v %v", r, err)
	}
	req, _ := http.NewRequest("GET", hs.URL+"/sessions", nil)
	req.Header.Set("Authorization", "Bearer tok")
	r, err := http.DefaultClient.Do(req)
	if err != nil || r.StatusCode != 200 {
		t.Fatalf("%v %v", r, err)
	}
	var body struct{ Sessions []loggedSession }
	_ = json.NewDecoder(r.Body).Decode(&body)
	if len(body.Sessions) != 1 || body.Sessions[0].SessionID != "new" {
		t.Errorf("body: %+v", body)
	}
}

func TestFsDirs(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	for _, d := range []string{"proj/sub", ".hidden"} {
		if err := os.MkdirAll(filepath.Join(home, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(home, "secret.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(home, "proj"), filepath.Join(home, "ln")); err != nil {
		t.Fatal(err)
	}
	s := NewServer(Config{}, "tok", t.Logf)
	get := func(p string) (int, map[string]any) {
		w := httptest.NewRecorder()
		s.fsDirs(w, p)
		var m map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &m)
		return w.Code, m
	}
	code, m := get(home)
	if code != 200 {
		t.Fatalf("%d %v", code, m)
	}
	var names []string
	for _, e := range m["entries"].([]any) {
		names = append(names, e.(map[string]any)["name"].(string))
	}
	if strings.Join(names, ",") != ".hidden,ln,proj" || m["files"].(float64) != 1 {
		t.Errorf("entries %v files %v", names, m["files"])
	}
	if code, _ := get("/etc"); code == 200 {
		t.Errorf("outside the home: %d", code)
	}
	if code, _ := get("relative"); code == 200 {
		t.Errorf("relative: %d", code)
	}
}
