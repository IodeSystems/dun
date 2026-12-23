package acpgw

// The side bar's data (docs/dun-acp.md "The side bar's data"; Carl's
// mockup, docs/mockups/sidebar.html): the side bar draws every session,
// the ones the desk has not opened too, so /sessions' rows carry what it
// shows of each — the spend so far (cost), the last tool call's line
// (line), where it stands (activity) and its next scheduled firing (next)
// — and the answer carries the host's loops (loops: the gateway's
// dun_loop's and dund's /loop and /schedule entries) for its Scheduled
// section. As they change, the gateway pushes the rows of the sessions it
// holds, and the loops, to every desk connected to any of its agents: a
// _dunacp/sessions note (pushSide). A desk with no connection to a host
// reads them on its next /sessions.

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/iodesystems/dun/proto"
)

// noteSessions is the push: {host, rows: [sidePatch], loops?: [sideLoop]}.
// Only a desk that asks for it in its initialize gets it
// (clientCapabilities._meta["dunacp/sessions"]: true): an editor's ACP
// client, or a test reading every message, is not sent what it did not ask.
const (
	noteSessions = "_dunacp/sessions"
	capSessions  = "dunacp/sessions"
)

// wantsSide: initialize's params ask for the pushes.
func wantsSide(params json.RawMessage) bool {
	var p struct {
		Caps struct {
			Meta map[string]any `json:"_meta"`
		} `json:"clientCapabilities"`
	}
	_ = json.Unmarshal(params, &p)
	return p.Caps.Meta[capSessions] == true
}

// sidePeer is a desk that may want the pushes (conn).
type sidePeer interface{ wantsSide() bool }

func (c *conn) wantsSide() bool { return c.side.Load() }

// The activities (Carl 2026-12-15, the mockup's legend: "Waiting on you ·
// Working · Working on a plan · Scheduled · Done · Your turn · Stopped").
const (
	actWaiting     = "waiting"      // a permission or a form waits on the person
	actWorking     = "working"      // a turn runs
	actPlanWorking = "plan-working" // a turn runs on a plan (an entry not completed) or with subagents
	actScheduled   = "scheduled"    // no turn runs and a loop or a scheduled message is set
	actDone        = "done"         // the turn ended with every plan entry completed
	actYourTurn    = "your-turn"    // the turn ended and nothing is asked
	actStopped     = "stopped"      // the last turn ended short: max_tokens, max_turn_requests, refusal, cancelled, or an error
)

var (
	// sideDelay coalesces a session's changes into one push.
	sideDelay = 300 * time.Millisecond
	// sideTail is how much of a log's end /sessions reads for a row the
	// gateway does not hold; sideSeedMax, how many of a held session's
	// newest log entries seed what the gateway keeps of it.
	sideTail    = int64(256 << 10)
	sideSeedMax = 5000
	// sideDundTTL is how long dund's schedule is reused.
	sideDundTTL = 5 * time.Second
)

// sideCost is a session's spend so far: the last usage_update's cost.
// Estimate: the agent priced it itself (the cost's _meta.estimate, dun's).
type sideCost struct {
	Amount   float64 `json:"amount"`
	Currency string  `json:"currency,omitempty"`
	Estimate bool    `json:"estimate,omitempty"`
}

// sideNext is a session's next scheduled firing, or one loop of the
// host's. At is when; zero with Idle, a self-paced loop that fires when
// the session's turn ends, or an idle loop that fires when it goes quiet.
// Every is the loop's pace: "5m", "self", "cron <expr>", "idle [after]";
// "" for a message scheduled once. Gate is the command that must exit 0
// first ("idle, if gh run fails"). From says whose: "gateway" (dun_loop,
// loops.go) or "dund" (/loop and /schedule, dund's scheduler).
type sideNext struct {
	From   string    `json:"from"`
	At     time.Time `json:"at,omitzero"`
	Idle   bool      `json:"idle,omitempty"`
	Every  string    `json:"every,omitempty"`
	Gate   string    `json:"gate,omitempty"`
	Prompt string    `json:"prompt,omitempty"`
}

