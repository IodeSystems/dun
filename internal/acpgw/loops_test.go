package acpgw

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iodesystems/std/testwait"
)

// fakeClock is the loops' clock in a test: it moves when the test says.
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func useClock(h *loopHub) *fakeClock {
	c := &fakeClock{t: time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)}
	h.now = func() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
	return c
}

func (c *fakeClock) add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

func isLoopNote(g got) bool { return g.Method == noteLoop }

// loopReplies is how many turns the loop's prompt "echo looped" answered.
func loopReplies(s *Server, sid string) int {
	n := 0
	for _, m := range sessionLog(s, "fake", sid) {
		if m.method() == "session/update" && strings.Contains(string(m.get("params")), `"text":"looped"`) {
			n++
		}
	}
	return n
}

// dun_loop fires on the clock, as the session's prompt (marked), its
// count ends it; the desk is told the loop and its end; too short an
// every is refused.
func TestLoopFiresAndCounts(t *testing.T) {
	t.Parallel()
	s, hs := mcpServer(t, nil)
	clk := useClock(s.loops)
	d := dial(t, hs)
	d.init()
	sid := d.newSessionIn(t.TempDir())
	if out := gwTool(s, sid, "dun_loop", map[string]any{"prompt": "echo looped", "every": "30s"}); !strings.Contains(out, "isError") {
		t.Fatalf("every 30s: %s", out)
	}
	if out := gwTool(s, sid, "dun_loop", map[string]any{"prompt": "echo looped", "every": "5m", "count": 2}); !strings.Contains(out, "every 5m, 2 times") {
		t.Fatalf("dun_loop: %s", out)
	}
	n, _ := d.until("the loop's note", isLoopNote)
	if !strings.Contains(string(n.Params), `"every":"5m"`) || !strings.Contains(string(n.Params), `"prompt":"echo looped"`) {
		t.Fatalf("the note: %s", n.Params)
	}
	if in := s.loops.info("fake", sid); in == nil || in.Every != "5m" {
		t.Fatalf("info: %+v", in)
	}
	s.loops.tick() // not due yet
	clk.add(4 * time.Minute)
	s.loops.tick()
	if loopReplies(s, sid) != 0 {
		t.Fatal("fired early")
	}
	clk.add(time.Minute)
	s.loops.tick()
	d.until("the first firing's end", isMethod(notePromptDone))
	log := sessionLog(s, "fake", sid)
	if loopReplies(s, sid) != 1 || countMarked(log, metaLoop) != 1 {
		t.Fatalf("after the first firing: %d replies, %d marked", loopReplies(s, sid), countMarked(log, metaLoop))
	}
	clk.add(5 * time.Minute)
	s.loops.tick()
	d.until("the second firing's end", isMethod(notePromptDone))
	if s.loops.info("fake", sid) != nil {
		t.Fatal("the loop runs on past its count")
	}
	ends := 0
	for _, m := range sessionLog(s, "fake", sid) {
		if m.method() == noteLoop && strings.Contains(string(m.get("params")), `"loop":null`) {
			ends++
		}
	}
	if ends != 1 {
		t.Fatalf("%d notes of the loop's end in the log", ends)
	}
	clk.add(5 * time.Minute)
	s.loops.tick()
	testwait.Never(t, "a third firing", 200*time.Millisecond, func() bool { return loopReplies(s, sid) > 2 })
}

// A firing due while a turn runs waits for its end, and two due meanwhile
// are one.
func TestLoopWaitsForTheTurn(t *testing.T) {
	t.Parallel()
	s, hs := mcpServer(t, nil)
	clk := useClock(s.loops)
	d := dial(t, hs)
	d.init()
	sid := d.newSessionIn(t.TempDir())
	gwTool(s, sid, "dun_loop", map[string]any{"prompt": "echo looped", "every": "1m"})
	id := d.request("session/prompt", prompt(sid, "ask"))
	q, _ := d.until("the question", isMethod("session/request_permission"))
	clk.add(time.Minute)
	s.loops.tick()
	clk.add(time.Minute)
	s.loops.tick()
	if loopReplies(s, sid) != 0 || countMarked(sessionLog(s, "fake", sid), metaLoop) != 0 {
		t.Fatal("fired during the turn")
	}
	d.respond(q.ID, map[string]any{"outcome": map[string]any{"outcome": "selected", "optionId": "allow"}})
	d.until("the turn's end", isResponse(id))
	testwait.Until(t, "the firing after the turn", 0, func() bool { return loopReplies(s, sid) == 1 })
	testwait.Never(t, "a stacked firing", 200*time.Millisecond, func() bool { return countMarked(sessionLog(s, "fake", sid), metaLoop) > 1 })
}

