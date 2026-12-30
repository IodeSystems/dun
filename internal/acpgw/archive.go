package acpgw

// Closing a session with a reason, and deleting one (docs/dun-acp.md
// "Closing, archiving and deleting sessions (as built)"; Carl 2026-12-12:
// "when we close a session, we should be able to cite the reason
// quickly").
//
//	→ _dunacp/session/archive {sessionId, reason, note?, review?, title?, cwd?}
//	← {archived: {reason, note?, at}, reviewing?, reviewError?}
//
// reason is one of done, abandoned, superseded, duplicate, blocked. The
// gateway keeps it with the time in <home>/archive.json, stops the
// session's dun_loop, and lets the session go: its desks are told
// (_dunacp/session_mark), its own process stops, and the gateway no
// longer holds it. Its log stays, so /sessions lists it (with archived)
// and a session/load brings it back, which clears the archive: opening an
// archived session is unarchiving it. review true has the session reviewed
// in the background once it is archived (reviews.go): the answer does not
// wait for it.
//
//	→ _dunacp/session/unarchive {sessionId}  ← {unarchived: bool}
//	→ _dunacp/session/delete {sessionId}     ← {deleted: true}
//
// Delete is for the gateway's record only, and permanent: the session is
// ended as session/close ends it (its log goes), and its entries in
// titles.json, loops.json, archive.json and favorites.json go with it. The agent's own
// files (Claude Code's transcripts, dun's session files) are the agent's
// and stay.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	methodArchive   = "_dunacp/session/archive"
	methodUnarchive = "_dunacp/session/unarchive"
	methodDelete    = "_dunacp/session/delete"
	// noteMark is a session's marks for its desks: {sessionId, archived
	// (null when not), reviewOf ("" when not a review)}.
	noteMark = "_dunacp/session_mark"
)

// archiveReasons are the reasons a session is closed with, in the desk's order.
var archiveReasons = []string{"done", "abandoned", "superseded", "duplicate", "blocked"}

// archiveInfo is an archived session's mark, as /sessions and the desks
// see it.
type archiveInfo struct {
	Reason string    `json:"reason"`
	Note   string    `json:"note,omitempty"`
	At     time.Time `json:"at"`
	Review string    `json:"review,omitempty"` // the review session's id: a close before 2026-12-18, when a review was a session
}

// marksFile is <home>/archive.json.
type marksFile struct {
	Archived map[string]archiveInfo `json:"archived"` // "agent:sid" → its archive
	Reviews  map[string]string      `json:"reviews"`  // "agent:reviewSid" → the reviewed session's id
}

// markStore keeps archive.json, as titleStore keeps titles.json.
type markStore struct {
	home func() string
	mu   sync.Mutex
	f    *marksFile // loaded on first use
}

func (t *markStore) file() string {
	if t.home() == "" {
		return ""
	}
	return filepath.Join(t.home(), "archive.json")
}

func (t *markStore) loadLocked() {
	if t.f != nil {
		return
	}
	t.f = &marksFile{}
	if p := t.file(); p != "" {
		if b, err := os.ReadFile(p); err == nil {
			_ = json.Unmarshal(b, t.f)
		}
	}
	if t.f.Archived == nil {
		t.f.Archived = map[string]archiveInfo{}
	}
	if t.f.Reviews == nil {
		t.f.Reviews = map[string]string{}
	}
}

func (t *markStore) saveLocked() error {
	p := t.file()
	if p == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(t.f, "", "  ")
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

// archived is session (agent, sid)'s archive, nil when it has none.
func (t *markStore) archived(agent, sid string) *archiveInfo {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.loadLocked()
	if e, ok := t.f.Archived[agent+":"+sid]; ok {
		return &e
	}
	return nil
}

func (t *markStore) archive(agent, sid string, e archiveInfo) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.loadLocked()
	t.f.Archived[agent+":"+sid] = e
	return t.saveLocked()
}

