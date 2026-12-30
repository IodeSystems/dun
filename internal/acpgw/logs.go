package acpgw

// Session logs on disk, and what the gateway rebuilds from them
// (docs/dun-acp.md "Session logs").

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// A session's log is capped, in memory and on disk; the oldest entries go
// first. Variables so tests can use small caps.
var (
	maxLogEntries = 50000
	maxLogBytes   = 64 << 20
	// maxTranscript bounds the earlier conversation given to a rebuilt
	// session's agent; the most recent part is kept.
	maxTranscript = 256 << 10
)

// The file may run a quarter over the window before it is rewritten
// without the oldest entries, so a full log is rewritten once per 16 MB
// (or 12,500 entries) of new traffic, not on every append.
func overWindow(entries int, bytes int64) bool {
	return entries > maxLogEntries+maxLogEntries/4 || bytes > int64(maxLogBytes+maxLogBytes/4)
}

// DefaultLogDays is how long a session's log is kept untouched before
// PruneLogs removes it.
const DefaultLogDays = 30

// logHeader is a log file's first line.
type logHeader struct {
	Version        int             `json:"dunacpLog"`
	SessionID      string          `json:"sessionId"`                // the desk's
	AgentSessionID string          `json:"agentSessionId,omitempty"` // the agent's, when a rebuild gave it another
	Cwd            string          `json:"cwd,omitempty"`
	Info           json.RawMessage `json:"info,omitempty"` // session/new's result less sessionId
	// Agent is the install the session started on (pin.go).
	Agent *agentPin `json:"agent,omitempty"`
	// Profile is the session's work-style profile (workstyle.go), fixed
	// when it started; "" vanilla.
	Profile string `json:"profile,omitempty"`
	// Outbox: the outbox was on for it (outboxtoggle.go), fixed when it
	// started; nil in a log from before the toggle (the default then).
	Outbox *bool `json:"outbox,omitempty"`
	// FirstSeq is the first entry's sequence number (window.go): entries are
	// numbered from it in line order, so a rewritten log's pages keep their
	// seqs. 0 in logs written before windows: they number from 1.
	FirstSeq int64 `json:"firstSeq,omitempty"`
	// SpawnedBy is the session that started this one, "<agent>:<session>"
	// as this gateway knows it: a subproject's session that another
	// session's dun_subproject started (projectsrun.go). "" for any other,
	// and in logs from before it: such a session is a root, as before. The
	// model reads it (model.go modelSource) to put the session under the
	// ask that started it (docs/notes/stream-children.md, phase a).
	SpawnedBy string `json:"spawnedBy,omitempty"`
}

// logStore is an agent's logs: <Home>/logs/<agent>/<session>.jsonl. Off
// when the gateway has no home.
type logStore struct {
	home  func() string
	agent string
	logf  func(string, ...any)
}

func (l *logStore) on() bool { return l != nil && l.home() != "" }

func (l *logStore) path(sid string) string {
	return filepath.Join(l.home(), "logs", l.agent, logFileName(sid))
}

