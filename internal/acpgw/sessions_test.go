package acpgw

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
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

	got, _ := s.loggedSessions()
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
	if rows, _ := s.loggedSessions(); len(rows) != 1 {
		t.Errorf("bounded: %d", len(rows))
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

// Logs with no message in them (sessions opened and left, from before
// empty sessions were deleted on close) are not listed but counted, unless
// the gateway holds the session; /sessions/cleanup removes them.
func TestLoggedSessionsHidesEmptyOnes(t *testing.T) {
	t.Parallel()
	s := NewServer(Config{Agents: map[string]AgentConfig{"fake": {Command: "/bin/false"}}}, "tok", t.Logf)
	s.Home = t.TempDir()
	now := time.Now()
	writeTestLog(t, s.Home, "fake", "used", "/w/a", []string{chunk("user_message_chunk", "fix it")}, now.Add(-3*time.Minute))
	writeTestLog(t, s.Home, "fake", "bare", "/w/a", nil, now.Add(-2*time.Minute))
	writeTestLog(t, s.Home, "fake", "notes", "/w/a", []string{chunk("agent_message_chunk", "Starting dun")}, now.Add(-time.Minute))
	writeTestLog(t, s.Home, "fake", "held", "/w/a", nil, now)
	s.agents["fake"].sessions["held"] = &session{id: "held"}

	rows, empty := s.loggedSessions()
	var ids []string
	for _, r := range rows {
		ids = append(ids, r.SessionID)
	}
	if strings.Join(ids, ",") != "held,used" || len(empty) != 2 {
		t.Fatalf("listed %v, empty %d", ids, len(empty))
	}

	hs := httptest.NewServer(s)
	defer hs.Close()
	do := func(method, path string) map[string]any {
		req, _ := http.NewRequest(method, hs.URL+path, nil)
		req.Header.Set("Authorization", "Bearer tok")
		r, err := http.DefaultClient.Do(req)
		if err != nil || r.StatusCode != 200 {
			t.Fatalf("%s %s: %v %v", method, path, r, err)
		}
		var m map[string]any
		_ = json.NewDecoder(r.Body).Decode(&m)
		return m
	}
	if m := do("GET", "/sessions?dund=0&agents=0"); m["empty"] != float64(2) {
		t.Fatalf("/sessions said empty %v", m["empty"])
	}
	if m := do("POST", "/sessions/cleanup"); m["removed"] != float64(2) {
		t.Fatalf("cleanup: %v", m)
	}
	for sid, want := range map[string]bool{"used": true, "held": true, "bare": false, "notes": false} {
		_, err := os.Stat(filepath.Join(s.Home, "logs", "fake", logFileName(sid)))
		if (err == nil) != want {
			t.Errorf("%s: there %v, want %v", sid, err == nil, want)
		}
	}
	// The mutation cleanupSessions: the same clean up (apiops.go).
	writeTestLog(t, s.Home, "fake", "bare2", "/w/a", nil, now)
	if v := mustFields(t, hs, `mutation { dun { v1 { cleanupSessions { removed } } } }`, nil)["cleanupSessions"]; string(v) != `{"removed":"1"}` {
		t.Fatalf("cleanupSessions: %s", v)
	}
	if _, err := os.Stat(filepath.Join(s.Home, "logs", "fake", logFileName("bare2"))); !os.IsNotExist(err) {
		t.Fatalf("bare2's log: %v", err)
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

// POST /fs/dirs makes a new session's folder: mkdir -p, 0755, under the
// home or a session root only, through the gate; a file in the way, or
// at the path, is a 409 in plain words, and GET /fs/dirs says the same.
func TestFsMkdir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := os.WriteFile(filepath.Join(home, "notes"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := NewServer(Config{}, "tok", t.Logf)
	hs := httptest.NewServer(s)
	t.Cleanup(hs.Close)
	do := func(method, p, token string) (int, string) {
		t.Helper()
		req, _ := http.NewRequest(method, hs.URL+"/fs/dirs?path="+url.QueryEscape(p), nil)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, strings.TrimSpace(string(b))
	}
	nested := filepath.Join(home, "work", "a", "b")
	if code, _ := do("POST", nested, ""); code != http.StatusUnauthorized {
		t.Fatalf("no token: %d", code)
	}
	if _, err := os.Stat(filepath.Join(home, "work")); !os.IsNotExist(err) {
		t.Fatalf("made without a token: %v", err)
	}
	if code, _ := do("GET", nested, "tok"); code != http.StatusNotFound {
		t.Fatalf("GET of a missing folder: %d", code)
	}
	code, body := do("POST", nested, "tok")
	if code != 200 || !strings.Contains(body, `"made":true`) {
		t.Fatalf("POST nested: %d %s", code, body)
	}
	for _, d := range []string{"work", "work/a", "work/a/b"} {
		fi, err := os.Stat(filepath.Join(home, d))
		if err != nil || !fi.IsDir() || fi.Mode().Perm()&^0o755 != 0 {
			t.Fatalf("%s: %v %v", d, fi, err)
		}
	}
	if code, body := do("POST", nested, "tok"); code != 200 || !strings.Contains(body, `"made":false`) {
		t.Fatalf("POST again: %d %s", code, body)
	}
	if code, _ := do("GET", nested, "tok"); code != 200 {
		t.Fatalf("GET once made: %d", code)
	}
	// A file at the path, or on the way.
	file := filepath.Join(home, "notes")
	if code, body := do("POST", file, "tok"); code != http.StatusConflict || body != file+" is a file, not a folder." {
		t.Fatalf("file at the path: %d %q", code, body)
	}
	if code, body := do("POST", filepath.Join(file, "sub"), "tok"); code != http.StatusConflict || body != file+" is a file, not a folder." {
		t.Fatalf("file on the way: %d %q", code, body)
	}
	if code, body := do("GET", file, "tok"); code != http.StatusConflict || body != file+" is a file, not a folder." {
		t.Fatalf("GET of a file: %d %q", code, body)
	}
	// Outside the home and the session roots: refused, nothing made.
	out := filepath.Join(t.TempDir(), "elsewhere")
	if code, body := do("POST", out, "tok"); code != http.StatusForbidden || !strings.Contains(body, "only in your home or an open session's folder") {
		t.Fatalf("outside: %d %q", code, body)
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Fatalf("made outside: %v", err)
	}
	if code, _ := do("POST", "work/rel", "tok"); code != http.StatusBadRequest {
		t.Fatalf("relative: %d", code)
	}
}

// A logged session's last message comes from the log's end: the agent's
// reply after its last tool call, or a prompt with no reply yet, cut to
// a line; a log longer than the tail is read from the tail only.
func TestLastMessage(t *testing.T) {
	s := NewServer(Config{Agents: map[string]AgentConfig{"fake": {Command: "/bin/false"}}}, "tok", t.Logf)
	s.Home = t.TempDir()
	now := time.Now()
	tool, _ := json.Marshal(map[string]any{"method": "session/update", "params": map[string]any{"update": map[string]any{"sessionUpdate": "tool_call", "toolCallId": "t1"}}})
	done, _ := json.Marshal(map[string]any{"method": notePromptDone, "params": map[string]any{"sessionId": "x"}})
	writeTestLog(t, s.Home, "fake", "replied", "/w/a", []string{
		chunk("user_message_chunk", "fix it"), chunk("agent_message_chunk", "Looking."), string(tool),
		chunk("agent_message_chunk", "Fixed the\n  handler; "), chunk("agent_message_chunk", "tests pass."), string(done),
	}, now.Add(-3*time.Minute))
	writeTestLog(t, s.Home, "fake", "asked", "/w/b", []string{
		chunk("user_message_chunk", "one"), chunk("agent_message_chunk", "ok"), string(done), chunk("user_message_chunk", "and now the docs"),
	}, now.Add(-2*time.Minute))
	// The gateway's own blocks are not the last message: instructions,
	// another session's message, any dunacp/ mark but a steered one.
	marked := func(key, text string) string {
		b, _ := json.Marshal(map[string]any{"method": "session/update", "params": map[string]any{"update": map[string]any{"sessionUpdate": "user_message_chunk", "content": map[string]any{"type": "text", "text": text, "_meta": map[string]any{key: map[string]any{}}}}}})
		return string(b)
	}
	writeTestLog(t, s.Home, "fake", "marked", "/w/e", []string{
		chunk("user_message_chunk", "go"), chunk("agent_message_chunk", "Went."), string(done),
		marked("dunacp/instructions", "[Startup]\n\nrun make"), marked("dunacp/from", "[Message from x]\n\nhi"), marked("dunacp/rename", "name yourself"),
		chunk("user_message_chunk", "[Instructions for this session, from dun-acp; they are not the person's message]\nbe brief"),
	}, now.Add(-30*time.Second))
	writeTestLog(t, s.Home, "fake", "steered", "/w/f", []string{chunk("user_message_chunk", "go"), chunk("agent_message_chunk", "Going."), marked("dunacp/steered", "and the docs")}, now.Add(-20*time.Second))
	long := strings.Repeat("x", 300)
	writeTestLog(t, s.Home, "fake", "long", "/w/c", []string{chunk("user_message_chunk", "go"), chunk("agent_message_chunk", long)}, now.Add(-time.Minute))
	rows, _ := s.loggedSessions()
	got := map[string][2]string{}
	for _, r := range rows {
		got[r.SessionID] = [2]string{r.LastWho, r.Last}
	}
	if g := got["replied"]; g != [2]string{"agent", "Fixed the handler; tests pass."} {
		t.Errorf("replied: %q", g)
	}
	if g := got["asked"]; g != [2]string{"user", "and now the docs"} {
		t.Errorf("asked: %q", g)
	}
	if g := got["marked"]; g != [2]string{"agent", "Went."} {
		t.Errorf("marked: %q", g)
	}
	if g := got["steered"]; g != [2]string{"user", "and the docs"} {
		t.Errorf("steered: %q", g)
	}
	if g := got["long"]; g[0] != "agent" || g[1] != strings.Repeat("x", 200)+"…" {
		t.Errorf("long: %q", g)
	}
	// Only the tail is read: a first prompt far back is not the last message.
	defer func(v int64) { maxTail = v }(maxTail)
	maxTail = 200
	pad := strings.Repeat("y", 400)
	writeTestLog(t, s.Home, "fake", "tail", "/w/d", []string{chunk("user_message_chunk", "early"), chunk("agent_message_chunk", pad), chunk("user_message_chunk", "late")}, now)
	p := filepath.Join(s.Home, "logs", "fake", logFileName("tail"))
	fi, _ := os.Stat(p)
	if text, who := lastMessage(p, fi.Size()); who != "user" || text != "late" {
		t.Errorf("tail: %q %q", who, text)
	}
	maxTail = 30 // a tail inside one line: nothing
	if text, who := lastMessage(p, fi.Size()); who != "" || text != "" {
		t.Errorf("cut: %q %q", who, text)
	}
}
