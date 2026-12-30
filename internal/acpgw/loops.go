package acpgw

// Loops (docs/dun-acp.md "Loops"; Carl 2026-12-12: "The agents don't have
// the ability to start a loop"). dun_loop, in dun-acp-msg, so every agent
// has it: the gateway sends the calling session a prompt every so often.
//
//   - One loop per session; a new dun_loop replaces it, dun_loop_stop ends
//     it, and count ends it after that many firings.
//   - The clock is internal/trigger's engine, dund's /loop's: a firing
//     that comes due while the session's turn runs waits for the turn's
//     end; at most one waits (Pending), however long the turn.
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

	"github.com/iodesystems/dun/internal/fsutil"
	"github.com/iodesystems/dun/internal/trigger"
	"github.com/iodesystems/dun/proto"
)

const (
	// noteLoop tells a session's desks its loop: {sessionId, loop}.
	noteLoop = "_dunacp/loop"
	// metaLoop marks a loop's prompt block: {every}.
	metaLoop = "dunacp/loop"
	// methodLoopStop is a desk's Stop loop: {sessionId} → {stopped}.
	methodLoopStop = "_dunacp/loop/stop"
)

// loopMin is the shortest every; loopWait, the longest the engine sleeps
// before it reads the wall clock again.
var (
	loopMin  = time.Minute
	loopWait = time.Minute
)

// loopEntry is one session's loop: its trigger (internal/trigger's: the
// same engine as dund's /loop), and what it asks of which session.
// loops.json keeps it as it always has (MarshalJSON).
type loopEntry struct {
	trigger.Entry
	Agent  string
	SID    string
	Prompt string
	Left   int // firings left; 0: until stopped
	// Cwd is where its gate runs (loopgate.go); the person allowed it.
	Cwd string
}

// Trig is the entry's trigger, for the engine.
func (e *loopEntry) Trig() *trigger.Entry { return &e.Entry }

// loopFile is a loop as loops.json keeps it: the shape from before the
// engine, every as a person writes it, next for at, skips for gated.
type loopFile struct {
	Agent     string         `json:"agent"`
	SID       string         `json:"sessionId"`
	Prompt    string         `json:"prompt"`
	Every     string         `json:"every"`
	Left      int            `json:"left,omitempty"`
	Next      time.Time      `json:"next"`
	Pending   bool           `json:"pending,omitempty"`
	Gate      string         `json:"gate,omitempty"`
	Cwd       string         `json:"cwd,omitempty"`
	Skips     int            `json:"skips,omitempty"`
	LastExit  *int           `json:"lastExit,omitempty"`
	Fired     time.Time      `json:"fired,omitzero"`
	Iteration int            `json:"iteration,omitempty"`
	GateLast  *proto.GateRun `json:"gateLast,omitempty"`
}

func (e loopEntry) MarshalJSON() ([]byte, error) {
	f := loopFile{Agent: e.Agent, SID: e.SID, Prompt: e.Prompt, Every: shortDuration(e.Every), Left: e.Left, Next: e.At,
		Pending: e.Pending, Gate: e.Gate, Cwd: e.Cwd, Skips: e.Gated, Fired: e.Fired, Iteration: e.Iteration, GateLast: e.GateLast}
	if e.GateLast != nil {
		x := e.GateLast.Exit
		f.LastExit = &x
	}
	return json.Marshal(f)
}

func (e *loopEntry) UnmarshalJSON(b []byte) error {
	var f loopFile
	if err := json.Unmarshal(b, &f); err != nil {
		return err
	}
	d, _ := time.ParseDuration(f.Every)
	*e = loopEntry{Agent: f.Agent, SID: f.SID, Prompt: f.Prompt, Left: f.Left, Cwd: f.Cwd,
		Entry: trigger.Entry{Every: max(d, loopMin), At: f.Next, Pending: f.Pending, Gate: f.Gate, Gated: f.Skips,
			Fired: f.Fired, Iteration: f.Iteration, GateLast: f.GateLast}}
	if e.GateLast == nil && f.LastExit != nil {
		e.GateLast = &proto.GateRun{Exit: *f.LastExit}
	}
	return nil
}

func (e *loopEntry) key() string { return e.Agent + ":" + e.SID }

