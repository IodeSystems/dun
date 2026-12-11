package acpgw

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// homeServer is a gateway with the fake agent and a home, so its sessions'
// logs are on disk; stop ends it, as a restart would.
type homeServer struct {
	s    *Server
	hs   *httptest.Server
	once sync.Once
}

func newHomeServer(t *testing.T, home string, env map[string]string) *homeServer {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	e := map[string]string{fakeAgentEnv: "1"}
	for k, v := range env {
		e[k] = v
	}
	s := NewServer(Config{Agents: map[string]AgentConfig{"fake": {Command: exe, Env: e}}}, "tok", t.Logf)
	s.Home = home
	h := &homeServer{s: s, hs: httptest.NewServer(s)}
	t.Cleanup(h.stop)
	return h
}

func (h *homeServer) stop() { h.once.Do(func() { h.hs.Close(); h.s.Close() }) }

func (d *desk) load(sid, cwd string) (got, []got) {
	d.t.Helper()
	id := d.request("session/load", map[string]any{"sessionId": sid, "cwd": cwd, "mcpServers": []any{}})
	return d.until("session/load answer", isResponse(id))
}

// promptAll sends a prompt and returns what came before its answer.
func (d *desk) promptAll(sid, text string) []got {
	d.t.Helper()
	id := d.request("session/prompt", prompt(sid, text))
	g, seen := d.until("prompt answer", isResponse(id))
	if g.Error != nil {
		d.t.Fatalf("prompt %q: %s", text, g.Error)
	}
	return seen
}

func sidOf(g got) string {
	var p struct {
		SessionID string `json:"sessionId"`
	}
	_ = json.Unmarshal(g.Params, &p)
	return p.SessionID
}

func logLines(t *testing.T, home, sid string) []string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(home, "logs", "fake", logFileName(sid)))
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
}

func sameReplay(t *testing.T, what string, a, b []got) {
	t.Helper()
	if len(a) != len(b) {
		t.Fatalf("%s: %d messages, want %d", what, len(a), len(b))
	}
	for i := range a {
		if a[i].Method != b[i].Method || string(a[i].Params) != string(b[i].Params) {
			t.Fatalf("%s: message %d is %s %s, want %s %s", what, i, a[i].Method, a[i].Params, b[i].Method, b[i].Params)
		}
	}
}

