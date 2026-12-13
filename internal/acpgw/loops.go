package acpgw

// Loops (docs/dun-acp.md "Loops"; Carl 2026-12-12: "The agents don't have
// the ability to start a loop"). dun_loop, in dun-acp-msg, so every agent
// has it: the gateway sends the calling session a prompt every so often.
//
//   - One loop per session; a new dun_loop replaces it, dun_loop_stop ends
//     it, and count ends it after that many firings.
//   - A firing that comes due while the session's turn runs waits for the
//     turn's end; at most one waits (Pending), however long the turn.
//   - Loops are kept in <home>/loops.json. After a restart an overdue loop
//     fires once and goes on from then: Next is always from the firing, not
//     from the last Next.
//   - A session the gateway does not hold (it restarted) is brought back
//     from its log, as a desk's session/load would; one with no log (ended)
//     drops its loop, logged.
//   - The desks see a session's loop as a _dunacp/loop note ({sessionId,
//     loop: {every, prompt, next, left} or null}), in its log, and in
//     /sessions' rows; a desk stops it with _dunacp/loop/stop.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	// noteLoop tells a session's desks its loop: {sessionId, loop}.
	noteLoop = "_dunacp/loop"
	// metaLoop marks a loop's prompt block: {every}.
	metaLoop = "dunacp/loop"
	// methodLoopStop is a desk's Stop loop: {sessionId} → {stopped}.
	methodLoopStop = "_dunacp/loop/stop"
)

// loopMin is the shortest every; loopIdle, how long the scheduler sleeps
// with nothing due (it is kicked on a change).
var (
	loopMin  = time.Minute
	loopIdle = time.Hour
)

// loopEntry is one session's loop, as loops.json keeps it.
type loopEntry struct {
	Agent  string    `json:"agent"`
	SID    string    `json:"sessionId"`
	Prompt string    `json:"prompt"`
	Every  string    `json:"every"`          // as given: "5m"
	Left   int       `json:"left,omitempty"` // firings left; 0: until stopped
	Next   time.Time `json:"next"`
	// Pending: it came due while a turn ran; it fires at the turn's end.
	Pending bool `json:"pending,omitempty"`
}

func (e *loopEntry) every() time.Duration {
	d, _ := time.ParseDuration(e.Every)
	return max(d, loopMin)
}

// loopInfo is a loop as the desks see it.
type loopInfo struct {
	Every  string    `json:"every"`
	Prompt string    `json:"prompt"`
	Next   time.Time `json:"next"`
	Left   int       `json:"left,omitempty"`
}

func (e *loopEntry) info() *loopInfo {
	return &loopInfo{Every: e.Every, Prompt: e.Prompt, Next: e.Next, Left: e.Left}
}

type loopHub struct {
	s    *Server
	home func() string
	now  func() time.Time // the tests' clock
	mu   sync.Mutex
	m    map[string]*loopEntry // "agent:sid"; nil until loaded
	busy map[string]bool       // firing now: a second firing of it waits
	kick chan struct{}
	stop chan struct{}
	once sync.Once
	run  sync.Once
}

func newLoopHub(s *Server, home func() string) *loopHub {
	return &loopHub{s: s, home: home, now: time.Now, kick: make(chan struct{}, 1), stop: make(chan struct{})}
}

func (h *loopHub) close() { h.once.Do(func() { close(h.stop) }) }

// StartLoops runs the loops (dun-acp serve): those loops.json kept fire
// from now, an overdue one once.
func (s *Server) StartLoops() {
	s.loops.run.Do(func() { go s.loops.loop() })
}

func (h *loopHub) loop() {
	for {
		t := time.NewTimer(h.untilNext())
		select {
		case <-t.C:
			h.tick()
		case <-h.kick:
			t.Stop()
		case <-h.stop:
			t.Stop()
			return
		}
	}
}

func (h *loopHub) poke() {
	select {
	case h.kick <- struct{}{}:
	default:
	}
}

// untilNext is how long until the next loop is due.
func (h *loopHub) untilNext() time.Duration {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.loadLocked()
	d := loopIdle
	now := h.now()
	for _, e := range h.m {
		d = min(d, max(0, e.Next.Sub(now)))
	}
	return d
}

