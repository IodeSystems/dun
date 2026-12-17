package acpgw

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func steerParams(sid, id string, texts ...string) map[string]any {
	var blocks []any
	for _, t := range texts {
		blocks = append(blocks, map[string]any{"type": "text", "text": t})
	}
	p := map[string]any{"sessionId": sid, "prompt": blocks}
	if id != "" {
		p["_meta"] = map[string]any{steerIDKey: id}
	}
	return p
}

// steeredMark is a user_message_chunk's steered mark: "part/id", or "".
func steeredMark(g got) string {
	var p struct {
		Update struct {
			Meta map[string]struct {
				Part int    `json:"part"`
				ID   string `json:"id"`
			} `json:"_meta"`
		} `json:"update"`
	}
	_ = json.Unmarshal(g.Params, &p)
	if m, ok := p.Update.Meta[metaSteered]; ok {
		return fmt.Sprintf("%d/%s", m.Part, m.ID)
	}
	return ""
}

// summary names what a desk was sent: methods, chunks and steered marks.
func summary(gs []got) string {
	var out []string
	for _, g := range gs {
		switch {
		case g.Method == "session/update" && steeredMark(g) != "":
			out = append(out, "steered "+steeredMark(g)+" "+chunkText(g))
		case g.Method == "session/update" && !strings.HasPrefix(chunkText(g), "agent_message_chunk:tick"):
			out = append(out, chunkText(g))
		case g.Method != "" && g.Method != "session/update":
			out = append(out, g.Method)
		}
	}
	return strings.Join(out, "|")
}

// dun's way: the message is logged where the model took it (the turn's
// next tick in the fake), for every desk, the one that sent it too.
func TestSteering(t *testing.T) {
	home := t.TempDir()
	h := newHomeServer(t, home, nil)
	d1, d2 := dial(t, h.hs), dial(t, h.hs)
	d1.init()
	d2.init()
	sid := d1.newSession()
	d2.load(sid, "/tmp")

	pid := d1.request("session/prompt", prompt(sid, "slow 2"))
	d1.until("a tick", func(g got) bool { return strings.HasPrefix(chunkText(g), "agent_message_chunk:tick") })
	att := "<attachment name=\"a.txt\">\none\n</attachment>"
	id := d1.request(methodSteering, steerParams(sid, "q1", "go left", att))
	g, seen := d1.until("the steering answer", isResponse(id))
	if g.Error != nil || !strings.Contains(string(g.Result), `"queued"`) {
		t.Fatalf("steering: %s %s", g.Result, g.Error)
	}
	if strings.Contains(summary(seen), "steered") {
		t.Fatalf("shown before the agent took it: %s", summary(seen))
	}
	want := "steered 0/q1 user_message_chunk:go left|steered 1/q1 user_message_chunk:" + att + "|agent_message_chunk:steered: go left. "
	_, seen = d1.until("the prompt's answer", isResponse(pid))
	if s := summary(seen); s != want {
		t.Fatalf("the desk that steered saw\n%s\nwant\n%s", s, want)
	}
	_, seen = d2.until("the turn's end", isMethod(notePromptDone))
	if s := summary(seen); !strings.Contains(s, want) || strings.Contains(s, noteSteering) {
		t.Fatalf("the other desk saw\n%s", s)
	}

	// A later desk's replay has it where it landed.
	d3 := dial(t, h.hs)
	d3.init()
	_, replay := d3.load(sid, "/tmp")
	if s := summary(replay); s != "user_message_chunk:slow 2|"+want+"|"+notePromptDone {
		t.Fatalf("replay %s", s)
	}
	var onDisk bool
	for _, l := range logLines(t, home, sid) {
		onDisk = onDisk || (strings.Contains(l, metaSteered) && strings.Contains(l, "go left"))
		if strings.Contains(l, noteSteering) {
			t.Fatalf("dun's notification logged: %s", l)
		}
	}
	if !onDisk {
		t.Fatal("the steering message is not in the log on disk")
	}
}