// loopInfo is a loop as the desks see it.
type loopInfo struct {
	Every    string    `json:"every"`
	Prompt   string    `json:"prompt"`
	Next     time.Time `json:"next"`
	Left     int       `json:"left,omitempty"`
	Gate     string    `json:"gate,omitempty"`
	Skips    int       `json:"skips,omitempty"`
	LastExit *int      `json:"lastExit,omitempty"`
}

func (e *loopEntry) info() *loopInfo {
	in := &loopInfo{Every: shortDuration(e.Every), Prompt: e.Prompt, Next: e.At, Left: e.Left, Gate: e.Gate, Skips: e.Gated}
	if e.GateLast != nil {
		x := e.GateLast.Exit
		in.LastExit = &x
	}
	return in
}

type loopHub struct {
	s    *Server
	home func() string
	now  func() time.Time // the tests' clock
	eng  *trigger.Engine[string, loopEntry, *loopEntry]
	load sync.Once
	run  sync.Once
}

func newLoopHub(s *Server, home func() string) *loopHub {
	h := &loopHub{s: s, home: home, now: time.Now}
	h.eng = &trigger.Engine[string, loopEntry, *loopEntry]{
		Now:          func() time.Time { return h.now() },
		MaxWait:      loopWait,
		Burst:        4,
		Stagger:      15 * time.Second,
		IdleCooldown: time.Minute,
		Ready:        func(_ string, e loopEntry) trigger.Readiness { return h.ready(e) },
		Gate: func(f trigger.Firing[string, loopEntry], timeout time.Duration) trigger.Result {
			return trigger.Result{Run: runGate(f.E.Cwd, f.E.Gate, timeout)}
		},
		GateTimeout: func(e *trigger.Entry) time.Duration { return trigger.HalfPace(e, gateTimeout) },
		Act:         func(f trigger.Firing[string, loopEntry]) trigger.Outcome { return h.send(f.E) },
		Retry:       func(e *trigger.Entry, _ time.Time) time.Duration { return e.Every },
		BusyRetry:   func(e *trigger.Entry) time.Duration { return e.Every },
		Ended: func(_ string, e *loopEntry) bool {
			if e.Left > 0 {
				e.Left--
				return e.Left == 0
			}
			return false
		},
		Moved: func(_ string, e loopEntry, gone bool) {
			if gone {
				h.tell(e.Agent, e.SID, nil)
				return
			}
			h.tell(e.Agent, e.SID, e.info())
		},
		Changed: h.save,
		Logf:    s.Logf,
	}
	return h
}

func (h *loopHub) close() { h.eng.Close(5 * time.Second) }

// StartLoops runs the loops (dun-acp serve): those loops.json kept fire
// from now, an overdue one once.
func (s *Server) StartLoops() {
	s.loops.run.Do(func() {
		s.loops.loaded()
		s.loops.eng.Start()
	})
}

// tick is one look: the loops due fire.
func (h *loopHub) tick() {
	h.loaded()
	h.eng.Look()
}

func (h *loopHub) file() string {
	if h.home() == "" {
		return ""
	}
	return filepath.Join(h.home(), "loops.json")
}

// loaded reads loops.json once.
func (h *loopHub) loaded() *trigger.Engine[string, loopEntry, *loopEntry] {
	h.load.Do(func() {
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
		sort.Slice(es, func(i, j int) bool { return es[i].key() < es[j].key() })
		saved := h.eng.Changed
		h.eng.Changed = nil // loading is not a change
		for _, e := range es {
			if e.Agent != "" && e.SID != "" && e.Prompt != "" {
				h.eng.Put(e.key(), *e)
			}
		}
		h.eng.Changed = saved
	})
	return h.eng
}

// save writes loops.json.
func (h *loopHub) save() {
	h.s.sideMarkLoops() // the side bar's Scheduled section (sidebar.go)
	p := h.file()
	if p == "" {
		return
	}
	es := h.eng.All()
	sort.Slice(es, func(i, j int) bool { return es[i].key() < es[j].key() })
	b, _ := json.MarshalIndent(es, "", "  ")
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		h.s.Logf("dun-acp: loops: %v", err)
		return
	}
	if err := fsutil.WriteAtomic(p, append(b, '\n'), 0o600); err != nil {
		h.s.Logf("dun-acp: loops: %v", err)
	}
}

