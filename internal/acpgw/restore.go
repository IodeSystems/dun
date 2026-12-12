package acpgw

// Bringing a session back from its log after the gateway, or its agent,
// restarted (docs/dun-acp.md "Session logs").

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
)

// What a desk is told when a session comes back from its log.
const (
	msgRebuilt  = "Rebuilt from the gateway's log: the agent was restarted and given the earlier conversation."
	msgReloaded = "Reloaded by the agent: it replayed the conversation from its own store."
)

// restore answers session/load for a session the gateway does not hold
// but has a log of. An agent that loads sessions is asked to (its replay
// starts the log over); one that does not, or fails to, gets a new session
// in the same directory, mapped to the desk's id, and the earlier
// conversation with the next prompt. It reports whether it took the
// request; if not, fromClient handles it as before.
func (a *Agent) restore(c peer, m msg) bool {
	sid := m.sessionID()
	if sid == "" || !a.logs.on() {
		return false
	}
	// waits for a restore under way; false when the session is held.
	queued := func() (bool, bool) {
		s := a.sessions[sid]
		if s == nil {
			return false, false
		}
		if s.restoring != nil {
			s.restoring.waiters = append(s.restoring.waiters, waiter{c, m["id"]})
			return true, true
		}
		return s.info != nil, false
	}
	a.mu.Lock()
	held, took := queued()
	a.mu.Unlock()
	if held {
		return took
	}
	saved, err := a.logs.read(sid) // not under the lock: it may be 64 MB
	if err != nil {
		a.logf("dun-acp: %s: %v", a.Name, err)
	}
	if saved == nil {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if held, took := queued(); held {
		return took
	}
	if a.proc == nil || a.initRes == nil {
		c.send(errorResponse(m["id"], codeInternal, "the agent is not running"))
		return true
	}
	var p struct {
		MCPServers json.RawMessage `json:"mcpServers"`
	}
	_ = json.Unmarshal(m["params"], &p)
	s := a.sessionLocked(sid)
	s.cwd = saved.hdr.Cwd
	if s.cwd == "" {
		s.cwd = paramCwd(m)
	}
	s.info = nil
	s.restoring = &restoring{saved: saved, mcpServers: p.MCPServers}
	s.attach(c)
	if !agentLoads(a.initRes) {
		a.rebuild(c, m["id"], s)
		return true
	}
	// The agent's replay is the log from here; the saved one is kept for
	// a rebuild if the agent cannot load it.
	s.log, s.logSizes, s.logBytes = nil, nil, 0
	as := saved.hdr.AgentSessionID
	if as == "" {
		as = sid
	}
	if as != sid {
		s.agentID = as
		a.agentSids[as] = sid
	}
	lm := setParam(m.withSessionID(as), "cwd", s.cwd)
	lm, mcp := a.offerBrowser(lm, sid)
	id := a.gid()
	a.out[idKey(id)] = &outReq{from: c, id: m["id"], method: "session/load", sid: sid, cwd: s.cwd, mcp: mcp, restore: s}
	if err := a.toAgent(lm.withID(id)); err != nil {
		delete(a.out, idKey(id))
		a.restoreFailed(s, c, m["id"], errorResponse(nil, codeInternal, err.Error()))
	}
	return true
}

// holdIfBound holds a session/load when the agent already has startBound
// processes starting — spawned, initialize not yet settled — so a burst
// of restores after a gateway restart does not swamp the machine with
// engine starts. The request waits in arrival order for one to settle
// (admitLocked); it is not refused. session/new starts no engine, and no
// other method is held.
func (a *Agent) holdIfBound(c peer, m msg) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.startingLocked() < startBound {
		return false
	}
	a.startQ = append(a.startQ, heldStart{c: c, m: m})
	return true
}

// startingLocked is how many of the agent's processes are starting:
// spawned, initialize not yet settled — a start that settled with an
// error has ready cleared, so it no longer holds a slot. One process
// serves the agent, so this is 0 or 1.
func (a *Agent) startingLocked() int {
	if a.proc != nil && a.initRes == nil && a.ready != nil {
		return 1
	}
	return 0
}

