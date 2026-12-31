package acpgw

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeDeleteEnv makes the fake offer _dun/session/delete as dun does
// ("refuse": it refuses every one, as dund would a session a prompt
// reached first).
const fakeDeleteEnv = "ACPGW_FAKE_DELETE"

// fakeDeleteEmpty answers _dun/session/delete: refused for a session a
// prompt reached, else deleted.
func fakeDeleteEmpty(send func(map[string]any), id json.RawMessage, params json.RawMessage, prompted map[string]bool) {
	var p struct {
		SessionID string `json:"sessionId"`
		IfEmpty   bool   `json:"ifEmpty"`
	}
	_ = json.Unmarshal(params, &p)
	if !p.IfEmpty || prompted[p.SessionID] || os.Getenv(fakeDeleteEnv) == "refuse" {
		send(map[string]any{"id": id, "error": map[string]any{"code": -32011, "message": "the session is kept: a message was sent to it",
			"data": map[string]any{"error": "a message was sent to it"}}})
		return
	}
	send(map[string]any{"id": id, "result": map[string]any{"deleted": true, "removed": []string{p.SessionID + ".jsonl"}}})
}

type closeAnswer struct {
	Closed    bool     `json:"closed"`
	Deleted   bool     `json:"deleted"`
	Removed   []string `json:"removed"`
	Elsewhere bool     `json:"elsewhere"`
	Kept      string   `json:"kept"`
}

func (d *desk) closeEmpty(sid string) closeAnswer {
	d.t.Helper()
	id := d.request(methodCloseEmpty, map[string]any{"sessionId": sid})
	r, _ := d.until("close_empty answer", isResponse(id))
	if r.Error != nil {
		d.t.Fatalf("close_empty: %s", r.Error)
	}
	var a closeAnswer
	if err := json.Unmarshal(r.Result, &a); err != nil {
		d.t.Fatal(err)
	}
	return a
}

func logPath(home, sid string) string { return filepath.Join(home, "logs", "fake", logFileName(sid)) }

func gone(p string) bool {
	_, err := os.Stat(p)
	return os.IsNotExist(err)
}

// An empty session of an agent that deletes them (dun) is deleted through
// it: the agent's answer names what it removed, the gateway's log goes,
// and the session no longer loads.
func TestCloseEmpty_DeletesThroughTheAgent(t *testing.T) {
	t.Parallel()
	home, cwd := t.TempDir(), t.TempDir()
	g := newHomeServer(t, home, map[string]string{fakeDeleteEnv: "1"})
	d := dial(t, g.hs)
	d.init()
	sid := d.newSessionIn(cwd)
	if gone(logPath(home, sid)) {
		t.Fatal("no log to begin with")
	}
	a := d.closeEmpty(sid)
	if !a.Closed || !a.Deleted || len(a.Removed) != 1 || a.Removed[0] != sid+".jsonl" {
		t.Fatalf("answer %+v", a)
	}
	if !gone(logPath(home, sid)) {
		t.Fatal("the gateway's log is still there")
	}
	if r, _ := d.load(sid, cwd); r.Error == nil {
		t.Fatalf("a deleted session loaded: %s", r.Result)
	}
}

// A session a prompt was sent in is kept, as is: its log, and it still
// takes prompts. The gateway refuses before asking the agent.
func TestCloseEmpty_KeepsAPromptedSession(t *testing.T) {
	t.Parallel()
	home, cwd := t.TempDir(), t.TempDir()
	g := newHomeServer(t, home, map[string]string{fakeDeleteEnv: "1"})
	d := dial(t, g.hs)
	d.init()
	sid := d.newSessionIn(cwd)
	d.promptAll(sid, "hello")
	a := d.closeEmpty(sid)
	if a.Closed || a.Kept != "it has a message" {
		t.Fatalf("answer %+v", a)
	}
	if gone(logPath(home, sid)) {
		t.Fatal("the log of a kept session went")
	}
	d.promptAll(sid, "again")
}

