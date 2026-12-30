package acpgw

// Stop has two layers (Carl 2026-12-17: "when you stop a session or a
// subagent in desk, offer to just stop the agent, or all downstream
// tasks (count them, subagents, and background tasks)"; docs/dun-acp.md
// "Stop all"; decisions.md "Stop has two layers").
//
//	→ _dunacp/session/downstream {sessionId}
//	← {count, agents, commands, calls, tasks, items: [bgItem]}
//
// What runs downstream of a session, from /background's data
// (background.go) with no threshold on calls: its jobs (each owner's: a
// hosted sub-agent's are listed by its parent's `dun acp`), its running
// tool calls (one that starts a sub-agent is an agent), the sessions it
// spawned, every level (dund's rows whose spawned_by leads to it, running
// or queued: agents), an older engine's sub-agents that are not idle, and
// the task owners the gateway runs for its plan's steps; then theirs, as
// far down as they go. A sub-agent's session (<parent>.<n>) has its jobs
// (its parent's rows of owner "child n") and its calls.
//
//	→ _dunacp/session/stop_all {sessionId}
//	← {turn, agents, commands, calls, tasks, failed, message}
//
// Stops the turn, then ends everything downstream: the agent's
// _dun/session/stop_all (internal/acp stopall.go: the turn, its commands'
// process groups, its calls), on the session's own agent, or for an older
// engine's sub-agent on its parent's (agent: n); then the sessions it
// spawned, every level, by dund (`dun session <id> stop-tree`,
// proto.StopTree: each marked stopped so none starts or spawns again,
// deepest first its engine's stop-all and its engine stopped); then each
// task owner of its plan, the same way, paused (so the queue does not
// start it again) and its process stopped. An
// agent without _dun/session/stop_all has its turn stopped (session/cancel
// with _meta["dun/stopTurn"]). What was ended is said in the session, a
// line every desk shows and the log keeps (_dunacp/session_stopped).
// Idempotent: nothing running is "Nothing else was running."

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/iodesystems/dun/proto"
	"strconv"
	"strings"
	"time"

	"github.com/iodesystems/dun/internal/plansvc"
)

const (
	methodDownstream   = "_dunacp/session/downstream"
	methodStopAllGw    = "_dunacp/session/stop_all"
	methodStopAllAgent = "_dun/session/stop_all"
	noteSessionStopped = "_dunacp/session_stopped"
)

// stopAllWait bounds the agent's answer: it waits for its commands' kills.
var stopAllWait = 90 * time.Second

// downstream is _dunacp/session/downstream's answer.
type downstream struct {
	Count    int      `json:"count"`
	Agents   int      `json:"agents"`
	Commands int      `json:"commands"`
	Calls    int      `json:"calls"`
	Tasks    int      `json:"tasks"`
	Items    []bgItem `json:"items"`
}

// dundIDOf is the id dund knows session sid of a by: its agent's id when
// the gateway named it apart.
func (a *Agent) dundIDOf(sid string) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	if ss := a.sessions[sid]; ss != nil && ss.agentID != "" {
		return ss.agentID
	}
	return sid
}

// heldAs is the gateway's id of the session dund knows as did, "" when
// the gateway does not hold it.
func (a *Agent) heldAs(did string) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	if ss := a.sessions[did]; ss != nil {
		return did
	}
	for sid, ss := range a.sessions {
		if ss.agentID == did {
			return sid
		}
	}
	return ""
}

// downstreamOf is what runs downstream of session sid of a.
func (s *Server) downstreamOf(ctx context.Context, a *Agent, sid string) downstream {
	bg := s.backgroundMin(ctx, time.Now(), 0)
	out := downstream{Items: []bgItem{}}
	keys := map[string]bool{}
	s.collectDown(ctx, bg.Items, a, sid, map[string]bool{}, func(it bgItem) {
		if keys[it.Key] {
			return
		}
		keys[it.Key] = true
		out.Items = append(out.Items, it)
		switch it.Kind {
		case "agent":
			out.Agents++
		case "job":
			out.Commands++
		case "call":
			out.Calls++
		case "task":
			out.Tasks++
		}
	})
	out.Count = len(out.Items)
	return out
}