// A new dun_loop replaces the session's loop; dun_loop_stop ends it.
func TestLoopReplaceAndStop(t *testing.T) {
	t.Parallel()
	s, hs := mcpServer(t, nil)
	clk := useClock(s.loops)
	d := dial(t, hs)
	d.init()
	sid := d.newSessionIn(t.TempDir())
	gwTool(s, sid, "dun_loop", map[string]any{"prompt": "echo first", "every": "1m"})
	gwTool(s, sid, "dun_loop", map[string]any{"prompt": "echo looped", "every": "2m"})
	if in := s.loops.info("fake", sid); in == nil || in.Prompt != "echo looped" || in.Every != "2m" {
		t.Fatalf("not replaced: %+v", in)
	}
	clk.add(2 * time.Minute)
	s.loops.tick()
	d.until("the firing's end", isMethod(notePromptDone))
	for _, m := range sessionLog(s, "fake", sid) {
		if strings.Contains(string(m.get("params")), `"text":"first"`) {
			t.Fatal("the replaced loop fired")
		}
	}
	if out := gwTool(s, sid, "dun_loop_stop", map[string]any{}); !strings.Contains(out, "loop stopped") {
		t.Fatalf("dun_loop_stop: %s", out)
	}
	gwTool(s, sid, "dun_loop", map[string]any{"prompt": "echo looped", "every": "2m"})
	id := d.request(methodLoopStop, map[string]any{"sessionId": sid}) // the desk's Stop loop
	if g, _ := d.until("the stop's answer", isResponse(id)); !strings.Contains(string(g.Result), `"stopped":true`) {
		t.Fatalf("%s: %s %s", methodLoopStop, g.Result, g.Error)
	}
	if out := gwTool(s, sid, "dun_loop_stop", map[string]any{}); !strings.Contains(out, "no loop") {
		t.Fatalf("dun_loop_stop again: %s", out)
	}
	clk.add(10 * time.Minute)
	s.loops.tick()
	testwait.Never(t, "a firing after the stop", 200*time.Millisecond, func() bool { return loopReplies(s, sid) > 1 })
}

// Loops outlive the gateway: after a restart an overdue one fires once
// (its session brought back from its log) and goes on from then; a loop
// whose session ended is dropped.
func TestLoopAfterRestart(t *testing.T) {
	t.Parallel()
	home, cwd := t.TempDir(), t.TempDir()
	g1 := newHomeServer(t, home, nil)
	clk := useClock(g1.s.loops)
	d := dial(t, g1.hs)
	d.init()
	sid := d.newSessionIn(cwd)
	ended := d.newSessionIn(cwd)
	d.promptAll(sid, "hello")
	gwTool(g1.s, sid, "dun_loop", map[string]any{"prompt": "echo looped", "every": "5m"})
	gwTool(g1.s, ended, "dun_loop", map[string]any{"prompt": "echo looped", "every": "5m"})
	id := d.request("session/close", map[string]any{"sessionId": ended})
	d.until("session/close's answer", isResponse(id))
	g1.stop()

	g2 := newHomeServer(t, home, nil)
	clk2 := useClock(g2.s.loops)
	clk2.t = clk.t.Add(20 * time.Minute) // four firings overdue
	g2.s.loops.tick()
	testwait.Until(t, "the overdue firing", 0, func() bool {
		a := g2.s.agents["fake"]
		a.mu.Lock()
		held := a.sessions[sid] != nil
		a.mu.Unlock()
		return held && loopReplies(g2.s, sid) == 1
	})
	in := g2.s.loops.info("fake", sid)
	if in == nil || !in.Next.Equal(clk2.t.Add(5*time.Minute)) {
		t.Fatalf("next after the overdue firing: %+v", in)
	}
	if g2.s.loops.info("fake", ended) != nil {
		t.Fatal("the ended session's loop is kept")
	}
	g2.s.loops.tick()
	testwait.Never(t, "a second overdue firing", 200*time.Millisecond, func() bool { return countMarked(sessionLog(g2.s, "fake", sid), metaLoop) > 1 })
	b, _ := os.ReadFile(filepath.Join(home, "loops.json"))
	var es []loopEntry
	if json.Unmarshal(b, &es) != nil || len(es) != 1 || es[0].SID != sid {
		t.Fatalf("loops.json: %s", b)
	}
}