// logFileName is a session id made safe for a file name: letters, digits,
// '_' and '-' as they are, any other byte as %XX (so two ids never share a
// name), and an id too long for a name as %h and its SHA-256.
func logFileName(sid string) string {
	var b strings.Builder
	for i := 0; i < len(sid); i++ {
		c := sid[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-' {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	n := b.String()
	if len(n) > 200 {
		sum := sha256.Sum256([]byte(sid))
		n = "%h" + hex.EncodeToString(sum[:])
	}
	return n + ".jsonl"
}

func (l *logStore) exists(sid string) bool {
	if !l.on() {
		return false
	}
	_, err := os.Stat(l.path(sid))
	return err == nil
}

func (l *logStore) remove(sid string) {
	if !l.on() {
		return
	}
	if err := os.Remove(l.path(sid)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		l.logf("dun-acp: %s: removing a session's log: %v", l.agent, err)
	}
}

// savedLog is a log read back: its header and the window's entries.
type savedLog struct {
	hdr     logHeader
	log     []msg
	sizes   []int
	seqs    []int64
	nextSeq int64 // the seq after the last entry, for a rebuild's session
	bytes   int
	// ends is each entry's end in the file (the byte after its newline).
	// w is the newest record seq the window's entries carry and wAt its
	// entry's index; wAt is -1 with none (recordseq.go).
	ends []int64
	w    uint64
	wAt  int
	// bgAtW is the background track as of W's entry, folded in the read
	// (keepSaved takes it); the replay applies on top.
	bgAtW bgTrack
}

// read reads sid's log, nil if there is none. A line that does not parse
// (the last one, cut short by a crash) is skipped.
func (l *logStore) read(sid string) (*savedLog, error) {
	if !l.on() {
		return nil, nil
	}
	// One read: the entries alias the file's bytes, no copy each. The file
	// is at most a quarter over the ring's caps (overWindow), so the bytes
	// the ring drops and the file still keeps in memory are that quarter.
	data, err := os.ReadFile(l.path(sid))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	first, rest := data, []byte(nil)
	if i := bytes.IndexByte(data, '\n'); i >= 0 {
		first, rest = data[:i+1], data[i+1:]
	}
	var out savedLog
	if json.Unmarshal(first, &out.hdr) != nil || out.hdr.Version != 1 || out.hdr.SessionID != sid {
		return nil, fmt.Errorf("%s: not a session log for %s", l.path(sid), sid)
	}
	s := &session{}
	s.nextSeq = out.hdr.FirstSeq // 0 in a pre-window log: remember starts at 1
	off := int64(len(first))
	var ends []int64
	var ws []uint64 // each entry's record seq, 0 for none
	var bg bgFold
	var bgAtW bgFold
	for len(rest) > 0 {
		line := rest
		if i := bytes.IndexByte(rest, '\n'); i >= 0 {
			line, rest = rest[:i+1], rest[i+1:]
		} else {
			rest = nil
		}
		off += int64(len(line))
		if m, perr := parseLogLine(line); perr == nil {
			s.remember(m)
			ends = append(ends, off)
			bg.add(m)
			w, _ := recordSeqOf(m)
			if w > 0 {
				bgAtW = bg.clone()
			}
			ws = append(ws, w)
		}
	}
	out.bgAtW = bgAtW.track(time.Now())
	out.log, out.sizes, out.seqs, out.bytes = s.log, s.logSizes, s.logSeqs, s.logBytes
	out.nextSeq = s.nextSeq
	// The window is the last len(log) entries read.
	out.ends, ws = ends[len(ends)-len(out.log):], ws[len(ws)-len(out.log):]
	out.wAt = -1
	for i := len(ws) - 1; i >= 0; i-- {
		if ws[i] > 0 {
			out.w, out.wAt = ws[i], i
			break
		}
	}
	return &out, nil
}

// logFile is a session's log open for appending.
type logFile struct {
	path    string
	f       *os.File
	w       *bufio.Writer
	entries int
	bytes   int64
	logf    func(string, ...any)
}

// newLogFile is f, at path, buffered for appending.
func newLogFile(path string, f *os.File, logf func(string, ...any)) *logFile {
	return &logFile{path: path, f: f, w: bufio.NewWriterSize(f, 64<<10), logf: logf}
}

// writeLog writes s's log afresh, header and window (a temporary file
// renamed over the old), and opens it for appending.
func writeLog(path string, s *session, logf func(string, ...any)) (*logFile, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return nil, err
	}
	lf := newLogFile(path, f, logf)
	firstSeq := s.nextSeq
	if len(s.logSeqs) > 0 {
		firstSeq = s.logSeqs[0]
	}
	hdr, _ := json.Marshal(logHeader{Version: 1, SessionID: s.id, AgentSessionID: s.agentID, Cwd: s.cwd, Info: s.info, Agent: s.pin, Profile: s.profile, Outbox: &s.outbox, FirstSeq: firstSeq, SpawnedBy: s.startedBy})
	_, _ = lf.w.Write(append(hdr, '\n'))
	for _, m := range s.log {
		b := m.bytes()
		_, _ = lf.w.Write(append(b, '\n'))
		lf.entries++
		lf.bytes += int64(len(b) + 1)
	}
	err = lf.w.Flush()
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		f.Close()
		os.Remove(tmp)
		return nil, err
	}
	return lf, nil
}

