package acpgw

// The sessions this host has logs of, for the desk's session list and its
// recent locations (docs/dun-acp.md "Closing a session's window"), and the
// folders a new session may start in (/fs/dirs).

import (
	"bufio"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// maxListed bounds /sessions' answer; maxScan, how much of each log is
// read for its first prompt and its title.
var (
	maxListed = 200
	maxScan   = int64(256 << 10)
)

// loggedSession is one row of /sessions.
type loggedSession struct {
	Agent     string    `json:"agent"`
	SessionID string    `json:"sessionId"`
	Cwd       string    `json:"cwd"`
	Title     string    `json:"title,omitempty"`  // the agent's session_info_update, if any in the scanned part; dun_rename's (titles.json)
	Loop      *loopInfo `json:"loop,omitempty"`   // its dun_loop, if any (loops.go)
	Prompt    string    `json:"prompt,omitempty"` // the first prompt's start
	Updated   time.Time `json:"updated"`          // the log's last write
	Size      int64     `json:"size"`
	Live      bool      `json:"live"` // the gateway holds the session now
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
	// An agent's own sessions (listed.go): Listed marks one its session/list
	// gave; InUse, one that looks open in another client (Claude Code's
	// registry holds it, or it changed within two minutes): the desk offers
	// a fork rather than resuming it.
	Listed bool `json:"listed,omitempty"`
	InUse  bool `json:"inUse,omitempty"`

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
	writeJSON(w, http.StatusOK, map[string]any{"removed": n})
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
	row.SessionID, row.Cwd, row.AgentSessionID = h.SessionID, h.Cwd, h.AgentSessionID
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

// fsDirs serves GET /fs/dirs?path=DIR: DIR's folders, for picking where a
// new session starts. It is confined to the gateway user's home and the
// session roots, and names folders only: no file names, no contents (a
// session started there can read them, as the agent can).
func (s *Server) fsDirs(w http.ResponseWriter, p string) {
	allowed := s.roots()
	if home, err := os.UserHomeDir(); err == nil {
		allowed = append(allowed, home)
	}
	real, err := confine(p, allowed)
	if err != nil {
		fileError(w, err)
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
