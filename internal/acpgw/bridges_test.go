package acpgw

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/testwait"
)

// The bridge tests' duns: the test binary as a dun that loads sessions
// (as dun acp does: dund's session goes on), at version v.
func bridgeDun(t *testing.T, bin, v string) {
	t.Helper()
	env := fakeDunEnv(v, "")
	env[fakeLoadEnv] = "1"
	fakeBin(t, bin, "dun", env)
}

const (
	bridgeOld = "v0.26.0-rc.2.dev.487"
	bridgeNew = "v0.26.0-rc.2.dev.519"
)

// procOf is session sid's process now (nil asleep or moving).
func procOf(a *Agent, sid string) *process {
	a.mu.Lock()
	defer a.mu.Unlock()
	if s := a.sessions[sid]; s != nil {
		return s.proc
	}
	return nil
}

func waitGone(t *testing.T, p *process) {
	t.Helper()
	testwait.Until(t, "the old bridge to exit", 0, func() bool {
		select {
		case <-p.done:
			return true
		default:
			return false
		}
	})
}

// restoredOf is a session_restored note's sessionId and message.
func restoredOf(g got) (string, string) {
	var p struct {
		SessionID string `json:"sessionId"`
		Message   string `json:"message"`
	}
	_ = json.Unmarshal(g.Params, &p)
	return p.SessionID, p.Message
}

// dun updated under two sessions (Carl 2026-12-18): the idle one moves to
// the new build at once, loaded again in a new bridge, its desk told; the
// one whose turn waits on the person's question is not cut: the question
// stays open and answerable on the old bridge, and the session moves when
// its turn ends. Each is pinned to the new build, and the old bridges exit.
func TestBridgesFollowAnUpdate(t *testing.T) {
	uh, home, cwd := t.TempDir(), t.TempDir(), t.TempDir()
	bin := filepath.Join(uh, ".local", "bin")
	bridgeDun(t, bin, bridgeOld)
	g := newDetGW(t, Config{}, home, uh, bin, nil)
	d := dialAgent(t, g.hs, "dun.local-bin")
	d.init()
	idle := d.newSessionIn(cwd)
	d.promptAll(idle, "hello")
	asking := d.newSessionIn(cwd)
	d.request("session/prompt", prompt(asking, "ask"))
	q, _ := d.until("the question", isMethod("session/request_permission"))
	a := g.s.agent("dun.local-bin")
	oldIdle, oldAsking := procOf(a, idle), procOf(a, asking)
	if oldIdle == nil || oldAsking == nil {
		t.Fatal("no processes")
	}

	bridgeDun(t, bin, bridgeNew) // `dun update`: the file replaced
	ans := g.agents(t)           // the desk's look sees the file changed
	row, _ := agentNamed(ans, "dun.local-bin")
	if row.Version != bridgeNew {
		t.Fatalf("the install: %+v", row)
	}
	if b := row.Bridges; b == nil || b.Older != 1 || b.Waiting != 1 || b.Running != bridgeOld {
		t.Fatalf("bridges: %+v", row.Bridges)
	}
	n, _ := d.until("the idle session's move", isMethod(noteSessionRestored))
	if sid, m := restoredOf(n); sid != idle || !strings.Contains(m, "dun was updated") || !strings.Contains(m, bridgeNew) {
		t.Fatalf("note: %s", n.Params)
	}
	waitGone(t, oldIdle)
	if seen := d.promptAll(idle, "hello"); len(seen) == 0 || chunkText(seen[len(seen)-1]) != "agent_message_chunk:hi" {
		t.Fatalf("after the move: %+v", seen)
	}
	if h := headerOf(t, home, "dun.local-bin", idle); h.Agent == nil || h.Agent.Version != bridgeNew {
		t.Fatalf("the idle session's pin: %+v", h.Agent)
	}
	if procOf(a, asking) != oldAsking {
		t.Fatal("the asking session was moved mid-turn")
	}

	// Another look moves nothing more while the question is open.
	g.agents(t)
	if procOf(a, asking) != oldAsking {
		t.Fatal("moved mid-turn on the second look")
	}
	// The question is answered on the bridge that asked it; the turn ends;
	// then the session moves.
	d.respond(q.ID, map[string]any{"outcome": map[string]any{"outcome": "selected", "optionId": "allow"}})
	c, _ := d.until("the answer", isMethod("session/update"))
	if chunkText(c) != "agent_message_chunk:answer:allow" {
		t.Fatalf("after the answer: %s", c.Params)
	}
	n, _ = d.until("the asking session's move", isMethod(noteSessionRestored))
	if sid, _ := restoredOf(n); sid != asking {
		t.Fatalf("note: %s", n.Params)
	}
	waitGone(t, oldAsking)
	d.promptAll(asking, "hello")
	if h := headerOf(t, home, "dun.local-bin", asking); h.Agent == nil || h.Agent.Version != bridgeNew {
		t.Fatalf("the asking session's pin: %+v", h.Agent)
	}
	row, _ = agentNamed(g.agents(t), "dun.local-bin")
	if row.Bridges != nil {
		t.Fatalf("bridges after both moved: %+v", row.Bridges)
	}
	if got := a.running(); got > 3 { // the two sessions' bridges and at most the probe
		t.Fatalf("%d processes run", got)
	}
}

