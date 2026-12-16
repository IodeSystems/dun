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

	"github.com/iodesystems/dun/internal/testwait"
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
	if m.method() != "session/update" || json.Unmarshal(m["params"], &p) != nil || p.Update.Kind != "user_message_chunk" {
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
	return msg{"method": json.RawMessage(`"` + g.Method + `"`), "params": g.Params}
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
// renamed in titles.json; it is kept over a restart, and an empty title
// is refused.
func TestRenameByThePerson(t *testing.T) {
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

func nudgeOn(t *testing.T, d time.Duration) {
	old := renameNudgeAfter
	renameNudgeAfter = d
	t.Cleanup(func() { renameNudgeAfter = old })
}

// The rename nudge: once, after a new session's first turn, when it has no
// title; never when the agent titled it, nor without dun-acp-msg's tools.
func TestRenameNudge(t *testing.T) {
	nudgeOn(t, 10*time.Millisecond)
	s, hs := mcpServer(t, nil)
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
	d2 := dial(t, hs2)
	d2.init()
	bare := d2.newSessionIn(cwd)
	d2.promptAll(bare, "hello")
	testwait.Never(t, "a nudge without the tools", 200*time.Millisecond, func() bool { return countMarked(sessionLog(s2, "fake", bare), metaNudge) > 0 })
}

// A session brought back after a restart had its first turn before: no
// nudge.
func TestRenameNudgeNotOnResume(t *testing.T) {
	home, cwd := t.TempDir(), t.TempDir()
	g1 := newHomeServer(t, home, nil)
	d := dial(t, g1.hs)
	d.init()
	sid := d.newSessionIn(cwd)
	d.promptAll(sid, "hello")
	g1.stop()

	nudgeOn(t, 10*time.Millisecond)
	g2 := newHomeServer(t, home, nil)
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
	nudgeOn(t, 300*time.Millisecond)
	s, hs := mcpServer(t, nil)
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
