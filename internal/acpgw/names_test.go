package acpgw

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/std/testwait"
)

// marked reports whether m is a user_message_chunk whose block carries
// _meta key.
func marked(m msg, key string) bool {
	var p struct {
		Update struct {
			Kind    string `json:"sessionUpdate"`
			Content struct {
				Meta map[string]json.RawMessage `json:"_meta"`
			} `json:"content"`
		} `json:"update"`
	}
	if m.method() != "session/update" || json.Unmarshal(m.get("params"), &p) != nil || p.Update.Kind != "user_message_chunk" {
		return false
	}
	_, ok := p.Update.Content.Meta[key]
	return ok
}

func countMarked(ms []msg, key string) int {
	n := 0
	for _, m := range ms {
		if marked(m, key) {
			n++
		}
	}
	return n
}

func gotMsg(g got) msg {
	return msg{f: fields{"method": json.RawMessage(`"` + g.Method + `"`), "params": g.Params}}
}

func isTitle(want string) func(got) bool {
	return func(g got) bool { t, ok := titleOfUpdate(gotMsg(g)); return ok && t == want }
}

func rowTitle(t *testing.T, s *Server, sid string) string {
	t.Helper()
	rows, _ := s.loggedSessions()
	for _, r := range rows {
		if r.SessionID == sid {
			return r.Title
		}
	}
	t.Fatalf("no row for %s in %+v", sid, rows)
	return ""
}

func gwTool(s *Server, sid, name string, args any) string {
	raw, _ := json.Marshal(args)
	return toolTextOf(s.msg.callTool(context.Background(), mcpBinding{agent: "fake", sid: sid}, name, raw))
}

// dun_rename sets the calling session's title: to the desk on it (as an
// agent's own session_info_update), in /sessions, kept over a restart and
// sent again after the agent's session/load replay (which starts the log
// over without it); a later title of the agent's wins over it.
func TestRename(t *testing.T) {
	t.Parallel()
	home, cwd := t.TempDir(), t.TempDir()
	env := map[string]string{fakeLoadEnv: "1"}
	g1 := newHomeServer(t, home, env)
	d := dial(t, g1.hs)
	d.init()
	sid := d.newSessionIn(cwd)
	d.promptAll(sid, "hello") // a log with no message is not listed
	if out := gwTool(g1.s, sid, "dun_rename", map[string]any{"title": "  Fix   login\nbug  "}); !strings.Contains(out, "Fix login bug") {
		t.Fatalf("dun_rename: %s", out)
	}
	d.until("the title", isTitle("Fix login bug"))
	if got := rowTitle(t, g1.s, sid); got != "Fix login bug" {
		t.Fatalf("/sessions' title: %q", got)
	}
	if out := gwTool(g1.s, sid, "dun_rename", map[string]any{"title": " "}); !strings.Contains(out, "isError") {
		t.Fatalf("an empty title: %s", out)
	}
	long := strings.Repeat("abcdefghij ", 6)
	gwTool(g1.s, sid, "dun_rename", map[string]any{"title": long})
	if got := rowTitle(t, g1.s, sid); len([]rune(got)) > titleMax || !strings.HasPrefix(got, "abcdefghij") {
		t.Fatalf("a long title: %q", got)
	}
	gwTool(g1.s, sid, "dun_rename", map[string]any{"title": "Fix login bug"}) // the later rename wins
	if got := rowTitle(t, g1.s, sid); got != "Fix login bug" {
		t.Fatalf("the later rename: %q", got)
	}
	g1.stop()

	g2 := newHomeServer(t, home, env)
	if got := rowTitle(t, g2.s, sid); got != "Fix login bug" {
		t.Fatalf("/sessions' title after a restart: %q", got)
	}
	d2 := dial(t, g2.hs)
	d2.init()
	g, seen := d2.load(sid, cwd)
	if g.Error != nil {
		t.Fatalf("session/load: %s", g.Error)
	}
	found := false
	for _, x := range seen {
		found = found || isTitle("Fix login bug")(x)
	}
	if !found {
		t.Fatalf("no title in the reload's replay: %+v", seen)
	}
	// A reattach has it from the log.
	d3 := dial(t, g2.hs)
	d3.init()
	if _, again := d3.load(sid, cwd); len(again) != len(seen) {
		t.Fatalf("a reattach: %d messages, want %d", len(again), len(seen))
	}
	d2.promptAll(sid, "title Agent Says")
	if got := rowTitle(t, g2.s, sid); got != "Agent Says" {
		t.Fatalf("the agent's later title: %q", got)
	}
	b, _ := os.ReadFile(filepath.Join(home, "titles.json"))
	if !strings.Contains(string(b), `"by": "agent"`) {
		t.Fatalf("titles.json: %s", b)
	}
}

