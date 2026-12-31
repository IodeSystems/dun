package acpgw

// dund's sessions in the desk (docs/dun-acp.md "dund's sessions in the
// desk"): the sessions the host's dund runs and the saved ones dun can
// resume, whatever started them (an editor's `dun acp`, the TUI, the web
// app), listed beside the gateway's own in /sessions. The list is dun's
// own: `dun sessions --all --json`, run with the host's dun (the agent a
// dund session opens with), so dun-acp reads no dun file itself and does
// not link dun's session code. Opening one is a session/load of its id on
// that agent: `dun acp` attaches to the live engine, or has dund resume
// the saved conversation.

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/iodesystems/dun/internal/fsutil"
	"github.com/iodesystems/dun/proto"
)

// dundTTL is how long a listing is reused: every desk's list, the
// switcher and the empty desk ask at once. dundSessions.noReuse: never.
const dundTTL = 5 * time.Second

var (
	// dundListN is how many of dund's sessions /sessions lists by default,
	// dundListMax the most a desk may ask for (?dund=N, "More…").
	dundListN   = 30
	dundListMax = 500
	// dundListTimeout bounds `dun sessions`.
	dundListTimeout = 15 * time.Second
	// originsMax bounds the origins remembered (dund-origins.json).
	originsMax = 5000
)

// dunSessionRow is the part of `dun sessions --json`'s row
// (internal/sesslist Row) this reads.
type dunSessionRow struct {
	ID         string    `json:"id"`
	Workspace  string    `json:"workspace"`
	Status     string    `json:"status"` // running, stopped, saved
	LastActive time.Time `json:"last_active"`
	Last       string    `json:"last_request"`
	Attached   int       `json:"attached"`
	State      string    `json:"state"` // busy, asking, idle
	// LastEventAt is when the engine said its last event (RFC 3339): since
	// when it is in State, for Background (background.go).
	LastEventAt string              `json:"last_event_at"`
	Clients     []proto.ClientState `json:"clients"`
	Origin      *proto.ClientState  `json:"origin"`
	// SpawnedBy is the row's parent: a plan owner's spawner ("you": the
	// person), a hosted sub-agent's session. Agent is a hosted sub-agent's
	// number (its engine is its parent's), Title its brief's first line.
	// A row from an older dun names a hosted one only by its id:
	// proto.LoadChildRow fills both.
	SpawnedBy string `json:"spawned_by"`
	Agent     int    `json:"agent"`
	Title     string `json:"title"`
}

// dundListing is one run of `dun sessions`.
type dundListing struct {
	rows  []dunSessionRow
	total int
	up    bool // dund answered: running and stopped are known
	agent string
	err   string
	n     int
	at    time.Time
}

// dundSessions caches the listing and the origins learnt.
type dundSessions struct {
	mu   sync.Mutex
	last *dundListing
	run  sync.Mutex // one `dun sessions` at a time
	// noReuse: each listing runs `dun sessions`, none is reused for
	// dundTTL. Tests set it before the first listing.
	noReuse bool

	omu     sync.Mutex
	origins map[string]originSeen // by dund session id
	loaded  bool
}

type originSeen struct {
	Source string    `json:"source"`
	At     time.Time `json:"at"`
}

// dundInfo is what /sessions says about dund's list.
type dundInfo struct {
	Up    bool   `json:"up"`              // dund answered
	Agent string `json:"agent,omitempty"` // the agent its sessions open with
	Total int    `json:"total"`           // sessions dun found
	Shown int    `json:"shown"`           // listed here (deduped with the gateway's)
	Asked int    `json:"asked"`           // how many were asked for
	Error string `json:"error,omitempty"`
}