// The agent has the last word: a refusal (dund saw a prompt first) keeps
// the session and its log.
func TestCloseEmpty_AgentRefuses(t *testing.T) {
	t.Parallel()
	home, cwd := t.TempDir(), t.TempDir()
	g := newHomeServer(t, home, map[string]string{fakeDeleteEnv: "refuse"})
	d := dial(t, g.hs)
	d.init()
	sid := d.newSessionIn(cwd)
	a := d.closeEmpty(sid)
	if a.Closed || !strings.Contains(a.Kept, "a message was sent") {
		t.Fatalf("answer %+v", a)
	}
	if gone(logPath(home, sid)) {
		t.Fatal("the log of a kept session went")
	}
	d.promptAll(sid, "still here")
}

// An agent that deletes nothing (claude, codex) has its empty session
// closed: session/close, the gateway's log gone, its own files its own.
func TestCloseEmpty_OtherAgentIsClosed(t *testing.T) {
	t.Parallel()
	home, cwd := t.TempDir(), t.TempDir()
	g := newHomeServer(t, home, nil)
	d := dial(t, g.hs)
	d.init()
	sid := d.newSessionIn(cwd)
	a := d.closeEmpty(sid)
	if !a.Closed || a.Deleted {
		t.Fatalf("answer %+v", a)
	}
	if !gone(logPath(home, sid)) {
		t.Fatal("the gateway's log is still there")
	}
}

// Two desks: the first to close is let go (the other still shows it);
// the last one's close deletes it. A pop-out that leaves first does not
// count.
func TestCloseEmpty_LastDeskDeletes(t *testing.T) {
	t.Parallel()
	home, cwd := t.TempDir(), t.TempDir()
	g := newHomeServer(t, home, map[string]string{fakeDeleteEnv: "1"})
	d1 := dial(t, g.hs)
	d1.init()
	sid := d1.newSessionIn(cwd)
	d2 := dial(t, g.hs)
	d2.init()
	if r, _ := d2.load(sid, cwd); r.Error != nil {
		t.Fatal(string(r.Error))
	}
	if a := d1.closeEmpty(sid); a.Closed || !a.Elsewhere {
		t.Fatalf("first desk: %+v", a)
	}
	if gone(logPath(home, sid)) {
		t.Fatal("deleted while another desk had it")
	}
	if a := d2.closeEmpty(sid); !a.Closed || !a.Deleted {
		t.Fatalf("last desk: %+v", a)
	}

	// The pop-out (d2) leaves, then the desk (d1) closes.
	sid = d1.newSessionIn(cwd)
	if r, _ := d2.load(sid, cwd); r.Error != nil {
		t.Fatal(string(r.Error))
	}
	id := d2.request(methodLeaveSession, map[string]any{"sessionId": sid})
	if r, _ := d2.until("leave answer", isResponse(id)); r.Error != nil {
		t.Fatal(string(r.Error))
	}
	if a := d1.closeEmpty(sid); !a.Closed || !a.Deleted {
		t.Fatalf("after the pop-out left: %+v", a)
	}
}

// A session whose agent stopped idle is woken (session/load) to be
// deleted.
func TestCloseEmpty_WakesAStoppedSession(t *testing.T) {
	t.Parallel()
	home, cwd := t.TempDir(), t.TempDir()
	g := newHomeServer(t, home, map[string]string{fakeDeleteEnv: "1", fakeLoadEnv: "1"})
	d := dial(t, g.hs)
	d.init()
	sid := d.newSessionIn(cwd)
	a := g.s.agent("fake")
	a.mu.Lock()
	a.stopProc(a.sessions[sid].proc) // as the idle stop does
	asleep := a.sessions[sid].asleep()
	a.mu.Unlock()
	if !asleep {
		t.Fatal("the session did not sleep")
	}
	if ans := d.closeEmpty(sid); !ans.Closed || !ans.Deleted {
		t.Fatalf("answer %+v", ans)
	}
	if !gone(logPath(home, sid)) {
		t.Fatal("the gateway's log is still there")
	}
}