// sideLoop is one of the host's loops (or scheduled messages), for the
// Scheduled section: its session as the rows name it (Agent, SessionID),
// dund's entry id and session name for one of dund's, runs so far, and
// for a gateway loop with a count the firings left.
type sideLoop struct {
	sideNext
	Agent     string `json:"agent"`
	SessionID string `json:"sessionId"`
	ID        int    `json:"id,omitempty"`
	Name      string `json:"name,omitempty"`
	Runs      int    `json:"runs,omitempty"`
	Left      int    `json:"left,omitempty"`
}

// sidePatch is a pushed row: a session's side bar fields. Each replaces
// the desk's (absent: none).
type sidePatch struct {
	Agent     string    `json:"agent"`
	SessionID string    `json:"sessionId"`
	Live      bool      `json:"live"`
	Updated   time.Time `json:"updated"`
	Cost      *sideCost `json:"cost,omitempty"`
	Line      string    `json:"line,omitempty"`
	Activity  string    `json:"activity,omitempty"`
	Next      *sideNext `json:"next,omitempty"`
}

// sideTrack is what a session's messages say of it, applied in order:
// every field is its latest value, so a message applied twice in order
// (a seed over what was applied already) changes nothing.
type sideTrack struct {
	cost     *sideCost
	line     string
	plan     int             // entries in the last plan
	planOpen int             // of those, not completed
	subs     map[string]bool // subagent tool calls running, by id
	stop     string          // the last turn's stopReason
	failed   bool            // the last turn ended in an error
}

// apply takes one message of the session's; it reports whether what the
// side bar shows changed.
func (t *sideTrack) apply(m msg) bool {
	switch m.method() {
	case notePromptDone:
		var p struct {
			StopReason string          `json:"stopReason"`
			Error      json.RawMessage `json:"error"`
		}
		_ = json.Unmarshal(m["params"], &p)
		failed := len(p.Error) > 0 && string(p.Error) != "null"
		ch := t.stop != p.StopReason || t.failed != failed || len(t.subs) > 0
		t.stop, t.failed, t.subs = p.StopReason, failed, nil
		return ch
	case "session/update":
	default:
		return false
	}
	var p struct {
		Update struct {
			Kind       string `json:"sessionUpdate"`
			ToolCallID string `json:"toolCallId"`
			Title      string `json:"title"`
			Status     string `json:"status"`
			RawInput   struct {
				TitleForUser string `json:"title_for_user"`
				Subagent     any    `json:"subagent_type"`
			} `json:"rawInput"`
			Cost *struct {
				Amount   *float64 `json:"amount"`
				Currency string   `json:"currency"`
				Meta     struct {
					Estimate bool `json:"estimate"`
				} `json:"_meta"`
			} `json:"cost"`
			Entries []struct {
				Status string `json:"status"`
			} `json:"entries"`
			Meta map[string]json.RawMessage `json:"_meta"`
		} `json:"update"`
	}
	if json.Unmarshal(m["params"], &p) != nil {
		return false
	}
	u := p.Update
	switch u.Kind {
	case "usage_update":
		if u.Cost == nil || u.Cost.Amount == nil {
			return false
		}
		c := &sideCost{Amount: *u.Cost.Amount, Currency: u.Cost.Currency, Estimate: u.Cost.Meta.Estimate}
		if t.cost != nil && *t.cost == *c {
			return false
		}
		t.cost = c
		return true
	case "tool_call", "tool_call_update":
		ch := false
		title := strings.TrimSpace(u.RawInput.TitleForUser)
		if title == "" {
			title = strings.TrimSpace(u.Title)
		}
		if title != "" {
			if l := oneLine(title, 200); l != t.line {
				t.line, ch = l, true
			}
		}
		if u.ToolCallID != "" {
			_, sub := u.RawInput.Subagent.(string)
			running := u.Status == "pending" || u.Status == "in_progress" || (u.Status == "" && u.Kind == "tool_call")
			switch {
			case sub && running && !t.subs[u.ToolCallID]:
				if t.subs == nil {
					t.subs = map[string]bool{}
				}
				t.subs[u.ToolCallID], ch = true, true
			case (u.Status == "completed" || u.Status == "failed") && t.subs[u.ToolCallID]:
				delete(t.subs, u.ToolCallID)
				ch = true
			}
		}
		return ch
	case "plan":
		open := 0
		for _, e := range u.Entries {
			if e.Status != "completed" {
				open++
			}
		}
		ch := t.plan != len(u.Entries) || t.planOpen != open
		t.plan, t.planOpen = len(u.Entries), open
		return ch
	case "user_message_chunk":
		// A new turn: the last one's end no longer stands. The gateway's own
		// blocks (another session's message, instructions) are not the
		// person's prompt, but they start a turn too.
		ch := t.stop != "" || t.failed
		t.stop, t.failed = "", false
		return ch
	}
	return false
}