// unarchive clears session (agent, sid)'s archive; false when it had none.
func (t *markStore) unarchive(agent, sid string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.loadLocked()
	k := agent + ":" + sid
	if _, ok := t.f.Archived[k]; !ok {
		return false
	}
	delete(t.f.Archived, k)
	_ = t.saveLocked()
	return true
}

// reviewOf is the id of the session that session (agent, sid) reviews, "" for none.
func (t *markStore) reviewOf(agent, sid string) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.loadLocked()
	return t.f.Reviews[agent+":"+sid]
}

func (t *markStore) setReview(agent, sid, of string) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.loadLocked()
	t.f.Reviews[agent+":"+sid] = of
	return t.saveLocked()
}

// forget drops everything kept of session (agent, sid) (a delete).
func (t *markStore) forget(agent, sid string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.loadLocked()
	k := agent + ":" + sid
	_, a := t.f.Archived[k]
	_, r := t.f.Reviews[k]
	if a || r {
		delete(t.f.Archived, k)
		delete(t.f.Reviews, k)
		_ = t.saveLocked()
	}
}

// markNote is session sid's marks as a note for its desks.
func markNote(sid string, archived *archiveInfo, reviewOf string) msg {
	return notification(noteMark, map[string]any{"sessionId": sid, "archived": archived, "reviewOf": reviewOf})
}

// markRows puts the archives and review marks on /sessions' rows (the
// gateway's own, dund's and the agents' listed ones alike).
func (s *Server) markRows(rows []loggedSession) {
	for i := range rows {
		r := &rows[i]
		r.Archived = s.marks.archived(r.Agent, r.SessionID)
		r.ReviewOf = s.marks.reviewOf(r.Agent, r.SessionID)
	}
}

// ---- the desk's requests

// sessionAct answers the archive, unarchive, delete, restart_engine,
// stop_engine, downstream and stop_all requests of desk c. It takes a.mu
// itself (it runs on its own goroutine). Each calls the function its gat
// op calls (apiops.go); c is used only to answer, and by delete to leave
// the caller out of its mark.
func (s *Server) sessionAct(a *Agent, c peer, m msg) {
	id, sid := m.get("id"), m.sessionID()
	if sid == "" {
		c.send(errorResponse(id, codeInvalidParams, "sessionId is required"))
		return
	}
	answer := func(v any, e *opErr) {
		if e != nil {
			c.send(errorResponse(id, codeInvalidParams, e.msg))
			return
		}
		c.send(response(id, v))
	}
	switch m.method() {
	case methodUnarchive:
		c.send(response(id, unarchived{s.marks.unarchive(a.Name, sid)}))
	case methodDelete:
		s.deleteSession(a, c, id, sid)
	case methodRestartEngine:
		answer(map[string]bool{"restarted": true}, s.restartEngine(a, sid, "restart")) // restartengine.go
	case methodStopEngine:
		answer(map[string]bool{"stopped": true}, s.restartEngine(a, sid, "stop"))
	case methodDownstream:
		c.send(response(id, s.sessionDownstream(a, sid))) // stopall.go
	case methodStopAllGw:
		c.send(response(id, s.stopAllSession(a, sid))) // stopall.go
	case methodArchive:
		var p archiveArgs
		_ = json.Unmarshal(m.get("params"), &p)
		answer(s.archiveDo(a, sid, p))
	}
}

// treeUnder is the sessions under dun session sid by SpawnedBy, every
// level, deepest first, from dund's list (listDund); none for another
// agent's session, or when the list cannot be read.
func (s *Server) treeUnder(ctx context.Context, a *Agent, sid string) []string {
	var out []string
	for _, r := range s.rowsUnder(ctx, a, sid) {
		out = append(out, r.ID)
	}
	return out
}