// set starts (or replaces) session (agent, sid)'s loop, with no gate.
func (h *loopHub) set(agent, sid, prompt, every string, count int) (*loopInfo, error) {
	e, err := newLoop(agent, sid, prompt, every, count)
	if err != nil {
		return nil, err
	}
	return h.install(e), nil
}

// newLoop is a loop from dun_loop's arguments, not started.
func newLoop(agent, sid, prompt, every string, count int) (*loopEntry, error) {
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
	return &loopEntry{Agent: agent, SID: sid, Prompt: prompt, Entry: trigger.Entry{Every: d}, Left: count}, nil
}

// install starts e, replacing the session's loop (one per session): its
// first firing is every from now.
func (h *loopHub) install(e *loopEntry) *loopInfo {
	e.At = h.now().Add(e.Every)
	h.loaded().Put(e.key(), *e)
	info := e.info()
	h.tell(e.Agent, e.SID, info)
	return info
}

// setGate sets (or, with "", clears) the gate of session (agent, sid)'s
// loop; false when it has none.
func (h *loopHub) setGate(agent, sid, gate, cwd string) bool {
	e, found, _ := h.loaded().Update(agent+":"+sid, func(e *loopEntry) (bool, error) {
		e.Gate, e.Cwd, e.Gated, e.GateLast = gate, cwd, 0, nil
		return true, nil
	})
	if found {
		h.tell(agent, sid, e.info())
	}
	return found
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
	_, ok := h.loaded().Remove(agent + ":" + sid)
	if ok {
		h.tell(agent, sid, nil)
	}
	return ok
}

// all is every loop, by agent and session.
func (h *loopHub) all() []loopEntry {
	out := h.loaded().All()
	sort.Slice(out, func(i, j int) bool { return out[i].key() < out[j].key() })
	return out
}

// info is session (agent, sid)'s loop, nil for none.
func (h *loopHub) info(agent, sid string) *loopInfo {
	if e, ok := h.loaded().Get(agent + ":" + sid); ok {
		return e.info()
	}
	return nil
}

// note is session (agent, sid)'s loop as a note, nil for none (a
// session/load's replay lacks it: Agent.replayExtras).
func (h *loopHub) note(agent, sid string) msg {
	in := h.info(agent, sid)
	if in == nil {
		return msg{}
	}
	return loopNoteOf(sid, in)
}

func loopNoteOf(sid string, in *loopInfo) msg {
	return notification(noteLoop, map[string]any{"sessionId": sid, "loop": in})
}

// tell records the session's loop in its log and sends it to its desks.
// The engine's lock is not held (a.mu is taken).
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

// turnEnded fires session (agent, sid)'s loop if it waited for the turn.
func (h *loopHub) turnEnded(agent, sid string) {
	k := agent + ":" + sid
	if h.loaded().Wake(func(key string, _ loopEntry) bool { return key == k }) > 0 {
		h.eng.Look()
	}
}

// loopBlock is a loop's prompt as a block, marked for the desks.
func loopBlock(e loopEntry) json.RawMessage {
	b, _ := json.Marshal(map[string]any{"type": "text", "text": e.Prompt,
		"_meta": map[string]any{metaLoop: map[string]string{"every": shortDuration(e.Every)}}})
	return b
}

// session is where e's session is: held and idle, held and busy (a turn,
// a restore), or not held (absent).
const (
	sessIdle = iota
	sessBusy
	sessAbsent
)

// look is e's session's state; with prompt, an idle one is given e's
// prompt as a turn, now.
func (h *loopHub) look(a *Agent, e loopEntry, prompt bool) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	s := a.sessions[e.SID]
	switch {
	case s != nil && s.info != nil:
		if s.prompting || s.steerTurn != "" || len(s.held) > 0 || s.waking {
			return sessBusy
		}
		if prompt {
			a.promptAs(&msgWaiter{id: "loop-" + newConnID(), wake: make(chan struct{}, 1)}, e.SID, []json.RawMessage{loopBlock(e)})
		}
		return sessIdle
	case s != nil && s.restoring != nil:
		return sessBusy
	}
	return sessAbsent
}