// activity is where the session stands: asking, a question waits on the
// person; prompting, a turn runs; scheduled, a loop or message is set.
func (t *sideTrack) activity(asking, prompting, scheduled bool) string {
	switch {
	case asking:
		return actWaiting
	case prompting && (t.planOpen > 0 || len(t.subs) > 0):
		return actPlanWorking
	case prompting:
		return actWorking
	case t.failed || (t.stop != "" && t.stop != "end_turn"):
		return actStopped
	case scheduled:
		return actScheduled
	case t.plan > 0 && t.planOpen == 0:
		return actDone
	}
	return actYourTurn
}

// sideSeed applies the session's newest log entries once, so what a
// restored or reloaded session held before the gateway did counts. a.mu
// is held.
func (ss *session) sideSeed() {
	if ss.sideSeeded {
		return
	}
	ss.sideSeeded = true
	for _, m := range ss.log[max(0, len(ss.log)-sideSeedMax):] {
		ss.side.apply(m)
	}
}

// scanSide is what a log's last sideTail bytes say of its session, for a
// row the gateway does not hold. Only the lines that can matter are
// parsed.
func scanSide(path string, size int64) sideTrack {
	var t sideTrack
	f, err := os.Open(path)
	if err != nil {
		return t
	}
	defer f.Close()
	off := max(0, size-sideTail)
	buf := make([]byte, size-off)
	n, _ := f.ReadAt(buf, off)
	buf = buf[:n]
	if off > 0 {
		i := bytes.IndexByte(buf, '\n')
		if i < 0 {
			return t
		}
		buf = buf[i+1:]
	}
	keys := [][]byte{[]byte(`"usage_update"`), []byte(`"tool_call`), []byte(`"plan"`), []byte(`"user_message_chunk"`), []byte(notePromptDone)}
	for _, line := range bytes.Split(buf, []byte{'\n'}) {
		hit := false
		for _, k := range keys {
			if bytes.Contains(line, k) {
				hit = true
				break
			}
		}
		if !hit {
			continue
		}
		if m, err := parseMsg(line); err == nil {
			t.apply(m)
		}
	}
	return t
}

// sideHub coalesces the changes to push, and keeps dund's schedule.
type sideHub struct {
	mu    sync.Mutex
	dirty map[[2]string]bool // agent, sid
	loops bool               // the loops changed: push them, and every held session's row
	timer *time.Timer

	dmu      sync.Mutex
	dundAt   time.Time
	dundList []proto.SchedEntry
	lastSent string // the loops last pushed, as JSON
}

// mark says session (agent, sid)'s row changed. It takes no agent's lock.
func (s *Server) sideMark(agent, sid string) {
	h := &s.side
	h.mu.Lock()
	if h.dirty == nil {
		h.dirty = map[[2]string]bool{}
	}
	h.dirty[[2]string{agent, sid}] = true
	h.armLocked(s)
	h.mu.Unlock()
}

// sideMarkLoops says the loops changed.
func (s *Server) sideMarkLoops() {
	h := &s.side
	h.mu.Lock()
	h.loops = true
	h.armLocked(s)
	h.mu.Unlock()
}

func (h *sideHub) armLocked(s *Server) {
	if h.timer == nil {
		h.timer = time.AfterFunc(sideDelay, func() { s.pushSide(context.Background()) })
	}
}