func (h *loopHub) file() string {
	if h.home() == "" {
		return ""
	}
	return filepath.Join(h.home(), "loops.json")
}

// loadLocked reads loops.json once. h.mu is held.
func (h *loopHub) loadLocked() {
	if h.m != nil {
		return
	}
	h.m = map[string]*loopEntry{}
	p := h.file()
	if p == "" {
		return
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return
	}
	var es []*loopEntry
	_ = json.Unmarshal(b, &es)
	for _, e := range es {
		if e.Agent != "" && e.SID != "" && e.Prompt != "" {
			h.m[e.Agent+":"+e.SID] = e
		}
	}
}

// saveLocked writes loops.json. h.mu is held.
func (h *loopHub) saveLocked() {
	p := h.file()
	if p == "" {
		return
	}
	es := make([]*loopEntry, 0, len(h.m))
	for _, e := range h.m {
		es = append(es, e)
	}
	sort.Slice(es, func(i, j int) bool { return es[i].Agent+es[i].SID < es[j].Agent+es[j].SID })
	b, _ := json.MarshalIndent(es, "", "  ")
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		h.s.Logf("dun-acp: loops: %v", err)
		return
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		h.s.Logf("dun-acp: loops: %v", err)
		return
	}
	if err := os.Rename(tmp, p); err != nil {
		h.s.Logf("dun-acp: loops: %v", err)
	}
}

// set starts (or replaces) session (agent, sid)'s loop.
func (h *loopHub) set(agent, sid, prompt, every string, count int) (*loopInfo, error) {
	prompt = strings.TrimSpace(prompt)
	if prompt == "" {
		return nil, errors.New("a loop needs a prompt")
	}
	d, err := time.ParseDuration(strings.TrimSpace(every))
	if err != nil {
		return nil, fmt.Errorf("every: %q is not a duration (5m, 1h, 90s)", every)
	}
	if d < loopMin {
		return nil, fmt.Errorf("every: %s is less than the shortest, %s", d, loopMin)
	}
	if count < 0 {
		return nil, errors.New("count: 0 (until stopped) or more")
	}
	h.mu.Lock()
	h.loadLocked()
	e := &loopEntry{Agent: agent, SID: sid, Prompt: prompt, Every: shortDuration(d), Left: count, Next: h.now().Add(d)}
	h.m[agent+":"+sid] = e
	h.saveLocked()
	info := e.info()
	h.mu.Unlock()
	h.tell(agent, sid, info)
	h.poke()
	return info, nil
}

// shortDuration is d as a person writes it: 5m, 1h, 1h30m, 90s.
func shortDuration(d time.Duration) string {
	s := d.String()
	if strings.HasSuffix(s, "m0s") {
		s = strings.TrimSuffix(s, "0s")
	}
	if strings.HasSuffix(s, "h0m") {
		s = strings.TrimSuffix(s, "0m")
	}
	return s
}

// stopLoop ends session (agent, sid)'s loop; false when it had none.
func (h *loopHub) stopLoop(agent, sid string) bool {
	h.mu.Lock()
	h.loadLocked()
	_, ok := h.m[agent+":"+sid]
	if ok {
		delete(h.m, agent+":"+sid)
		h.saveLocked()
	}
	h.mu.Unlock()
	if ok {
		h.tell(agent, sid, nil)
		h.poke()
	}
	return ok
}

// info is session (agent, sid)'s loop, nil for none.
func (h *loopHub) info(agent, sid string) *loopInfo {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.loadLocked()
	if e := h.m[agent+":"+sid]; e != nil {
		return e.info()
	}
	return nil
}

// note is session (agent, sid)'s loop as a note, nil for none (a
// session/load's replay lacks it: Agent.replayExtras).
func (h *loopHub) note(agent, sid string) msg {
	in := h.info(agent, sid)
	if in == nil {
		return nil
	}
	return loopNoteOf(sid, in)
}

func loopNoteOf(sid string, in *loopInfo) msg {
	return notification(noteLoop, map[string]any{"sessionId": sid, "loop": in})
}

// tell records the session's loop in its log and sends it to its desks.
// h.mu is not held (a.mu is taken).
func (h *loopHub) tell(agent, sid string, in *loopInfo) {
	a := h.s.agent(agent)
	if a == nil {
		return
	}
	n := loopNoteOf(sid, in)
	a.mu.Lock()
	defer a.mu.Unlock()
	if s := a.sessions[sid]; s != nil && s.info != nil {
		s.record(n)
		s.broadcast(n, nil)
	}
}

