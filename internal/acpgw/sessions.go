package acpgw

// The sessions this host has logs of, for the desk's session list and its
// recent locations (docs/dun-acp.md "Closing a session's window"), and the
// folders a new session may start in (/fs/dirs: listed, or made).

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/iodesystems/dun/proto"
)

// maxListed bounds /sessions' answer; maxScan, how much of each log is
// read for its first prompt and its title; maxTail, how much of its end
// is read for its last message.
var (
	maxListed = 200
	maxScan   = int64(256 << 10)
	maxTail   = int64(64 << 10)
)

// loggedSession is one row of /sessions.
type loggedSession struct {
	Agent     string    `json:"agent"`
	SessionID string    `json:"sessionId"`
	Cwd       string    `json:"cwd"`
	Title     string    `json:"title,omitempty"` // the agent's session_info_update, if any in the scanned part; dun_rename's (titles.json)
	Loop      *loopInfo `json:"loop,omitempty"`  // its dun_loop, if any (loops.go)
	// Archived is its close's reason, note and time (archive.go); ReviewOf,
	// for a session review, the id of the session it reviews (review.go).
	Archived *archiveInfo `json:"archived,omitempty"`
	ReviewOf string       `json:"reviewOf,omitempty"`
	Prompt   string       `json:"prompt,omitempty"` // the first prompt's start
	// Last is the start of the session's last message, from the log's end
	// (lastMessage), and LastWho whose: "agent" (its reply) or "user" (a
	// prompt with no reply yet). The side bar and the switcher show it
	// under the session's name. Its time is Updated: a log's entries carry
	// none, and its last write is the last message's or later.
	Last    string    `json:"last,omitempty"`
	LastWho string    `json:"lastWho,omitempty"`
	Updated time.Time `json:"updated"` // the log's last write
	Size    int64     `json:"size"`
	Live    bool      `json:"live"` // the gateway holds the session now
	// AgentSessionID is the agent's id when a rebuild gave it another (the
	// log header's): a dun session's dund id, for the dedupe with dund's.
	AgentSessionID string `json:"agentSessionId,omitempty"`
	// dund's sessions (dundsessions.go): Dund marks one the gateway does
	// not hold; Source is who started it ("IntelliJ IDEA", "terminal",
	// "web", "dun-acp", "dun" when unknown); Status is live (an engine
	// runs and a client follows it), idle (an engine, no client) or saved;
	// State is the engine's (busy, asking, idle). Clients are those
	// attached now, on a gateway row too.
	Dund    bool     `json:"dund,omitempty"`
	Source  string   `json:"source,omitempty"`
	Status  string   `json:"status,omitempty"`
	State   string   `json:"state,omitempty"`
	Clients []string `json:"clients,omitempty"`
	// Parent is a sub-agent's hosting session, by dund's id (its own id is
	// <parent>.<n>): the desk nests its row under its parent's.
	Parent string `json:"parent,omitempty"`
	// SpawnedBy is a plan owner's spawner, by dund's id ("you": the
	// person; proto.SessionSummary.SpawnedBy): the Asks view puts the
	// owner under the ask that spawned it (docs/asks.md "The agent chain").
	SpawnedBy string `json:"spawnedBy,omitempty"`
	// StartedBy is who started it as the gateway recorded it (its log
	// header's spawnedBy: "<agent>:<session>"), apart from dund's SpawnedBy,
	// which means a plan owner (docs/notes/stream-children.md).
	StartedBy string `json:"startedBy,omitempty"`
	// An agent's own sessions (listed.go): Listed marks one its session/list
	// gave; InUse, one that looks open in another client (Claude Code's
	// registry holds it, or it changed within two minutes): the desk offers
	// a fork rather than resuming it.
	Listed bool `json:"listed,omitempty"`
	InUse  bool `json:"inUse,omitempty"`
	// The side bar's (sidebar.go; docs/dun-acp.md "The side bar's data"):
	// the spend so far, the last tool call's title_for_user (else its
	// title) on one line, where it stands, and its next scheduled firing.
	// Activity is not State: State is dund's engine's (busy, asking, idle).
	Cost     *proto.ChatCost `json:"cost,omitempty"`
	Line     string          `json:"line,omitempty"`
	Activity string          `json:"activity,omitempty"`
	Next     *proto.Firing   `json:"next,omitempty"`

	// empty: the log holds no message (no prompt, no replayed one) and is
	// small enough to have been read whole; with no session behind it,
	// it is not listed (closeempty.go), only counted.
	empty bool
	path  string
}

