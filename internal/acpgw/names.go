package acpgw

// Session names (docs/dun-acp.md "Session names"; Carl 2026-12-12: "They
// should be the same name as their dir, but after the first response, we
// send a meta message telling it to rename themselves to the task at hand
// (short is better, 3 words max)").
//
//   - A session with no title is shown by its folder's name (the desk's
//     nav/model.ts).
//   - The person's Rename (renameByPerson) wins over the agent's later
//     titles: noteTitle sends and logs the person's in their place.
//   - dun_rename, in dun-acp-msg, sets the calling session's title: a
//     session_info_update the gateway makes, in the session's log and to
//     every desk on it, as an agent's own title reaches them. The gateway
//     keeps it in <home>/titles.json too, since an agent's session/load
//     replay starts the log over without it (it is sent again after such a
//     load) and /sessions reads only the start of a log.
//   - The name of a dun session: when a new session's first turn ends with
//     no title, the gateway asks its agent for one with _dun/session/name
//     (internal/acp name.go), which dun answers with a side call, not a
//     turn: the session is not marked working, the person's next message
//     neither waits behind it nor is steered into it, and its spend is the
//     session's. The title is given as dun_rename gives one.
//   - The nudge, for an agent without _dun/session/name: after a new
//     session's first turn ends with no title (the agent's own or
//     dun_rename's), the gateway sends it one prompt asking it to call
//     dun_rename, marked "dunacp/nudge" so a desk shows a quiet line. It
//     waits renameNudgeAfter first, and for the end of any turn that starts
//     meanwhile: a prompt the person sends right after the first answer
//     goes first (decisions.md "Sessions name themselves").

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	// metaNudge marks the rename nudge's prompt block: {kind: "rename"}.
	metaNudge = "dunacp/nudge"
	// titleMax caps a dun_rename title, in characters.
	titleMax = 40
	// nudgeText is the nudge, as the agent reads it. Its tag is one dun
	// reads as a message in the person's place (harness autoTag): it is
	// not the person's turn, so it archives nothing and sets no goal.
	nudgeText = "[dun-acp] Not from the person: name this session for the task at hand: call dun_rename with a title of 3 words or fewer (shorter is better). Reply with nothing else."
)

// renameNudgeAfter is how long a new session's first turn's end waits for a
// title (an agent may send its own a moment later) and for the person's next
// prompt before the nudge goes. Negative: no nudge (the tests' default:
// gw_test.go TestMain; names_test.go turns it on). Read when an agent is made.
var renameNudgeAfter = 2 * time.Second

// titleOfArg is a dun_rename title as kept: one line, spaces collapsed, at
// most titleMax characters.
func titleOfArg(t string) string {
	t = strings.Join(strings.Fields(t), " ")
	if utf8.RuneCountInString(t) > titleMax {
		r := []rune(t)
		t = strings.TrimSpace(string(r[:titleMax]))
	}
	return t
}

// ---- the titles the gateway keeps

type titleEntry struct {
	Title string    `json:"title"`
	By    string    `json:"by"` // "dun_rename", or "agent" (a later title of its own)
	At    time.Time `json:"at"`
}

// titleStore is <home>/titles.json: "agent:sid" → its title, for the
// sessions a dun_rename named (and the agent's own titles after that).
type titleStore struct {
	home func() string
	mu   sync.Mutex
	m    map[string]titleEntry // loaded on first use
}

func (t *titleStore) file() string {
	if t.home() == "" {
		return ""
	}
	return filepath.Join(t.home(), "titles.json")
}

// loadLocked reads the file once. t.mu is held.
func (t *titleStore) loadLocked() {
	if t.m != nil {
		return
	}
	t.m = map[string]titleEntry{}
	if p := t.file(); p != "" {
		if b, err := os.ReadFile(p); err == nil {
			_ = json.Unmarshal(b, &t.m)
		}
	}
}

func (t *titleStore) get(agent, sid string) (titleEntry, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.loadLocked()
	e, ok := t.m[agent+":"+sid]
	return e, ok
}

// set keeps a title; an agent's own is kept only for a session dun_rename
// named (the log has the others, and is read for them).
func (t *titleStore) set(agent, sid, title, by string) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.loadLocked()
	k := agent + ":" + sid
	if old, ok := t.m[k]; !kept(by) && (!ok || old.Title == title) {
		return nil
	}
	t.m[k] = titleEntry{Title: title, By: by, At: time.Now().UTC()}
	return t.saveLocked()
}

