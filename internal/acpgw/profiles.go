package acpgw

// Isolation profiles at the gateway (aw4 i_1m9zsm0bh0bznfmgm0s9qp;
// docs/dun-acp.md "Isolation profiles"). A dun session runs at one of
// agentkit's profiles (internal/isoprofile). The system and this host each
// may set a minimum (approved system settings: profile.minimum, and
// profile.minimum.<host id>); the stricter applies, and a new session that
// names no profile starts at it. Tightening is free. A loosening (a start
// below the minimum, or a running session widened) goes only with the
// person's confirmation: an approved system change (subject
// profile.loosen.<host id>, a passkey or the authenticator's code, kept in
// History) naming this session, its agent and the profile, used once. The
// gateway records each in profile-loosenings.jsonl in its home, which the
// Security window lists.
//
//	GET /host/profiles  profilesAnswer
//
// A session/new's _meta.dun = {"profile": "<ref>", "profileApproval":
// "<request>"}; a session/set_config_option of configId "profile" carries
// the approval in its _meta.dun.profileApproval. Without one, a loosening
// is refused with codeProfileConfirm and data saying what to confirm.
// Another agent's sessions (Claude Code, Codex: externalagent.go) carry
// no profile, the loosest: under a minimum, starting one is a loosening to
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
	"github.com/iodesystems/dun/internal/isoprofile"
)

// codeProfileConfirm: a loosening without the person's confirmation; data
// is a profileAsk.
const codeProfileConfirm = -32051

// SystemLog is the system's log as the gateway reads it (an
// *acpsys.Host).
type SystemLog interface {
	LogState() *acpsys.LogState
	LogCopy() *acpsys.LogCopy
}

// profileGate holds what the checks read: the system's log, this host's
// id and the record of confirmations used.
type profileGate struct {
	log    SystemLog
	hostID string
	path   string // the record (profile-loosenings.jsonl)
	now    func() time.Time

	mu   sync.Mutex
	used map[string]bool // requests used, from the record
}

// EnableProfiles turns the minimum and the confirmations on: log is the
// system's, hostSignPub this host's signing key.
func (s *Server) EnableProfiles(log SystemLog, hostSignPub []byte) {
	s.profiles = &profileGate{log: log, hostID: acpsys.HostID(hostSignPub), path: filepath.Join(s.Home, "profile-loosenings.jsonl"), now: time.Now}
	s.amu.Lock()
	for _, a := range s.agents {
		a.mu.Lock()
		a.profiles = s.profiles
		a.mu.Unlock()
	}
	s.amu.Unlock()
}

// minimum is the minimums in force now (none without a system).
func (g *profileGate) minimum() isoprofile.Minimum {
	st := g.log.LogState()
	if st == nil {
		return isoprofile.Minimum{}
	}
	return isoprofile.MinimumOf(st.Settings, g.hostID)
}

// loosening is one confirmation the gateway took: the system's record and
// the session it went to.
type loosening struct {
	isoprofile.Confirmed
	Widens  []string  `json:"widens,omitempty"` // the dimensions it widened
	Session string    `json:"session"`          // the desk's id (a new session's, once it answered)
	Taken   time.Time `json:"taken"`            // the gateway's clock
}