// The log survives a restart: the fake agent cannot load sessions, so the
// session is rebuilt on a new agent session from it. The desk keeps its
// id throughout, the new agent gets the earlier conversation once, and its
// questions and file reads reach the desk and the session's files.
func TestRebuildAfterRestart(t *testing.T) {
	home, cwd := t.TempDir(), t.TempDir()
	_ = os.WriteFile(filepath.Join(cwd, "f.txt"), []byte("file text"), 0o600)
	g1 := newHomeServer(t, home, nil)
	d := dial(t, g1.hs)
	d.init()
	sidA := d.newSessionIn(cwd) // s1, left alone
	sid := d.newSessionIn(cwd)  // s2
	d.promptAll(sid, "hello")
	d2 := dial(t, g1.hs)
	d2.init()
	_, before := d2.load(sid, cwd)
	if len(before) != 3 {
		t.Fatalf("replay before the restart: %+v", before)
	}
	fi, err := os.Stat(filepath.Join(home, "logs", "fake", logFileName(sid)))
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("the log file: %v %v", fi, err)
	}
	if di, _ := os.Stat(filepath.Join(home, "logs", "fake")); di.Mode().Perm() != 0o700 {
		t.Fatalf("the log dir's mode: %v", di.Mode())
	}
	g1.stop()

	g2 := newHomeServer(t, home, nil)
	d3 := dial(t, g2.hs)
	d3.init()
	g, seen := d3.load(sid, "/elsewhere")
	if g.Error != nil || !strings.Contains(string(g.Result), `"currentModeId":"code"`) {
		t.Fatalf("session/load after the restart: %s %s", g.Result, g.Error)
	}
	if len(seen) != len(before)+1 {
		t.Fatalf("replay after the restart: %d messages, want %d", len(seen), len(before)+1)
	}
	sameReplay(t, "the replay after the restart", seen[:len(before)], before)
	note := seen[len(before)]
	if note.Method != noteSessionRestored || !strings.Contains(string(note.Params), `"how":"rebuilt"`) || sidOf(note) != sid {
		t.Fatalf("the note: %s %s", note.Method, note.Params)
	}
	var hdr logHeader
	_ = json.Unmarshal([]byte(logLines(t, home, sid)[0]), &hdr)
	if hdr.SessionID != sid || hdr.AgentSessionID != "s1" || hdr.Cwd != cwd {
		t.Fatalf("the header after the rebuild: %+v", hdr)
	}

	// A new session whose id (each process of the fake numbers from s1) a
	// held or logged session has gets another.
	sidC := d3.newSessionIn(cwd)
	if !strings.HasPrefix(sidC, "s1~") {
		t.Fatalf("a new session that would reuse s1: %q", sidC)
	}

	// The next prompt carries the transcript first; the one after does not.
	seen = d3.promptAll(sid, "hello")
	var texts []string
	for _, g := range seen {
		if g.Method == "session/update" {
			if sidOf(g) != sid {
				t.Fatalf("an update under %q: %s", sidOf(g), g.Params)
			}
			texts = append(texts, chunkText(g))
		}
	}
	if len(texts) != 2 || !strings.HasPrefix(texts[0], "agent_message_chunk:transcript:[The earlier conversation") ||
		!strings.Contains(texts[0], "User: hello\n\nAgent: hi") || texts[1] != "agent_message_chunk:hi" {
		t.Fatalf("the first prompt after the rebuild: %q", texts)
	}
	seen = d3.promptAll(sid, "hello")
	if len(seen) != 1 || chunkText(seen[0]) != "agent_message_chunk:hi" {
		t.Fatalf("the second prompt after the rebuild: %+v", seen)
	}

	// The agent's question and file read, under the desk's id.
	id := d3.request("session/prompt", prompt(sid, "ask"))
	q, _ := d3.until("the question", isMethod("session/request_permission"))
	if sidOf(q) != sid {
		t.Fatalf("the question's session: %s", q.Params)
	}
	d3.respond(q.ID, map[string]any{"outcome": map[string]any{"outcome": "selected", "optionId": "allow"}})
	_, seen = d3.until("the answer", isResponse(id))
	if c := seen[len(seen)-1]; chunkText(c) != "agent_message_chunk:answer:allow" || sidOf(c) != sid {
		t.Fatalf("after the answer: %s", c.Params)
	}
	seen = d3.promptAll(sid, "read "+filepath.Join(cwd, "f.txt"))
	if c := seen[len(seen)-1]; chunkText(c) != "agent_message_chunk:read:file text" || sidOf(c) != sid {
		t.Fatalf("the agent's fs/read_text_file: %s", c.Params)
	}
	// The other new session is the agent's s2, under its own id.
	seen = d3.promptAll(sidC, "hello")
	if c := seen[len(seen)-1]; chunkText(c) != "agent_message_chunk:hi" || sidOf(c) != sidC {
		t.Fatalf("the session with another id: %s", c.Params)
	}
	// The untouched one is rebuilt as well, on the agent's s3.
	if g, seen := d3.load(sidA, cwd); g.Error != nil || len(seen) != 1 || seen[0].Method != noteSessionRestored {
		t.Fatalf("rebuilding %s: %s %+v", sidA, g.Error, seen)
	}
	seen = d3.promptAll(sidA, "hello")
	if c := seen[len(seen)-1]; chunkText(c) != "agent_message_chunk:hi" || sidOf(c) != sidA {
		t.Fatalf("%s after its rebuild: %s", sidA, c.Params)
	}
	d4 := dial(t, g2.hs)
	d4.init()
	_, inMemory := d4.load(sid, cwd)
	g2.stop()

	// A second restart rebuilds it again, all of it.
	g3 := newHomeServer(t, home, nil)
	d5 := dial(t, g3.hs)
	d5.init()
	g, seen = d5.load(sid, cwd)
	if g.Error != nil || len(seen) != len(inMemory)+1 {
		t.Fatalf("after a second restart: %s %d messages, want %d", g.Error, len(seen), len(inMemory)+1)
	}
	sameReplay(t, "the replay after a second restart", seen[:len(inMemory)], inMemory)
	seen = d5.promptAll(sid, "hello")
	if c := seen[len(seen)-1]; chunkText(c) != "agent_message_chunk:hi" || sidOf(c) != sid {
		t.Fatalf("a prompt after a second restart: %s", c.Params)
	}
}