// A dun updated from a terminal, with no desk looking: the watcher sees it.
func TestBridgesWatcher(t *testing.T) {
	old := bridgeWatchEvery
	bridgeWatchEvery = 20 * time.Millisecond
	t.Cleanup(func() { bridgeWatchEvery = old })
	uh, home, cwd := t.TempDir(), t.TempDir(), t.TempDir()
	bin := filepath.Join(uh, ".local", "bin")
	bridgeDun(t, bin, bridgeOld)
	g := newDetGW(t, Config{}, home, uh, bin, nil)
	d := dialAgent(t, g.hs, "dun.local-bin")
	d.init()
	sid := d.newSessionIn(cwd)
	d.promptAll(sid, "hello")
	p := procOf(g.s.agent("dun.local-bin"), sid)
	bridgeDun(t, bin, bridgeNew)
	n, _ := d.until("the move", isMethod(noteSessionRestored))
	if s, m := restoredOf(n); s != sid || !strings.Contains(m, bridgeNew) {
		t.Fatalf("note: %s", n.Params)
	}
	waitGone(t, p)
	d.promptAll(sid, "hello")
}

// The desk's Restart: POST /agents/follow moves that agent's bridges now.
func TestBridgesFollowRoute(t *testing.T) {
	uh, home, cwd := t.TempDir(), t.TempDir(), t.TempDir()
	bin := filepath.Join(uh, ".local", "bin")
	bridgeDun(t, bin, bridgeOld)
	g := newDetGW(t, Config{}, home, uh, bin, nil)
	d := dialAgent(t, g.hs, "dun.local-bin")
	d.init()
	sid := d.newSessionIn(cwd)
	d.promptAll(sid, "hello")
	if _, code, _ := g.do(t, "POST", "/agents/follow", `{"id":"nope"}`); code != 400 {
		t.Fatalf("no such agent: %d", code)
	}
	// Nothing changed: nothing moves.
	if ans, code, body := g.do(t, "POST", "/agents/follow", `{"id":"dun.local-bin"}`); code != 200 || len(ans.Agents) != 1 || ans.Agents[0].Bridges != nil {
		t.Fatalf("follow, unchanged: %d %s", code, body)
	}
	p := procOf(g.s.agent("dun.local-bin"), sid)
	bridgeDun(t, bin, bridgeNew)
	if _, code, body := g.do(t, "POST", "/agents/follow", `{"id":"dun.local-bin"}`); code != 200 {
		t.Fatalf("follow: %d %s", code, body)
	}
	d.until("the move", isMethod(noteSessionRestored))
	waitGone(t, p)
	d.promptAll(sid, "hello")
	if h := headerOf(t, home, "dun.local-bin", sid); h.Agent.Version != bridgeNew {
		t.Fatalf("pin: %+v", h.Agent)
	}
}

// A question the gateway holds for an idle session, its own (a proposal
// or a loop's gate: here a gate), across a move to a new build (Carl
// 2026-12-18: "open proposals and toolcalls should be reimported"): it
// does not hold the move, which happens at once; the desk keeps the one
// request it has (no withdrawal, no second request), and its answer after
// the move is taken.
func TestBridgesFollowCarriesTheGatewaysQuestion(t *testing.T) {
	uh, home, cwd := t.TempDir(), t.TempDir(), t.TempDir()
	bin := filepath.Join(uh, ".local", "bin")
	bridgeDun(t, bin, bridgeOld)
	g := newDetGW(t, Config{}, home, uh, bin, nil)
	d := dialAgent(t, g.hs, "dun.local-bin")
	d.init()
	sid := d.newSessionIn(cwd)
	d.promptAll(sid, "hello")
	a := g.s.agent("dun.local-bin")
	answered := make(chan bool, 1)
	if !a.askPerson(sid, map[string]any{"toolCallId": "dunacp-gate-x", "title": "Allow this loop's gate?", "kind": "execute"}, nil,
		func(ok bool) { answered <- ok }) {
		t.Fatal("no desk has the question")
	}
	q, _ := d.until("the question", isMethod("session/request_permission"))
	old := procOf(a, sid)

	bridgeDun(t, bin, bridgeNew) // `dun update`
	g.agents(t)
	n, seen := d.until("the move", isMethod(noteSessionRestored))
	if s, _ := restoredOf(n); s != sid {
		t.Fatalf("note: %s", n.Params)
	}
	waitGone(t, old)
	// The desk reloads the session, as it does on the note.
	lid := d.request("session/load", map[string]any{"sessionId": sid, "cwd": cwd, "mcpServers": []any{}})
	_, more := d.until("the load's answer", isResponse(lid))
	for _, m := range append(seen, more...) {
		if m.Method == methodCancelRequest || (m.Method == "session/request_permission" && string(m.ID) != string(q.ID)) {
			t.Fatalf("the question was withdrawn or asked anew: %s %s", m.Method, m.Params)
		}
	}
	d.respond(q.ID, map[string]any{"outcome": map[string]any{"outcome": "selected", "optionId": "allow"}})
	select {
	case ok := <-answered:
		if !ok {
			t.Fatal("the answer was not the person's allow")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the answer was not taken")
	}
	d.promptAll(sid, "hello")
}
