package acpgw

// Sandboxes at the gateway (aw4 i_1m9zsm0bh0bznfmgm0s9qp;
// docs/dun-acp.md "Sandboxes"). A dun session runs at one of
// agentkit's isolation profiles (internal/sandbox). The system and this
// host each may set a minimum (approved system settings: sandbox.minimum,
// and sandbox.minimum.<host id>; profile.* before 2026-12-17, still read);
// the stricter applies. Each may set a default too (sandbox.default, and
// sandbox.default.<host id>): a new session that names no sandbox starts
// at the host's default, else the system's, else the minimum, and at the
// minimum when the default is below it (sandbox.Start). Tightening is
// free. A loosening (a start below the minimum, or a running session
// widened) goes only with the
// person's confirmation: an approved system change (subject
// sandbox.loosen.<host id>, a passkey or the authenticator's code, kept in
// History) naming this session, its agent and the sandbox, used once. The
// gateway records each in profile-loosenings.jsonl in its home (the file
// keeps its name), which the
// Security window lists.
//
//	GET /host/sandboxes  sandboxesAnswer (also /host/profiles, deprecated)
//
// A session/new's _meta.dun = {"sandbox": "<ref>", "sandboxApproval":
// "<request>"}; a session/set_config_option of configId "sandbox" carries
// the approval in its _meta.dun.sandboxApproval. Without one, a loosening
// is refused with codeSandboxConfirm and data saying what to confirm.
// Deprecated, still read: "profile" naming a sandbox ref (or none),
// "profileApproval", and configId "profile" (a desk or a dun before
// 2026-12-17; "profile" is now the work-style profile, profilemeta.go).
// Another agent's sessions (Claude Code, Codex: externalagent.go) carry
// no sandbox, the loosest: under a minimum, starting one is a loosening to
// none, confirmed the same way, and listed the same way.

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/iodesystems/dun/internal/acpsys"
	"github.com/iodesystems/dun/internal/sandbox"
)

// codeSandboxConfirm: a loosening without the person's confirmation; data
// is a sandboxAsk.
const codeSandboxConfirm = -32051

// SystemLog is the system's log as the gateway reads it (an
// *acpsys.Host).
type SystemLog interface {
	LogState() *acpsys.LogState
	LogCopy() *acpsys.LogCopy
}

// sandboxGate holds what the checks read: the system's log, this host's
// id and the record of confirmations used.
type sandboxGate struct {
	log    SystemLog
	hostID string
	path   string // the record (profile-loosenings.jsonl)
	now    func() time.Time

	mu   sync.Mutex
	used map[string]bool // requests used, from the record
}

// EnableSandboxes turns the minimum and the confirmations on: log is the
// system's, hostSignPub this host's signing key.
func (s *Server) EnableSandboxes(log SystemLog, hostSignPub []byte) {
	s.sandboxes = &sandboxGate{log: log, hostID: acpsys.HostID(hostSignPub), path: filepath.Join(s.Home, "profile-loosenings.jsonl"), now: time.Now}
	s.amu.Lock()
	for _, a := range s.agents {
		a.mu.Lock()
		a.sandboxes = s.sandboxes
		a.mu.Unlock()
	}
	s.amu.Unlock()
}

// systemLog is the system's log and this host's id, as EnableSandboxes
// gave them; nil: none. The browser's setting "Agents may run scripts on
// any site" reads it too (browserscript.go).
func (s *Server) systemLog() (SystemLog, string) {
	if s.sandboxes == nil {
		return nil, ""
	}
	return s.sandboxes.log, s.sandboxes.hostID
}

// minimum is the minimums in force now (none without a system).
func (g *sandboxGate) minimum() sandbox.Minimum {
	st := g.log.LogState()
	if st == nil {
		return sandbox.Minimum{}
	}
	return sandbox.MinimumOf(st.Settings, g.hostID)
}

// defaults is the defaults set now (none without a system).
func (g *sandboxGate) defaults() sandbox.Default {
	st := g.log.LogState()
	if st == nil {
		return sandbox.Default{}
	}
	return sandbox.DefaultOf(st.Settings, g.hostID)
}

// loosening is one confirmation the gateway took: the system's record and
// the session it went to.
type loosening struct {
	sandbox.Confirmed
	Widens  []string  `json:"widens,omitempty"` // the dimensions it widened
	Session string    `json:"session"`          // the desk's id (a new session's, once it answered)
	Taken   time.Time `json:"taken"`            // the gateway's clock
}