// dun's delivered can come before its answer to the steering request
// (Carl 2026-12-17: messages the agent answered still read "queued"). It is
// logged then, with the desk's id, once.
func TestSteeringDeliveredBeforeAnswer(t *testing.T) {
	h := newHomeServer(t, t.TempDir(), nil)
	d1, d2 := dial(t, h.hs), dial(t, h.hs)
	d1.init()
	d2.init()
	sid := d1.newSession()
	d2.load(sid, "/tmp")
	pid := d1.request("session/prompt", prompt(sid, "slow 1"))
	d1.until("a tick", func(g got) bool { return strings.HasPrefix(chunkText(g), "agent_message_chunk:tick") })
	d1.request(methodSteering, steerParams(sid, "q1", "early go"))
	_, seen := d1.until("the prompt's answer", isResponse(pid))
	if s := summary(seen); strings.Count(s, "steered 0/q1 user_message_chunk:early go") != 1 {
		t.Fatalf("the desk that steered saw\n%s", s)
	}
	d3 := dial(t, h.hs)
	d3.init()
	_, replay := d3.load(sid, "/tmp")
	if s := summary(replay); strings.Count(s, "steered 0/q1 user_message_chunk:early go") != 1 {
		t.Fatalf("replay %s", s)
	}
}

// One whose delivery dun never said is logged when the turn that took it
// ends (its done): no desk is left showing it queued.
func TestSteeringDoneWithoutDelivered(t *testing.T) {
	h := newHomeServer(t, t.TempDir(), nil)
	d1 := dial(t, h.hs)
	d1.init()
	sid := d1.newSession()
	pid := d1.request("session/prompt", prompt(sid, "slow 1"))
	d1.until("a tick", func(g got) bool { return strings.HasPrefix(chunkText(g), "agent_message_chunk:tick") })
	d1.request(methodSteering, steerParams(sid, "q1", "unsaid go"))
	d1.until("the prompt's answer", isResponse(pid))
	d1.until("the steered message", func(g got) bool { return steeredMark(g) == "0/q1" })
	d3 := dial(t, h.hs)
	d3.init()
	_, replay := d3.load(sid, "/tmp")
	if s := summary(replay); strings.Count(s, "steered 0/q1 user_message_chunk:unsaid go") != 1 {
		t.Fatalf("replay %s", s)
	}
}

// A steering message no running turn takes starts a turn of its own (dun:
// the message the turn ended before is the next turn's input); the gateway
// follows it as a prompt's turn: started, then done at its end.
func TestSteeringStartsTurn(t *testing.T) {
	h := newHomeServer(t, t.TempDir(), nil)
	d1, d2 := dial(t, h.hs), dial(t, h.hs)
	d1.init()
	d2.init()
	sid := d1.newSession()
	d2.load(sid, "/tmp")
	d1.request(methodSteering, steerParams(sid, "q1", "go"))
	_, seen := d2.until("the turn's end", isMethod(notePromptDone))
	want := "steered 0/q1 user_message_chunk:go|" + notePromptStarted + "|agent_message_chunk:steered: go. "
	if s := summary(seen); s != want {
		t.Fatalf("saw\n%s\nwant\n%s", s, want)
	}
}

// One the turn has not taken is taken back by _session/unsteer: the desks
// are told, and nothing is logged.
func TestUnsteer(t *testing.T) {
	h := newHomeServer(t, t.TempDir(), nil)
	d1, d2 := dial(t, h.hs), dial(t, h.hs)
	d1.init()
	d2.init()
	sid := d1.newSession()
	d2.load(sid, "/tmp")
	pid := d1.request("session/prompt", prompt(sid, "slow 1"))
	d1.request(methodSteering, steerParams(sid, "q9", "oops"))
	d1.request("_session/unsteer", map[string]any{"sessionId": sid})
	w, _ := d2.until("withdrawn", isMethod(noteSteering))
	if !strings.Contains(string(w.Params), `"withdrawn"`) || !strings.Contains(string(w.Params), `"q9"`) {
		t.Fatalf("%s", w.Params)
	}
	_, seen := d1.until("the prompt's answer", isResponse(pid))
	d3 := dial(t, h.hs)
	d3.init()
	_, replay := d3.load(sid, "/tmp")
	if s := summary(append(seen, replay...)); strings.Contains(s, "oops") {
		t.Fatalf("a withdrawn message was shown: %s", s)
	}
}