// rowsUnder is treeUnder's rows.
func (s *Server) rowsUnder(ctx context.Context, a *Agent, sid string) []dunSessionRow {
	if !s.isDunAgent(a) {
		return nil
	}
	l := s.listDund(ctx, a, treeListRows)
	kids := map[string][]dunSessionRow{}
	for _, r := range l.rows {
		if r.SpawnedBy != "" {
			kids[r.SpawnedBy] = append(kids[r.SpawnedBy], r)
		}
	}
	var out []dunSessionRow
	seen := map[string]bool{sid: true}
	var walk func(id string, depth int)
	walk = func(id string, depth int) {
		if depth >= 32 {
			return
		}
		for _, c := range kids[id] {
			if !seen[c.ID] {
				seen[c.ID] = true
				walk(c.ID, depth+1)
				out = append(out, c)
			}
		}
	}
	walk(sid, 0)
	return out
}

// treeListRows is how many of dund's rows a cascade reads.
const treeListRows = 1000

// unarchived is _dunacp/session/unarchive's answer.
type unarchived struct {
	Unarchived bool `json:"unarchived"`
}

// archiveArgs is _dunacp/session/archive's params beside sessionId.
type archiveArgs struct {
	Reason string `json:"reason"`
	Note   string `json:"note,omitempty"`
	Review bool   `json:"review,omitempty"`
	Title  string `json:"title,omitempty"`
	Cwd    string `json:"cwd,omitempty"`
}

// archiveDo archives session sid of a (archiveSession) and puts the
// host's model before it answers. It cascades (docs/sessions.md "The
// cascade"): a dun session's children by SpawnedBy, every level, are
// archived first, for the same reason and with no review; the desk's
// Close… listed them. Their engines are stopped first (dund's stop-tree,
// as Stop all's): an archive leaves no child running.
func (s *Server) archiveDo(a *Agent, sid string, p archiveArgs) (archiveAnswer, *opErr) {
	ctx := context.Background()
	kids := s.treeUnder(ctx, a, sid)
	if len(kids) > 0 {
		if _, err := s.stopTree(ctx, a, a.dundIDOf(sid)); err != nil {
			s.Logf("dun-acp: %s: archive of %s: its children's engines: %v", a.Name, sid, err)
		}
	}
	for _, c := range kids {
		if _, err := s.archiveSession(ctx, a, c, p.Reason, "closed with "+sid, false, "", ""); err != nil {
			return archiveAnswer{}, &opErr{http.StatusBadRequest, fmt.Sprintf("its child %s: %v", c, err)}
		}
	}
	ans, err := s.archiveSession(ctx, a, sid, p.Reason, p.Note, p.Review, p.Title, p.Cwd)
	if err != nil {
		return archiveAnswer{}, &opErr{http.StatusBadRequest, err.Error()}
	}
	s.modelPutNow() // in the host's model before the answer (model.go)
	return ans, nil
}

// archiveAnswer is _dunacp/session/archive's answer.
type archiveAnswer struct {
	Archived    archiveInfo `json:"archived"`
	ReviewError string      `json:"reviewError,omitempty"`
	// Reviewing: the reviews start in the background.
	Reviewing bool `json:"reviewing,omitempty"`
}

