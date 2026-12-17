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
	"strings"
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

// acquire is the window b's session acts on. Asked for no named browser (want
// nil): the one it owns; else an unowned window someone watches, if the
// person there allows; else a new throwaway one of its own. Asked for one
// (*want, a named browser's name; "" is throwaway): the one it owns if it is in
// that named browser; else an unowned one there someone watches, if the person
// allows; else a new one there, which in a named browser its agent is not
// allowed in only if the person says so. A window it owned elsewhere is
// let go then (unowned, so the person keeps it): a session holds one
// window.
func (h *browserHub) acquire(ctx context.Context, b mcpBinding, want *string) (w *bwin, created bool, err error) {
	fits := func(w *bwin) bool { return want == nil || w.named == *want }
	if w := h.sessionWindow(b.agent, b.sid); w != nil && fits(w) {
		return w, false, nil
	}
	l := h.ownerLock(b.agent, b.sid)
	l.Lock()
	defer l.Unlock()
	cur := h.sessionWindow(b.agent, b.sid)
	if cur != nil && fits(cur) {
		return cur, false, nil
	}
	spec := winSpec{}
	if want != nil {
		spec.Browser = *want
	}
	if spec.Browser != "" {
		if _, err := h.named(spec.Browser); err != nil {
			return nil, false, h.noNamed(err)
		}
	}
	w, refused := h.claim(ctx, b, want)
	if w != nil {
		h.letGo(cur)
		return w, false, nil
	}
	if refused != "" && want != nil {
		return nil, false, fmt.Errorf("the person refused to let this session use browser %s (this action was not done)", refused)
	}
	if spec.Browser != "" && !h.namedAllows(spec.Browser, b.agent) {
		if w, err = h.askNamed(ctx, b, spec.Browser); err != nil {
			return nil, false, err
		}
	} else {
		h.openMu.Lock()
		w, _, err = h.openLocked(ctx, "", "", spec)
		h.openMu.Unlock()
		if err != nil {
			return nil, false, err
		}
	}
	h.openMu.Lock()
	h.letGo(cur)
	w.mu.Lock()
	w.agent, w.sid, w.driver, w.reserved = b.agent, b.sid, "agent", ""
	w.mu.Unlock()
	h.openMu.Unlock()
	w.changed()
	return w, true, nil
}

// noNamed is a tool's answer for a named browser that is not there: it names
// the ones that are.
func (h *browserHub) noNamed(err error) error {
	ps, _ := h.namedList()
	names := make([]string, 0, len(ps))
	for _, p := range ps {
		names = append(names, p.Name)
	}
	if len(names) == 0 {
		return fmt.Errorf("%v: this host has no named browsers (the person makes them, in a browser window)", err)
	}
	return fmt.Errorf("%v (browsers: %s)", err, strings.Join(names, ", "))
}

// askNamed opens a window in named browser, unowned and kept from other
// sessions, and asks the person there whether b's session may use the
// named browser: once (this window), always (its agent joins the named browser's
// allowed agents), or not (the window closes). The session's desks are
// told, so a desk not showing the window opens it.
func (h *browserHub) askNamed(ctx context.Context, b mcpBinding, profile string) (*bwin, error) {
	h.openMu.Lock()
	w, _, err := h.openLocked(ctx, "", "", winSpec{Browser: profile})
	h.openMu.Unlock()
	if err != nil {
		return nil, err
	}
	w.mu.Lock()
	w.reserved = ownerKey(b.agent, b.sid)
	w.mu.Unlock()
	actx, cancel := context.WithTimeout(ctx, askTimeout)
	defer cancel()
	choice := w.askAs(actx, "browser", "", namedAskDetail(profile), b.agent, b.sid)
	switch choice {
	case "always":
		if err := h.allowAgent(profile, b.agent); err != nil {
			h.logf("dun-acp: browser %s: %v", profile, err)
		}
	case "once":
	default:
		h.close(w)
		return nil, fmt.Errorf("the person refused to let this session use browser %s (this action was not done)", profile)
	}
	return w, nil
}

// namedAskDetail is what the person is told when an agent asks for a
// named browser.
func namedAskDetail(profile string) string {
	return "Browser " + profile + " holds its own logins (cookies, saved sessions). The agent would act as you on the sites it is signed in to."
}

// letGo releases w (a session's old window) to the person: unowned, its
// questions refused, its session's desks told.
func (h *browserHub) letGo(w *bwin) {
	if w == nil {
		return
	}
	w.mu.Lock()
	agent, sid := w.agent, w.sid
	w.agent, w.sid, w.driver = "", "", "person"
	asks := w.asks
	w.asks = nil
	w.mu.Unlock()
	for _, a := range asks {
		a.answer("refuse")
	}
	w.changed()
	h.announceTo(agent, sid, w.ID, "lost")
}

// claimable are the unowned windows a desk is watching that b's session
// has not been refused, the newest first.
func (h *browserHub) claimable(b mcpBinding, want *string) []*bwin {
	h.mu.Lock()
	ws := make([]*bwin, 0, len(h.wins))
	for _, w := range h.wins {
		ws = append(ws, w)
	}
	h.mu.Unlock()
	var out []*bwin
	for _, w := range ws {
		w.mu.Lock()
		ok := w.agent == "" && w.reserved == "" && w.gone == "" && len(w.viewers) > 0 && !w.declined[ownerKey(b.agent, b.sid)] && (want == nil || w.named == *want)
		for _, a := range w.asks {
			ok = ok && a.Kind != "claim" && a.Kind != "browser" // one session asks at a time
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
// b's session may use it; yes binds it to the session. A window in a
// named browser whose agents do not include b's is asked about as the named browser
// (once, always, refuse); refused names that named browser.
func (h *browserHub) claim(ctx context.Context, b mcpBinding, want *string) (*bwin, string) {
	ws := h.claimable(b, want)
	if len(ws) == 0 {
		return nil, ""
	}
	w := ws[0]
	cctx, cancel := context.WithTimeout(ctx, claimTimeout)
	defer cancel()
	w.mu.Lock()
	prof := w.named
	w.mu.Unlock()
	var choice string
	if prof != "" && !h.namedAllows(prof, b.agent) {
		choice = w.askAs(cctx, "browser", "", namedAskDetail(prof), b.agent, b.sid)
		if choice == "always" {
			if err := h.allowAgent(prof, b.agent); err != nil {
				h.logf("dun-acp: browser %s: %v", prof, err)
			}
		}
	} else {
		choice = w.askAs(cctx, "claim", "", "", b.agent, b.sid)
	}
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
		if choice == "refuse" && prof != "" {
			return nil, prof
		}
		return nil, ""
	}
	w.changed()
	h.announce(w, "given")
	return w, ""
}

// assign is the person giving w to agent's session sid, or releasing it
// (agent ""). The session that had it is told in its next tool call; a
// session given w that owned another window lets that one go (unowned, so
// the person still has it).
func (h *browserHub) assign(w *bwin, agent, sid string) error {
	if agent != "" {
		a := h.s.agent(agent)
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
