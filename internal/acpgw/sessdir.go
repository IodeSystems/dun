package acpgw

// A session's own directory (plansvc.SessionDir: <root>/<agent>-<session>,
// with its plan.md; docs/dun-acp.md "The session directory"). Carl
// 2026-12-17: "Perhaps in ~/.dun/acp/$sessionId and these files are
// allowed to be edited." So the gateway allows, without asking the person,
// an agent's permission request whose every path is under that session's
// own directory (symlinks resolved), and only its own: a request that
// names any other path, or none, goes to the desks as before. Its fs/*
// may read and write there as in its working directory.
//
// Codex: the gateway starts codex-acp with no sandbox flags (detect.go's
// KnownAgents: no args), so there is no writable-roots list to add the
// directory to; Codex's own sandbox config decides, and an edit it asks
// for is allowed here.

import (
	"encoding/json"

	"github.com/iodesystems/dun/internal/plansvc"
)

const methodPermission = "session/request_permission"

// ownDir is session sid's own directory ("" none: no task host).
func (a *Agent) ownDir(sid string) string {
	if a.sys == nil {
		return ""
	}
	return a.sys.sessionDirOf(a.Name, sid)
}

// selfAllowed answers an agent's permission request for an edit or a read
// of files only under its session's own directory, with the request's
// allow-once option; false leaves the request to the desks. a.mu is held.
func (a *Agent) selfAllowed(p *process, m msg) bool {
	if m.method() != methodPermission || p == nil {
		return false
	}
	dir := a.ownDir(m.sessionID())
	if dir == "" {
		return false
	}
	var rp struct {
		ToolCall struct {
			Kind      string `json:"kind"`
			Locations []struct {
				Path string `json:"path"`
			} `json:"locations"`
			RawInput json.RawMessage `json:"rawInput"`
		} `json:"toolCall"`
		Options []struct {
			OptionID string `json:"optionId"`
			Kind     string `json:"kind"`
		} `json:"options"`
	}
	if json.Unmarshal(m.get("params"), &rp) != nil {
		return false
	}
	switch rp.ToolCall.Kind {
	case "edit", "read":
	default:
		return false
	}
	paths := permissionPaths(rp.ToolCall.RawInput)
	for _, l := range rp.ToolCall.Locations {
		paths = append(paths, l.Path)
	}
	if len(paths) == 0 {
		return false
	}
	for _, path := range paths {
		if !plansvc.InSessionDir(dir, path) {
			return false
		}
	}
	opt := ""
	for _, o := range rp.Options {
		if o.Kind == "allow_once" {
			opt = o.OptionID
			break
		}
	}
	if opt == "" {
		return false
	}
	a.logf("dun-acp: %s %s: allowed an edit in its own session directory", a.Name, m.sessionID())
	p.q.put(response(m.get("id"), map[string]any{"outcome": map[string]string{"outcome": "selected", "optionId": opt}}).bytes())
	return true
}

// permissionPaths are the paths a tool call's raw input names: Claude
// Code's file_path, path and notebook_path; Codex's changes, by path.
func permissionPaths(raw json.RawMessage) []string {
	var in map[string]json.RawMessage
	if json.Unmarshal(raw, &in) != nil {
		return nil
	}
	var out []string
	for _, k := range []string{"file_path", "path", "notebook_path"} {
		var s string
		if json.Unmarshal(in[k], &s) == nil && s != "" {
			out = append(out, s)
		}
	}
	var changes map[string]json.RawMessage
	if json.Unmarshal(in["changes"], &changes) == nil {
		for k := range changes {
			out = append(out, k)
		}
	}
	return out
}