// dunAgent is the agent dund's sessions open with: the host's default when
// it is a dun, else the first dun (by name). A dund session is dund's, not
// one install's: every dun on the host talks to the one dund its home
// names, so the default dun is the entry whose dund it is.
func (s *Server) dunAgent(ctx context.Context) *Agent {
	_, def, _ := s.detected(ctx)
	isDun := func(a *Agent) bool {
		if a == nil || a.isGone() || !s.isDunAgent(a) {
			return false
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		return !a.shared() && (len(a.cfg.Args) == 0 || a.cfg.Args[0] == "acp") // its command is dun itself
	}
	if a := s.agent(def); isDun(a) {
		return a
	}
	for _, a := range s.agentList() {
		if isDun(a) {
			return a
		}
	}
	return nil
}

// isDunAgent: a is dun, by its own initialize (a process ran) or by the
// detection's probe of it.
func (s *Server) isDunAgent(a *Agent) bool {
	a.mu.Lock()
	dun := a.isDun()
	a.mu.Unlock()
	if dun {
		return true
	}
	r, ok := s.describe(a.Name)
	return ok && r.Kind == "dun"
}

// listDund runs `dun sessions --all --json -n N` with a's command and
// environment, or reuses a listing of at least n made within dundTTL
// (never with noReuse).
func (s *Server) listDund(ctx context.Context, a *Agent, n int) *dundListing {
	d := &s.dund
	d.mu.Lock()
	if l := d.last; l != nil && l.agent == a.Name && l.n >= n && !d.noReuse && time.Since(l.at) < dundTTL {
		d.mu.Unlock()
		return l
	}
	d.mu.Unlock()
	d.run.Lock()
	defer d.run.Unlock()
	d.mu.Lock()
	if l := d.last; l != nil && l.agent == a.Name && l.n >= n && !d.noReuse && time.Since(l.at) < dundTTL {
		d.mu.Unlock()
		return l // another request ran it meanwhile
	}
	d.mu.Unlock()

	a.mu.Lock()
	command := a.cfg.Command
	env := cleanEnv(os.Environ())
	for k, v := range a.cfg.Env {
		env = append(env, k+"="+v)
	}
	a.mu.Unlock()
	l := &dundListing{agent: a.Name, n: n, at: time.Now()}
	ctx, cancel := context.WithTimeout(ctx, dundListTimeout)
	defer cancel()
	// --workspace /: no workspace comes first, every one newest first.
	cmd := exec.CommandContext(ctx, command, "sessions", "--all", "--json", "-n", strconv.Itoa(n), "--workspace", "/")
	cmd.Env, cmd.Dir = env, "/"
	out, err := cmd.Output()
	var j struct {
		Sessions []dunSessionRow `json:"sessions"`
		Total    int             `json:"total"`
		Dund     bool            `json:"dund"`
	}
	switch {
	case err != nil:
		var ee *exec.ExitError
		if errors.As(err, &ee) && len(ee.Stderr) > 0 {
			err = errors.New(strings.TrimSpace(lastLine(string(ee.Stderr))))
		}
		l.err = "dun sessions: " + err.Error()
	case json.Unmarshal(out, &j) != nil:
		l.err = "dun sessions: not the JSON expected (an older dun?)"
	default:
		l.rows, l.total, l.up = j.Sessions, j.Total, j.Dund
		for i := range l.rows {
			proto.LoadChildRow(l.rows[i].ID, &l.rows[i].SpawnedBy, &l.rows[i].Agent)
		}
	}
	if l.err != "" {
		s.Logf("dun-acp: %s: %s", a.Name, l.err)
	}
	for _, r := range l.rows {
		s.learnOrigin(r.ID, r.Origin, r.Clients)
	}
	d.mu.Lock()
	d.last = l
	d.mu.Unlock()
	return l
}

// sourceOf names a client as the desk marks a session: the editor's name
// without its version ("IntelliJ IDEA"), "terminal" (the TUI), "web",
// "dun-acp" (a gateway's own `dun acp`); "" when it says nothing.
func sourceOf(c *proto.ClientState) string {
	if c == nil {
		return ""
	}
	switch c.Kind {
	case proto.ClientTUI:
		return "terminal"
	case proto.ClientWeb:
		return "web"
	case proto.ClientACP:
		f := strings.Fields(c.Name)
		for len(f) > 1 && startsVersion(f[len(f)-1]) {
			f = f[:len(f)-1]
		}
		name := strings.Join(f, " ")
		switch {
		case name == "":
			return "editor"
		case strings.HasPrefix(name, "dun-acp"):
			return "dun-acp"
		}
		return name
	}
	return ""
}

func startsVersion(w string) bool {
	w = strings.TrimPrefix(strings.TrimPrefix(w, "v"), "V")
	return w != "" && w[0] >= '0' && w[0] <= '9'
}

// clientsText names the clients attached now, each once: "IntelliJ IDEA",
// "terminal".
func clientsText(cs []proto.ClientState) []string {
	var out []string
	for _, c := range cs {
		n := sourceOf(&c)
		if n != "" && !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	return out
}

// learnOrigin remembers where dund session id came from, the first time it
// is told: dund's origin, else its first named client. Kept in
// <home>/dund-origins.json, so a session dund has forgotten (an editor
// closed it) is still marked when it is only a saved file.
func (s *Server) learnOrigin(id string, origin *proto.ClientState, clients []proto.ClientState) {
	src := sourceOf(origin)
	if src == "" {
		for _, c := range clients {
			if src = sourceOf(&c); src != "" {
				break
			}
		}
	}
	if src == "" || id == "" {
		return
	}
	d := &s.dund
	d.omu.Lock()
	defer d.omu.Unlock()
	s.loadOriginsLocked()
	if _, ok := d.origins[id]; ok {
		return
	}
	d.origins[id] = originSeen{Source: src, At: time.Now().UTC()}
	if len(d.origins) > originsMax {
		ids := make([]string, 0, len(d.origins))
		for k := range d.origins {
			ids = append(ids, k)
		}
		sort.Slice(ids, func(i, j int) bool { return d.origins[ids[i]].At.Before(d.origins[ids[j]].At) })
		for _, k := range ids[:len(ids)-originsMax] {
			delete(d.origins, k)
		}
	}
	if s.Home == "" {
		return
	}
	b, _ := json.Marshal(d.origins)
	if err := fsutil.WriteAtomic(filepath.Join(s.Home, "dund-origins.json"), b, 0o600); err != nil {
		s.Logf("dun-acp: dund-origins.json: %v", err)
	}
}

func (s *Server) loadOriginsLocked() {
	d := &s.dund
	if d.loaded {
		return
	}
	d.loaded = true
	d.origins = map[string]originSeen{}
	if s.Home == "" {
		return
	}
	if b, err := os.ReadFile(filepath.Join(s.Home, "dund-origins.json")); err == nil {
		_ = json.Unmarshal(b, &d.origins)
		if d.origins == nil {
			d.origins = map[string]originSeen{}
		}
	}
}

func (s *Server) originOf(id string) string {
	d := &s.dund
	d.omu.Lock()
	defer d.omu.Unlock()
	s.loadOriginsLocked()
	return d.origins[id].Source
}

// learnLiveOrigins asks dund's own socket for its sessions (cheap: dund
// answers from memory) and remembers their origins; the msg loop runs it,
// so a session an editor opens and closes between two desk lists is still
// marked later.
func (s *Server) learnLiveOrigins(ctx context.Context, sock string) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	ev, err := dundAsk(ctx, sock, &proto.ListSessions{})
	if err != nil {
		return
	}
	if l, ok := ev.Payload.(*proto.SessionList); ok {
		for _, it := range l.Items {
			s.learnOrigin(it.ID, it.Origin, it.Clients)
		}
	}
}

// dundRows are dund's sessions as /sessions rows, less those the gateway
// lists already (a gateway dun session is a dund session too: shown once,
// as the gateway's, with dund's clients added to it).
func (s *Server) dundRows(ctx context.Context, n int, logged []loggedSession) ([]loggedSession, *dundInfo) {
	a := s.dunAgent(ctx)
	if a == nil {
		return nil, nil
	}
	l := s.listDund(ctx, a, n)
	info := &dundInfo{Up: l.up, Agent: a.Name, Total: l.total, Asked: n, Error: l.err}
	// The gateway's dun sessions, by the id dund knows them by.
	mine := map[string]int{} // dund id -> index in logged (-1: live, no log row)
	dun := map[string]bool{}
	for _, x := range s.agentList() {
		if !s.isDunAgent(x) {
			continue
		}
		dun[x.Name] = true
		x.mu.Lock()
		for id, ss := range x.sessions {
			mine[id] = -1
			if ss.agentID != "" {
				mine[ss.agentID] = -1
			}
		}
		x.mu.Unlock()
	}
	for i, r := range logged {
		if !dun[r.Agent] {
			continue
		}
		mine[r.SessionID] = i
		if r.AgentSessionID != "" {
			mine[r.AgentSessionID] = i
		}
	}
	var out []loggedSession
	for _, r := range l.rows {
		if i, ok := mine[r.ID]; ok {
			if i >= 0 {
				logged[i].Clients = clientsText(r.Clients)
				// The agent chain (docs/asks.md): a held sub-agent or plan
				// owner is still its parent's.
				if logged[i].SpawnedBy == "" {
					logged[i].SpawnedBy = r.SpawnedBy
				}
			}
			continue
		}
		row := loggedSession{Agent: a.Name, SessionID: r.ID, Cwd: r.Workspace, Prompt: oneLine(r.Last, 200),
			Updated: r.LastActive, Dund: true, Clients: clientsText(r.Clients), State: r.State, SpawnedBy: r.SpawnedBy}
		if r.Agent > 0 && row.Title == "" { // an in-process sub-agent: its brief's first line
			row.Title = oneLine(r.Title, 200)
		}
		if row.Prompt != "" {
			row.Last, row.LastWho = row.Prompt, "user" // dund's last request: its newest message the list has
		}
		switch {
		case r.Status == "running" && r.Attached > 0:
			row.Status = "live"
		case r.Status == "running":
			row.Status = "idle"
		default:
			row.Status = "saved"
		}
		row.Source = s.originOf(r.ID)
		if row.Source == "" {
			row.Source = sourceOf(r.Origin)
		}
		if row.Source == "" && len(row.Clients) > 0 {
			row.Source = row.Clients[0]
		}
		if row.Source == "" {
			row.Source = "dun"
		}
		out = append(out, row)
	}
	info.Shown = len(out)
	return out, info
}

// oneLine is t on one line, at most n bytes (whole runes) and an ellipsis.
func oneLine(t string, n int) string {
	t = strings.Join(strings.Fields(t), " ")
	if len(t) <= n {
		return t
	}
	r := []rune(t)
	for len(string(r)) > n {
		r = r[:len(r)-1]
	}
	return string(r) + "…"
}