// An agent that takes steering and says nothing more: logged at its
// answer, for the other desks (the sender shows it itself).
func TestSteeringQuiet(t *testing.T) {
	h := newHomeServer(t, t.TempDir(), map[string]string{fakeSteerEnv: "quiet"})
	d1, d2 := dial(t, h.hs), dial(t, h.hs)
	d1.init()
	d2.init()
	sid := d1.newSession()
	d2.load(sid, "/tmp")
	pid := d1.request("session/prompt", prompt(sid, "slow 1"))
	id := d1.request(methodSteering, steerParams(sid, "q1", "left"))
	_, seen := d1.until("the steering answer", isResponse(id))
	_, more := d1.until("the prompt's answer", isResponse(pid))
	if s := summary(append(seen, more...)); strings.Contains(s, "user_message_chunk:left") {
		t.Fatalf("the sender was sent its own message: %s", s)
	}
	_, seen = d2.until("the turn's end", isMethod(notePromptDone))
	if s := summary(seen); !strings.Contains(s, "steered 0/q1 user_message_chunk:left") {
		t.Fatalf("the other desk saw %s", s)
	}
}

// An agent without _session/steering answers -32601: the desk is told,
// and nothing is logged as the user's.
func TestSteeringRefused(t *testing.T) {
	h := newHomeServer(t, t.TempDir(), map[string]string{fakeNoSteerEnv: "1"})
	d1, d2 := dial(t, h.hs), dial(t, h.hs)
	d1.init()
	d2.init()
	sid := d1.newSession()
	d2.load(sid, "/tmp")
	pid := d1.request("session/prompt", prompt(sid, "slow 1"))
	id := d1.request(methodSteering, steerParams(sid, "", "go left"))
	g, _ := d1.until("the steering answer", isResponse(id))
	if g.Error == nil || !strings.Contains(string(g.Error), "-32601") {
		t.Fatalf("want -32601, got %s %s", g.Result, g.Error)
	}
	d1.until("the prompt's answer", isResponse(pid))
	_, seen := d2.until("the turn's end", isMethod(notePromptDone))
	d3 := dial(t, h.hs)
	d3.init()
	_, replay := d3.load(sid, "/tmp")
	if s := summary(append(seen, replay...)); strings.Contains(s, "go left") {
		t.Fatalf("a refused steering message was shown: %s", s)
	}
}

func TestSteeringBlocks(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{`{"sessionId":"s","prompt":[{"type":"text","text":"a"},{"type":"text","text":"b"}]}`, `{"type":"text","text":"a"}|{"type":"text","text":"b"}`},
		{`{"sessionId":"s","text":"hi"}`, `{"text":"hi","type":"text"}`},
		{`{"sessionId":"s","message":"yo"}`, `{"text":"yo","type":"text"}`},
		{`{"sessionId":"s"}`, ``},
		{`nope`, ``},
	} {
		var got []string
		for _, b := range steeringBlocks(json.RawMessage(c.in)) {
			got = append(got, string(b))
		}
		if strings.Join(got, "|") != c.want {
			t.Errorf("%s: got %q want %q", c.in, strings.Join(got, "|"), c.want)
		}
	}
	if id := steeringID(json.RawMessage(`{"_meta":{"dun/steeringId":"q1"}}`)); id != "q1" {
		t.Errorf("steeringID %q", id)
	}
}

// dun's view of a sub-agent (_dun/agent) goes to every desk of the session
// and is never logged: a replay is the owner's conversation, and a view
// asks for the child's history itself.
func TestAgentViewNotLogged(t *testing.T) {
	home := t.TempDir()
	h := newHomeServer(t, home, nil)
	d1, d2 := dial(t, h.hs), dial(t, h.hs)
	d1.init()
	d2.init()
	sid := d1.newSession()
	d2.load(sid, "/tmp")
	d1.request("session/prompt", prompt(sid, "childnote"))
	d2.until("the child's note", isMethod(noteAgentView))
	d2.until("the turn's end", isMethod(notePromptDone))
	d3 := dial(t, h.hs)
	d3.init()
	if _, replay := d3.load(sid, "/tmp"); strings.Contains(summary(replay), noteAgentView) {
		t.Fatalf("replayed: %s", summary(replay))
	}
	for _, l := range logLines(t, home, sid) {
		if strings.Contains(l, noteAgentView) {
			t.Fatalf("logged: %s", l)
		}
	}
}