// serveSessions serves GET /sessions: the sessions with a log on this
// host, live or not, newest first, at most maxListed.
func (s *Server) serveSessions(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.gate(w, r); !ok {
		return
	}
	rows, empty := s.loggedSessions()
	n := dundListN
	if v, err := strconv.Atoi(r.URL.Query().Get("dund")); err == nil {
		n = max(0, min(v, dundListMax))
	}
	ans := map[string]any{"host": s.Name}
	if n > 0 {
		if more, info := s.dundRows(r.Context(), n, rows); info != nil {
			rows = append(rows, more...)
			sort.SliceStable(rows, func(i, j int) bool { return rows[i].Updated.After(rows[j].Updated) })
			ans["dund"] = info
		}
	}
	na := dundListN
	if v, err := strconv.Atoi(r.URL.Query().Get("agents")); err == nil {
		na = max(0, min(v, dundListMax))
	}
	if na > 0 {
		if more, infos := s.listedRows(r.Context(), na, rows); len(infos) > 0 {
			rows = append(rows, more...)
			sort.SliceStable(rows, func(i, j int) bool { return rows[i].Updated.After(rows[j].Updated) })
			ans["listed"] = infos
		}
	}
	s.markRows(rows)                             // archive.go
	ans["loops"] = s.sideRows(r.Context(), rows) // sidebar.go
	ans["sessions"] = rows
	ans["empty"] = len(empty) // the desk's "Clean up N empty sessions" (/sessions/cleanup)
	writeJSON(w, http.StatusOK, ans)
}

// serveSessionsCleanup serves POST /sessions/cleanup: it removes the logs
// /sessions leaves out as empty (no message, no session the gateway holds)
// and answers {removed: N}. An agent's own files are its own: dun prunes
// its empty transcripts itself (harness.PruneSessions).
func (s *Server) serveSessionsCleanup(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.gate(w, r); !ok {
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "POST", http.StatusMethodNotAllowed)
		return
	}
	writeJSON(w, http.StatusOK, removed{s.cleanupSessions()})
}

// removed is how many empty sessions' logs went.
type removed struct {
	Removed int `json:"removed"`
}

// cleanupSessions removes the logs of the empty sessions the gateway
// does not hold: POST /sessions/cleanup and the mutation cleanupSessions.
func (s *Server) cleanupSessions() int {
	_, empty := s.loggedSessions()
	n := 0
	for _, row := range empty {
		a := s.agent(row.Agent)
		if a == nil {
			continue
		}
		a.mu.Lock()
		held := a.sessions[row.SessionID] != nil
		if !held {
			if os.Remove(row.path) == nil {
				n++
			}
			if base, ok := strings.CutSuffix(row.path, ".jsonl"); ok {
				_ = os.Remove(base + ".mcp.json") // its servers and rules (mcpconfig.go), as PruneLogs
			}
		}
		a.mu.Unlock()
	}
	s.Logf("dun-acp: removed %d empty sessions' logs", n)
	return n
}

// serveSessionsRename is the person's rename of a session: POST
// {agent, sessionId, title}; an empty title is refused.
func (s *Server) serveSessionsRename(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.gate(w, r); !ok {
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "POST", http.StatusMethodNotAllowed)
		return
	}
	var b renameArgs
	if json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&b) != nil {
		b.SessionID = ""
	}
	t, e := s.renameSession(b)
	if e != nil {
		e.write(w)
		return
	}
	writeJSON(w, http.StatusOK, renamed{t})
}

