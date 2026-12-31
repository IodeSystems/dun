package acpgw

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// A session/new's work-style profile, for an agent that is not dun: its
// section is first in the session's instructions (here by the prompt
// route) and in the built-in server's, and the session keeps it (its log's
// header). Vanilla adds nothing; a name that is no profile is refused.
func TestWorkStyleProfile_AnyAgent(t *testing.T) {
	t.Parallel()
	s, hs := tasksServer(t, 3)
	d := dial(t, hs)
	d.init()
	newIn := func(profile string) (string, json.RawMessage) {
		p := map[string]any{"cwd": t.TempDir(), "mcpServers": []any{}}
		if profile != "" {
			p["_meta"] = map[string]any{"dun": map[string]any{"profile": profile}}
		}
		g, _ := d.until("session/new answer", isResponse(d.request("session/new", p)))
		var r struct {
			SessionID string `json:"sessionId"`
		}
		_ = json.Unmarshal(g.Result, &r)
		return r.SessionID, g.Error
	}
	const section = "Work style: task-driver"
	sysInstr := func(sid string) string {
		url, auth := sysServer(t, d, sid)
		_, body, _ := mcpCall(url, auth, "initialize", map[string]any{"protocolVersion": "2025-06-18"})
		return string(body)
	}

	sid, _ := newIn("Task-Driver")
	if instr := reply(d.promptAll(sid, "instr")); !strings.HasPrefix(instr, "[Instructions for this session") || !strings.Contains(instr, section) {
		t.Fatalf("the instructions: %q", instr)
	}
	if b := sysInstr(sid); !strings.Contains(b, section) {
		t.Fatalf("the built-in server's: %s", b)
	}
	a := s.agent("fake")
	a.mu.Lock()
	got := a.sessions[sid].profile
	a.mu.Unlock()
	if got != "task-driver" {
		t.Fatalf("the session's profile: %q", got)
	}
	if !strings.Contains(string(sessionLogHeader(t, s, sid)), `"profile":"task-driver"`) {
		t.Fatalf("the log's header: %s", sessionLogHeader(t, s, sid))
	}

	van, _ := newIn("vanilla")
	if instr := reply(d.promptAll(van, "instr")); strings.Contains(instr, "Work style") {
		t.Fatalf("vanilla's instructions: %q", instr)
	}
	if b := sysInstr(van); strings.Contains(b, "Work style") {
		t.Fatalf("vanilla's built-in server: %s", b)
	}

	if _, e := newIn("lean"); !strings.Contains(string(e), "unknown profile") {
		t.Fatalf("lean: %s", e)
	}
}

// sessionLogHeader is the first line of session sid's log on disk (fake's).
func sessionLogHeader(t *testing.T, s *Server, sid string) []byte {
	t.Helper()
	a := s.agent("fake")
	a.mu.Lock()
	path := a.logs.path(sid)
	a.mu.Unlock()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	line, _, _ := bytes.Cut(b, []byte("\n"))
	return line
}
