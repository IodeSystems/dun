package acpgw

// ACP's fs/read_text_file and fs/write_text_file, which the gateway offers
// agents and answers itself, within the session's working directory: a
// read gets a desk's unsaved buffer when one has the file open with
// changes, else the disk; a write goes to the disk and to every desk with
// the file open. Agents ask the person before writing (dun does) as they
// would in any editor; the gateway adds no question of its own.

import (
	"encoding/json"
	"errors"
	"io/fs"
	"strings"
)

// codeNotFound is ACP's resource_not_found.
const codeNotFound = -32002

// paramCwd is a request's params.cwd (session/new, session/load).
func paramCwd(m msg) string {
	var p struct {
		Cwd string `json:"cwd"`
	}
	_ = json.Unmarshal(m.get("params"), &p)
	return p.Cwd
}

// roots is the working directories of the agent's sessions.
func (a *Agent) roots() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []string
	for _, s := range a.sessions {
		if s.cwd != "" {
			out = append(out, s.cwd)
		}
	}
	return out
}

// fsRequest takes an agent's fs/* request, answering it off the lock; it
// reports false for any other request. a.mu is held.
//
// This is the one place an agent's fs/* is answered, and today always by
// this gateway's own files (a.files), since a session's workspace host is
// its agent's. When a session can move to an agent on another host while
// its workspace stays put, the session (a.sessions[sid]) names its
// workspace host and this hands the request to that host instead: the
// relay to its /fs/ (hosts.go), which then answers with its desks'
// buffers. docs/dun-acp.md "Many hosts as built".
func (a *Agent) fsRequest(proc *process, m msg) bool {
	method := m.method()
	if method != "fs/read_text_file" && method != "fs/write_text_file" {
		return false
	}
	p, id, sid := proc, m.get("id"), m.sessionID()
	cwd := ""
	if s := a.sessions[sid]; s != nil {
		cwd = s.cwd
	}
	own := a.ownDir(sid) // its session directory: plan.md (sessdir.go)
	answer := func(res msg) {
		if p != nil {
			p.q.put(res.bytes())
		}
	}
	if a.files == nil {
		answer(errorResponse(id, -32601, method+": this gateway offers no files"))
		return true
	}
	go func() {
		if cwd == "" {
			answer(errorResponse(id, codeInvalidParams, method+": the gateway does not know session "+sid+"'s working directory"))
			return
		}
		var res msg
		if method == "fs/read_text_file" {
			res = a.fsRead(id, []string{cwd, own}, m.get("params"))
		} else {
			res = a.fsWrite(id, sid, []string{cwd, own}, m.get("params"))
		}
		answer(res)
	}()
	return true
}

func fsErr(id json.RawMessage, err error) msg {
	code := codeInternal
	switch {
	case errors.Is(err, fs.ErrNotExist):
		code = codeNotFound
	case errors.Is(err, errOutside):
		code = codeInvalidParams
	}
	return errorResponse(id, code, err.Error())
}

func (a *Agent) fsRead(id json.RawMessage, roots []string, params json.RawMessage) msg {
	var p struct {
		Path  string `json:"path"`
		Line  *int   `json:"line"`
		Limit *int   `json:"limit"`
	}
	if err := json.Unmarshal(params, &p); err != nil || p.Path == "" {
		return errorResponse(id, codeInvalidParams, "fs/read_text_file: {sessionId, path, line?, limit?}")
	}
	real, err := confine(p.Path, roots)
	if err != nil {
		return fsErr(id, err)
	}
	content, ok := a.files.buffer(real)
	if !ok {
		if content, _, err = readText(real); err != nil {
			return fsErr(id, err)
		}
	}
	return response(id, map[string]string{"content": sliceLines(content, p.Line, p.Limit)})
}

// sliceLines is limit lines of content from line (1-based); nil is all.
func sliceLines(content string, line, limit *int) string {
	if line == nil && limit == nil {
		return content
	}
	lines := strings.SplitAfter(content, "\n")
	if n := len(lines); n > 0 && lines[n-1] == "" {
		lines = lines[:n-1]
	}
	start := 0
	if line != nil && *line > 1 {
		start = *line - 1
	}
	if start >= len(lines) {
		return ""
	}
	end := len(lines)
	if limit != nil && *limit >= 0 && start+*limit < end {
		end = start + *limit
	}
	return strings.Join(lines[start:end], "")
}

func (a *Agent) fsWrite(id json.RawMessage, sid string, roots []string, params json.RawMessage) msg {
	var p struct {
		Path    string  `json:"path"`
		Content *string `json:"content"`
	}
	if err := json.Unmarshal(params, &p); err != nil || p.Path == "" || p.Content == nil {
		return errorResponse(id, codeInvalidParams, "fs/write_text_file: {sessionId, path, content}")
	}
	real, err := confine(p.Path, roots)
	if err != nil {
		return fsErr(id, err)
	}
	h := a.files
	h.writeMu.Lock()
	defer h.writeMu.Unlock()
	h.expect(real, version([]byte(*p.Content)))
	v, err := writeText(real, *p.Content)
	if err != nil {
		return fsErr(id, err)
	}
	h.changed(real, *p.Content, v, changeBy{By: "agent", SessionID: sid, Agent: a.Name})
	return response(id, nil)
}