// collectDown gives add each item downstream of session sid of a, and
// goes down into the sub-agents' and task owners' sessions. seen is the
// sessions done.
func (s *Server) collectDown(ctx context.Context, items []bgItem, a *Agent, sid string, seen map[string]bool, add func(bgItem)) {
	if seen[a.Name+"\x00"+sid] {
		return
	}
	seen[a.Name+"\x00"+sid] = true
	did := a.dundIDOf(sid)
	parent, n, child := proto.ParseChildSession(did)
	parentSid := ""
	if child {
		parentSid = a.heldAs(parent)
	}
	var down []bgItem
	for _, it := range items {
		switch {
		case it.Agent == a.Name && it.SessionID == sid && (it.Kind == "job" || it.Kind == "call" || it.Kind == "agent" && it.Call != nil):
			add(it)
		case child && it.Kind == "job" && it.Agent == a.Name && it.SessionID == parentSid && it.Job != nil && it.Job.Owner == "child "+strconv.Itoa(n):
			add(it) // its jobs, as its parent's agent lists them
		case it.Kind == "agent" && it.Call == nil && it.Agent == a.Name && it.Parent == did && it.State != "idle":
			add(it)
			down = append(down, it)
		}
	}
	for _, it := range down {
		if !it.Dund {
			s.collectDown(ctx, items, a, it.SessionID, seen, add)
			continue
		}
		// One the gateway does not hold: its parent's jobs of it.
		_, cn, _ := proto.ParseChildSession(it.SessionID)
		for _, j := range items {
			if j.Kind == "job" && j.Agent == a.Name && j.SessionID == sid && j.Job != nil && j.Job.Owner == "child "+strconv.Itoa(cn) {
				add(j)
			}
		}
	}
	if !child { // the sessions it spawned, every level: dund's rows (StopTree stops them)
		for _, r := range s.rowsUnder(ctx, a, did) {
			if r.Agent == 0 && (r.Status == "running" || r.State == proto.StateQueued) {
				it := bgItem{Kind: "agent", Key: "engine:" + a.Name + ":" + r.ID, Agent: a.Name, SessionID: r.ID, Cwd: r.Workspace,
					Title: oneLine(r.Last, 200), State: r.State, Parent: r.SpawnedBy, Dund: true}
				held := a.heldAs(r.ID)
				if held != "" {
					it.SessionID, it.Dund = held, false
				}
				add(it)
				if held != "" { // its jobs and calls, as the gateway sees them
					s.collectDown(ctx, items, a, held, seen, add)
				}
			}
		}
	}
	for _, o := range s.tasks.ownedBy(s.tasks.planOf(a.Name, sid)) {
		add(taskItem(o))
		if oa := s.agent(o.Agent); oa != nil {
			s.collectDown(ctx, items, oa, o.SID, seen, add)
		}
	}
}

