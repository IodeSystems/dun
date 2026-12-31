package acpgw

import (
	"strings"
	"testing"
)

// fakeOneCall is the fake's "call ID": the person's message (when user is not
// ""), a tool call of that id, its end, and "did ID".
func fakeOneCall(send func(map[string]any), sid, user, cid string) {
	up := func(u map[string]any) {
		send(map[string]any{"method": "session/update", "params": map[string]any{"sessionId": sid, "update": u}})
	}
	if user != "" {
		up(map[string]any{"sessionUpdate": "user_message_chunk", "content": map[string]any{"type": "text", "text": user}})
	}
	up(map[string]any{"sessionUpdate": "tool_call", "toolCallId": cid, "title": "Run " + cid, "kind": "execute", "status": "in_progress"})
	up(map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": cid, "status": "completed"})
	up(map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": "did " + cid}})
}

// Carl 2026-12-28: "Why can't I scroll back". dun replays its own store on
// a reload, and its compaction folded the earlier turns out of it: the
// gateway took that replay as the log and the earlier turns were gone from
// the desk and from the file. Now the saved log stays above the replay,
// cut at the newest tool call both have.
func TestReloadKeepsTheEarlierTurns(t *testing.T) {
	t.Parallel()
	home, cwd := t.TempDir(), t.TempDir()
	env := map[string]string{fakeLoadEnv: "compacted"}
	g1 := newHomeServer(t, home, env)
	d := dial(t, g1.hs)
	d.init()
	sid := d.newSessionIn(cwd)
	d.promptAll(sid, "call c1")
	d.promptAll(sid, "call c2")
	g1.stop()

	g2 := newHomeServer(t, home, env)
	d2 := dial(t, g2.hs)
	d2.init()
	id := d2.requestMeta("session/load", map[string]any{"sessionId": sid, "cwd": cwd, "mcpServers": []any{}}, map[string]any{windowMetaKey: 400})
	g, seen := d2.until("windowed load answer", isResponse(id))
	if g.Error != nil {
		t.Fatalf("session/load after the restart: %s", g.Error)
	}
	var texts []string
	for _, x := range seen {
		if x.Method == "session/update" {
			texts = append(texts, chunkText(x))
		}
	}
	all := strings.Join(texts, "\n")
	for _, want := range []string{"user_message_chunk:call c1", "agent_message_chunk:did c1", "user_message_chunk:call c2"} {
		if !strings.Contains(all, want) {
			t.Fatalf("the window after the reload lacks %q:\n%s", want, all)
		}
	}
	if strings.Count(all, "agent_message_chunk:did c2") != 1 || strings.Count(all, "user_message_chunk:call c2") != 1 {
		t.Fatalf("the last turn twice, or not at all:\n%s", all)
	}
	if strings.Contains(all, "summary of the earlier turns") {
		t.Fatalf("the compaction's summary stands in for turns the log has:\n%s", all)
	}
	// The file is started over with the joined log: a second restart has it.
	file := strings.Join(logLines(t, home, sid), "\n")
	if !strings.Contains(file, `"text":"did c1"`) || strings.Count(file, `"text":"did c2"`) != 1 {
		t.Fatalf("the log file after the reload:\n%s", file)
	}
}

func chunkMsg(kind, text string) msg {
	return notification("session/update", map[string]any{"sessionId": "s", "update": map[string]any{"sessionUpdate": kind, "content": map[string]any{"type": "text", "text": text}}})
}

func callNote(id string) msg {
	return notification("session/update", map[string]any{"sessionId": "s", "update": map[string]any{"sessionUpdate": "tool_call", "toolCallId": id}})
}

func TestSpliceAt(t *testing.T) {
	t.Parallel()
	saved := []msg{chunkMsg("user_message_chunk", "a"), callNote("t1"), chunkMsg("agent_message_chunk", "x"), chunkMsg("user_message_chunk", "b"), callNote("t2"), chunkMsg("agent_message_chunk", "y")}
	for _, c := range []struct {
		name   string
		replay []msg
		k, j   int
		ok     bool
	}{
		{"the newest shared call", []msg{chunkMsg("agent_message_chunk", "sum"), chunkMsg("user_message_chunk", "b"), callNote("t2"), chunkMsg("agent_message_chunk", "y"), callNote("t3")}, 4, 2, true},
		{"a pinned old call and the newest one: the newest", []msg{callNote("t1"), callNote("t2")}, 4, 1, true},
		{"no shared call: the newest shared message", []msg{chunkMsg("agent_message_chunk", "sum"), chunkMsg("user_message_chunk", "b"), chunkMsg("agent_message_chunk", "y2")}, 3, 1, true},
		{"nothing shared: the replay alone", []msg{chunkMsg("agent_message_chunk", "replayed")}, 0, 0, false},
	} {
		k, j, ok := spliceAt(saved, c.replay)
		if k != c.k || j != c.j || ok != c.ok {
			t.Errorf("%s: spliceAt = %d, %d, %v; want %d, %d, %v", c.name, k, j, ok, c.k, c.j, c.ok)
		}
	}
}