// pushSide sends what changed to every desk on every agent.
func (s *Server) pushSide(ctx context.Context) {
	h := &s.side
	h.mu.Lock()
	dirty, loops := h.dirty, h.loops
	h.dirty, h.loops, h.timer = nil, false, nil
	h.mu.Unlock()
	all, dundLoops := s.sideLoops(ctx)
	b, _ := json.Marshal(all)
	h.dmu.Lock()
	if string(b) != h.lastSent {
		loops = true // dund's changed too (a /loop typed in a session)
		h.lastSent = string(b)
	}
	h.dmu.Unlock()
	var rows []sidePatch
	for _, a := range s.agentList() {
		a.mu.Lock()
		for sid, ss := range a.sessions {
			if loops || dirty[[2]string{a.Name, sid}] {
				rows = append(rows, s.livePatch(a, ss, dundLoops))
			}
		}
		a.mu.Unlock()
	}
	if len(rows) == 0 && !loops {
		return
	}
	s.modelMark() // what it sends is the gateway source's too (model.go)
	sort.Slice(rows, func(i, j int) bool { return rows[i].Agent+rows[i].SessionID < rows[j].Agent+rows[j].SessionID })
	p := map[string]any{"host": s.Name, "rows": rows}
	if rows == nil {
		p["rows"] = []sidePatch{}
	}
	if loops {
		p["loops"] = all
	}
	n := notification(noteSessions, p)
	for _, a := range s.agentList() {
		a.mu.Lock()
		for c := range a.peers {
			if w, ok := c.(sidePeer); ok && w.wantsSide() {
				c.send(n)
			}
		}
		a.mu.Unlock()
	}
}

// livePatch is held session ss's row. a.mu is held.
func (s *Server) livePatch(a *Agent, ss *session, dund map[string]*sideNext) sidePatch {
	ss.sideSeed()
	asking := false
	for _, r := range a.in {
		if r.sid == ss.id {
			asking = true
			break
		}
	}
	next := s.nextOf(a.Name, ss.id, dund, ss.id, ss.agentID)
	p := sidePatch{Agent: a.Name, SessionID: ss.id, Live: true, Updated: time.Now().UTC(),
		Cost: ss.side.cost, Line: ss.side.line, Next: next,
		Activity: ss.side.activity(asking, ss.prompting, next != nil)}
	return p
}

// nextOf is session (agent, sid)'s next firing: its gateway loop's, else
// the soonest of dund's entries for any of ids (dund knows a gateway's
// dun session by its agent id).
func (s *Server) nextOf(agent, sid string, dund map[string]*sideNext, ids ...string) *sideNext {
	if in := s.loops.info(agent, sid); in != nil {
		return &sideNext{From: "gateway", At: in.Next.UTC(), Every: in.Every, Gate: in.Gate, Prompt: in.Prompt}
	}
	for _, id := range ids {
		if n := dund[id]; id != "" && n != nil {
			return n
		}
	}
	return nil
}