// records is every confirmation taken, oldest first.
func (g *profileGate) records() []loosening {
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
func (g *profileGate) take(request string) bool {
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
func (g *profileGate) record(c isoprofile.Confirmed, sid string) {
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
// it is below it, else past the session's profile (as its ask said).
func (g *profileGate) widens(l isoprofile.Loosening) []string {
	p, err := isoprofile.Lookup(l.Profile)
	if err != nil {
		return nil
	}
	if min := g.minimum(); min.Needs(p) {
		return min.Widens(p)
	}
	from, err := isoprofile.Lookup(l.From)
	if err != nil {
		return nil
	}
	return isoprofile.Widens(from, p)
}

// profileAsk is a refusal's data: what the person confirms.
type profileAsk struct {
	Need    string `json:"need"` // "profile_confirmation"
	Subject string `json:"subject"`
	isoprofile.Loosening
	// Widens is the dimensions the loosening widens (agentkit's
	// LoosenedDimensions): past the minimum, or past the session's
	// profile.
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
	out := msg{}
	for k, v := range m {
		out[k] = v
	}
	out["params"], _ = json.Marshal(p)
	return out
}

// profileOf is the profile a session runs at, from its config options
// (the profile option's _meta.dun.box, else its value): None when it says
// none, or has no such option.
func (s *session) profileOf() isoprofile.Stamp {
	var info struct {
		Opts []struct {
			ID   string          `json:"id"`
			Cur  string          `json:"currentValue"`
			Meta json.RawMessage `json:"_meta"`
		} `json:"configOptions"`
	}
	_ = json.Unmarshal(s.info, &info)
	for _, o := range info.Opts {
		if o.ID != "profile" {
			continue
		}
		var m struct {
			Dun struct {
				Box *isoprofile.Stamp `json:"box"`
			} `json:"dun"`
		}
		if json.Unmarshal(o.Meta, &m) == nil && m.Dun.Box != nil {
			return *m.Dun.Box
		}
		st, _ := isoprofile.Lookup(o.Cur)
		return st
	}
	return isoprofile.None
}

// gateProfile checks a desk's session/new, or session/set_config_option
// of the profile, against the minimum: it answers m to go on (a new
// session's profile filled in from the minimum), the confirmation it
// takes ("" none), and false when it refused (c is answered). s is the
// session a change is of. a.mu is held.
func (a *Agent) gateProfile(c peer, m msg, s *session) (msg, *isoprofile.Confirmed, bool) {
	g := a.profiles
	if g == nil {
		return m, nil, true
	}
	external := a.external() // externalagent.go: its profile is none
	if external && m.method() != "session/new" {
		return m, nil, true // it has no profile option to change
	}
	p, d := dunMeta(m["params"])
	min := g.minimum()
	var want, from isoprofile.Stamp
	var err error
	need := false
	sid := ""
	switch m.method() {
	case "session/new":
		ref := rawStr(d["profile"])
		if external {
			want = isoprofile.None // whatever it was asked: it runs at none
		} else if ref == "" {
			want = min.Effective() // new sessions start at the minimum
			if !isoprofile.IsNone(want) {
				d["profile"], _ = json.Marshal(isoprofile.Ref(want))
				m = withDunMeta(m, p, d)
			}
		} else if want, err = isoprofile.Lookup(ref); err != nil {
			c.send(errorResponse(m["id"], codeInvalidParams, err.Error()))
			return m, nil, false
		}
		need = min.Needs(want)
	case "session/set_config_option":
		var v struct {
			ConfigID string `json:"configId"`
			Value    string `json:"value"`
		}
		_ = json.Unmarshal(m["params"], &v)
		if v.ConfigID != "profile" {
			return m, nil, true
		}
		if want, err = isoprofile.Lookup(v.Value); err != nil {
			c.send(errorResponse(m["id"], codeInvalidParams, err.Error()))
			return m, nil, false
		}
		if s != nil {
			from, sid = s.profileOf(), s.id
		}
		need = isoprofile.Loosens(from, want) || min.Needs(want)
	default:
		return m, nil, true
	}
	if !need {
		return m, nil, true
	}
	ask := profileAsk{Need: "profile_confirmation", Subject: isoprofile.LoosenSubject(g.hostID), Error: min.Err,
		Loosening: isoprofile.Loosening{Agent: a.Name, Session: sid, Profile: isoprofile.Ref(want), Hash: want.Hash,
			From: isoprofile.Ref(from), Minimum: isoprofile.Ref(min.Effective())}}
	if min.Needs(want) {
		ask.Widens = min.Widens(want)
	} else {
		ask.Widens = isoprofile.Widens(from, want)
	}
	refuse := func(why string) (msg, *isoprofile.Confirmed, bool) {
		e, _ := json.Marshal(map[string]any{"code": codeProfileConfirm, "message": why, "data": ask})
		c.send(msg{"jsonrpc": rawString("2.0"), "id": m["id"], "error": e})
		return m, nil, false
	}
	want1 := ask.Loosening
	want1.Request = rawStr(d["profileApproval"])
	if g.log.LogState() == nil {
		return refuse("isolation profile " + isoprofile.Name(want) + " is a loosening, and this host is in no system to confirm it: start a new session at it")
	}
	conf, ok := isoprofile.ConfirmedIn(g.log.LogCopy(), g.log.LogState(), ask.Subject, want1)
	if !ok {
		what := "below this host's minimum, " + isoprofile.Name(min.Effective())
		if sid != "" && !min.Needs(want) {
			what = "wider than the session's " + isoprofile.Name(from)
		}
		if len(ask.Widens) > 0 {
			what += " (it widens " + strings.Join(ask.Widens, ", ") + ")"
		}
		if external {
			return refuse(fmt.Sprintf("%s carries no isolation profile, %s: confirm it (a passkey or the code) to start it", a.Name, what))
		}
		return refuse(fmt.Sprintf("isolation profile %s is %s: confirm it (a passkey or the code) to run this session at it", isoprofile.Name(want), what))
	}
	if !g.take(want1.Request) {
		return refuse("that confirmation was used: confirm this one again")
	}
	return m, &conf, true
}

// profileRow is a session at a profile looser than the minimum, or one a
// confirmation widened, and who confirmed it.
type profileRow struct {
	Agent   string `json:"agent"`
	Session string `json:"session"`
	Title   string `json:"title,omitempty"`
	Profile string `json:"profile"` // a name, or none
	// External: an agent other than dun, which carries no profile.
	External bool `json:"external,omitempty"`
	// Below: looser than the minimum now.
	Below bool `json:"below"`
	// By, Method, At: the last confirmation taken for it ("" none: it ran
	// below a minimum set after it started).
	By     string    `json:"by,omitempty"`
	Method string    `json:"method,omitempty"`
	At     time.Time `json:"at,omitzero"`
}

// profilesAnswer is GET /host/profiles, and /host/trust's profiles.
type profilesAnswer struct {
	// Profiles are agentkit's, this release's revision, weakest first.
	Profiles []isoprofile.Stamp `json:"profiles"`
	// Minimum is the system's and this host's; Effective the stricter.
	Minimum   isoprofile.Minimum `json:"minimum"`
	Effective isoprofile.Stamp   `json:"effective"`
	// Subjects are the system settings: the system's minimum, this
	// host's, and a loosening's confirmation.
	Subjects struct {
		System string `json:"system"`
		Host   string `json:"host"`
		Loosen string `json:"loosen"`
	} `json:"subjects"`
	// System: the host is in a system (else nothing can be confirmed).
	System bool `json:"system"`
	// Sessions are those looser than the minimum, or widened by a
	// confirmation.
	Sessions []profileRow `json:"sessions"`
}

func (s *Server) profilesState() profilesAnswer {
	out := profilesAnswer{Profiles: isoprofile.Profiles(), Sessions: []profileRow{}}
	g := s.profiles
	if g == nil {
		return out
	}
	out.System = g.log.LogState() != nil
	out.Minimum = g.minimum()
	out.Effective = out.Minimum.Effective()
	out.Subjects.System, out.Subjects.Host, out.Subjects.Loosen = isoprofile.SystemSubject, isoprofile.HostSubject(g.hostID), isoprofile.LoosenSubject(g.hostID)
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
			p := ses.profileOf()
			l, confirmed := last[a.Name+"\x00"+sid]
			below := out.Minimum.Needs(p)
			if !below && !confirmed {
				continue
			}
			r := profileRow{Agent: a.Name, Session: sid, Title: ses.title, Profile: isoprofile.Name(p), Below: below, External: a.external()}
			if confirmed {
				r.By, r.Method, r.At = l.By, l.Method, l.Taken
			}
			out.Sessions = append(out.Sessions, r)
		}
		a.mu.Unlock()
	}
	return out
}

func (s *Server) serveProfiles(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		http.Error(w, "GET /host/profiles", http.StatusMethodNotAllowed)
		return
	}
	writeJSON(w, http.StatusOK, s.profilesState())
}