func (t *titleStore) remove(agent, sid string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.loadLocked()
	if _, ok := t.m[agent+":"+sid]; ok {
		delete(t.m, agent+":"+sid)
		_ = t.saveLocked()
	}
}

func (t *titleStore) saveLocked() error {
	p := t.file()
	if p == "" {
		return nil // kept in memory only (a gateway with no home)
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(t.m, "", "  ")
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

// titleUpdate is the session_info_update that gives a session its title.
func titleUpdate(sid, title string) msg {
	return notification("session/update", map[string]any{"sessionId": sid,
		"update": map[string]any{"sessionUpdate": "session_info_update", "title": title}})
}

// titleOfUpdate is the title a session/update sets, if it sets one.
func titleOfUpdate(m msg) (string, bool) {
	if m.method() != "session/update" {
		return "", false
	}
	var p struct {
		Update struct {
			Kind  string  `json:"sessionUpdate"`
			Title *string `json:"title"`
		} `json:"update"`
	}
	if json.Unmarshal(m.f["params"], &p) != nil || p.Update.Kind != "session_info_update" || p.Update.Title == nil {
		return "", false
	}
	return *p.Update.Title, true
}

// noteTitle takes an agent's own title of s (agentNote) and returns m as
// the desks and the log get it. A name the person set (Rename) stays: the
// agent's title is replaced by it (docs/decisions.md "A session's name, one
// order everywhere"). a.mu is held.
func (a *Agent) noteTitle(s *session, m msg) msg {
	t, ok := titleOfUpdate(m)
	if !ok || strings.TrimSpace(t) == "" {
		return m
	}
	if a.titles != nil {
		if e, set := a.titles.get(a.Name, s.id); set && e.By == "person" {
			s.title = e.Title
			return withTitle(m, e.Title)
		}
		if t != s.title {
			_ = a.titles.set(a.Name, s.id, t, "agent")
		}
	}
	s.title = t
	return m
}

// withTitle is session_info_update m with its title replaced, its other
// fields as they were.
func withTitle(m msg, title string) msg {
	var p map[string]json.RawMessage
	var u map[string]json.RawMessage
	if json.Unmarshal(m.f["params"], &p) != nil || json.Unmarshal(p["update"], &u) != nil {
		return m
	}
	u["title"], _ = json.Marshal(title)
	p["update"], _ = json.Marshal(u)
	out := msg{f: fields{}}
	for k, v := range m.f {
		out.f[k] = v
	}
	out.f["params"], _ = json.Marshal(p)
	return out
}

// rename sets session sid's title (dun_rename): in its log, to its desks,
// and in titles.json.
func (a *Agent) rename(sid, title string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	s := a.sessions[sid]
	if s == nil || s.info == nil {
		return errors.New("the gateway does not hold this session")
	}
	s.title = title
	s.nudged = true // named: no nudge
	u := titleUpdate(sid, title)
	s.record(u)
	s.broadcast(u, nil)
	if a.titles == nil {
		return nil
	}
	return a.titles.set(a.Name, sid, title, "dun_rename")
}

// gatewayTitle is the title a session/load's replay lacks: dun_rename's,
// when it is the latest. Nil when there is none.
func (a *Agent) gatewayTitle(sid string) []msg {
	if a.titles == nil {
		return nil
	}
	e, ok := a.titles.get(a.Name, sid)
	if !ok || !kept(e.By) {
		return nil
	}
	return []msg{titleUpdate(sid, e.Title)}
}

// kept: a title the gateway gave (dun_rename's or the person's), which a
// session/load's replay lacks, as against an agent's own, in its log.
func kept(by string) bool { return by == "dun_rename" || by == "person" }

// renameByPerson is the desk's Rename (POST /sessions/rename): a held
// session as dun_rename names it (its log, its desks), and one only in the
// logs in titles.json, which /sessions reads.
func (a *Agent) renameByPerson(sid, title string) error {
	a.mu.Lock()
	held := a.sessions[sid] != nil && a.sessions[sid].info != nil
	a.mu.Unlock()
	if held {
		if err := a.rename(sid, title); err != nil {
			return err
		}
	}
	if a.titles == nil {
		if held {
			return nil
		}
		return errors.New("this gateway keeps no titles (no home)")
	}
	return a.titles.set(a.Name, sid, title, "person")
}

// ---- the nudge

// nudgeBlock is the nudge as a prompt block, marked for the desks.
func nudgeBlock() json.RawMessage {
	b, _ := json.Marshal(map[string]any{"type": "text", "text": nudgeText,
		"_meta": map[string]any{metaNudge: map[string]string{"kind": "rename"}}})
	return b
}

// nudgeAfterTurn arms the nudge when session sid's turn ended: a new
// session (session/new through this gateway), untitled, not nudged yet,
// with the dun-acp-msg tools (hasTools). An agent that names a session
// itself (_dun/session/name) is asked now instead, outside its turns.
func (a *Agent) nudgeAfterTurn(sid string, hasTools func(agent, sid string) bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.nudgeAfter < 0 {
		return
	}
	s := a.sessions[sid]
	if s == nil || !s.fresh || s.nudged || s.nudgeArmed || s.title != "" {
		return
	}
	if offersName(a.initRes) {
		s.nudged = true // asked once
		go a.nameBySideCall(sid)
		return
	}
	if !hasTools(a.Name, sid) { // a.mu before the browser hub's, as offerMsg
		s.nudged = true // it could not answer it
		return
	}
	s.nudgeArmed = true
	time.AfterFunc(a.nudgeAfter, func() { a.nudge(sid) })
}

// nudge sends the nudge, unless the session was named meanwhile; a turn
// running now (the person's next prompt) goes first, and its end arms the
// nudge again.
func (a *Agent) nudge(sid string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	s := a.sessions[sid]
	if s == nil {
		return
	}
	s.nudgeArmed = false
	if s.nudged || s.title != "" || s.info == nil {
		return
	}
	if s.prompting || s.steerTurn != "" || len(s.held) > 0 || s.waking {
		return // its turn's end arms it again
	}
	s.nudged = true
	a.promptAs(&msgWaiter{id: "nudge-" + newConnID(), wake: make(chan struct{}, 1)}, sid, []json.RawMessage{nudgeBlock()})
}

// methodDunName is dun's _dun/session/name (internal/acp name.go).
const methodDunName = "_dun/session/name"

// nameWait bounds the agent's answer to _dun/session/name: one model call.
var nameWait = 2 * time.Minute

// offersName: initialize's answer res offers _dun/session/name.
func offersName(res json.RawMessage) bool {
	var r struct {
		Caps struct {
			Meta map[string]json.RawMessage `json:"_meta"`
		} `json:"agentCapabilities"`
	}
	_ = json.Unmarshal(res, &r)
	_, ok := r.Caps.Meta["dun/name"]
	return ok
}

// nameBySideCall asks the agent for session sid's name and gives it, as
// dun_rename does, unless the session was named meanwhile. It is a
// request beside the session's turns, never one of them: nothing waits for
// it, and a failure leaves the session as it was (its first words).
func (a *Agent) nameBySideCall(sid string) {
	ctx, cancel := context.WithTimeout(context.Background(), nameWait)
	defer cancel()
	m, err := a.callSession(ctx, sid, methodDunName, map[string]any{"sessionId": sid})
	if err == nil && m.f["error"] != nil {
		err = errors.New(string(m.f["error"]))
	}
	var r struct {
		Title string `json:"title"`
	}
	if err == nil {
		_ = json.Unmarshal(m.f["result"], &r)
		if r.Title = titleOfArg(r.Title); r.Title == "" {
			err = errors.New("no title")
		}
	}
	if err != nil {
		a.logf("dun-acp: %s: naming session %s: %v", a.Name, sid, err)
		return
	}
	a.mu.Lock()
	s := a.sessions[sid]
	named := s == nil || s.info == nil || s.title != ""
	a.mu.Unlock()
	if named {
		return // the agent's own title, the person's or dun_rename's came first
	}
	if err := a.rename(sid, r.Title); err != nil {
		a.logf("dun-acp: %s: naming session %s: %v", a.Name, sid, err)
		return
	}
	if a.named != nil {
		a.named() // in the host's model as it is made (model.go)
	}
}

// hasMsgTools reports whether session (agent, sid) was offered dun-acp-msg:
// a browser MCP secret is bound to it (offerBrowser offers both).
func (h *browserHub) hasMsgTools(agent, sid string) bool {
	if h == nil {
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, b := range h.mcp {
		if b.agent == agent && b.sid == sid {
			return true
		}
	}
	return false
}
