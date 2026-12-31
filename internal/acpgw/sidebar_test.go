package acpgw

import (
	"bufio"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/dun/proto"
)

// fakeSpend is the fake agent's "spend <stopReason>": a subagent's tool
// call with a title_for_user, its end, a usage_update with a cost, and
// the turn's end with stopReason.
func fakeSpend(send func(map[string]any), id json.RawMessage, sid, text string) bool {
	stop, ok := strings.CutPrefix(text, "spend ")
	if !ok {
		return false
	}
	up := func(u map[string]any) {
		send(map[string]any{"method": "session/update", "params": map[string]any{"sessionId": sid, "update": u}})
	}
	up(map[string]any{"sessionUpdate": "tool_call", "toolCallId": "c1", "title": "bash", "status": "in_progress",
		"rawInput": map[string]any{"command": "make e2e", "title_for_user": "Running the e2e\nsuite"}})
	up(map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": "c1", "status": "completed"})
	up(map[string]any{"sessionUpdate": "usage_update", "used": 1000, "size": 200000,
		"cost": map[string]any{"amount": 1.84, "currency": "USD", "_meta": map[string]any{"estimate": true}}})
	send(map[string]any{"id": id, "result": map[string]any{"stopReason": strings.TrimSpace(stop)}})
	return true
}

func sideUpdate(kind string, u map[string]any) msg {
	u["sessionUpdate"] = kind
	return notification("session/update", map[string]any{"sessionId": "s", "update": u})
}

// What a session's messages say of it, and where that leaves it.
func TestSideTrack(t *testing.T) {
	t.Parallel()
	var tr sideTrack
	if a := tr.activity(false, false, false); a != actYourTurn {
		t.Errorf("nothing yet: %s", a)
	}
	if !tr.apply(sideUpdate("tool_call", map[string]any{"toolCallId": "a", "title": "Read go.mod", "status": "in_progress"})) || tr.line != "Read go.mod" {
		t.Errorf("a tool call's title: %q", tr.line)
	}
	tr.apply(sideUpdate("tool_call", map[string]any{"toolCallId": "b", "title": "Task", "status": "in_progress",
		"rawInput": map[string]any{"subagent_type": "explore", "title_for_user": "Looking for the  list\ncode"}}))
	if tr.line != "Looking for the list code" || tr.activity(false, true, false) != actPlanWorking {
		t.Errorf("a subagent's: %q %s", tr.line, tr.activity(false, true, false))
	}
	if tr.activity(true, true, false) != actWaiting {
		t.Error("an ask is waiting, over working")
	}
	tr.apply(sideUpdate("tool_call_update", map[string]any{"toolCallId": "b", "status": "completed"}))
	if tr.activity(false, true, false) != actWorking {
		t.Errorf("the subagent ended: %s", tr.activity(false, true, false))
	}
	tr.apply(sideUpdate("plan", map[string]any{"entries": []any{map[string]any{"status": "completed"}, map[string]any{"status": "in_progress"}}}))
	if tr.activity(false, true, false) != actPlanWorking {
		t.Error("a plan with an open entry")
	}
	if tr.apply(sideUpdate("usage_update", map[string]any{"used": 1, "size": 2})) {
		t.Error("a usage_update with no cost changes nothing")
	}
	tr.apply(sideUpdate("usage_update", map[string]any{"cost": map[string]any{"amount": 0.5, "currency": "USD"}}))
	if tr.apply(sideUpdate("usage_update", map[string]any{"cost": map[string]any{"amount": 0.5, "currency": "USD"}})) {
		t.Error("the same cost again is no change")
	}
	if tr.cost == nil || tr.cost.Amount != 0.5 || tr.cost.Estimate {
		t.Errorf("cost: %+v", tr.cost)
	}
	tr.apply(sideUpdate("plan", map[string]any{"entries": []any{map[string]any{"status": "completed"}}}))
	tr.apply(notification(notePromptDone, map[string]any{"sessionId": "s", "stopReason": "end_turn"}))
	if a := tr.activity(false, false, false); a != actDone {
		t.Errorf("the plan finished: %s", a)
	}
	if a := tr.activity(false, false, true); a != actScheduled {
		t.Errorf("with a loop: %s", a)
	}
	tr.apply(sideUpdate("user_message_chunk", map[string]any{"content": map[string]any{"type": "text", "text": "go on"}}))
	tr.apply(notification(notePromptDone, map[string]any{"sessionId": "s", "stopReason": "max_turn_requests"}))
	if a := tr.activity(false, false, true); a != actStopped {
		t.Errorf("a turn cap: %s, over scheduled", a)
	}
	tr.apply(sideUpdate("user_message_chunk", map[string]any{"content": map[string]any{"type": "text", "text": "again"}}))
	tr.apply(notification(notePromptDone, map[string]any{"sessionId": "s", "error": map[string]any{"message": "boom"}}))
	if a := tr.activity(false, false, false); a != actStopped {
		t.Errorf("an error: %s", a)
	}
	tr.apply(sideUpdate("user_message_chunk", map[string]any{"content": map[string]any{"type": "text", "text": "and"}}))
	if a := tr.activity(false, false, false); a != actDone {
		t.Errorf("a new turn clears the stop: %s", a)
	}
}

// A log the gateway does not hold is read from its end.
func TestScanSide(t *testing.T) {
	home := t.TempDir()
	at := time.Now().Add(-time.Hour)
	usage := sideUpdate("usage_update", map[string]any{"cost": map[string]any{"amount": 2.1, "currency": "USD"}})
	call := sideUpdate("tool_call", map[string]any{"toolCallId": "x", "title": "Edit sidebar.go", "status": "completed"})
	done := notification(notePromptDone, map[string]any{"sessionId": "s", "stopReason": "max_tokens"})
	writeTestLog(t, home, "fake", "s1", "/w", []string{chunk("user_message_chunk", "go"), string(call.bytes()), string(usage.bytes()), string(done.bytes())}, at)
	p := filepath.Join(home, "logs", "fake", logFileName("s1"))
	fi, _ := os.Stat(p)
	tr := scanSide(p, fi.Size())
	if tr.cost == nil || tr.cost.Amount != 2.1 || tr.line != "Edit sidebar.go" || tr.activity(false, false, false) != actStopped {
		t.Errorf("scanned: %+v %+v", tr, tr.cost)
	}
	old := sideTail
	sideTail = 40 // the tail cuts into the header and the first lines
	t.Cleanup(func() { sideTail = old })
	if tr := scanSide(p, fi.Size()); tr.cost != nil || tr.line != "" {
		t.Errorf("a short tail: %+v", tr)
	}
}

// sideNote reads the desk's messages until a _dunacp/sessions note whose
// row for sid ok accepts. ok sees the note's loops too: a push can be
// snapshotted just before a loop is set, so a row already naming the
// loop can arrive in a note that still carries the old (empty) loops
// list; the next push carries both, and the note to assert on is the
// one that does.
func sideNote(t *testing.T, d *desk, sid string, ok func(sidePatch, []sideLoop) bool) (sidePatch, []sideLoop) {
	t.Helper()
	for range 200 {
		g := d.next()
		if g.Method != noteSessions {
			continue
		}
		var p struct {
			Host  string      `json:"host"`
			Rows  []sidePatch `json:"rows"`
			Loops []sideLoop  `json:"loops"`
		}
		if err := json.Unmarshal(g.Params, &p); err != nil {
			t.Fatal(err)
		}
		for _, r := range p.Rows {
			if r.SessionID == sid && ok(r, p.Loops) {
				return r, p.Loops
			}
		}
	}
	t.Fatalf("no %s note for %s", noteSessions, sid)
	return sidePatch{}, nil
}

// The side bar's fields are pushed to the desks as they change, and are
// in /sessions' rows: the cost, the last title_for_user, the activity and
// the next firing, with the host's loops.
func TestSidePushedAndListed(t *testing.T) {
	old := sideDelay
	sideDelay = time.Millisecond
	t.Cleanup(func() { sideDelay = old })
	s, hs := newTestServer(t)
	s.Home = t.TempDir()
	other := dial(t, hs)
	other.init() // asks for no pushes
	d := dial(t, hs)
	g, _ := d.until("initialize answer", isResponse(d.request("initialize", map[string]any{"protocolVersion": 1,
		"clientCapabilities": map[string]any{"_meta": map[string]any{capSessions: true}}})))
	if g.Error != nil {
		t.Fatalf("initialize: %s", g.Error)
	}
	sid := d.newSession()

	d.request("session/prompt", prompt(sid, "spend max_turn_requests"))
	r, _ := sideNote(t, d, sid, func(r sidePatch, _ []sideLoop) bool { return r.Activity == actStopped })
	if r.Cost == nil || r.Cost.Amount != 1.84 || r.Cost.Currency != "USD" || !r.Cost.Estimate || r.Line != "Running the e2e suite" || !r.Live || r.Agent != "fake" {
		t.Errorf("pushed: %+v %+v", r, r.Cost)
	}

	// A loop: scheduled, with its next firing, and in the loops.
	if _, err := s.loops.set("fake", sid, "check CI", "10m", 0); err != nil {
		t.Fatal(err)
	}
	r, loops := sideNote(t, d, sid, func(r sidePatch, loops []sideLoop) bool {
		return r.Next != nil && len(loops) == 1 && loops[0].SessionID == sid
	})
	if r.Next.From != "gateway" || r.Next.Every != "10m" || r.Next.Prompt != "check CI" || r.Next.At.IsZero() {
		t.Errorf("next: %+v", r.Next)
	}
	if r.Activity != actStopped {
		t.Errorf("a stopped turn stays stopped with a loop: %s", r.Activity)
	}
	if len(loops) != 1 || loops[0].SessionID != sid || loops[0].Agent != "fake" || loops[0].From != "gateway" {
		t.Errorf("loops: %+v", loops)
	}

	// A question waiting on the person.
	d.request("session/prompt", prompt(sid, "ask"))
	sideNote(t, d, sid, func(r sidePatch, _ []sideLoop) bool { return r.Activity == actWaiting })

	code, _, body := get(t, hs, "/sessions", nil)
	if code != 200 {
		t.Fatalf("/sessions: %d %s", code, body)
	}
	var ans struct {
		Sessions []loggedSession `json:"sessions"`
		Loops    []sideLoop      `json:"loops"`
	}
	if err := json.Unmarshal([]byte(body), &ans); err != nil {
		t.Fatal(err)
	}
	if len(ans.Sessions) != 1 {
		t.Fatalf("rows: %s", body)
	}
	row := ans.Sessions[0]
	if row.Cost == nil || row.Cost.Amount != 1.84 || row.Line != "Running the e2e suite" || row.Activity != actWaiting || row.Next == nil || row.Next.Every != "10m" {
		t.Errorf("listed: %s", body)
	}
	if len(ans.Loops) != 1 || ans.Loops[0].Prompt != "check CI" {
		t.Errorf("listed loops: %+v", ans.Loops)
	}
	// The desk that did not ask was sent none: all it has read since its
	// initialize is the answer to this.
	_, seen := other.until("its session", isResponse(other.request("session/new", map[string]any{"cwd": "/tmp", "mcpServers": []any{}})))
	for _, g := range seen {
		if g.Method == noteSessions {
			t.Fatalf("a desk that did not ask got %s", noteSessions)
		}
	}
}

// A log only (the gateway does not hold its session) is listed from its
// end, scheduled by its loop.
func TestSideListedFromALog(t *testing.T) {
	t.Parallel()
	s := NewServer(Config{Agents: map[string]AgentConfig{"fake": {Command: "/bin/false"}}}, "tok", t.Logf)
	s.Home = t.TempDir()
	usage := sideUpdate("usage_update", map[string]any{"cost": map[string]any{"amount": 0.07, "currency": "USD"}})
	call := sideUpdate("tool_call", map[string]any{"toolCallId": "x", "title": "Drafting the changelog", "status": "completed"})
	done := notification(notePromptDone, map[string]any{"sessionId": "s", "stopReason": "end_turn"})
	writeTestLog(t, s.Home, "fake", "s1", "/w", []string{chunk("user_message_chunk", "go"), string(call.bytes()), string(usage.bytes()), string(done.bytes())}, time.Now())
	if _, err := s.loops.set("fake", "s1", "draft the changelog", "1h", 0); err != nil {
		t.Fatal(err)
	}
	rows, _ := s.loggedSessions()
	loops := s.sideRows(t.Context(), rows)
	if len(rows) != 1 || rows[0].Cost == nil || rows[0].Cost.Amount != 0.07 || rows[0].Line != "Drafting the changelog" || rows[0].Activity != actScheduled || rows[0].Next == nil {
		t.Fatalf("rows: %+v", rows)
	}
	if len(loops) != 1 || loops[0].Every != "1h" {
		t.Errorf("loops: %+v", loops)
	}
}

// fakeDundSched serves sched_list on a unix socket with es, as dund does.
func fakeDundSched(t *testing.T, es []proto.SchedEntry) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "dund")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "dund.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				var cmd proto.Command
				if json.NewDecoder(bufio.NewReader(c)).Decode(&cmd) != nil {
					return
				}
				var ev proto.Event
				if _, ok := cmd.Payload.(*proto.SchedList); ok {
					ev = proto.NewEvent(&proto.SchedListing{Entries: es})
				} else {
					ev = proto.NewEvent(&proto.Ack{Error: cmd.Type + " needs a session"})
				}
				ev.Re = cmd.CID
				_ = json.NewEncoder(c).Encode(ev)
			}()
		}
	}()
	return sock
}