// admitLocked admits held restores in arrival order while a start slot is
// free: a start settled, successfully or with an error, or the agent
// exited. restore takes the lock again itself, so each admission drops it
// around the call.
func (a *Agent) admitLocked() {
	for len(a.startQ) > 0 && a.startingLocked() < startBound {
		h := a.startQ[0]
		a.startQ = a.startQ[1:]
		a.mu.Unlock()
		ok := a.restore(h.c, h.m)
		a.mu.Lock()
		if !ok {
			if s := a.sessions[h.m.sessionID()]; s != nil && s.info != nil {
				a.reattach(h.c, s, h.m["id"])
				continue
			}
			h.c.send(errorResponse(h.m["id"], codeInternal, "the agent is not running"))
		}
	}
}

// rebuild replays s's saved log to the desk that asked and starts a new
// agent session in its directory; restored finishes it.
func (a *Agent) rebuild(c peer, deskID json.RawMessage, s *session) {
	r := s.restoring
	s.log, s.logSizes, s.logBytes = r.saved.log, r.saved.sizes, r.saved.bytes
	if s.agentID != "" {
		delete(a.agentSids, s.agentID)
		s.agentID = ""
	}
	if a.peers[c] {
		for _, m := range s.log {
			c.send(m)
		}
	}
	mcpServers := r.mcpServers
	if len(mcpServers) == 0 || string(mcpServers) == "null" {
		mcpServers = json.RawMessage("[]")
	}
	nm := msg{"jsonrpc": rawString("2.0"), "method": rawString("session/new")}
	nm["params"], _ = json.Marshal(map[string]any{"cwd": s.cwd, "mcpServers": mcpServers})
	nm, mcp := a.offerBrowser(nm, s.id)
	id := a.gid()
	a.out[idKey(id)] = &outReq{from: c, id: deskID, method: "session/new", sid: s.id, cwd: s.cwd, mcp: mcp, restore: s}
	if err := a.toAgent(nm.withID(id)); err != nil {
		delete(a.out, idKey(id))
		a.restoreFailed(s, c, deskID, errorResponse(nil, codeInternal, err.Error()))
	}
}

// restored takes the agent's answer to a restore's session/load or
// session/new.
func (a *Agent) restored(o *outReq, m msg) {
	s := o.restore
	_, failed := m["error"]
	if o.mcp != "" {
		a.browser.bindMCP(o.mcp, a.Name, s.id, s.id, failed)
	}
	if a.sessions[s.id] != s { // closed meanwhile, or the agent exited
		return
	}
	how, text := "reloaded", msgReloaded
	if o.method == "session/load" {
		if failed {
			a.logf("dun-acp: %s: session/load %s failed (%s); rebuilding it from the log", a.Name, s.id, m["error"])
			a.rebuild(o.from, o.id, s)
			return
		}
	} else {
		if failed {
			a.restoreFailed(s, o.from, o.id, m)
			return
		}
		if as := m.sessionID(); as != "" && as != s.id {
			s.agentID = as
			a.agentSids[as] = s.id
		}
		s.context = transcript(s.log)
		how, text = "rebuilt", msgRebuilt
	}
	s.info = infoOf(m["result"])
	waiters := s.restoring.waiters
	s.restoring = nil
	note := notification(noteSessionRestored, map[string]string{"sessionId": s.id, "how": how, "message": text})
	s.record(note)
	a.startLog(s) // logs.go: the header has the agent's id and the new info
	s.broadcast(note, nil)
	if a.peers[o.from] {
		o.from.send(msg{"jsonrpc": rawString("2.0"), "id": o.id, "result": s.info})
	}
	for _, w := range waiters {
		if a.peers[w.c] {
			a.reattach(w.c, s, w.id)
		}
	}
}

// restoreFailed answers a restore's desks with the agent's error and
// forgets the session; its log stays for another try.
func (a *Agent) restoreFailed(s *session, c peer, deskID json.RawMessage, e msg) {
	ws := []waiter{{c, deskID}}
	if s.restoring != nil {
		ws = append(ws, s.restoring.waiters...)
	}
	for _, w := range ws {
		w.c.send(e.withID(w.id))
	}
	if s.agentID != "" {
		delete(a.agentSids, s.agentID)
	}
	if a.sessions[s.id] == s {
		delete(a.sessions, s.id)
	}
}