// What a firing found.
const (
	loopFired = iota
	loopBusy  // a turn runs: it waits for the end
	loopGone  // no such session any more
)

// tick fires the loops that are due.
func (h *loopHub) tick() {
	now := h.now()
	h.mu.Lock()
	h.loadLocked()
	var due []loopEntry
	for _, e := range h.m {
		if !e.Next.After(now) {
			due = append(due, *e)
		}
	}
	h.mu.Unlock()
	for _, e := range due {
		h.fire(e, now)
	}
}

// turnEnded fires session (agent, sid)'s loop if it waited for the turn.
func (h *loopHub) turnEnded(agent, sid string) {
	h.mu.Lock()
	h.loadLocked()
	e := h.m[agent+":"+sid]
	var c loopEntry
	if e != nil {
		c = *e
	}
	h.mu.Unlock()
	if e != nil && c.Pending {
		h.fire(c, h.now())
	}
}

// fire sends e's prompt and moves it on: Next is from now (an overdue loop
// fires once), Left counts down, a gone session's loop is dropped.
func (h *loopHub) fire(e loopEntry, now time.Time) {
	k := e.Agent + ":" + e.SID
	h.mu.Lock()
	if h.busy[k] {
		h.mu.Unlock()
		return // a tick and a turn's end at once: one fires
	}
	if h.busy == nil {
		h.busy = map[string]bool{}
	}
	h.busy[k] = true
	h.mu.Unlock()
	r := h.send(e)
	h.mu.Lock()
	delete(h.busy, k)
	cur := h.m[k]
	if cur == nil || cur.Prompt != e.Prompt || cur.Every != e.Every || !cur.Next.Equal(e.Next) {
		h.mu.Unlock()
		return // replaced or stopped meanwhile
	}
	var tell *loopInfo
	ended := false
	switch r {
	case loopGone:
		delete(h.m, k)
		h.s.Logf("dun-acp: loop of %s %s dropped: the session is gone", e.Agent, e.SID)
	case loopBusy:
		cur.Pending = true
		if !cur.Next.After(now) {
			cur.Next = now.Add(cur.every())
		}
	default:
		cur.Pending = false
		cur.Next = now.Add(cur.every())
		if cur.Left > 0 {
			cur.Left--
			if cur.Left == 0 {
				delete(h.m, k)
				ended = true
			}
		}
		if !ended {
			tell = cur.info()
		}
	}
	h.saveLocked()
	h.mu.Unlock()
	if r == loopFired {
		h.tell(e.Agent, e.SID, tell)
	} else if ended {
		h.tell(e.Agent, e.SID, nil)
	}
}

// loopBlock is a loop's prompt as a block, marked for the desks.
func loopBlock(e loopEntry) json.RawMessage {
	b, _ := json.Marshal(map[string]any{"type": "text", "text": e.Prompt,
		"_meta": map[string]any{metaLoop: map[string]string{"every": e.Every}}})
	return b
}

// send gives e's session its prompt as a turn, now, if no turn runs.
func (h *loopHub) send(e loopEntry) int {
	a := h.s.agent(e.Agent)
	if a == nil {
		return loopGone
	}
	try := func() (int, bool) {
		a.mu.Lock()
		defer a.mu.Unlock()
		s := a.sessions[e.SID]
		switch {
		case s != nil && s.info != nil:
			if s.prompting || s.steerTurn != "" || len(s.held) > 0 || s.waking {
				return loopBusy, true
			}
			a.promptAs(&msgWaiter{id: "loop-" + newConnID(), wake: make(chan struct{}, 1)}, e.SID, []json.RawMessage{loopBlock(e)})
			return loopFired, true
		case s != nil && s.restoring != nil:
			return loopBusy, true
		}
		return 0, false
	}
	if r, ok := try(); ok {
		return r
	}
	if !a.logs.exists(e.SID) {
		return loopGone
	}
	ctx, cancel := context.WithTimeout(context.Background(), initTimeout+time.Minute)
	defer cancel()
	if err := a.bringBack(ctx, e.SID); err != nil {
		h.s.Logf("dun-acp: loop of %s %s: %v", e.Agent, e.SID, err)
		return loopBusy // tried again when it is next due
	}
	if r, ok := try(); ok {
		return r
	}
	return loopBusy
}

