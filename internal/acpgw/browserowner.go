package acpgw

// Who a browser window belongs to. A window is bound to at most one
// session, its owner (bwin.agent, bwin.sid), or to none (a person's own
// window, or one the person released). A session's browser tools act only
// on the window it owns: one it has none of gets a window of its own (made
// then), or an unowned one someone is watching, if the person in it says
// yes. The person can give a window to another session, or release it;
// the session that loses it is told in its next tool call's answer, and
// acts on nothing until it asks again. Design: docs/dun-acp.md "Browser
// ownership".

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"
)

// claimTimeout bounds how long a session's first browser action waits for
// the person to say whether it may use an unowned window they are
// watching; with no answer it gets a window of its own.
var claimTimeout = 30 * time.Second

func ownerKey(agent, sid string) string { return agent + "\x00" + sid }

// ownerNotice is what a session is told in its next tool call: it lost its
// window (an error, and the call does nothing), or it was given one.
type ownerNotice struct {
	text string
	lost bool
}

// ownerLock serializes one session's getting a window, so two tool calls
// at once do not make two.
func (h *browserHub) ownerLock(agent, sid string) *sync.Mutex {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.acquiring == nil {
		h.acquiring = map[string]*sync.Mutex{}
	}
	k := ownerKey(agent, sid)
	m := h.acquiring[k]
	if m == nil {
		m = &sync.Mutex{}
		h.acquiring[k] = m
	}
	return m
}

func (h *browserHub) notify(agent, sid string, n ownerNotice) {
	if agent == "" {
		return
	}
	h.mu.Lock()
	if h.notices == nil {
		h.notices = map[string]ownerNotice{}
	}
	h.notices[ownerKey(agent, sid)] = n
	h.mu.Unlock()
}

func (h *browserHub) takeNotice(agent, sid string) (ownerNotice, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	k := ownerKey(agent, sid)
	n, ok := h.notices[k]
	delete(h.notices, k)
	return n, ok
}

// acquire is the window b's session acts on: the one it owns; else an
// unowned window someone watches, if the person there allows; else a new
// one of its own.
func (h *browserHub) acquire(ctx context.Context, b mcpBinding) (w *bwin, created bool, err error) {
	if w := h.sessionWindow(b.agent, b.sid); w != nil {
		return w, false, nil
	}
	l := h.ownerLock(b.agent, b.sid)
	l.Lock()
	defer l.Unlock()
	if w := h.sessionWindow(b.agent, b.sid); w != nil {
		return w, false, nil
	}
	if w := h.claim(ctx, b); w != nil {
		return w, false, nil
	}
	return h.open(ctx, b.agent, b.sid)
}

// claimable are the unowned windows a desk is watching that b's session
// has not been refused, the newest first.
func (h *browserHub) claimable(b mcpBinding) []*bwin {
	h.mu.Lock()
	ws := make([]*bwin, 0, len(h.wins))
	for _, w := range h.wins {
		ws = append(ws, w)
	}
	h.mu.Unlock()
	var out []*bwin
	for _, w := range ws {
		w.mu.Lock()
		ok := w.agent == "" && w.gone == "" && len(w.viewers) > 0 && !w.declined[ownerKey(b.agent, b.sid)]
		for _, a := range w.asks {
			ok = ok && a.Kind != "claim" // one session asks at a time
		}
		w.mu.Unlock()
		if ok {
			out = append(out, w)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].born.After(out[j].born) })
	return out
}

// claim asks the person in the newest unowned window they watch whether
// b's session may use it; yes binds it to the session.
func (h *browserHub) claim(ctx context.Context, b mcpBinding) *bwin {
	ws := h.claimable(b)
	if len(ws) == 0 {
		return nil
	}
	w := ws[0]
	cctx, cancel := context.WithTimeout(ctx, claimTimeout)
	defer cancel()
	choice := w.askAs(cctx, "claim", "", "", b.agent, b.sid)
	w.mu.Lock()
	if choice == "refuse" {
		w.declined[ownerKey(b.agent, b.sid)] = true
	}
	ok := choice != "refuse" && w.agent == "" && w.gone == ""
	if ok {
		w.agent, w.sid, w.driver = b.agent, b.sid, "agent"
	}
	w.mu.Unlock()
	if !ok {
		return nil
	}
	w.changed()
	h.announce(w, "given")
	return w
}

// assign is the person giving w to agent's session sid, or releasing it
// (agent ""). The session that had it is told in its next tool call; a
// session given w that owned another window lets that one go (unowned, so
// the person still has it).
func (h *browserHub) assign(w *bwin, agent, sid string) error {
	if agent != "" {
		a := h.s.agents[agent]
		if a == nil || sid == "" {
			return fmt.Errorf("no session %s of %s to give the window to", sid, agent)
		}
		a.mu.Lock()
		known := a.sessions[sid] != nil
		a.mu.Unlock()
		if !known {
			return fmt.Errorf("no session %s of %s to give the window to", sid, agent)
		}
	}
	h.openMu.Lock() // no session's window is made meanwhile
	defer h.openMu.Unlock()
	var prev *bwin
	if agent != "" {
		if p := h.sessionWindow(agent, sid); p != nil && p != w {
			prev = p
		}
	}
	w.mu.Lock()
	if w.gone != "" {
		w.mu.Unlock()
		return errors.New("the window closed")
	}
	oldAgent, oldSid := w.agent, w.sid
	if oldAgent == agent && oldSid == sid {
		w.mu.Unlock()
		return nil
	}
	w.agent, w.sid = agent, sid
	w.driver = "person"
	if agent != "" {
		w.driver = "agent"
	}
	asks := w.asks // the old owner's questions go unanswered: refused
	w.asks = nil
	url := w.url
	w.mu.Unlock()
	for _, x := range asks {
		x.answer("refuse")
	}
	if prev != nil {
		prev.mu.Lock()
		prev.agent, prev.sid, prev.driver = "", "", "person"
		pasks := prev.asks
		prev.asks = nil
		prev.mu.Unlock()
		for _, x := range pasks {
			x.answer("refuse")
		}
		prev.changed()
	}
	w.changed()
	if oldAgent != "" {
		what := "released the browser window you were using"
		if agent != "" {
			what = "gave the browser window you were using to another session (" + agent + ")"
		}
		h.notify(oldAgent, oldSid, ownerNotice{lost: true, text: "The person " + what + ": you no longer have it, and this action was not done. Your next browser action gets you a window of your own (a new one, at about:blank)."})
		h.announceTo(oldAgent, oldSid, w.ID, "lost")
	}
	if agent != "" {
		h.notify(agent, sid, ownerNotice{text: "The person gave you a browser window, at " + url + "; your browser actions now act on it. "})
		h.announce(w, "given")
	}
	return nil
}

// errNotYours is a tool's answer on a window another session owns.
func errNotYours(w *bwin) error {
	return fmt.Errorf("browser window %s belongs to another session: a session acts only on its own window (this action was refused)", w.ID)
}

// begin and end bracket an agent's tool call on w, for the desks' "driving".
func (w *bwin) begin() {
	w.mu.Lock()
	w.acts++
	w.acting++
	w.mu.Unlock()
	w.changed()
}

func (w *bwin) end() {
	w.mu.Lock()
	w.acting--
	w.mu.Unlock()
	w.changed()
}