// An agent that loads sessions is asked to; its replay starts the log over.
func TestReloadAfterRestart(t *testing.T) {
	home, cwd := t.TempDir(), t.TempDir()
	env := map[string]string{fakeLoadEnv: "1"}
	g1 := newHomeServer(t, home, env)
	d := dial(t, g1.hs)
	d.init()
	sid := d.newSessionIn(cwd)
	d.promptAll(sid, "hello")
	g1.stop()

	g2 := newHomeServer(t, home, env)
	d2 := dial(t, g2.hs)
	d2.init()
	g, seen := d2.load(sid, cwd)
	if g.Error != nil || len(seen) != 2 || chunkText(seen[0]) != "agent_message_chunk:replayed" ||
		seen[1].Method != noteSessionRestored || !strings.Contains(string(seen[1].Params), `"how":"reloaded"`) {
		t.Fatalf("session/load after the restart: %s %+v", g.Error, seen)
	}
	lines := logLines(t, home, sid)
	if len(lines) != 3 || strings.Contains(strings.Join(lines, "\n"), "hello") {
		t.Fatalf("the log after the agent's replay:\n%s", strings.Join(lines, "\n"))
	}
	d3 := dial(t, g2.hs)
	d3.init()
	_, again := d3.load(sid, cwd)
	sameReplay(t, "a reattach after the reload", again, seen)
	seen = d2.promptAll(sid, "hello")
	if len(seen) != 1 || chunkText(seen[0]) != "agent_message_chunk:hi" {
		t.Fatalf("a prompt after the reload (no transcript): %+v", seen)
	}
}

// An agent that offers session/load but fails it: the gateway rebuilds.
func TestReloadFailsRebuilds(t *testing.T) {
	home, cwd := t.TempDir(), t.TempDir()
	env := map[string]string{fakeLoadEnv: "fail"}
	g1 := newHomeServer(t, home, env)
	d := dial(t, g1.hs)
	d.init()
	sid := d.newSessionIn(cwd)
	d.promptAll(sid, "hello")
	g1.stop()

	g2 := newHomeServer(t, home, env)
	d2 := dial(t, g2.hs)
	d2.init()
	g, seen := d2.load(sid, cwd)
	if g.Error != nil || len(seen) != 4 || chunkText(seen[0]) != "user_message_chunk:hello" ||
		!strings.Contains(string(seen[3].Params), `"how":"rebuilt"`) {
		t.Fatalf("session/load after the restart: %s %+v", g.Error, seen)
	}
}

// The file is rewritten without the oldest entries once it runs a quarter
// over the window, and a restart replays the window.
func TestLogWindowOnDisk(t *testing.T) {
	old := maxLogEntries
	maxLogEntries = 8
	t.Cleanup(func() { maxLogEntries = old })
	home, cwd := t.TempDir(), t.TempDir()
	g1 := newHomeServer(t, home, nil)
	d := dial(t, g1.hs)
	d.init()
	sid := d.newSessionIn(cwd)
	most := 0
	for i := 0; i < 10; i++ { // three entries each
		d.promptAll(sid, "hello")
		if n := len(logLines(t, home, sid)) - 1; n > most {
			most = n
		}
	}
	if most > 10 || most < 9 {
		t.Fatalf("the file held up to %d entries; want it rewritten past 10", most)
	}
	d2 := dial(t, g1.hs)
	d2.init()
	_, before := d2.load(sid, cwd)
	if len(before) != 8 {
		t.Fatalf("the window in memory: %d", len(before))
	}
	g1.stop()
	g2 := newHomeServer(t, home, nil)
	d3 := dial(t, g2.hs)
	d3.init()
	_, seen := d3.load(sid, cwd)
	sameReplay(t, "the window after a restart", seen[:len(seen)-1], before)
}