// renameArgs is POST /sessions/rename's body and the mutation
// renameSession's.
type renameArgs struct {
	Agent     string `json:"agent"`
	SessionID string `json:"sessionId"`
	Title     string `json:"title"`
}

// renamed is the title the session has now.
type renamed struct {
	Title string `json:"title"`
}

// renameSession is the person's rename of a session, put in the host's
// model before it answers.
func (s *Server) renameSession(b renameArgs) (string, *opErr) {
	if b.SessionID == "" {
		return "", &opErr{http.StatusBadRequest, "{agent, sessionId, title}"}
	}
	t := titleOfArg(b.Title)
	if t == "" {
		return "", &opErr{http.StatusBadRequest, "a title"}
	}
	a := s.agent(b.Agent)
	if a == nil {
		return "", &opErr{http.StatusNotFound, "no agent " + b.Agent}
	}
	if err := a.renameByPerson(b.SessionID, t); err != nil {
		return "", &opErr{http.StatusInternalServerError, err.Error()}
	}
	s.modelPutNow() // in the host's model before the answer (model.go)
	return t, nil
}

// loggedSessions is the logs /sessions lists, and those it leaves out as
// empty.
func (s *Server) loggedSessions() (out, empty []loggedSession) {
	out = []loggedSession{}
	if s.Home == "" {
		return out, nil
	}
	type file struct {
		agent, path string
		fi          fs.FileInfo
	}
	var files []file
	for _, a := range s.agentList() {
		n := a.Name
		dir := filepath.Join(s.Home, "logs", n)
		ents, _ := os.ReadDir(dir)
		for _, e := range ents {
			if !strings.HasSuffix(e.Name(), ".jsonl") {
				continue
			}
			if fi, err := e.Info(); err == nil && fi.Mode().IsRegular() {
				files = append(files, file{n, filepath.Join(dir, e.Name()), fi})
			}
		}
	}
	sort.Slice(files, func(i, j int) bool { return files[i].fi.ModTime().After(files[j].fi.ModTime()) })
	for _, f := range files {
		if len(out) >= maxListed {
			break
		}
		row, ok := scanLog(f.path)
		if !ok {
			continue
		}
		row.Agent, row.Updated, row.Size, row.path = f.agent, f.fi.ModTime(), f.fi.Size(), f.path
		if !row.empty {
			row.Last, row.LastWho = lastMessage(f.path, f.fi.Size())
		}
		a := s.agent(f.agent)
		a.mu.Lock()
		row.Live = a.sessions[row.SessionID] != nil
		a.mu.Unlock()
		if t, ok := s.titles.get(f.agent, row.SessionID); ok {
			row.Title = t.Title // dun_rename's, or a later one of the agent's (names.go)
		}
		row.Loop = s.loops.info(f.agent, row.SessionID) // loops.go
		if row.empty && f.fi.Size() <= maxScan && !row.Live {
			empty = append(empty, row)
			continue
		}
		out = append(out, row)
	}
	return out, empty
}