// ownedBy is the owners plan delegated a step to that hold a running
// slot (copies).
func (h *taskHub) ownedBy(plan string) []gwOwner {
	if h == nil {
		return nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []gwOwner
	for _, o := range h.owners {
		if o.By == plan && o.running && o.SID != "" {
			out = append(out, *o)
		}
	}
	return out
}

// stopResult is _dunacp/session/stop_all's answer.
type stopResult struct {
	Turn     bool     `json:"turn"`
	Agents   []string `json:"agents"`
	Commands []string `json:"commands"`
	Calls    []string `json:"calls"`
	Tasks    []string `json:"tasks"`
	Failed   []string `json:"failed"`
	Message  string   `json:"message"`
}

// line is what the session is told: what was ended, and what was not.
func (r stopResult) line() string {
	var parts []string
	if r.Turn {
		parts = append(parts, "the turn")
	}
	count := func(n int, one, many string) {
		if n == 1 {
			parts = append(parts, "1 "+one)
		} else if n > 1 {
			parts = append(parts, strconv.Itoa(n)+" "+many)
		}
	}
	count(len(r.Agents), "sub-agent", "sub-agents")
	count(len(r.Commands), "command", "commands")
	count(len(r.Calls), "tool call", "tool calls")
	count(len(r.Tasks), "task", "tasks")
	line := "Nothing else was running."
	if len(parts) > 0 {
		line = "Stopped: " + joinAnd(parts) + "."
	}
	if len(r.Failed) > 0 {
		line += " Not ended: " + strings.Join(r.Failed, "; ") + "."
	}
	return line
}

// joinAnd is "a, b and c".
func joinAnd(p []string) string {
	if len(p) < 2 {
		return strings.Join(p, "")
	}
	return strings.Join(p[:len(p)-1], ", ") + " and " + p[len(p)-1]
}

// stopAllOf stops session sid of a and everything downstream of it.
func (s *Server) stopAllOf(ctx context.Context, a *Agent, sid string, seen map[string]bool) stopResult {
	r := stopResult{Agents: []string{}, Commands: []string{}, Calls: []string{}, Tasks: []string{}, Failed: []string{}}
	if seen[a.Name+"\x00"+sid] {
		return r
	}
	seen[a.Name+"\x00"+sid] = true
	did := a.dundIDOf(sid)
	on, params := sid, map[string]any{"sessionId": sid}
	if parent, n, ok := proto.ParseChildSession(did); ok {
		if p := a.heldAs(parent); p != "" {
			on, params = p, map[string]any{"sessionId": p, "agent": n} // its parent's agent ends it
		}
	}
	m, err := a.callSession(ctx, on, methodStopAllAgent, params)
	switch {
	case err != nil:
		r.Failed = append(r.Failed, err.Error())
	case m.get("error") != nil && errorCode(m) == codeMethodNotFound:
		// No Stop all: the turn, as Stop stops it.
		a.mu.Lock()
		if ss := a.sessions[sid]; ss != nil {
			r.Turn = ss.prompting
		}
		a.mu.Unlock()
		if _, err := a.callSession(ctx, sid, "session/cancel", map[string]any{"sessionId": sid, "_meta": map[string]any{"dun/stopTurn": true}}); err != nil {
			r.Failed = append(r.Failed, err.Error())
		}
	case m.get("error") != nil:
		r.Failed = append(r.Failed, errorText(m.get("error")))
	default:
		var got struct {
			Turn   bool     `json:"turn"`
			Agents []string `json:"agents"`
			Jobs   []string `json:"jobs"`
			Calls  []string `json:"calls"`
			Failed []string `json:"failed"`
		}
		_ = json.Unmarshal(m.get("result"), &got)
		r.Turn = got.Turn
		r.Agents = append(r.Agents, got.Agents...)
		r.Commands = append(r.Commands, got.Jobs...)
		r.Calls = append(r.Calls, got.Calls...)
		r.Failed = append(r.Failed, got.Failed...)
	}
	// The sessions it spawned, every level: dund stops them (StopTree),
	// after its own turn, which started them, has stopped.
	if _, _, legacy := proto.ParseChildSession(did); !legacy && s.isDunAgent(a) {
		t, err := s.stopTree(ctx, a, did)
		if err != nil {
			r.Failed = append(r.Failed, "the sessions it started: "+err.Error())
		}
		r.Agents = append(r.Agents, t.Agents...)
		r.Commands = append(r.Commands, t.Jobs...)
		r.Calls = append(r.Calls, t.Calls...)
		r.Failed = append(r.Failed, t.Failed...)
	}
	for _, o := range s.tasks.ownedBy(s.tasks.planOf(a.Name, sid)) {
		if oa := s.agent(o.Agent); oa != nil {
			sub := s.stopAllOf(ctx, oa, o.SID, seen)
			r.Agents = append(r.Agents, sub.Agents...)
			r.Commands = append(r.Commands, sub.Commands...)
			r.Calls = append(r.Calls, sub.Calls...)
			r.Tasks = append(r.Tasks, sub.Tasks...)
			for _, f := range sub.Failed {
				r.Failed = append(r.Failed, "task "+o.ID+": "+f)
			}
		}
		s.tasks.update(o.ID, func(x *gwOwner) { x.Paused, x.UntilOn = plansvc.PausedStopped, false })
		s.tasks.StopOwner(o.ID, "stopped with the session that delegated it (Stop all)")
		r.Tasks = append(r.Tasks, oneLine(o.Title, 80))
	}
	return r
}

// stopTree has dund stop every session under dund session did by
// SpawnedBy (`dun session <did> stop-tree --json`, proto.StopTree): what
// it stopped, Agents their ids.
func (s *Server) stopTree(ctx context.Context, a *Agent, did string) (proto.StopAllResult, error) {
	var r proto.StopAllResult
	ctx, cancel := context.WithTimeout(ctx, stopAllWait)
	defer cancel()
	out, err := a.runDun(ctx, "session", did, "stop-tree", "--json")
	if err != nil {
		return r, err
	}
	if err := json.Unmarshal([]byte(lastLine(strings.TrimSpace(string(out)))), &r); err != nil {
		return r, fmt.Errorf("dun's answer to stop-tree: %q", strings.TrimSpace(string(out)))
	}
	return r, nil
}

// stopAllSession stops session sid of a and everything downstream
// (_dunacp/session/stop_all, the mutation stopAll), and says what was
// ended in the session.
func (s *Server) stopAllSession(a *Agent, sid string) stopResult {
	ctx, cancel := context.WithTimeout(context.Background(), 2*stopAllWait+time.Minute) // its agent's, then dund's
	defer cancel()
	r := s.stopAllOf(ctx, a, sid, map[string]bool{})
	r.Message = r.line()
	s.Logf("dun-acp: %s: stop all of %s: %s", a.Name, sid, r.Message)
	n := notification(noteSessionStopped, map[string]string{"sessionId": sid, "message": r.Message})
	a.mu.Lock()
	if ss := a.sessions[sid]; ss != nil {
		ss.record(n)
		ss.broadcast(n, nil)
	}
	a.mu.Unlock()
	return r
}

// sessionDownstream is what runs downstream of session sid of a
// (_dunacp/session/downstream, the query downstream), read within 30 s.
func (s *Server) sessionDownstream(a *Agent, sid string) downstream {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return s.downstreamOf(ctx, a, sid)
}

// callSession sends session sid of a the request method, as a desk would
// (a session asleep is woken for it), and waits for the answer: a
// response, or nil for a notification.
func (a *Agent) callSession(ctx context.Context, sid, method string, params any) (msg, error) {
	w := &msgWaiter{sid: sid, id: "stop-" + newConnID(), wake: make(chan struct{}, 1)}
	a.mu.Lock()
	if a.sessions[sid] == nil {
		a.mu.Unlock()
		return msg{}, fmt.Errorf("the gateway does not hold session %s", sid)
	}
	a.peers[w] = true
	if method == "session/cancel" {
		a.fromClientLocked(w, notification(method, params))
		a.mu.Unlock()
		a.detach(w)
		return msg{}, nil
	}
	a.fromClientLocked(w, request(1, method, params))
	a.mu.Unlock()
	defer a.detach(w)
	ctx, cancel := context.WithTimeout(ctx, stopAllWait)
	defer cancel()
	for {
		m, ok := w.next(ctx)
		if !ok {
			return msg{}, fmt.Errorf("%s did not answer stop all", a.Name)
		}
		if m.isResponse() && string(m.get("id")) == "1" {
			return m, nil
		}
	}
}
