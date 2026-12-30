package acpgw

// Bringing a session back from its log after the gateway, or its agent,
// restarted (docs/dun-acp.md "Session logs").

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"time"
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
// conversation with the next prompt. It runs in a process of its own (or
// the shared one). It reports whether it took the request; if not,
// fromClient handles it as before.
func (a *Agent) restore(c peer, m msg) bool {
	sid := m.sessionID()
	if sid == "" || !a.logs.on() {
		return false
	}
	accept, from := loadOverride(m) // pin.go
	if from != "" && from != a.Name && a.reg != nil {
		if err := a.reg.moveSession(from, a.Name, sid); err != nil {
			c.send(errorResponse(m.get("id"), codeInvalidRequest, err.Error()))
			return true
		}
	}
	// waits for a restore under way; false when the session is held.
	queued := func() (bool, bool) {
		s := a.sessions[sid]
		if s == nil {
			return false, false
		}
		if s.restoring != nil {
			s.restoring.waiters = append(s.restoring.waiters, waiter{c, m.get("id"), windowMeta(m)})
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
	pin := saved.hdr.Agent
	if accept {
		pin = nil // pinned again to what runs it now
	}
	exe, perr := a.pinExe(pin)
	if perr != nil {
		c.send(errResponse(m.get("id"), perr))
		return true
	}
	if a.initRes == nil {
		c.send(errorResponse(m.get("id"), codeInternal, "the agent is not running"))
		return true
	}
	var p struct {
		MCPServers json.RawMessage `json:"mcpServers"`
	}
	_ = json.Unmarshal(m.get("params"), &p)
	s := a.sessionLocked(sid)
	s.cwd = saved.hdr.Cwd
	if s.cwd == "" {
		s.cwd = paramCwd(m)
	}
	s.info = nil
	s.pin = pin
	s.profile = saved.hdr.Profile // workstyle.go
	s.startedBy = saved.hdr.SpawnedBy
	if saved.hdr.Outbox != nil { // outboxtoggle.go
		s.outbox = *saved.hdr.Outbox
	} else {
		s.outbox = a.outboxDefault()
	}
	win := windowMeta(m)
	s.restoring = &restoring{saved: saved, mcpServers: p.MCPServers, win: win}
	if win == 0 {
		s.attach(c)
	} // a windowed desk stays out of the session's broadcast: restored()
	// attaches it and answers with its window when the session is back
	proc, err := a.procForExe(sid, s.cwd, exe)
	if err != nil {
		a.restoreFailed(s, c, m.get("id"), errResponse(nil, err))
		return true
	}
	a.onReadyLocked(proc, func(err error) {
		if err != nil {
			a.restoreFailed(s, c, m.get("id"), errorResponse(nil, codeInternal, err.Error()))
			return
		}
		if a.sessions[sid] != s {
			if proc != a.proc {
				a.stopProc(proc)
			}
			return
		}
		if err := a.pinCheck(pin, proc); err != nil {
			if proc != a.proc {
				a.stopProc(proc)
			}
			a.restoreFailed(s, c, m.get("id"), errResponse(nil, err))
			return
		}
		if proc != a.proc {
			proc.sess = s
		}
		if !agentLoads(a.initRes) {
			a.rebuild(proc, c, m.get("id"), s)
			return
		}
		// The agent's replay is the log from here, the saved entries older
		// than it put back above it when it answers (earlier.go); the saved
		// log is kept for that, and for a rebuild if the agent cannot load it.
		s.log, s.logSizes, s.logSeqs, s.logBytes = nil, nil, nil, 0
		s.sideSeeded = false // the agent's replay is its log now (sidebar.go)
		// A dun agent replays only the record's entries after W: the log
		// starts as the saved entries up to W's line (recordseq.go).
		incremental := agentLoadsAfter(a.initRes) && saved.wAt >= 0
		if incremental {
			s.keepSaved(saved.wAt + 1)
			s.restoring.after = saved.w
			// A desk that asked no window waits out the replay too, and
			// is sent the whole log after it (restored): the kept entries
			// come before the replay, and a tombstone may take one.
			if win == 0 {
				s.detach(c)
				s.restoring.unwindowed = true
			}
		}
		as := saved.hdr.AgentSessionID
		if as == "" {
			as = sid
		}
		if as != sid {
			s.agentID = as
		}
		proc.sids[as] = sid
		lm := setParam(m.withSessionID(as), "cwd", s.cwd)
		if incremental {
			lm = withLoadAfter(lm, saved.w, maxLogEntries)
		}
		st := a.setupFor(sid, s.cwd)
		lm = a.offerSetup(lm, st)
		lm, mcp := a.offerBrowser(lm, sid)
		id := a.gid()
		a.out[idKey(id)] = &outReq{from: c, id: m.get("id"), method: "session/load", sid: sid, cwd: s.cwd, mcp: mcp, restore: s, proc: proc, setup: st}
		if err := a.send(proc, lm.withID(id)); err != nil {
			delete(a.out, idKey(id))
			a.restoreFailed(s, c, m.get("id"), errorResponse(nil, codeInternal, err.Error()))
		}
	})
	return true
}

// rebuild replays s's saved log to the desk that asked and starts a new
// agent session in its directory on p; restored finishes it.
func (a *Agent) rebuild(p *process, c peer, deskID json.RawMessage, s *session) {
	r := s.restoring
	s.log, s.logSizes, s.logBytes = r.saved.log, r.saved.sizes, r.saved.bytes
	s.sideSeeded = false // seeded again from the saved log (sidebar.go)
	s.logSeqs, s.nextSeq = r.saved.seqs, r.saved.nextSeq
	if s.agentID != "" {
		delete(p.sids, s.agentID)
		s.agentID = ""
	}
	if a.peers[c] {
		if r.win > 0 {
			a.sendWindow(c, s, r.win) // the window's head, not the whole log
		} else {
			for _, m := range s.log {
				c.send(m)
			}
		}
	}
	mcpServers := r.mcpServers
	if len(mcpServers) == 0 || string(mcpServers) == "null" {
		mcpServers = json.RawMessage("[]")
	}
	nm := msg{f: fields{"jsonrpc": rawString("2.0"), "method": rawString("session/new")}}
	nm.f["params"], _ = json.Marshal(map[string]any{"cwd": s.cwd, "mcpServers": mcpServers})
	st := a.setupFor(s.id, s.cwd)
	nm = a.offerSetup(nm, st)
	nm, mcp := a.offerBrowser(nm, s.id)
	id := a.gid()
	a.out[idKey(id)] = &outReq{from: c, id: deskID, method: "session/new", sid: s.id, cwd: s.cwd, mcp: mcp, restore: s, proc: p, setup: st}
	if err := a.send(p, nm.withID(id)); err != nil {
		delete(a.out, idKey(id))
		a.restoreFailed(s, c, deskID, errorResponse(nil, codeInternal, err.Error()))
	}
}

// restored takes the agent's answer to a restore's session/load or
// session/new.
func (a *Agent) restored(o *outReq, m msg) {
	s := o.restore
	_, failed := m.lookup("error")
	if o.mcp != "" {
		a.browser.bindMCP(o.mcp, a.Name, s.id, s.id, failed)
	}
	if a.sessions[s.id] != s { // closed meanwhile, or the agent exited
		if o.proc != nil && o.proc != a.proc {
			a.stopProc(o.proc)
		}
		return
	}
	how, text := "reloaded", msgReloaded
	incremental, rewrite := false, false
	if o.method == "session/load" {
		if failed {
			a.logf("dun-acp: %s: session/load %s failed (%s); rebuilding it from the log", a.Name, s.id, m.get("error"))
			a.rebuild(o.proc, o.from, o.id, s)
			return
		}
		r := s.restoring
		if seq, dropped := loadedAfter(m.get("result")); r.after > 0 && seq == r.after {
			incremental, rewrite = true, s.withTombstones(dropped, r.after) // recordseq.go
		} else {
			if r.after > 0 {
				s.dropSaved(r.saved.wAt + 1) // the replay is the whole conversation: today's path
			}
			s.keepEarlier(r.saved.log)
		}
	} else {
		if failed {
			if o.proc != nil && o.proc != a.proc {
				a.stopProc(o.proc)
			}
			a.restoreFailed(s, o.from, o.id, m)
			return
		}
		if as := m.sessionID(); as != "" {
			if as != s.id {
				s.agentID = as
			}
			o.proc.sids[as] = s.id
		}
		s.context = transcript(s.log)
		how, text = "rebuilt", msgRebuilt
	}
	s.opened(m.get("result")) // forms.go: s.info was nil, so the answer's info and any options before it
	s.proc = o.proc
	if s.pin == nil {
		s.pin = a.pinOf(o.proc) // pin.go
	}
	s.inlineHash, s.instrHash = o.setup.inlineHash, hashOf(o.setup.instr)
	s.instrPending = true
	waiters := s.restoring.waiters
	win := s.restoring.win
	saved, unwindowed := s.restoring.saved, s.restoring.unwindowed
	s.restoring = nil
	note := notification(noteSessionRestored, map[string]string{"sessionId": s.id, "how": how, "message": text})
	if incremental && !rewrite && samePin(saved.hdr.Agent, s.pin) {
		a.appendLog(s, saved) // recordseq.go: the file cut at W's line, the replay appended
		s.record(note)
	} else {
		s.record(note)
		a.startLog(s) // logs.go: the header has the agent's id and the new info
	}
	a.adopt(o.proc, s)
	s.broadcast(note, nil)
	a.replayExtras(s) // a load's replay started the log over without them
	if win > 0 {
		// The windowed desk waited out the replay (restore.go): back for
		// the rest, and answered in reattach shape — the window's head
		// (a rebuild already sent its own), then the result.
		s.attach(o.from)
		if o.method == "session/load" {
			a.sendWindow(o.from, s, win)
		}
	} else if unwindowed && a.peers[o.from] {
		s.attach(o.from)
		for _, m := range s.log {
			o.from.send(m)
		}
	}
	if a.peers[o.from] {
		o.from.send(msg{f: fields{"jsonrpc": rawString("2.0"), "id": o.id, "result": s.info}})
	}
	for _, w := range waiters {
		if a.peers[w.c] {
			if w.win > 0 {
				s.attach(w.c)
				a.sendWindow(w.c, s, w.win)
				w.c.send(msg{f: fields{"jsonrpc": rawString("2.0"), "id": w.id, "result": s.info}})
				continue
			}
			a.reattach(w.c, s, msg{f: fields{"id": w.id}})
		}
	}
}

// restoreFailed answers a restore's desks with the agent's error and
// forgets the session; its log stays for another try.
func (a *Agent) restoreFailed(s *session, c peer, deskID json.RawMessage, e msg) {
	ws := []waiter{{c, deskID, 0}}
	if s.restoring != nil {
		ws = append(ws, s.restoring.waiters...)
	}
	for _, w := range ws {
		w.c.send(e.withID(w.id))
	}
	if a.sessions[s.id] == s {
		delete(a.sessions, s.id)
	}
}

// deskSid is the id desks know a new agent session of p's as: the agent's,
// unless a session the gateway holds or has a log of already has it (an
// agent that numbers its sessions from 1 each time it starts reuses ids,
// and so do two processes of it), when it is the agent's id and a suffix.
// Either way p.sids maps it.
func (a *Agent) deskSid(p *process, as string) string {
	stub := a.sessions[as]
	isStub := stub != nil && stub.info == nil && stub.restoring == nil && (stub.proc == p || stub.proc == nil)
	if (stub == nil || isStub) && !a.logs.exists(as) {
		if p != nil {
			p.sids[as] = as
		}
		return as
	}
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return a.aliasSid(p, as, as+"~"+base64.RawURLEncoding.EncodeToString(b))
}

// aliasSid makes d the id desks know p's new session as, the agent's id
// as: what the agent sent under as before its answer moves to d, and p.sids
// maps it. a.mu is held.
func (a *Agent) aliasSid(p *process, as, d string) string {
	stub := a.sessions[as]
	isStub := stub != nil && stub.info == nil && stub.restoring == nil && (stub.proc == p || stub.proc == nil)
	s := a.sessionLocked(d)
	if isStub {
		// updates the agent sent before its answer
		for _, m := range stub.log {
			s.remember(m.withSessionID(d))
		}
		delete(a.sessions, as)
	}
	s.agentID = as
	if p != nil {
		p.sids[as] = d
	}
	return d
}

// closeSession ends a session for good: its log and its servers' file are
// removed, and the agent is asked to close it if it can (ACP's
// session/close); else the gateway answers. A process of its own stops.
func (a *Agent) closeSession(c peer, m msg, sid string) {
	a.closeWith(c, m.get("id"), sid, nil, true)
}

// closeWith is closeSession answering the desk's deskID with answer (nil:
// the agent's own answer, or {}); tell false does not ask the agent (it
// has closed the session itself: closeempty.go).
func (a *Agent) closeWith(c peer, deskID json.RawMessage, sid string, answer any, tell bool) {
	reply := func() {
		if answer == nil {
			answer = map[string]any{}
		}
		c.send(response(deskID, answer))
	}
	as := sid
	p := a.proc
	if s := a.sessions[sid]; s != nil {
		if s.agentID != "" {
			as = s.agentID
		}
		p = s.proc
		s.disk.close()
		s.disk = nil
		a.failPending(s, "the session was closed")
		delete(a.sessions, sid)
	}
	a.logs.remove(sid)
	if a.store != nil {
		a.store.removeSession(a.Name, sid)
	}
	own := p != nil && p != a.proc
	if !tell || !agentCloses(a.initRes) || p == nil {
		if own {
			a.stopProc(p)
		}
		reply()
		return
	}
	id := a.gid()
	o := &outReq{from: c, id: deskID, method: "session/close", sid: sid, proc: p}
	if answer != nil {
		o.done = func(msg) { reply() } // whatever the agent said: the gateway has closed it
	}
	a.out[idKey(id)] = o
	if err := a.send(p, notification("session/close", map[string]string{"sessionId": as}).withID(id)); err != nil {
		delete(a.out, idKey(id))
		reply()
	}
	if own {
		go func() { // after its answer, or in a while
			select {
			case <-p.done:
			case <-time.After(5 * time.Second):
			}
			a.mu.Lock()
			a.stopProc(p)
			a.mu.Unlock()
		}()
	}
}

// withContext puts a rebuilt session's earlier conversation before the
// prompt's own blocks, once.
func (a *Agent) withContext(s *session, m msg) msg {
	if s.context == "" {
		return m
	}
	var p map[string]json.RawMessage
	if json.Unmarshal(m.get("params"), &p) != nil || p == nil {
		return m
	}
	var blocks []json.RawMessage
	_ = json.Unmarshal(p["prompt"], &blocks)
	if slashPrompt(blocks) {
		return m // the transcript waits for the first real prompt: a slash command is control, not conversation (procenv.go)
	}
	p["prompt"], _ = json.Marshal(append([]json.RawMessage{transcriptBlock(s.context, s.id, a.initRes)}, blocks...))
	s.context = ""
	c := m.withID(m.get("id"))
	c.f["params"], _ = json.Marshal(p)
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
	// A load's answer to the gateway (recordseq.go), not the session's:
	// the header keeps no dropped message's text.
	var meta map[string]json.RawMessage
	if json.Unmarshal(info["_meta"], &meta) == nil && meta != nil {
		delete(meta, afterSeqKey)
		delete(meta, droppedKey)
		if len(meta) == 0 {
			delete(info, "_meta")
		} else {
			info["_meta"], _ = json.Marshal(meta)
		}
	}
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