// records is every confirmation taken, oldest first.
func (g *sandboxGate) records() []loosening {
	var out []loosening
	b, err := os.ReadFile(g.path)
	if err != nil {
		return out
	}
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(make([]byte, 0, 4096), 1<<20)
	for sc.Scan() {
		var l loosening
		if json.Unmarshal(sc.Bytes(), &l) == nil {
			out = append(out, l)
		}
	}
	return out
}

// take marks request used, or reports that it was.
func (g *sandboxGate) take(request string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.used == nil {
		g.used = map[string]bool{}
		for _, l := range g.records() {
			g.used[l.Request] = true
		}
	}
	if g.used[request] {
		return false
	}
	g.used[request] = true
	return true
}

// record keeps a confirmation taken for sid.
func (g *sandboxGate) record(c sandbox.Confirmed, sid string) {
	b, _ := json.Marshal(loosening{Confirmed: c, Widens: g.widens(c.Loosening), Session: sid, Taken: g.now().UTC()})
	g.mu.Lock()
	defer g.mu.Unlock()
	f, err := os.OpenFile(g.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	_, _ = f.Write(append(b, '\n'))
	_ = f.Close()
}

// widens is what the confirmed loosening l widens: past the minimum when
// it is below it, else past the session's sandbox (as its ask said).
func (g *sandboxGate) widens(l sandbox.Loosening) []string {
	p, err := sandbox.Lookup(l.Sandbox)
	if err != nil {
		return nil
	}
	if min := g.minimum(); min.Needs(p) {
		return min.Widens(p)
	}
	from, err := sandbox.Lookup(l.From)
	if err != nil {
		return nil
	}
	return sandbox.Widens(from, p)
}

// sandboxAsk is a refusal's data: what the person confirms.
type sandboxAsk struct {
	Need    string `json:"need"` // "sandbox_confirmation"
	Subject string `json:"subject"`
	sandbox.Loosening
	// Widens is the dimensions the loosening widens (agentkit's
	// LoosenedDimensions): past the minimum, or past the session's
	// sandbox.
	Widens []string `json:"widens,omitempty"`
	Error  string   `json:"error,omitempty"` // a minimum that could not be read
}

// dunMeta is a request's _meta.dun, as a map to add to.
func dunMeta(params json.RawMessage) (map[string]json.RawMessage, map[string]json.RawMessage) {
	var p map[string]json.RawMessage
	_ = json.Unmarshal(params, &p)
	if p == nil {
		p = map[string]json.RawMessage{}
	}
	var meta map[string]json.RawMessage
	_ = json.Unmarshal(p["_meta"], &meta)
	if meta == nil {
		meta = map[string]json.RawMessage{}
	}
	var d map[string]json.RawMessage
	_ = json.Unmarshal(meta["dun"], &d)
	if d == nil {
		d = map[string]json.RawMessage{}
	}
	return p, d
}

// metaSandbox is _meta.dun's sandbox: "sandbox", else a "profile" that
// names one (deprecated: its key before 2026-12-17), and old then.
func metaSandbox(d map[string]json.RawMessage) (ref string, old bool) {
	if s := rawStr(d["sandbox"]); s != "" {
		return s, false
	}
	if s := rawStr(d["profile"]); isSandboxRef(s) {
		return s, true
	}
	return "", false
}

// isSandboxRef: s names a sandbox (one of agentkit's, or none), not a
// work-style profile.
func isSandboxRef(s string) bool {
	return sandbox.IsRef(s) || strings.EqualFold(strings.TrimSpace(s), sandbox.NoneName)
}

// isSandboxOption: config option id, at value, is the sandbox's: "sandbox",
// or a dun's from before 2026-12-17, "profile" at a sandbox.
func isSandboxOption(id, value string) bool {
	return id == "sandbox" || id == "profile" && (value == "" || isSandboxRef(value))
}

func rawStr(raw json.RawMessage) string {
	var s string
	_ = json.Unmarshal(raw, &s)
	return s
}

// withDunMeta is m with params' _meta.dun set to d.
func withDunMeta(m msg, p, d map[string]json.RawMessage) msg {
	var meta map[string]json.RawMessage
	_ = json.Unmarshal(p["_meta"], &meta)
	if meta == nil {
		meta = map[string]json.RawMessage{}
	}
	meta["dun"], _ = json.Marshal(d)
	p["_meta"], _ = json.Marshal(meta)
	out := msg{f: fields{}}
	for k, v := range m.f {
		out.f[k] = v
	}
	out.f["params"], _ = json.Marshal(p)
	return out
}

// sandboxOf is the sandbox a session runs at, from its config options
// (the sandbox option's _meta.dun.box, else its value): None when it says
// none, or has no such option.
func (s *session) sandboxOf() sandbox.Stamp {
	var info struct {
		Opts []struct {
			ID   string          `json:"id"`
			Cur  string          `json:"currentValue"`
			Meta json.RawMessage `json:"_meta"`
		} `json:"configOptions"`
	}
	_ = json.Unmarshal(s.info, &info)
	for _, o := range info.Opts {
		if !isSandboxOption(o.ID, o.Cur) {
			continue
		}
		var m struct {
			Dun struct {
				Box *sandbox.Stamp `json:"box"`
			} `json:"dun"`
		}
		if json.Unmarshal(o.Meta, &m) == nil && m.Dun.Box != nil {
			return *m.Dun.Box
		}
		st, _ := sandbox.Lookup(o.Cur)
		return st
	}
	return sandbox.None
}

// gateSandbox checks a desk's session/new, or session/set_config_option
// of the sandbox, against the minimum: it answers m to go on (a new
// session that names none filled in with sandbox.Start: the default, else
// the minimum), the confirmation it
// takes ("" none), and false when it refused (c is answered). s is the
// session a change is of. a.mu is held.
func (a *Agent) gateSandbox(c peer, m msg, s *session) (msg, *sandbox.Confirmed, bool) {
	g := a.sandboxes
	if g == nil {
		return m, nil, true
	}
	external := a.external() // externalagent.go: its sandbox is none
	if external && m.method() != "session/new" {
		return m, nil, true // it has no sandbox option to change
	}
	p, d := dunMeta(m.f["params"])
	min := g.minimum()
	var want, from sandbox.Stamp
	var err error
	need := false
	sid := ""
	switch m.method() {
	case "session/new":
		ref, old := metaSandbox(d)
		if old { // the old key's sandbox, moved to its own
			delete(d, "profile")
			d["sandbox"], _ = json.Marshal(ref)
			m = withDunMeta(m, p, d)
		}
		if external {
			want = sandbox.None // whatever it was asked: it runs at none
		} else if ref == "" {
			want = sandbox.Start(min, g.defaults()) // the default, else the minimum
			if !sandbox.IsNone(want) {
				d["sandbox"], _ = json.Marshal(sandbox.Ref(want))
				m = withDunMeta(m, p, d)
			}
		} else if want, err = sandbox.Lookup(ref); err != nil {
			c.send(errorResponse(m.f["id"], codeInvalidParams, err.Error()))
			return m, nil, false
		}
		need = min.Needs(want)
	case "session/set_config_option":
		var v struct {
			ConfigID string `json:"configId"`
			Value    string `json:"value"`
		}
		_ = json.Unmarshal(m.f["params"], &v)
		if !isSandboxOption(v.ConfigID, v.Value) {
			return m, nil, true
		}
		if want, err = sandbox.Lookup(v.Value); err != nil {
			c.send(errorResponse(m.f["id"], codeInvalidParams, err.Error()))
			return m, nil, false
		}
		if s != nil {
			from, sid = s.sandboxOf(), s.id
		}
		need = sandbox.Loosens(from, want) || min.Needs(want)
	default:
		return m, nil, true
	}
	if !need {
		return m, nil, true
	}
	ask := sandboxAsk{Need: "sandbox_confirmation", Subject: sandbox.LoosenSubject(g.hostID), Error: min.Err,
		Loosening: sandbox.Loosening{Agent: a.Name, Session: sid, Sandbox: sandbox.Ref(want), Hash: want.Hash,
			From: sandbox.Ref(from), Minimum: sandbox.Ref(min.Effective())}}
	if min.Needs(want) {
		ask.Widens = min.Widens(want)
	} else {
		ask.Widens = sandbox.Widens(from, want)
	}
	refuse := func(why string) (msg, *sandbox.Confirmed, bool) {
		e, _ := json.Marshal(map[string]any{"code": codeSandboxConfirm, "message": why, "data": ask})
		c.send(msg{f: fields{"jsonrpc": rawString("2.0"), "id": m.f["id"], "error": e}})
		return m, nil, false
	}
	want1 := ask.Loosening
	want1.Request = rawStr(d["sandboxApproval"])
	if want1.Request == "" {
		want1.Request = rawStr(d["profileApproval"]) // deprecated: its name before 2026-12-17
	}
	if g.log.LogState() == nil {
		return refuse("sandbox " + sandbox.Name(want) + " is a loosening, and this host is in no system to confirm it: start a new session at it")
	}
	conf, ok := sandbox.ConfirmedIn(g.log.LogCopy(), g.log.LogState(), ask.Subject, want1)
	if !ok {
		what := "below this host's minimum, " + sandbox.Name(min.Effective())
		if sid != "" && !min.Needs(want) {
			what = "wider than the session's " + sandbox.Name(from)
		}
		if len(ask.Widens) > 0 {
			what += " (it widens " + strings.Join(ask.Widens, ", ") + ")"
		}
		if external {
			return refuse(fmt.Sprintf("%s carries no sandbox, %s: confirm it (a passkey or the code) to start it", a.Name, what))
		}
		return refuse(fmt.Sprintf("sandbox %s is %s: confirm it (a passkey or the code) to run this session at it", sandbox.Name(want), what))
	}
	if !g.take(want1.Request) {
		return refuse("that confirmation was used: confirm this one again")
	}
	return m, &conf, true
}

// sandboxRow is a session at a sandbox looser than the minimum, or one a
// confirmation widened, and who confirmed it.
type sandboxRow struct {
	Agent   string `json:"agent"`
	Session string `json:"session"`
	Title   string `json:"title,omitempty"`
	Sandbox string `json:"sandbox"` // a name, or none
	// External: an agent other than dun, which carries no sandbox.
	External bool `json:"external,omitempty"`
	// Below: looser than the minimum now.
	Below bool `json:"below"`
	// By, Method, At: the last confirmation taken for it ("" none: it ran
	// below a minimum set after it started).
	By     string    `json:"by,omitempty"`
	Method string    `json:"method,omitempty"`
	At     time.Time `json:"at,omitzero"`
}

// sandboxesAnswer is GET /host/sandboxes, and /host/trust's sandboxes.
type sandboxesAnswer struct {
	// Sandboxes are agentkit's, this release's revision, weakest first.
	Sandboxes []sandbox.Stamp `json:"sandboxes"`
	// Minimum is the system's and this host's; Effective the stricter.
	Minimum   sandbox.Minimum `json:"minimum"`
	Effective sandbox.Stamp   `json:"effective"`
	// Default is the system's and this host's; Start what a new session
	// that names no sandbox starts at (sandbox.Start).
	Default sandbox.Default `json:"default"`
	Start   sandbox.Stamp   `json:"start"`
	// Subjects are the system settings: the system's minimum, this
	// host's, a loosening's confirmation, the system's default and this
	// host's.
	Subjects struct {
		System        string `json:"system"`
		Host          string `json:"host"`
		Loosen        string `json:"loosen"`
		SystemDefault string `json:"systemDefault"`
		HostDefault   string `json:"hostDefault"`
	} `json:"subjects"`
	// System: the host is in a system (else nothing can be confirmed).
	System bool `json:"system"`
	// Sessions are those looser than the minimum, or widened by a
	// confirmation.
	Sessions []sandboxRow `json:"sessions"`
}

func (s *Server) sandboxesState() sandboxesAnswer {
	out := sandboxesAnswer{Sandboxes: sandbox.All(), Sessions: []sandboxRow{}}
	g := s.sandboxes
	if g == nil {
		return out
	}
	out.System = g.log.LogState() != nil
	out.Minimum = g.minimum()
	out.Effective = out.Minimum.Effective()
	out.Default = g.defaults()
	out.Start = sandbox.Start(out.Minimum, out.Default)
	out.Subjects.SystemDefault, out.Subjects.HostDefault = sandbox.SystemDefaultSubject, sandbox.HostDefaultSubject(g.hostID)
	out.Subjects.System, out.Subjects.Host, out.Subjects.Loosen = sandbox.SystemSubject, sandbox.HostSubject(g.hostID), sandbox.LoosenSubject(g.hostID)
	last := map[string]loosening{}
	for _, l := range g.records() {
		last[l.Agent+"\x00"+l.Session] = l
	}
	for _, a := range s.agentList() {
		a.mu.Lock()
		for sid, ses := range a.sessions {
			if ses.info == nil {
				continue
			}
			p := ses.sandboxOf()
			l, confirmed := last[a.Name+"\x00"+sid]
			below := out.Minimum.Needs(p)
			if !below && !confirmed {
				continue
			}
			r := sandboxRow{Agent: a.Name, Session: sid, Title: ses.title, Sandbox: sandbox.Name(p), Below: below, External: a.external()}
			if confirmed {
				r.By, r.Method, r.At = l.By, l.Method, l.Taken
			}
			out.Sessions = append(out.Sessions, r)
		}
		a.mu.Unlock()
	}
	return out
}

func (s *Server) serveSandboxes(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		http.Error(w, "GET /host/sandboxes", http.StatusMethodNotAllowed)
		return
	}
	writeJSON(w, http.StatusOK, s.sandboxesState())
}
