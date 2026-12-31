package acpgw

// A session remembers the install it started on (docs/dun-acp.md "Agents on
// a host (as built)"): its agent's id, the version the process said in its
// initialize, and the file it ran. The pin is kept in the session and in its
// log's header, and every later process of the session (a wake after the
// idle stop, a session/load after a restart) runs that file and must say
// that version. When the file is gone or says another version the session
// is not started on something else: the desk is told (codeAgentChanged,
// with the pin, what the install is now and the host's default) and asks
// the person, who may continue on the default; that is a session/load with
// "_meta": {"dunacp/agent": {"accept": true}} (the same agent, as it is
// now) or {"from": "<old id>"} on the other agent's endpoint (the log moves
// to it and the session is rebuilt there).

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// codeAgentChanged: the session's install is gone or changed; data says
// how (pinError).
const codeAgentChanged = -32050

// agentPin is what a session started on.
type agentPin struct {
	ID      string `json:"id"`
	Version string `json:"version,omitempty"`
	Path    string `json:"path,omitempty"`
	Label   string `json:"label,omitempty"`
}

// pinError is a pinned install that is gone or changed.
type pinError struct {
	Reason  string    `json:"reason"` // "gone" or "version"
	Pinned  agentPin  `json:"pinned"`
	Current *agentPin `json:"current,omitempty"` // the install as it is now (version)
	Default *agentPin `json:"default,omitempty"` // what the desk offers instead
	msg     string
}

func (e *pinError) Error() string { return e.msg }

// response is e as a JSON-RPC error to id.
func (e *pinError) response(id json.RawMessage) msg {
	b, _ := json.Marshal(map[string]any{"code": codeAgentChanged, "message": e.msg, "data": e})
	return msg{f: fields{"jsonrpc": rawString("2.0"), "id": id, "error": b}}
}

// errResponse is err as a JSON-RPC error to id: a pinError with its data.
func errResponse(id json.RawMessage, err error) msg {
	var pe *pinError
	if errors.As(err, &pe) {
		return pe.response(id)
	}
	return errorResponse(id, codeInternal, err.Error())
}

// agentRegistry is what an agent asks of the gateway about the others
// (agents.go).
type agentRegistry interface {
	describe(id string) (Detected, bool)
	defaultEntry() (Detected, bool)
	moveSession(from, to, sid string) error
	ranVersion(id, file, version string)
}

// setEntry is a detection's row for a: where its next processes start
// from. a.mu is taken.
func (a *Agent) setEntry(r Detected) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.gone = false
	a.label, a.version = r.Label, r.Version
	if r.Source != SourceConfig && r.Command != "" {
		c := a.config() // a.mu orders the writers
		c.Command, c.Args = r.Command, r.Args
		a.cfg.Store(&c)
	}
}

// setGone marks a as no longer on the host: its live sessions run on, a
// new one is refused, and a session that must start again is told.
func (a *Agent) setGone() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.gone = true
}

func (a *Agent) isGone() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.gone
}

// labelLocked is how the desk names a. a.mu is held.
func (a *Agent) labelLocked() string {
	if a.label != "" {
		return a.label
	}
	return a.Name
}

// pinOf is what a session that runs in p is pinned to. a.mu is held.
func (a *Agent) pinOf(p *process) *agentPin {
	if p == nil || a.shared() {
		return nil
	}
	return &agentPin{ID: a.Name, Version: p.version, Path: p.exe, Label: a.labelLocked()}
}

// pinErr says what became of pin: gone, or now at version now. a.mu is
// held (the registry takes its own locks, never an agent's).
func (a *Agent) pinErr(reason string, pin agentPin, now string) *pinError {
	if pin.Label == "" {
		pin.Label = a.labelLocked()
	}
	e := &pinError{Reason: reason, Pinned: pin}
	host := "this host"
	switch reason {
	case "gone":
		e.msg = fmt.Sprintf("This session ran on %s, which is no longer on %s.", pin.Label, host)
	default:
		e.msg = fmt.Sprintf("This session ran on %s; that install is now %s.", pin.Label, now)
		cur := agentPin{ID: a.Name, Version: now, Path: pin.Path, Label: a.labelLocked()}
		e.Current = &cur
	}
	if a.reg != nil {
		if d, ok := a.reg.defaultEntry(); ok {
			e.Default = &agentPin{ID: d.ID, Version: d.Version, Path: d.Path, Label: d.Label}
		}
	}
	return e
}

// pinExe is the file a session pinned to pin runs: pin's own, while it is
// there. "" (the agent's command) when the session has no pin or runs on
// the shared process. a.mu is held.
func (a *Agent) pinExe(pin *agentPin) (string, error) {
	if a.gone && (pin == nil || pin.Path == "" || !isExec(pin.Path)) {
		p := agentPin{ID: a.Name}
		if pin != nil {
			p = *pin
		}
		return "", a.pinErr("gone", p, "")
	}
	if pin == nil || pin.Path == "" || a.shared() {
		return "", nil
	}
	if !isExec(pin.Path) {
		return "", a.pinErr("gone", *pin, "")
	}
	return pin.Path, nil
}

// pinCheck is p's version against the session's pin. a.mu is held.
func (a *Agent) pinCheck(pin *agentPin, p *process) error {
	if pin == nil || pin.Version == "" || a.shared() || p == nil || p.version == pin.Version {
		return nil
	}
	now := p.version
	if now == "" {
		now = "of no version"
	}
	return a.pinErr("version", *pin, now)
}

// loadOverride is a session/load's "_meta": {"dunacp/agent": {...}}: accept
// the install as it is now, or move the session here from agent from.
func loadOverride(m msg) (accept bool, from string) {
	var p struct {
		Meta struct {
			Agent struct {
				Accept bool   `json:"accept"`
				From   string `json:"from"`
			} `json:"dunacp/agent"`
		} `json:"_meta"`
	}
	_ = json.Unmarshal(m.get("params"), &p)
	return p.Meta.Agent.Accept || p.Meta.Agent.From != "", p.Meta.Agent.From
}

// moveSession moves session sid's log from agent from to agent to, for a
// session/load on to that continues it there. A session from holds live,
// with a process, is refused: it runs on where it is. One it holds asleep
// (its process stopped, and its install gone) is let go.
func (s *Server) moveSession(from, to, sid string) error {
	if from == to {
		return nil
	}
	if !agentName.MatchString(from) {
		return fmt.Errorf("no agent %q", from)
	}
	if fa := s.agent(from); fa != nil {
		fa.mu.Lock()
		ss := fa.sessions[sid]
		if ss != nil && (ss.proc != nil || ss.waking || ss.prompting || ss.restoring != nil) {
			fa.mu.Unlock()
			return fmt.Errorf("session %s is running on %s: it carries on there", sid, from)
		}
		if ss != nil {
			ss.disk.close()
			ss.disk = nil
			fa.failPending(ss, "the session moved to "+to)
			delete(fa.sessions, sid)
		}
		fa.mu.Unlock()
	}
	if s.Home == "" {
		return nil
	}
	src := filepath.Join(s.Home, "logs", from, logFileName(sid))
	dst := filepath.Join(s.Home, "logs", to, logFileName(sid))
	if _, err := os.Stat(src); err != nil {
		return nil // no log there: nothing to move (the agent may know it)
	}
	if _, err := os.Stat(dst); err == nil {
		return fmt.Errorf("%s already has a session %s", to, sid)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	return os.Rename(src, dst)
}