// The person's rename (POST /sessions/rename, the desk's Rename): a held
// session's desks see it and /sessions lists it; one only in the logs is
// renamed in titles.json; it is kept over a restart and over the agent's
// later title, and an empty title is refused.
func TestRenameByThePerson(t *testing.T) {
	t.Parallel()
	home, cwd := t.TempDir(), t.TempDir()
	env := map[string]string{fakeLoadEnv: "1"}
	g1 := newHomeServer(t, home, env)
	d := dial(t, g1.hs)
	d.init()
	sid := d.newSessionIn(cwd)
	d.promptAll(sid, "hello")
	rename := func(g *homeServer, title string) int {
		code, _ := postJSON(t, g.hs.URL+"/sessions/rename", fmt.Sprintf(`{"agent":"fake","sessionId":%q,"title":%q}`, sid, title))
		return code
	}
	if c := rename(g1, " Login   fix "); c != http.StatusOK {
		t.Fatalf("rename: %d", c)
	}
	d.until("the title", isTitle("Login fix"))
	if got := rowTitle(t, g1.s, sid); got != "Login fix" {
		t.Fatalf("/sessions' title: %q", got)
	}
	if c := rename(g1, "  "); c != http.StatusBadRequest {
		t.Fatalf("an empty title: %d", c)
	}
	// The mutation renameSession: the same rename (apiops.go).
	renameOp := `mutation($b: dun_RenameArgsInput!) { dun { v1 { renameSession(body: $b) { title } } } }`
	if v := mustFields(t, g1.hs, renameOp, map[string]any{"b": map[string]any{"agent": "fake", "sessionId": sid, "title": " By   the op "}})["renameSession"]; string(v) != `{"title":"By the op"}` {
		t.Fatalf("renameSession: %s", v)
	}
	d.until("the title", isTitle("By the op"))
	if got := rowTitle(t, g1.s, sid); got != "By the op" {
		t.Fatalf("/sessions' title after the mutation: %q", got)
	}
	if _, msg, code := op(t, g1.hs, renameOp, map[string]any{"b": map[string]any{"agent": "fake", "sessionId": sid, "title": "  "}}, "renameSession"); code != http.StatusBadRequest || msg != "a title" {
		t.Fatalf("the mutation with an empty title: %d %s", code, msg)
	}
	if c := rename(g1, "Login fix"); c != http.StatusOK {
		t.Fatalf("rename back: %d", c)
	}
	d.until("the title", isTitle("Login fix"))
	// The agent's later title does not replace the person's: its update reaches the desk with the person's.
	for _, x := range d.promptAll(sid, "title Agent Says") {
		if isTitle("Agent Says")(x) {
			t.Fatalf("the agent's title reached the desk over the person's: %+v", x)
		}
	}
	if got := rowTitle(t, g1.s, sid); got != "Login fix" {
		t.Fatalf("/sessions' title after the agent's own: %q", got)
	}
	g1.stop()

	g2 := newHomeServer(t, home, env) // the session only in the logs now
	if got := rowTitle(t, g2.s, sid); got != "Login fix" {
		t.Fatalf("after a restart: %q", got)
	}
	if c := rename(g2, "Auth work"); c != http.StatusOK {
		t.Fatalf("rename a logged session: %d", c)
	}
	if got := rowTitle(t, g2.s, sid); got != "Auth work" {
		t.Fatalf("a logged session's title: %q", got)
	}
	d2 := dial(t, g2.hs)
	d2.init()
	_, seen := d2.load(sid, cwd)
	found := false
	for _, x := range seen {
		found = found || isTitle("Auth work")(x)
	}
	if !found {
		t.Fatalf("no title in the reload's replay: %+v", seen)
	}
}

