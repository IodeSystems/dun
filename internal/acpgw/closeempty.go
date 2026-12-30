package acpgw

// Closing an empty session (Carl 2026-12-11: "When we close AN EMPTY
// session, it should go away - if we enter text in it, it should stay,
// but if has NO text, and NO history, it should be auto deleted";
// docs/dun-acp.md "Closing an empty session").
//
// A desk whose last view of a session closed, and that saw nothing in it
// (no message, no draft, nothing running: desk/src/emptyclose.ts), asks
//
//	→ _dunacp/session/close_empty {sessionId}
//	← {closed: true, deleted: bool, removed?: [...]}
//	  {closed: false, elsewhere: true}   another desk has it: this one is let go
//	  {closed: false, kept: "<why>"}     not empty: it stays as it was
//
// The gateway checks what it knows (its log holds no prompt and no
// replayed user message, no turn, no question, no queued message, no
// terminal running) and that no other desk is attached. Then, for an
// agent that offers it (dun: agentCapabilities._meta "dun/deleteEmpty"),
// _dun/session/delete {ifEmpty: true}, which the agent decides itself (dun:
// dund, under the lock a prompt takes): deleted, its files gone; refused,
// the session stays. Any other agent's session is closed as session/close
// closes it; the agent's own files are its own and stay. Either way the
// gateway's log of it goes.
//
//	→ _dunacp/session/leave {sessionId}  ← {}
//
// is a pop-out page saying, before it closes, that it no longer shows the
// session, so the desk's close_empty that follows does not count it.

import (
	"encoding/json"
	"strings"
)

const (
	methodCloseEmpty   = "_dunacp/session/close_empty"
	methodLeaveSession = "_dunacp/session/leave"
)

// leaveSession lets desk c go of session sid. a.mu is held.
func (a *Agent) leaveSession(c peer, m msg, sid string) {
	if s := a.sessions[sid]; s != nil {
		s.detach(c)
	}
	c.send(response(m.get("id"), map[string]any{}))
}

// detach drops c from s's desks.
func (s *session) detach(c peer) {
	for i, p := range s.peers {
		if p == c {
			s.peers = append(s.peers[:i:i], s.peers[i+1:]...)
			return
		}
	}
}

// closeEmpty answers _dunacp/session/close_empty. a.mu is held.
func (a *Agent) closeEmpty(c peer, m msg, sid string) {
	id := m.get("id")
	s := a.sessions[sid]
	if s == nil {
		c.send(response(id, map[string]any{"closed": false, "kept": "the gateway does not hold it"}))
		return
	}
	if why := a.notEmpty(s); why != "" {
		c.send(response(id, map[string]any{"closed": false, "kept": why}))
		return
	}
	for _, p := range s.peers {
		if p != c && a.peers[p] {
			s.detach(c)
			c.send(response(id, map[string]any{"closed": false, "elsewhere": true}))
			return
		}
	}
	method := agentDeletesEmpty(a.initRes)
	if method == "" {
		a.logf("dun-acp: %s: closed empty session %s", a.Name, sid)
		a.closeWith(c, id, sid, map[string]any{"closed": true, "deleted": false}, true)
		return
	}
	if s.asleep() {
		// Its agent stopped: it is woken (session/load) to delete it.
		s.pending = append(s.pending, queued{c, m})
		a.wake(s, "")
		return
	}
	as := sid
	if s.agentID != "" {
		as = s.agentID
	}
	gid := a.gid()
	a.out[idKey(gid)] = &outReq{from: c, id: id, method: method, sid: sid, proc: s.proc, done: func(r msg) {
		if e, failed := r.lookup("error"); failed {
			c.send(response(id, map[string]any{"closed": false, "kept": errorText(e)}))
			return
		}
		var res struct {
			Removed []string `json:"removed"`
		}
		_ = json.Unmarshal(r.get("result"), &res)
		if res.Removed == nil {
			res.Removed = []string{}
		}
		a.logf("dun-acp: %s: closed empty session %s; removed %s", a.Name, sid, strings.Join(res.Removed, ", "))
		a.closeWith(c, id, sid, map[string]any{"closed": true, "deleted": true, "removed": res.Removed}, false)
	}}
	req := notification(method, map[string]any{"sessionId": as, "ifEmpty": true}).withID(gid)
	if err := a.send(s.proc, req); err != nil {
		delete(a.out, idKey(gid))
		c.send(response(id, map[string]any{"closed": false, "kept": err.Error()}))
	}
}

// notEmpty says why s is not empty as the gateway sees it, "" when it is.
// a.mu is held.
func (a *Agent) notEmpty(s *session) string {
	switch {
	case s.prompting || s.steerTurn != "":
		return "a turn is running"
	case s.restoring != nil || s.waking:
		return "it is being brought back"
	case len(s.pending) > 0:
		return "messages wait for it"
	case len(s.steers) > 0 || len(s.held) > 0 || len(s.nextPrompt) > 0:
		return "messages wait for it"
	case s.context != "":
		return "it has an earlier conversation"
	}
	for _, r := range a.in {
		if r.sid == s.id {
			return "a question is open"
		}
	}
	if a.terms != nil && a.terms.running(a.Name, s.id) {
		return "a terminal is running"
	}
	if logHasMessage(s.log) {
		return "it has a message"
	}
	return ""
}

// logHasMessage reports whether a session's log holds a prompt: the
// person's (notePrompt logs it as user_message_chunk), a replayed one, or
// a steering message.
func logHasMessage(log []msg) bool {
	for _, m := range log {
		switch m.method() {
		case "session/prompt", methodSteering:
			return true
		case "session/update":
		default:
			continue
		}
		var p struct {
			Update struct {
				Kind string `json:"sessionUpdate"`
			} `json:"update"`
		}
		if json.Unmarshal(m.get("params"), &p) == nil && p.Update.Kind == "user_message_chunk" {
			return true
		}
	}
	return false
}

// agentDeletesEmpty is the method an agent's initialize offers for
// deleting an empty session (dun's _dun/session/delete), "" for none.
func agentDeletesEmpty(initRes json.RawMessage) string {
	var r struct {
		Caps struct {
			Meta struct {
				Delete struct {
					Method string `json:"method"`
				} `json:"dun/deleteEmpty"`
			} `json:"_meta"`
		} `json:"agentCapabilities"`
	}
	_ = json.Unmarshal(initRes, &r)
	if m := r.Caps.Meta.Delete.Method; strings.HasPrefix(m, "_") {
		return m
	}
	return ""
}

// errorText is a JSON-RPC error's message, with its data's error if any.
func errorText(e json.RawMessage) string {
	var v struct {
		Message string `json:"message"`
		Data    struct {
			Error string `json:"error"`
		} `json:"data"`
	}
	if json.Unmarshal(e, &v) != nil {
		return string(e)
	}
	if v.Data.Error != "" {
		return v.Data.Error
	}
	return v.Message
}

// running reports whether a terminal of agent's session sid still runs.
func (h *termHub) running(agent, sid string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, t := range h.terms {
		if t.agent != agent || t.sid != sid {
			continue
		}
		t.mu.Lock()
		live := t.exit == nil && !t.released
		t.mu.Unlock()
		if live {
			return true
		}
	}
	return false
}