// scanLog reads a log's header and, from its first maxScan bytes, the
// first prompt and the latest title.
func scanLog(path string) (loggedSession, bool) {
	var row loggedSession
	f, err := os.Open(path)
	if err != nil {
		return row, false
	}
	defer f.Close()
	br := bufio.NewReaderSize(io.LimitReader(f, maxScan), 64<<10)
	first, err := br.ReadBytes('\n')
	var h logHeader
	if json.Unmarshal(first, &h) != nil || h.Version != 1 || h.SessionID == "" {
		return row, false
	}
	row.SessionID, row.Cwd, row.AgentSessionID, row.StartedBy = h.SessionID, h.Cwd, h.AgentSessionID, h.SpawnedBy
	var prompt strings.Builder
	inPrompt := true // the first prompt is its chunks until another kind of entry
	row.empty = true // until a message turns up
	for err == nil {
		var line []byte
		line, err = br.ReadBytes('\n')
		var m struct {
			Method string `json:"method"`
			Params struct {
				Update struct {
					Kind    string `json:"sessionUpdate"`
					Title   *string
					Content struct {
						Type string `json:"type"`
						Text string `json:"text"`
					} `json:"content"`
				} `json:"update"`
			} `json:"params"`
		}
		if json.Unmarshal(line, &m) != nil || m.Method == "" {
			continue
		}
		u := m.Params.Update
		if u.Kind == "user_message_chunk" || m.Method == "session/prompt" || m.Method == methodSteering {
			row.empty = false
		}
		switch {
		case u.Kind == "user_message_chunk" && inPrompt:
			if u.Content.Type == "text" && prompt.Len() < 400 {
				prompt.WriteString(u.Content.Text)
			}
		case u.Kind == "session_info_update" && u.Title != nil:
			row.Title = *u.Title
		default:
			if prompt.Len() > 0 {
				inPrompt = false
			}
		}
	}
	row.Prompt = strings.Join(strings.Fields(prompt.String()), " ")
	if len(row.Prompt) > 200 {
		row.Prompt = row.Prompt[:200]
		for !utf8.ValidString(row.Prompt) {
			row.Prompt = row.Prompt[:len(row.Prompt)-1]
		}
		row.Prompt += "…"
	}
	return row, true
}

// lastMessage is the start of a log's last message (at most 200 bytes,
// on one line) and whose it is, "agent" or "user", from the log's last
// maxTail bytes only: a list of two hundred sessions does not read two
// hundred transcripts. A message is a run of chunks of one kind; a tool
// call or a turn's end closes it, so an agent's reply is its text after
// its last tool call. A message that starts before the tail is cut at it.
// Only what the person or the agent said counts: a block the gateway
// marked as its own (gatewayBlock: instructions, another session's
// message, any dunacp/ mark but a steered message's) is skipped.
func lastMessage(path string, size int64) (text, who string) {
	f, err := os.Open(path)
	if err != nil {
		return "", ""
	}
	defer f.Close()
	off := max(0, size-maxTail)
	buf := make([]byte, size-off)
	n, _ := f.ReadAt(buf, off)
	buf = buf[:n]
	if off > 0 {
		if i := bytes.IndexByte(buf, '\n'); i >= 0 {
			buf = buf[i+1:] // a cut line
		} else {
			return "", ""
		}
	}
	var cur strings.Builder
	open := false // the last message takes more chunks of its kind
	for _, line := range bytes.Split(buf, []byte{'\n'}) {
		if !bytes.Contains(line, []byte(`"session/update"`)) && !bytes.Contains(line, []byte(notePromptDone)) {
			continue // the header, a request, a response: skipped unparsed
		}
		var m struct {
			Method string `json:"method"`
			Params struct {
				Update struct {
					Kind    string                     `json:"sessionUpdate"`
					Meta    map[string]json.RawMessage `json:"_meta"`
					Content struct {
						Type string                     `json:"type"`
						Text string                     `json:"text"`
						Meta map[string]json.RawMessage `json:"_meta"`
					} `json:"content"`
				} `json:"update"`
			} `json:"params"`
		}
		if json.Unmarshal(line, &m) != nil {
			continue
		}
		u := m.Params.Update
		if gatewayBlock(u.Meta) || gatewayBlock(u.Content.Meta) || strings.HasPrefix(u.Content.Text, instrHeader) {
			continue
		}
		if m.Method == notePromptDone {
			open = false
			continue
		}
		var k string
		switch m.Params.Update.Kind {
		case "agent_message_chunk":
			k = "agent"
		case "user_message_chunk":
			k = "user"
		case "tool_call":
			open = false
			continue
		default:
			continue
		}
		if !open || k != who {
			cur.Reset()
			who, open = k, true
		}
		if m.Params.Update.Content.Type == "text" && cur.Len() < 400 {
			cur.WriteString(m.Params.Update.Content.Text)
		}
	}
	text = oneLine(cur.String(), 200)
	if text == "" {
		who = ""
	}
	return text, who
}