// deskSid is the id desks know a new agent session as: the agent's,
// unless a session the gateway holds or has a log of already has it (an
// agent that numbers its sessions from 1 each time it starts reuses ids),
// when it is the agent's id and a suffix, mapped.
func (a *Agent) deskSid(as string) string {
	if s := a.sessions[as]; (s == nil || s.info == nil && s.restoring == nil) && !a.logs.exists(as) {
		return as
	}
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	d := as + "~" + base64.RawURLEncoding.EncodeToString(b)
	s := a.sessionLocked(d)
	if stub := a.sessions[as]; stub != nil && stub.info == nil && stub.restoring == nil {
		// updates the agent sent before its answer
		for _, m := range stub.log {
			s.remember(m.withSessionID(d), len(m.bytes()))
		}
		delete(a.sessions, as)
	}
	s.agentID = as
	a.agentSids[as] = d
	return d
}

// closeSession ends a session for good: its log is removed, and the agent
// is asked to close it if it can (ACP's session/close); else the gateway
// answers.
func (a *Agent) closeSession(c peer, m msg, sid string) {
	as := sid
	if s := a.sessions[sid]; s != nil {
		if s.agentID != "" {
			as = s.agentID
			delete(a.agentSids, s.agentID)
		}
		s.disk.close()
		s.disk = nil
		delete(a.sessions, sid)
	}
	a.logs.remove(sid)
	if !agentCloses(a.initRes) {
		c.send(response(m["id"], map[string]any{}))
		return
	}
	id := a.gid()
	a.out[idKey(id)] = &outReq{from: c, id: m["id"], method: "session/close", sid: sid}
	if err := a.toAgent(m.withSessionID(as).withID(id)); err != nil {
		delete(a.out, idKey(id))
		c.send(response(m["id"], map[string]any{}))
	}
}

// withContext puts a rebuilt session's earlier conversation before the
// prompt's own blocks, once.
func (a *Agent) withContext(s *session, m msg) msg {
	if s.context == "" {
		return m
	}
	var p map[string]json.RawMessage
	if json.Unmarshal(m["params"], &p) != nil || p == nil {
		return m
	}
	var blocks []json.RawMessage
	_ = json.Unmarshal(p["prompt"], &blocks)
	p["prompt"], _ = json.Marshal(append([]json.RawMessage{transcriptBlock(s.context, s.id, a.initRes)}, blocks...))
	s.context = ""
	c := m.withID(m["id"])
	c["params"], _ = json.Marshal(p)
	return c
}

// toAgentSid is m with the session id the agent knows s by.
func (s *session) toAgentSid(m msg) msg {
	if s.agentID == "" {
		return m
	}
	return m.withSessionID(s.agentID)
}

// infoOf is a session/new or session/load result less sessionId.
func infoOf(res json.RawMessage) json.RawMessage {
	var info map[string]json.RawMessage
	_ = json.Unmarshal(res, &info)
	if info == nil {
		info = map[string]json.RawMessage{}
	}
	delete(info, "sessionId")
	b, _ := json.Marshal(info)
	return b
}

// agentLoads reports whether the agent's own initialize answer offers
// session/load.
func agentLoads(initRes json.RawMessage) bool {
	var r struct {
		Caps struct {
			Load bool `json:"loadSession"`
		} `json:"agentCapabilities"`
	}
	_ = json.Unmarshal(initRes, &r)
	return r.Caps.Load
}

// agentCloses reports whether the agent offers session/close
// (agentCapabilities.sessionCapabilities.close).
func agentCloses(initRes json.RawMessage) bool {
	var r struct {
		Caps struct {
			Session struct {
				Close json.RawMessage `json:"close"`
			} `json:"sessionCapabilities"`
		} `json:"agentCapabilities"`
	}
	_ = json.Unmarshal(initRes, &r)
	return len(r.Caps.Session.Close) > 0 && string(r.Caps.Session.Close) != "null" && string(r.Caps.Session.Close) != "false"
}