func TestCloseRemovesLog(t *testing.T) {
	home, cwd := t.TempDir(), t.TempDir()
	g := newHomeServer(t, home, nil)
	d := dial(t, g.hs)
	d.init()
	sid := d.newSessionIn(cwd)
	d.promptAll(sid, "hello")
	p := filepath.Join(home, "logs", "fake", logFileName(sid))
	if _, err := os.Stat(p); err != nil {
		t.Fatal(err)
	}
	id := d.request("session/close", map[string]any{"sessionId": sid})
	if r, _ := d.until("session/close answer", isResponse(id)); r.Error != nil {
		t.Fatalf("session/close: %s", r.Error)
	}
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Fatalf("the log after session/close: %v", err)
	}
	if r, _ := d.load(sid, cwd); r.Error == nil {
		t.Fatalf("a closed session loaded: %s", r.Result)
	}
}

func TestPruneLogs(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, "logs", "fake")
	_ = os.MkdirAll(dir, 0o700)
	for _, n := range []string{"old.jsonl", "new.jsonl", "cut.jsonl.tmp"} {
		_ = os.WriteFile(filepath.Join(dir, n), []byte("{}\n"), 0o600)
	}
	long := time.Now().Add(-31 * 24 * time.Hour)
	_ = os.Chtimes(filepath.Join(dir, "old.jsonl"), long, long)
	s := NewServer(Config{}, "tok", t.Logf)
	s.Home, s.LogDays = home, 0
	s.PruneLogs()
	if ents, _ := os.ReadDir(dir); len(ents) != 3 {
		t.Fatalf("LogDays 0 pruned: %d left", len(ents))
	}
	s.LogDays = DefaultLogDays
	s.PruneLogs()
	ents, _ := os.ReadDir(dir)
	if len(ents) != 1 || ents[0].Name() != "new.jsonl" {
		t.Fatalf("after pruning: %v", ents)
	}
}

func TestLogFileName(t *testing.T) {
	for in, want := range map[string]string{
		"s1": "s1.jsonl", "a/b.c": "a%2Fb%2Ec.jsonl", "..": "%2E%2E.jsonl", "a%2F": "a%252F.jsonl",
	} {
		if got := logFileName(in); got != want {
			t.Errorf("logFileName(%q) = %q, want %q", in, got, want)
		}
	}
	if n := logFileName(strings.Repeat("/", 100)); !strings.HasPrefix(n, "%h") || len(n) > 80 {
		t.Errorf("a long id: %q", n)
	}
}

func TestTranscript(t *testing.T) {
	up := func(u map[string]any) msg {
		return notification("session/update", map[string]any{"sessionId": "s", "update": u})
	}
	text := func(kind, t string) msg {
		return up(map[string]any{"sessionUpdate": kind, "content": map[string]any{"type": "text", "text": t}})
	}
	log := []msg{
		text("user_message_chunk", "fix "), text("user_message_chunk", "it"),
		text("agent_thought_chunk", "secret"),
		up(map[string]any{"sessionUpdate": "tool_call", "toolCallId": "t", "title": "Run tests", "status": "pending"}),
		up(map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": "t", "status": "completed",
			"content": []any{map[string]any{"type": "content", "content": map[string]any{"type": "text", "text": "OUTPUT"}}}}),
		text("agent_message_chunk", "done"),
		notification(notePromptDone, map[string]any{"sessionId": "s"}),
		text("user_message_chunk", "again"),
	}
	tr := transcript(log)
	want := "User: fix it\n\nTool call: Run tests (completed)\n\nAgent: done\n\nUser: again"
	if !strings.Contains(tr, want) || strings.Contains(tr, "secret") || strings.Contains(tr, "OUTPUT") {
		t.Fatalf("transcript:\n%s", tr)
	}
	old := maxTranscript
	maxTranscript = 30
	defer func() { maxTranscript = old }()
	if tr := transcript(log); !strings.Contains(tr, "left out") || strings.Contains(tr, "fix it") {
		t.Fatalf("a long transcript:\n%s", tr)
	}
	if b := string(transcriptBlock("x", "s", json.RawMessage(`{"agentCapabilities":{"promptCapabilities":{"embeddedContext":true}}}`))); !strings.Contains(b, `"type":"resource"`) {
		t.Fatalf("an embedded block: %s", b)
	}
}