// dund's entries (/loop, /schedule) are the host's loops too, and mark
// the dund session they belong to; a self-paced one is idle.
func TestSideDundLoops(t *testing.T) {
	t.Parallel()
	tenMin := 10 * time.Minute
	s := NewServer(Config{Agents: map[string]AgentConfig{"fake": {Command: "/bin/false"}}}, "tok", t.Logf)
	s.Home = t.TempDir()
	at := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	sock := fakeDundSched(t, []proto.SchedEntry{
		{ID: 2, Session: "d-watch", Name: "watch CI", Every: proto.SelfPaced, Text: "watch CI", Gate: "gh run list | grep -q failure", Awaiting: true},
		{ID: 1, Session: "d-notes", Name: "release notes", At: at, Every: 24 * time.Hour, Text: "draft the notes", Iteration: 3},
		{ID: 3, Session: "d-nightly", Name: "nightly", At: at.Add(time.Hour), Cron: "0 2 * * *", Text: "plan 4", Plan: true, Step: "4"},
		{ID: 4, Session: "d-queue", Name: "queue", At: time.Now().Add(-time.Minute).UTC(), Idle: &tenMin, Text: "check the queue"},
	})
	s.msg.dund = func() string { return sock }
	rows := []loggedSession{{Agent: "dun", SessionID: "d-notes", Dund: true, State: "idle"}, {Agent: "dun", SessionID: "d-busy", Dund: true, State: "busy"}}
	loops := s.sideRows(t.Context(), rows)
	if len(loops) != 4 || loops[0].ID != 1 || !loops[0].At.Equal(at) || loops[0].Every != "24h" || loops[0].Runs != 3 || loops[0].Name != "release notes" {
		t.Fatalf("loops: %+v", loops)
	}
	// A cron loop shows its expression as its pace, not as a one-off.
	if c := loops[1]; c.ID != 3 || c.Every != "cron 0 2 * * *" || c.Prompt != "plan 4" {
		t.Errorf("the cron one: %+v", c)
	}
	// An idle loop's At is a cooldown, not a firing: it shows idle, with
	// its after, sorted with the untimed ones (never as a past one-off).
	var self, idle *sideLoop
	for i := range loops[2:] {
		switch loops[2+i].ID {
		case 2:
			self = &loops[2+i]
		case 4:
			idle = &loops[2+i]
		}
	}
	if w := self; w == nil || !w.Idle || !w.At.IsZero() || w.Every != "self" || w.Gate == "" || w.From != "dund" {
		t.Errorf("the self-paced one: %+v", w)
	}
	if w := idle; w == nil || !w.Idle || !w.At.IsZero() || w.Every != "idle 10m" {
		t.Errorf("the idle one: %+v", w)
	}
	if rows[0].Activity != actScheduled || rows[0].Next == nil || !rows[0].Next.At.Equal(at) {
		t.Errorf("a dund row with a loop: %+v", rows[0])
	}
	if rows[1].Activity != actWorking || rows[1].Next != nil {
		t.Errorf("a busy dund row: %+v", rows[1])
	}
}