// add appends one entry. It is flushed at once, without fsync: the write
// lands in the page cache and the kernel writes it out, so a slow disk
// does not hold up the message path (only a page cache full of dirty pages
// would), and a gateway killed between messages loses nothing it was told.
func (lf *logFile) add(b []byte) error {
	_, _ = lf.w.Write(b)
	_ = lf.w.WriteByte('\n')
	if err := lf.w.Flush(); err != nil {
		return err
	}
	lf.entries++
	lf.bytes += int64(len(b) + 1)
	return nil
}

func (lf *logFile) close() {
	if lf != nil {
		_ = lf.w.Flush()
		_ = lf.f.Close()
	}
}

// startLog writes s's log afresh and keeps it open for s's next entries.
func (a *Agent) startLog(s *session) {
	if !a.logs.on() {
		return
	}
	s.disk.close()
	s.disk = nil
	path := a.logs.path(s.id)
	if s.startedBy == "" {
		// A log written afresh (a session/load's replay, a rewrite after a
		// restart) keeps who started the session: it is the log's only copy.
		if h, ok := readLogHeader(path); ok && h.SessionID == s.id {
			s.startedBy = h.SpawnedBy
		}
	}
	lf, err := writeLog(path, s, a.logf)
	if err != nil {
		a.logf("dun-acp: %s: session %s's log: %v", a.Name, s.id, err)
		return
	}
	s.disk = lf
}

// persist appends m to s's file, rewriting it without the oldest entries
// once it runs over the window. A failing disk stops the file, not the
// session.
func (s *session) persist(b []byte) {
	lf := s.disk
	if lf == nil {
		return
	}
	err := lf.add(b)
	if err == nil && overWindow(lf.entries, lf.bytes) {
		lf.close()
		var nf *logFile
		nf, err = writeLog(lf.path, s, lf.logf)
		s.disk = nf
		if err != nil {
			lf.logf("dun-acp: session %s's log: %v; it is no longer kept on disk", s.id, err)
		}
		return
	}
	if err != nil {
		lf.logf("dun-acp: session %s's log: %v; it is no longer kept on disk", s.id, err)
		lf.close()
		s.disk = nil
	}
}

// PruneLogs removes session logs untouched for s.LogDays days (0 keeps
// them), and temporary files a crash left. serve runs it at startup.
func (s *Server) PruneLogs() {
	if s.Home == "" || s.LogDays <= 0 {
		return
	}
	cut := time.Now().Add(-time.Duration(s.LogDays) * 24 * time.Hour)
	root := filepath.Join(s.Home, "logs")
	agents, _ := os.ReadDir(root)
	for _, ad := range agents {
		if !ad.IsDir() {
			continue
		}
		dir := filepath.Join(root, ad.Name())
		ents, _ := os.ReadDir(dir)
		for _, e := range ents {
			fi, err := e.Info()
			if err != nil || !fi.Mode().IsRegular() {
				continue
			}
			if strings.HasSuffix(e.Name(), ".tmp") || strings.HasSuffix(e.Name(), ".jsonl") && fi.ModTime().Before(cut) {
				if err := os.Remove(filepath.Join(dir, e.Name())); err != nil {
					s.Logf("dun-acp: pruning logs: %v", err)
				}
				if base, ok := strings.CutSuffix(e.Name(), ".jsonl"); ok {
					_ = os.Remove(filepath.Join(dir, base+".mcp.json")) // its servers and rules (mcpconfig.go)
				}
			}
		}
	}
}