// bringBack brings back a session the gateway does not hold from its log,
// as a desk's session/load would (restore.go), with no desk.
func (a *Agent) bringBack(ctx context.Context, sid string) error {
	w := &msgWaiter{sid: sid, id: "loop-" + newConnID(), wake: make(chan struct{}, 1)}
	defer a.detach(w)
	if _, err := a.initialize(ctx, w, json.RawMessage(`{"protocolVersion":1,"clientCapabilities":{}}`)); err != nil {
		return err
	}
	a.fromClient(w, request(1, "session/load", map[string]any{"sessionId": sid, "cwd": "", "mcpServers": []any{}}))
	for {
		m, ok := w.next(ctx)
		if !ok {
			return fmt.Errorf("%s did not bring back %s in time", a.Name, sid)
		}
		if !m.isResponse() || string(m["id"]) != "1" {
			continue
		}
		if e, failed := m["error"]; failed {
			return fmt.Errorf("%s could not bring back %s: %s", a.Name, sid, e)
		}
		return nil
	}
}

// ---- the tools, in dun-acp-msg

const loopsInstructions = " Names and loops: dun_rename sets your session's title (3 words or fewer); dun_loop sends your session a prompt every so often (every: 5m, 1h; count: how many times), and dun_loop_stop stops it."

func loopTools() []map[string]any {
	str := func(d string) map[string]any { return map[string]any{"type": "string", "description": d} }
	return []map[string]any{
		{"name": "dun_rename", "description": "Set your session's title, as the person's side bar and window show it: the task at hand, 3 words or fewer (shorter is better).",
			"inputSchema": map[string]any{"type": "object", "required": []string{"title"}, "properties": map[string]any{
				"title": str("the title, at most 40 characters"),
			}}},
		{"name": "dun_loop", "description": "Send your session prompt as a turn every `every` (a duration: 5m, 1h; at least 1m), after the turn running then ends; count stops it after that many. One loop per session: a new one replaces it.",
			"inputSchema": map[string]any{"type": "object", "required": []string{"prompt", "every"}, "properties": map[string]any{
				"prompt": str("what each turn is asked"),
				"every":  str("how often: 5m, 1h, 1h30m (at least 1m)"),
				"count":  map[string]any{"type": "integer", "description": "stop after this many firings (default: until dun_loop_stop)"},
			}}},
		{"name": "dun_loop_stop", "description": "Stop your session's loop (dun_loop).",
			"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}}},
	}
}

// loopTool answers a names or loops tool; false when name is not one.
func (s *Server) loopTool(b mcpBinding, name string, raw json.RawMessage) (any, bool) {
	var p struct {
		Title  string `json:"title"`
		Prompt string `json:"prompt"`
		Every  string `json:"every"`
		Count  int    `json:"count"`
	}
	switch name {
	case "dun_rename", "dun_loop", "dun_loop_stop":
	default:
		return nil, false
	}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &p); err != nil {
			return toolErr("arguments: " + err.Error()), true
		}
	}
	a := s.agent(b.agent)
	if a == nil || b.sid == "" {
		return toolErr("no session to act on"), true
	}
	switch name {
	case "dun_rename":
		t := titleOfArg(p.Title)
		if t == "" {
			return toolErr("title: give one (3 words or fewer)"), true
		}
		if err := a.rename(b.sid, t); err != nil {
			return toolErr(err.Error()), true
		}
		return toolText("this session is " + t + " now"), true
	case "dun_loop":
		in, err := s.loops.set(b.agent, b.sid, p.Prompt, p.Every, p.Count)
		if err != nil {
			return toolErr(err.Error()), true
		}
		times := "until dun_loop_stop"
		if in.Left > 0 {
			times = fmt.Sprintf("%d times", in.Left)
		}
		return toolText(fmt.Sprintf("looping every %s, %s; next at %s", in.Every, times, in.Next.Local().Format("15:04"))), true
	default:
		if !s.loops.stopLoop(b.agent, b.sid) {
			return toolText("this session has no loop"), true
		}
		return toolText("loop stopped"), true
	}
}