// sideLoops is every loop on the host: the gateway's, then dund's, each
// by when it fires (an idle one last); and dund's soonest per dund session
// id.
func (s *Server) sideLoops(ctx context.Context) ([]sideLoop, map[string]*sideNext) {
	out := []sideLoop{}
	for _, e := range s.loops.all() {
		out = append(out, sideLoop{sideNext: sideNext{From: "gateway", At: e.At.UTC(), Every: shortDuration(e.Every), Gate: e.Gate, Prompt: e.Prompt},
			Agent: e.Agent, SessionID: e.SID, Left: e.Left})
	}
	soonest := map[string]*sideNext{}
	es := s.dundSched(ctx)
	if len(es) > 0 {
		dunAgent := ""
		if a := s.dunAgent(ctx); a != nil {
			dunAgent = a.Name
		}
		gw := s.dundHeld() // dund id -> the gateway's (agent, sid)
		for _, e := range es {
			n := sideNext{From: "dund", At: e.At.UTC(), Idle: e.At.IsZero(), Gate: e.Gate, Prompt: e.Text}
			switch {
			case e.Cron != "":
				n.Every = "cron " + e.Cron
			case e.Idle != nil:
				// An idle loop has no firing time: its At is only the
				// cooldown after a run. It fires when the session goes quiet.
				n.At, n.Idle, n.Every = time.Time{}, true, "idle"
				if *e.Idle > 0 {
					n.Every += " " + shortDuration(*e.Idle)
				}
			case e.Every == proto.SelfPaced:
				n.Every = "self"
			case e.Every > 0:
				n.Every = shortDuration(e.Every)
			}
			l := sideLoop{sideNext: n, Agent: dunAgent, SessionID: e.Session, ID: e.ID, Name: e.Name, Runs: e.Iteration}
			if k, ok := gw[e.Session]; ok {
				l.Agent, l.SessionID = k[0], k[1]
			}
			out = append(out, l)
			if cur := soonest[e.Session]; cur == nil || soonerNext(&n, cur) {
				c := n
				soonest[e.Session] = &c
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return soonerNext(&out[i].sideNext, &out[j].sideNext) })
	return out, soonest
}

// soonerNext: x fires before y; one with no time (idle) after every timed one.
func soonerNext(x, y *sideNext) bool {
	if x.At.IsZero() != y.At.IsZero() {
		return y.At.IsZero()
	}
	return x.At.Before(y.At)
}

// dundHeld maps the dund ids of the gateway's dun sessions to their
// (agent, sid).
func (s *Server) dundHeld() map[string][2]string {
	out := map[string][2]string{}
	for _, a := range s.agentList() {
		if !s.isDunAgent(a) {
			continue
		}
		a.mu.Lock()
		for sid, ss := range a.sessions {
			out[sid] = [2]string{a.Name, sid}
			if ss.agentID != "" {
				out[ss.agentID] = [2]string{a.Name, sid}
			}
		}
		a.mu.Unlock()
	}
	return out
}

// dundSched is dund's schedule (sched_list), reused for sideDundTTL; nil
// when dund is not used, does not answer, or is older than sched_list.
func (s *Server) dundSched(ctx context.Context) []proto.SchedEntry {
	sock := s.msg.dund()
	if sock == "" {
		return nil
	}
	h := &s.side
	h.dmu.Lock()
	if time.Since(h.dundAt) < sideDundTTL {
		l := h.dundList
		h.dmu.Unlock()
		return l
	}
	h.dmu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	var l []proto.SchedEntry
	ev, err := dundAsk(ctx, sock, &proto.SchedList{})
	if err == nil {
		if r, ok := ev.Payload.(*proto.SchedListing); ok {
			l = r.Entries
		}
	}
	h.dmu.Lock()
	h.dundAt, h.dundList = time.Now(), l
	h.dmu.Unlock()
	return l
}

// sideRows fills /sessions' rows' side bar fields, and is the host's
// loops: a held session's from what the gateway keeps of it, a log's from
// its end, one of dund's from dund's state.
func (s *Server) sideRows(ctx context.Context, rows []loggedSession) []sideLoop {
	all, dund := s.sideLoops(ctx)
	for i := range rows {
		r := &rows[i]
		if r.Dund {
			r.Next = dund[r.SessionID]
			var t sideTrack
			r.Activity = t.activity(r.State == "asking", r.State == "busy", r.Next != nil)
			continue
		}
		if r.Listed || r.path == "" {
			continue // an agent's own list's: nothing the gateway read
		}
		if a := s.agent(r.Agent); a != nil {
			a.mu.Lock()
			ss := a.sessions[r.SessionID]
			if ss != nil {
				p := s.livePatch(a, ss, dund)
				r.Cost, r.Line, r.Activity, r.Next = p.Cost, p.Line, p.Activity, p.Next
			}
			a.mu.Unlock()
			if ss != nil {
				continue
			}
		}
		t := scanSide(r.path, r.Size)
		r.Cost, r.Line = t.cost, t.line
		r.Next = s.nextOf(r.Agent, r.SessionID, dund, r.SessionID, r.AgentSessionID)
		r.Activity = t.activity(false, false, r.Next != nil)
	}
	return all
}