// archiveSession closes session sid of a with reason (and note): its loop
// stops, it is let go, its archive is kept; review has it reviewed in the
// background after. title and cwd are the desk's, for a session the gateway no
// longer holds or logs.
func (s *Server) archiveSession(ctx context.Context, a *Agent, sid, reason, note string, review bool, title, cwd string) (archiveAnswer, error) {
	reason = strings.ToLower(strings.TrimSpace(reason))
	if !slices.Contains(archiveReasons, reason) {
		return archiveAnswer{}, fmt.Errorf("reason %q: one of %s", reason, strings.Join(archiveReasons, ", "))
	}
	note = strings.Join(strings.Fields(note), " ")
	if len(note) > 500 {
		note = note[:500]
	}
	e := archiveInfo{Reason: reason, Note: note, At: time.Now().UTC()}
	s.loops.stopLoop(a.Name, sid) // loops.go: a firing would bring it back
	heldCwd, heldTitle := a.letGo(sid, &e)
	if heldCwd != "" {
		cwd = heldCwd
	}
	if heldTitle != "" {
		title = heldTitle
	}
	if cwd == "" || title == "" {
		lc, lt := s.loggedNames(a, sid)
		cwd = cmpOr(cwd, lc)
		title = cmpOr(title, lt)
	}
	ans := archiveAnswer{Archived: e}
	if review && cwd == "" {
		ans.ReviewError = "the gateway does not know the session's folder"
		review = false
	}
	if err := s.marks.archive(a.Name, sid, e); err != nil {
		return archiveAnswer{}, err
	}
	ans.Archived = e
	s.Logf("dun-acp: %s: archived session %s (%s)", a.Name, sid, reason)
	if review {
		// After the close: the reviews start on their own (reviews.go).
		s.reviews.start(a, sid, cmpOr(title, filepath.Base(cwd)), cwd)
		ans.Reviewing = true
	}
	return ans, nil
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// loggedNames is session sid's folder and title from its log and
// titles.json, "" when unknown.
func (s *Server) loggedNames(a *Agent, sid string) (cwd, title string) {
	if t, ok := s.titles.get(a.Name, sid); ok {
		title = t.Title
	}
	if a.logs.on() {
		if row, ok := scanLog(a.logs.path(sid)); ok {
			cwd = row.Cwd
			title = cmpOr(title, row.Title)
		}
	}
	return cwd, title
}

// letGo ends what the gateway runs of session sid and stops holding it,
// keeping its log: its desks are told it is archived (e), what waited on
// it fails, its own process stops (the shared one is told session/close,
// which an agent takes as a detach). Its folder and title, when held.
func (a *Agent) letGo(sid string, e *archiveInfo) (cwd, title string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	s := a.sessions[sid]
	if s == nil {
		return "", ""
	}
	cwd, title = s.cwd, s.title
	s.broadcast(markNote(sid, e, ""), nil)
	p := s.proc
	s.disk.close()
	s.disk = nil
	a.failPending(s, "the session was closed (archived)")
	delete(a.sessions, sid)
	if p == nil {
		return cwd, title
	}
	if p != a.proc {
		a.stopProc(p)
		return cwd, title
	}
	if agentCloses(a.initRes) {
		as := sid
		if s.agentID != "" {
			as = s.agentID
		}
		gid := a.gid()
		a.out[idKey(gid)] = &outReq{method: "session/close", sid: sid, proc: p, done: func(msg) {}}
		if a.send(p, notification("session/close", map[string]string{"sessionId": as}).withID(gid)) != nil {
			delete(a.out, idKey(gid))
		}
	}
	return cwd, title
}

// deleteSession deletes session sid of a from the gateway's records, for
// good: it ends as session/close ends it (its log goes), and its title,
// loop, archive and favorite go. The agent's own files stay.
func (s *Server) deleteSession(a *Agent, c peer, id json.RawMessage, sid string) {
	s.loops.stopLoop(a.Name, sid)
	s.titles.remove(a.Name, sid)
	s.marks.forget(a.Name, sid)
	s.reviews.props.forget(a.Name, sid) // its reviews' proposals
	s.dropFavorite(a.Name, sid)         // favorites.go: the ones this gateway keeps for its own host
	a.mu.Lock()
	if ss := a.sessions[sid]; ss != nil {
		ss.broadcast(notification(noteMark, map[string]any{"sessionId": sid, "deleted": true}), c)
	}
	a.closeWith(c, id, sid, map[string]any{"deleted": true}, true)
	a.mu.Unlock()
	if a.logs.on() {
		_ = os.Remove(strings.TrimSuffix(a.logs.path(sid), ".jsonl") + ".mcp.json") // its servers and rules (mcpconfig.go), as PruneLogs
	}
	s.Logf("dun-acp: %s: deleted session %s", a.Name, sid)
}

// markNoteOf is session (agent, sid)'s marks as a note, nil when it has
// none (a session/load's replay lacks them: Agent.replayExtras).
func (s *Server) markNoteOf(agent, sid string) msg {
	ar, of := s.marks.archived(agent, sid), s.marks.reviewOf(agent, sid)
	if ar == nil && of == "" {
		return msg{}
	}
	return markNote(sid, ar, of)
}