// nudgeOn turns the rename nudge on for s's agents, after d (TestMain
// turns it off for the package: renameNudgeAfter). Before any session.
func nudgeOn(s *Server, d time.Duration) {
	for _, a := range s.agentList() {
		a.mu.Lock()
		a.nudgeAfter = d
		a.mu.Unlock()
	}
}

// The rename nudge: once, after a new session's first turn, when it has no
// title; never when the agent titled it, nor without dun-acp-msg's tools.
func TestRenameNudge(t *testing.T) {
	t.Parallel()
	s, hs := mcpServer(t, nil)
	nudgeOn(s, 10*time.Millisecond)
	s.SetSelfURL(hs.URL)
	d := dial(t, hs)
	d.init()
	cwd := t.TempDir()
	sid := d.newSessionIn(cwd)
	d.promptAll(sid, "hello")
	d.until("the nudge", func(g got) bool { return marked(gotMsg(g), metaNudge) })
	d.until("the nudge's turn's end", isMethod(notePromptDone))
	d.promptAll(sid, "hello")
	testwait.Never(t, "a second nudge", 200*time.Millisecond, func() bool { return countMarked(sessionLog(s, "fake", sid), metaNudge) > 1 })

	titled := d.newSessionIn(cwd)
	d.promptAll(titled, "title Mine")
	testwait.Never(t, "a nudge of a titled session", 200*time.Millisecond, func() bool { return countMarked(sessionLog(s, "fake", titled), metaNudge) > 0 })

	renamed := d.newSessionIn(cwd)
	gwTool(s, renamed, "dun_rename", map[string]any{"title": "Named"})
	d.promptAll(renamed, "hello")
	testwait.Never(t, "a nudge of a renamed session", 200*time.Millisecond, func() bool { return countMarked(sessionLog(s, "fake", renamed), metaNudge) > 0 })

	// No dun-acp-msg (no self URL to offer it at): no nudge.
	s2, hs2 := newTestServer(t)
	nudgeOn(s2, 10*time.Millisecond)
	d2 := dial(t, hs2)
	d2.init()
	bare := d2.newSessionIn(cwd)
	d2.promptAll(bare, "hello")
	testwait.Never(t, "a nudge without the tools", 200*time.Millisecond, func() bool { return countMarked(sessionLog(s2, "fake", bare), metaNudge) > 0 })
}

// A session brought back after a restart had its first turn before: no
// nudge.
func TestRenameNudgeNotOnResume(t *testing.T) {
	t.Parallel()
	home, cwd := t.TempDir(), t.TempDir()
	g1 := newHomeServer(t, home, nil)
	d := dial(t, g1.hs)
	d.init()
	sid := d.newSessionIn(cwd)
	d.promptAll(sid, "hello")
	g1.stop()

	g2 := newHomeServer(t, home, nil)
	nudgeOn(g2.s, 10*time.Millisecond)
	g2.s.SetSelfURL(g2.hs.URL)
	d2 := dial(t, g2.hs)
	d2.init()
	d2.load(sid, cwd)
	d2.promptAll(sid, "hello")
	testwait.Never(t, "a nudge of a resumed session", 200*time.Millisecond, func() bool { return countMarked(sessionLog(g2.s, "fake", sid), metaNudge) > 0 })
}