// transcript is a plain account of a log for an agent that has not seen
// it: the person's and the agent's messages and the tool calls with their
// outcomes; not thoughts, plans or tool output. The most recent
// maxTranscript of it, framed as the earlier conversation.
func transcript(log []msg) string {
	body := transcriptBody(log)
	if body == "" {
		return ""
	}
	if len(body) > maxTranscript {
		body = body[len(body)-maxTranscript:]
		if i := strings.Index(body, "\n\n"); i >= 0 {
			body = body[i+2:]
		}
		body = "(The start of the conversation is left out.)\n\n" + body
	}
	return "[The earlier conversation in this session, from the dun-acp gateway's log. " +
		"The agent behind this session was restarted and has not seen it; it is given here once, as context, " +
		"not as a request. Thoughts and tool output are left out.]\n\n" +
		body + "\n\n[End of the earlier conversation. The person's new message follows.]"
}

// transcriptBody is transcript's account, whole and unframed: "User: ",
// "Agent: " and "Tool call: " entries, a blank line between them (the
// session review's transcript file, review.go).
func transcriptBody(log []msg) string {
	type entry struct {
		who  string
		text strings.Builder
	}
	var es []*entry
	tools := map[string]*entry{}
	toolLine := func(e *entry, title, status string) {
		e.text.Reset()
		e.text.WriteString(title)
		if status != "" {
			e.text.WriteString(" (" + status + ")")
		}
	}
	type toolState struct{ title, status string }
	states := map[string]*toolState{}
	open := false // the last entry takes more chunks of its kind
	for _, m := range log {
		switch m.method() {
		case notePromptDone:
			open = false
			continue
		case "session/update":
		default:
			continue
		}
		var p struct {
			Update struct {
				Kind       string          `json:"sessionUpdate"`
				Content    json.RawMessage `json:"content"` // a block, or a tool call's list
				ToolCallID string          `json:"toolCallId"`
				Title      string          `json:"title"`
				Status     string          `json:"status"`
			} `json:"update"`
		}
		if json.Unmarshal(m.get("params"), &p) != nil {
			continue
		}
		u := p.Update
		switch u.Kind {
		case "user_message_chunk", "agent_message_chunk":
			who := "User"
			if u.Kind == "agent_message_chunk" {
				who = "Agent"
			}
			var block struct {
				Type string `json:"type"`
				Text string `json:"text"`
				URI  string `json:"uri"`
			}
			_ = json.Unmarshal(u.Content, &block)
			text := block.Text
			switch block.Type {
			case "text", "":
			case "resource_link":
				text = "[file: " + block.URI + "]"
			case "resource":
				text = "[a file's contents]"
			default:
				text = "[" + block.Type + "]"
			}
			if !open || len(es) == 0 || es[len(es)-1].who != who {
				es = append(es, &entry{who: who})
			}
			es[len(es)-1].text.WriteString(text)
			open = true
		case "tool_call", "tool_call_update":
			st := states[u.ToolCallID]
			if st == nil {
				st = &toolState{}
				states[u.ToolCallID] = st
				e := &entry{who: "Tool call"}
				es = append(es, e)
				tools[u.ToolCallID] = e
				open = false
			}
			if u.Title != "" {
				st.title = u.Title
			}
			if u.Status != "" {
				st.status = u.Status
			}
			toolLine(tools[u.ToolCallID], st.title, st.status)
		}
	}
	var b strings.Builder
	for _, e := range es {
		t := strings.TrimSpace(e.text.String())
		if t == "" {
			continue
		}
		b.WriteString(e.who + ": " + t + "\n\n")
	}
	return strings.TrimSpace(b.String())
}

// transcriptBlock is the transcript as a prompt content block: an
// embedded resource when the agent takes them, else text.
func transcriptBlock(t, sid string, initRes json.RawMessage) json.RawMessage {
	var r struct {
		Caps struct {
			Prompt struct {
				Embedded bool `json:"embeddedContext"`
			} `json:"promptCapabilities"`
		} `json:"agentCapabilities"`
	}
	_ = json.Unmarshal(initRes, &r)
	var b []byte
	if r.Caps.Prompt.Embedded {
		b, _ = json.Marshal(map[string]any{"type": "resource", "resource": map[string]any{
			"uri": "dun-acp:transcript/" + strings.TrimSuffix(logFileName(sid), ".jsonl"), "mimeType": "text/plain", "text": t}})
	} else {
		b, _ = json.Marshal(map[string]any{"type": "text", "text": t})
	}
	return b
}