// instrHeader starts the session's instructions as a prompt block (procenv.go instrBlock).
const instrHeader = "[Instructions for this session"

// gatewayBlock is whether a chunk's _meta marks it as the gateway's own
// (a dunacp/ key) rather than the person's: a steered message is theirs.
func gatewayBlock(meta map[string]json.RawMessage) bool {
	for k := range meta {
		if strings.HasPrefix(k, "dunacp/") && k != metaSteered {
			return true
		}
	}
	return false
}

// startRoots is where a new session's folder may be listed (/fs/dirs) or
// made (POST /fs/dirs): the gateway user's home and the session roots.
func (s *Server) startRoots() []string {
	allowed := s.roots()
	if home, err := os.UserHomeDir(); err == nil {
		allowed = append(allowed, home)
	}
	return allowed
}

// errNotFolder is a file where a folder was asked for.
var errNotFolder = errors.New("is a file, not a folder")

// fsDirs serves GET /fs/dirs?path=DIR: DIR's folders, for picking where a
// new session starts. It is confined to startRoots, and names folders
// only: no file names, no contents (a session started there can read
// them, as the agent can). DIR missing is a 404; DIR a file, a 409 "DIR
// is a file, not a folder." (the desk asks before starting there).
func (s *Server) fsDirs(w http.ResponseWriter, p string) {
	real, err := confine(p, s.startRoots())
	if err != nil {
		fileError(w, err)
		return
	}
	if fi, err := os.Stat(real); err == nil && !fi.IsDir() {
		http.Error(w, p+" "+errNotFolder.Error()+".", http.StatusConflict)
		return
	}
	ents, err := os.ReadDir(real)
	if err != nil {
		fileError(w, err)
		return
	}
	out := make([]dirEntry, 0, len(ents))
	files := 0
	for _, e := range ents {
		isDir := e.IsDir()
		if e.Type()&fs.ModeSymlink != 0 {
			if fi, err := os.Stat(filepath.Join(real, e.Name())); err == nil {
				isDir = fi.IsDir()
			}
		}
		if !isDir {
			files++
			continue
		}
		out = append(out, dirEntry{Name: e.Name(), Dir: true, Link: e.Type()&fs.ModeSymlink != 0})
	}
	writeJSON(w, 200, map[string]any{"path": p, "entries": out, "files": files})
}

// fsMkdir serves POST /fs/dirs?path=DIR: makes DIR and its missing parents
// (mkdir -p, 0755), for a new session in a folder that does not exist yet.
// Only under startRoots, where the picker lists: elsewhere a 403 in plain
// words. A file at DIR or on the way is a 409 "X is a file, not a
// folder."; DIR there already is a 200 with made false.
func (s *Server) fsMkdir(w http.ResponseWriter, p string) {
	real, err := confine(p, s.startRoots())
	if errors.Is(err, errOutside) {
		http.Error(w, "dun-acp makes folders only in your home or an open session's folder; "+p+" is outside them.", http.StatusForbidden)
		return
	}
	if err != nil {
		fileError(w, err)
		return
	}
	// The deepest part of the path there now: a folder, or the file in the way.
	for cur := real; ; cur = filepath.Dir(cur) {
		fi, err := os.Stat(cur)
		if err == nil {
			if !fi.IsDir() {
				name := cur
				if cur == real {
					name = p
				}
				http.Error(w, name+" "+errNotFolder.Error()+".", http.StatusConflict)
				return
			}
			if cur == real {
				writeJSON(w, 200, map[string]any{"path": p, "made": false})
				return
			}
			break
		}
		if !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR) || filepath.Dir(cur) == cur {
			fileError(w, err)
			return
		}
	}
	if err := os.MkdirAll(real, 0o755); err != nil {
		fileError(w, err)
		return
	}
	s.Logf("dun-acp: made the folder %s for a new session", real)
	writeJSON(w, 200, map[string]any{"path": p, "made": true})
}