// ready is whether e may fire, before its gate: a turn running waits for
// its end (Pending); a session with no log (ended) drops the loop.
func (h *loopHub) ready(e loopEntry) trigger.Readiness {
	a := h.s.agent(e.Agent)
	if a == nil {
		return trigger.Gone
	}
	switch h.look(a, e, false) {
	case sessBusy:
		return trigger.Busy
	case sessAbsent:
		if !a.logs.exists(e.SID) {
			h.s.Logf("dun-acp: loop of %s %s dropped: the session is gone", e.Agent, e.SID)
			return trigger.Gone
		}
	}
	return trigger.Go
}

// send gives e's session its prompt as a turn, bringing it back from its
// log when the gateway does not hold it (a restart).
func (h *loopHub) send(e loopEntry) trigger.Outcome {
	a := h.s.agent(e.Agent)
	if a == nil {
		return trigger.Drop
	}
	if h.look(a, e, false) == sessAbsent {
		ctx, cancel := context.WithTimeout(context.Background(), initTimeout+time.Minute)
		defer cancel()
		if err := a.bringBack(ctx, e.SID); err != nil {
			h.s.Logf("dun-acp: loop of %s %s: %v", e.Agent, e.SID, err)
			return trigger.Deferred // tried again when it is next due
		}
	}
	if h.look(a, e, true) != sessIdle {
		return trigger.Deferred // a turn started meanwhile: its end runs the gate again
	}
	return trigger.Ran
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
		if !m.isResponse() || string(m.get("id")) != "1" {
			continue
		}
		if e, failed := m.lookup("error"); failed {
			return fmt.Errorf("%s could not bring back %s: %s", a.Name, sid, e)
		}
		return nil
	}
}

// ---- the tools, in dun-acp-msg

const loopsInstructions = " Names and loops: dun_rename sets your session's title (3 words or fewer); dun_loop sends your session a prompt every so often (every: 5m, 1h; count: how many times; gate: a bash command that must exit 0 first, which the person allows), dun_loop_gate changes the gate, and dun_loop_stop stops it."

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
				"gate":   str("a bash command run in your session's folder before each firing; it fires only when the command exits 0. The person is asked to allow it first"),
			}}},
		{"name": "dun_loop_gate", "description": "Set or clear (\"\") the gate of your session's loop: a bash command run in your session's folder before each firing, which fires only when it exits 0. A new gate waits for the person to allow it.",
			"inputSchema": map[string]any{"type": "object", "required": []string{"gate"}, "properties": map[string]any{
				"gate": str("the command; \"\" clears it"),
			}}},
		{"name": "dun_loop_stop", "description": "Stop your session's loop (dun_loop).",
			"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}}},
	}
}

// loopTool answers a names or loops tool; false when name is not one.
func (s *Server) loopTool(ctx context.Context, b mcpBinding, name string, raw json.RawMessage) (any, bool) {
	var p struct {
		Title  string  `json:"title"`
		Prompt string  `json:"prompt"`
		Every  string  `json:"every"`
		Count  int     `json:"count"`
		Gate   *string `json:"gate"`
	}
	switch name {
	case "dun_rename", "dun_loop", "dun_loop_gate", "dun_loop_stop":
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
		s.modelPutNow() // in the host's model as it is made (model.go)
		return toolText("this session is " + t + " now"), true
	case "dun_loop":
		e, err := newLoop(b.agent, b.sid, p.Prompt, p.Every, p.Count)
		if err != nil {
			return toolErr(err.Error()), true
		}
		if p.Gate != nil && strings.TrimSpace(*p.Gate) != "" {
			return s.gatedLoop(ctx, a, e, strings.TrimSpace(*p.Gate)), true // loopgate.go
		}
		in := s.loops.install(e)
		times := "until dun_loop_stop"
		if in.Left > 0 {
			times = fmt.Sprintf("%d times", in.Left)
		}
		return toolText(fmt.Sprintf("looping every %s, %s; next at %s", in.Every, times, in.Next.Local().Format("15:04"))), true
	case "dun_loop_gate":
		if p.Gate == nil {
			return toolErr("gate: give the command, or \"\" to clear it"), true
		}
		return s.loopGate(ctx, a, b.sid, strings.TrimSpace(*p.Gate)), true // loopgate.go
	default:
		if !s.loops.stopLoop(b.agent, b.sid) {
			return toolText("this session has no loop"), true
		}
		return toolText("loop stopped"), true
	}
}