// The person's prompt right after the first answer goes first; the nudge
// follows its turn.
func TestRenameNudgeAfterTheNextPrompt(t *testing.T) {
	t.Parallel()
	s, hs := mcpServer(t, nil)
	nudgeOn(s, 300*time.Millisecond)
	s.SetSelfURL(hs.URL)
	d := dial(t, hs)
	d.init()
	sid := d.newSessionIn(t.TempDir())
	d.promptAll(sid, "hello")
	id := d.request("session/prompt", prompt(sid, "ask")) // waits on the desk's answer
	q, _ := d.until("the question", isMethod("session/request_permission"))
	testwait.Never(t, "the nudge during the person's turn", 500*time.Millisecond, func() bool { return countMarked(sessionLog(s, "fake", sid), metaNudge) > 0 })
	d.respond(q.ID, map[string]any{"outcome": map[string]any{"outcome": "selected", "optionId": "allow"}})
	d.until("the person's turn's end", isResponse(id))
	d.until("the nudge", func(g got) bool { return marked(gotMsg(g), metaNudge) })
	if n := countMarked(sessionLog(s, "fake", sid), metaNudge); n != 1 {
		t.Fatalf("%d nudges", n)
	}
}

// A dun session (one that offers _dun/session/name) is named beside its
// turns: no prompt, no turn, no nudge line, not shown working; the name
// comes to the desk, into /sessions and titles.json, once. It needs no
// dun-acp-msg tools (no self URL here).
func TestNameBySideCall(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s, hs := mcpServer(t, func(c *AgentConfig) { c.Env[fakeNamesEnv] = dir })
	nudgeOn(s, 10*time.Millisecond)
	d := dial(t, hs)
	d.init()
	sid := d.newSessionIn(t.TempDir())
	d.promptAll(sid, "hello")
	_, seen := d.until("the name", isTitle(fakeTitle))
	for _, g := range seen {
		if g.Method == notePromptStarted || marked(gotMsg(g), metaNudge) {
			t.Fatalf("the name was a turn: %s %s", g.Method, g.Params)
		}
	}
	if n := countMarked(sessionLog(s, "fake", sid), metaNudge); n != 0 {
		t.Fatalf("%d nudges", n)
	}
	if got := rowTitle(t, s, sid); got != fakeTitle {
		t.Fatalf("/sessions title %q", got)
	}
	if e, ok := s.titles.get("fake", sid); !ok || e.Title != fakeTitle {
		t.Fatalf("titles.json: %+v %v", e, ok)
	}
	d.promptAll(sid, "hello")
	testwait.Never(t, "a second name request", 200*time.Millisecond, func() bool {
		b, _ := os.ReadFile(filepath.Join(dir, "name.log"))
		return strings.Count(string(b), "\n") > 1
	})
}

// The person's turn while the name is being made: it starts at once (not
// queued behind the name), its words stream and it ends; the session was
// not shown working before it; the name comes after, and changes nothing
// of the turn.
func TestNameDoesNotHoldThePersonsTurn(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s, hs := mcpServer(t, func(c *AgentConfig) { c.Env[fakeNamesEnv] = "hold:" + dir })
	nudgeOn(s, 10*time.Millisecond)
	d := dial(t, hs)
	d.init()
	sid := d.newSessionIn(t.TempDir())
	d.promptAll(sid, "hello")
	testwait.Until(t, "the name asked for", 0, func() bool {
		_, err := os.Stat(filepath.Join(dir, "name.log"))
		return err == nil
	})
	a := s.agent("fake")
	a.mu.Lock()
	busy := a.sessions[sid].prompting
	a.mu.Unlock()
	if busy {
		t.Fatal("the session is in a turn while only its name is being made")
	}
	id := d.request("session/prompt", prompt(sid, "ask"))
	q, seen := d.until("the person's turn's question", isMethod("session/request_permission"))
	d.respond(q.ID, map[string]any{"outcome": map[string]any{"outcome": "selected", "optionId": "allow"}})
	_, more := d.until("the person's turn's end", isResponse(id))
	seen = append(seen, more...)
	words := false
	for _, g := range seen {
		if _, ok := titleOfUpdate(gotMsg(g)); ok {
			t.Fatal("the name came before the turn it was held over ended")
		}
		if marked(gotMsg(g), metaNudge) {
			t.Fatal("a nudge in the person's turn")
		}
		words = words || strings.Contains(string(g.Params), "answer:allow")
	}
	if !words {
		t.Fatalf("the turn's words did not stream: %d messages", len(seen))
	}
	d.until("the name", isTitle(fakeTitle))
}
