package acpgw

// The host's agents as the gateway serves them (docs/dun-acp.md "Agents on
// a host (as built)"): agents.json's, and with detection on (serve does
// it), the agents found on the host (detect.go) and the managed dun
// (managed.go), each at /a/<id>/acp. The set changes on a refresh, so it is
// read through agent() and agentList(), under amu. An agent that is no
// longer found stays in the set, gone: its live sessions run on, and a
// session pinned to it is told so when it is started again (pin.go).
//
// Host-scoped routes:
//
//	GET  /agents                 the agents, the default, what failed, the install
//	POST /agents/refresh         detect again (what failed is probed again)
//	POST /agents/default         {"id": "dun.managed"}: New session's agent
//	POST /agents/install         {"kind": "dun"}: install the managed dun
//	                             (signed release); GET /agents follows it
//	POST /agents/follow          {"id"}: move the agent's sessions whose
//	                             process is an older build to its install
//	                             (bridges.go); one in a turn at its end

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/iodesystems/dun/internal/fsutil"
)

// agent is the agent called name, nil if none.
func (s *Server) agent(name string) *Agent {
	s.amu.RLock()
	defer s.amu.RUnlock()
	return s.agents[name]
}

// AgentCount is how many agents are offered (not gone).
func (s *Server) AgentCount() int {
	n := 0
	for _, a := range s.agentList() {
		if !a.isGone() {
			n++
		}
	}
	return n
}

// agentList is every agent, gone ones too, in name order.
func (s *Server) agentList() []*Agent {
	s.amu.RLock()
	defer s.amu.RUnlock()
	out := make([]*Agent, 0, len(s.names))
	for _, n := range s.names {
		out = append(out, s.agents[n])
	}
	return out
}

// addAgentLocked makes agent name, wired to the gateway's hubs. s.amu is
// held (or the server is not serving yet).
func (s *Server) addAgentLocked(name string, cfg AgentConfig) *Agent {
	a := newAgent(name, cfg, s.Logf)
	a.files, a.terms, a.browser = s.hub, s.terms, s.browsers
	a.store, a.mcpx, a.tools = s.mcpStore, s.mcpx, s.tools
	a.logs = &logStore{home: func() string { return s.Home }, agent: name, logf: s.Logf}
	a.reg = s
	a.setupErr = s.setupErr                                              // setup.go
	a.sandboxes = s.sandboxes                                            // sandbox.go
	a.blessed = s.agentBlessed                                           // externalagent.go
	a.titles = s.titles                                                  // names.go
	a.named = s.modelPutNow                                              // names.go
	a.loopNote = func(sid string) msg { return s.loops.note(name, sid) } // loops.go
	a.loopStop = func(sid string) bool { return s.loops.stopLoop(name, sid) }
	a.sideKick = func(sid string) { s.sideMark(name, sid) }            // sidebar.go
	a.askKick = s.pushKick                                             // push.go
	a.sessionAct = func(c peer, m msg) { go s.sessionAct(a, c, m) }    // archive.go
	a.unarchive = func(sid string) { s.marks.unarchive(name, sid) }    // opening an archived session
	a.markOf = func(sid string) msg { return s.markNoteOf(name, sid) } // archive.go
	a.sys = s.tasks
	a.procStopped = func(sid string) { s.tasks.stopped(name, sid) } // tasks.go
	a.turnEnd = func(sid string) {
		s.projects.turnEnded(name, sid)               // projectsrun.go
		s.loops.turnEnded(name, sid)                  // loops.go
		s.tasks.turnEnded(name, sid)                  // tasks.go
		a.nudgeAfterTurn(sid, s.browsers.hasMsgTools) // names.go
	}
	s.agents[name] = a
	s.names = append(s.names, name)
	sort.Strings(s.names)
	return a
}

// detection is the gateway's view of its host's agents.
type detection struct {
	d     *Detector
	rows  []Detected // the last detection, the default first
	def   string     // the default's id
	at    time.Time
	stamp string // the files the gateway's own actions write (actionStamp), at that detection
	// settling is closed when the look at changed files that is running
	// (recheckFiles) is done: one at a time, the others wait for it.
	settling chan struct{}
	// apply makes a refresh's staleness check and its change to the
	// served set one step (RefreshAgents).
	apply   sync.Mutex
	seq     uint64 // refreshes started; each takes the next number
	stored  uint64 // the number of the refresh rows came from
	install InstallStatus
}

// InstallStatus is an install of the managed dun from the desk.
type InstallStatus struct {
	Kind    string `json:"kind,omitempty"`
	State   string `json:"state,omitempty"` // running, done, failed
	Version string `json:"version,omitempty"`
	Done    int64  `json:"done,omitempty"` // bytes downloaded
	Total   int64  `json:"total,omitempty"`
	Error   string `json:"error,omitempty"`
	// At is when it ended (zero while running).
	At time.Time `json:"at,omitzero"`
}

// EnableDetection turns on detection with d (and the managed dun's
// releases, m; nil installs none) and detects once.
func (s *Server) EnableDetection(ctx context.Context, d *Detector, m *Managed) {
	s.dmu.Lock()
	s.det = &detection{d: d}
	s.managed = m
	s.dmu.Unlock()
	s.RefreshAgents(ctx, LookAnswer)
	s.bridgeOnce.Do(func() { // bridges.go
		s.bridgeRuns.Add(1)
		go func() { defer s.bridgeRuns.Done(); s.watchBridges(s.bridgeStop) }()
	})
}

// settingsFile is agents-settings.json in the gateway's home: {"default": id}.
const settingsFile = "agents-settings.json"

type agentSettings struct {
	Default string `json:"default,omitempty"`
}

// DefaultSetting is the default agent the person chose on this host ("":
// none chosen).
func DefaultSetting(home string) string {
	var st agentSettings
	if home != "" {
		if b, err := os.ReadFile(filepath.Join(home, settingsFile)); err == nil {
			_ = json.Unmarshal(b, &st)
		}
	}
	return st.Default
}

// SaveDefaultSetting keeps id as the host's default agent, after checking it
// names one of rows that verified ("" clears it).
func SaveDefaultSetting(home, id string, rows []Detected) error {
	if id != "" {
		found := false
		for _, r := range rows {
			found = found || (r.ID == id && r.OK())
		}
		if !found {
			return fmt.Errorf("%w: %q", ErrNoSuchAgent, id)
		}
	}
	if home == "" {
		return errors.New("the gateway has no home to keep it in")
	}
	b, _ := json.MarshalIndent(agentSettings{Default: id}, "", "  ")
	return fsutil.WriteAtomic(filepath.Join(home, settingsFile), append(b, '\n'), 0o600)
}

// RefreshAgents detects the host's agents again and brings the served set
// in line: a new one is served, one whose file moved (the managed dun,
// updated) starts its next sessions from the new file, one no longer found
// is gone. look says which failures are probed again (Look).
func (s *Server) RefreshAgents(ctx context.Context, look Look) []Detected {
	s.dmu.Lock()
	det := s.det
	var seq uint64
	if det != nil {
		det.seq++
		seq = det.seq
	}
	s.dmu.Unlock()
	if det == nil {
		return nil
	}
	stamp := s.actionStamp()
	rows := det.d.Detect(ctx, s.cfg, look)
	def := DefaultAgent(DefaultSetting(s.Home), rows)
	sortRows(rows, def)

	// Refreshes overlap (a periodic one, the desk's, the one after an
	// install): one that started earlier and finishes later must not put
	// back what it saw before the newer one's change. The check and the
	// change are one step (det.apply): checked apart, an older refresh
	// that passed the check could mark gone what a newer one had just
	// added (the managed dun, right after its install).
	det.apply.Lock()
	defer det.apply.Unlock()
	s.dmu.Lock()
	stale := seq < det.stored
	s.dmu.Unlock()
	if stale {
		s.dmu.Lock()
		rows = det.rows
		s.dmu.Unlock()
		return rows
	}
	s.amu.Lock()
	live := map[string]bool{}
	for _, r := range rows {
		if !r.OK() && r.Source != SourceConfig {
			continue // a failure: listed as one, not served
		}
		live[r.ID] = true
		a := s.agents[r.ID]
		if a == nil {
			cfg := AgentConfig{Command: r.Command, Args: r.Args}
			if r.Source == SourceConfig {
				cfg = s.cfg.Agents[r.ID]
			}
			a = s.addAgentLocked(r.ID, cfg)
		}
		a.setEntry(r)
	}
	for n, a := range s.agents {
		if !live[n] {
			a.setGone()
		}
	}
	s.amu.Unlock()
	s.ensureLogAgents()

	s.dmu.Lock()
	if seq >= det.stored {
		det.rows, det.def, det.at, det.stamp, det.stored = rows, def, time.Now(), stamp, seq
	} else {
		rows = det.rows
	}
	s.dmu.Unlock()
	s.followBridges("") // a dun that changed: its sessions move to it (bridges.go)
	return rows
}

// ensureLogAgents serves, gone, every agent the home has logs of that is
// not served: its sessions' desks reach it and are told their agent is no
// longer here, and may move the session to another (pin.go).
func (s *Server) ensureLogAgents() {
	if s.Home == "" {
		return
	}
	ents, _ := os.ReadDir(filepath.Join(s.Home, "logs"))
	s.amu.Lock()
	defer s.amu.Unlock()
	for _, e := range ents {
		n := e.Name()
		if !e.IsDir() || !agentName.MatchString(n) || s.agents[n] != nil {
			continue
		}
		a := s.addAgentLocked(n, AgentConfig{})
		a.setGone()
	}
}

// detected is the last detection's rows and default, after a refresh when
// the managed dun changed since (an update by the timer, a rollback), an
// install's update ran (the timer's Update automatically, in its own
// process, records it), or a row's file changed (recheckFiles).
func (s *Server) detected(ctx context.Context) ([]Detected, string, bool) {
	s.dmu.Lock()
	det := s.det
	stale := det != nil && s.actionStamp() != det.stamp
	s.dmu.Unlock()
	if det == nil {
		return nil, "", false
	}
	if stale {
		s.RefreshAgents(ctx, LookAnswer)
	} else {
		s.recheckFiles(ctx, det)
	}
	s.dmu.Lock()
	defer s.dmu.Unlock()
	return det.rows, det.def, true
}

// actionStamp names the state of the files the gateway's own actions on a
// dun write: managed.json (the managed dun's install, the timer's update, a
// rollback) and updates-settings.json (each install's last update run, the
// timer's Update automatically's too). Either changing is a reason to
// detect again.
func (s *Server) actionStamp() string {
	st := ""
	if s.Home != "" {
		st = fileState(filepath.Join(s.Home, updatesFile))
	}
	return s.managed.stamp().String() + "\x00" + st
}

// recheckFiles detects again when a row's file changed since it was
// verified (a dun installed again at its path, as install.sh does; a
// symlink moved; the file removed): a stat per row on each look, a probe
// only of what changed, once it has kept still (Detector.settle), so a
// file being written is not run half-written. One look at a time: a
// request that comes meanwhile waits for it.
func (s *Server) recheckFiles(ctx context.Context, det *detection) {
	s.dmu.Lock()
	if ch := det.settling; ch != nil {
		s.dmu.Unlock()
		select {
		case <-ch:
		case <-ctx.Done():
		}
		return
	}
	changed := changedFiles(det.rows)
	if len(changed) == 0 {
		s.dmu.Unlock()
		return
	}
	ch := make(chan struct{})
	det.settling = ch
	s.dmu.Unlock()
	defer func() {
		s.dmu.Lock()
		det.settling = nil
		s.dmu.Unlock()
		close(ch)
	}()
	if det.d.settle(ctx, changed) {
		s.RefreshAgents(ctx, LookAnswer)
	}
}

// describe is agent id's row in the last detection.
func (s *Server) describe(id string) (Detected, bool) {
	s.dmu.Lock()
	defer s.dmu.Unlock()
	if s.det == nil {
		return Detected{}, false
	}
	for _, r := range s.det.rows {
		if r.ID == id {
			return r, true
		}
	}
	return Detected{}, false
}

// defaultEntry is the agent New session starts with, if any.
func (s *Server) defaultEntry() (Detected, bool) {
	s.dmu.Lock()
	def := ""
	if s.det != nil {
		def = s.det.def
	}
	s.dmu.Unlock()
	if def == "" {
		// No detection: agents.json's first.
		for _, a := range s.agentList() {
			if !a.isGone() {
				return Detected{ID: a.Name, Label: a.Name, Source: SourceConfig}, true
			}
		}
		return Detected{}, false
	}
	return s.describe(def)
}

// DetectFailure is a candidate that did not verify.
type DetectFailure struct {
	ID     string `json:"id"`
	Kind   string `json:"kind,omitempty"`
	Source string `json:"source"`
	Path   string `json:"path,omitempty"`
	Label  string `json:"label"`
	Error  string `json:"error"`
	Docs   string `json:"docs,omitempty"`
}

// AgentSetup is the desk's help for a host with no agent: what may be
// installed from here, and the adapters' setup guides.
type AgentSetup struct {
	Install []string    `json:"install,omitempty"` // "dun": the managed dun may be installed
	Docs    []AgentDocs `json:"docs,omitempty"`
}

// AgentDocs is a known agent's setup guide.
type AgentDocs struct {
	Kind  string `json:"kind"`
	Title string `json:"title"`
	URL   string `json:"url"`
}

// DetectAnswer is what /agents adds with detection on. Exported: huma
// leaves an unexported embedded struct out of the schema, so the ops
// answering agentsAnswer would lose its fields.
type DetectAnswer struct {
	Default  string          `json:"defaultAgent,omitempty"`
	Failed   []DetectFailure `json:"failed,omitempty"`
	Setup    *AgentSetup     `json:"agentSetup,omitempty"`
	Install  *InstallStatus  `json:"install,omitempty"`
	Detected *time.Time      `json:"detected,omitempty"`
	Updates  *UpdatesSummary `json:"updates,omitempty"` // updates.go
	// Dund is the host's dund (setup.go): not up, the gateway is in setup
	// mode and lists no agent. Nil from a gateway that does not need dund.
	Dund *DundStatus `json:"dund,omitempty"`
}

// installStatus is the managed dun's install, if one was asked for.
func (s *Server) installStatus() *InstallStatus {
	s.dmu.Lock()
	defer s.dmu.Unlock()
	if s.det == nil || s.det.install.State == "" {
		return nil
	}
	in := s.det.install
	return &in
}

// fillDetection adds the detection's view to /agents' answer: each served
// agent's row, the default first; what failed; the install (inst, read by
// the caller before it listed the agents).
func (s *Server) fillDetection(ctx context.Context, ans *agentsAnswer, inst *InstallStatus) {
	rows, def, on := s.detected(ctx)
	if !on {
		return
	}
	byID := map[string]int{}
	for i, a := range ans.Agents {
		byID[a.Name] = i
	}
	var out []AgentInfo
	for _, r := range rows {
		i, ok := byID[r.ID]
		if !ok {
			if !r.OK() && r.Source != SourceConfig {
				ans.Failed = append(ans.Failed, DetectFailure{ID: r.ID, Kind: r.Kind, Source: r.Source, Path: r.Path, Label: r.Label, Error: r.Error, Docs: r.Docs})
			}
			continue
		}
		info := ans.Agents[i]
		info.Kind, info.Title, info.Version, info.Path, info.Source = r.Kind, r.Title, r.Version, r.Path, r.Source
		if info.Title == "" {
			info.Title = r.Name
		}
		info.Label, info.Build, info.Error, info.Setup, info.Docs = r.Label, r.Build, r.Error, r.Setup, r.Docs
		// dun's model is read per request (dunModelStatus); the note was
		// the detection's. A model set up since (the desk's setup) drops
		// it, so the agent shows configured without a re-detection.
		if info.Dun != nil && info.Dun.Configured {
			info.Setup = ""
		}
		info.Default = r.ID == def
		if a := s.agent(r.ID); a != nil {
			info.Bridges = s.bridgeStatus(a) // bridges.go
		}
		out = append(out, info)
		delete(byID, r.ID)
	}
	ans.Agents = out
	if out == nil {
		ans.Agents = []AgentInfo{}
	}
	ans.Default = def
	s.dmu.Lock()
	at := s.det.at
	ans.Detected = &at
	s.dmu.Unlock()
	ans.Install = inst
	st := &AgentSetup{}
	if m := s.managed; m != nil && len(m.Keys) > 0 && m.ManifestURL != "" {
		st.Install = []string{"dun"}
	}
	for _, k := range s.det.d.Table {
		if k.Kind != "dun" && k.Docs != "" {
			st.Docs = append(st.Docs, AgentDocs{Kind: k.Kind, Title: k.Title, URL: k.Docs})
		}
	}
	ans.Setup = st
}

// serveAgentsAction serves POST /agents/{refresh,default,follow,install}
// (agentsDo; each a mutation too, apiops.go).
func (s *Server) serveAgentsAction(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.gate(w, r); !ok {
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "POST", http.StatusMethodNotAllowed)
		return
	}
	if e := s.detectionOff(); e != nil {
		e.write(w)
		return
	}
	var body agentAct
	b, _ := io.ReadAll(io.LimitReader(r.Body, 4096))
	if len(strings.TrimSpace(string(b))) > 0 && json.Unmarshal(b, &body) != nil {
		http.Error(w, "a JSON object", http.StatusBadRequest)
		return
	}
	act := strings.TrimPrefix(r.URL.Path, "/agents/")
	if !slices.Contains(agentActs, act) {
		http.NotFound(w, r)
		return
	}
	ans, e := s.agentsDo(r.Context(), act, body)
	if e != nil {
		e.write(w)
		return
	}
	writeJSON(w, http.StatusOK, ans)
}

// agentActs are POST /agents/<act>'s acts.
var agentActs = []string{"refresh", "default", "follow", "install"}

// agentAct is an act's body: default's and follow's id (an agent),
// install's kind ("dun").
type agentAct struct {
	ID   string `json:"id,omitempty"`
	Kind string `json:"kind,omitempty"`
}

// detectionOff is the 404 of a gateway with agent detection off.
func (s *Server) detectionOff() *opErr {
	s.dmu.Lock()
	on := s.det != nil
	s.dmu.Unlock()
	if !on {
		return &opErr{http.StatusNotFound, "agent detection is off on this gateway"}
	}
	return nil
}

// agentsDo does act, then answers what GET /agents answers.
func (s *Server) agentsDo(ctx context.Context, act string, body agentAct) (agentsAnswer, *opErr) {
	if e := s.detectionOff(); e != nil {
		return agentsAnswer{}, e
	}
	switch act {
	case "refresh":
		ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
		s.RefreshAgents(ctx, LookRetry)
	case "default":
		if err := s.SetDefaultAgent(body.ID); err != nil {
			return agentsAnswer{}, &opErr{http.StatusBadRequest, err.Error()}
		}
	case "follow":
		if s.agent(body.ID) == nil {
			return agentsAnswer{}, &opErr{http.StatusBadRequest, "no agent " + body.ID}
		}
		ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
		s.detected(ctx)
		s.followBridges(body.ID)
	case "install":
		if body.Kind != "dun" {
			return agentsAnswer{}, &opErr{http.StatusBadRequest, `{"kind": "dun"}: dun is what dun-acp installs`}
		}
		if err := s.startInstall(); err != nil {
			return agentsAnswer{}, &opErr{http.StatusConflict, err.Error()}
		}
	default:
		return agentsAnswer{}, &opErr{http.StatusNotFound, "no agents act " + act}
	}
	return s.agentsAnswer(ctx), nil
}

// SetDefaultAgent makes id the agent New session starts with on this host
// ("" goes back to the fallback: the managed dun, else the first found).
func (s *Server) SetDefaultAgent(id string) error {
	s.dmu.Lock()
	var rows []Detected
	if s.det != nil {
		rows = s.det.rows
	}
	s.dmu.Unlock()
	if err := SaveDefaultSetting(s.Home, id, rows); err != nil {
		return err
	}
	s.dmu.Lock()
	if s.det != nil {
		s.det.def = DefaultAgent(id, s.det.rows)
		sortRows(s.det.rows, s.det.def)
	}
	s.dmu.Unlock()
	return nil
}

// startInstall installs the managed dun in the background; /agents says
// how it goes, and a detection after it serves it.
func (s *Server) startInstall() error {
	s.dmu.Lock()
	defer s.dmu.Unlock()
	if s.managed == nil || len(s.managed.Keys) == 0 || s.managed.ManifestURL == "" {
		return ErrNoRelease
	}
	if s.det.install.State == "running" {
		return errors.New("an install is already running")
	}
	s.det.install = InstallStatus{Kind: "dun", State: "running"}
	go s.runInstall()
	return nil
}

func (s *Server) runInstall() {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	progress := func(done, total int64) {
		s.dmu.Lock()
		s.det.install.Done, s.det.install.Total = done, total
		s.dmu.Unlock()
	}
	res, err := s.managed.Install(ctx, progress)
	s.dmu.Lock()
	st := InstallStatus{Kind: "dun", State: "done", Version: res.To, Done: s.det.install.Done, Total: s.det.install.Total, At: time.Now().UTC()}
	s.dmu.Unlock()
	switch {
	case err != nil:
		st.State, st.Error = "failed", err.Error()
		s.Logf("dun-acp: installing the managed dun: %v", err)
	case !res.Staged:
		st.Version, _, _ = s.managed.Current()
		s.Logf("dun-acp: the managed dun %s is the newest release", st.Version)
	default:
		s.Logf("dun-acp: installed the managed dun %s at %s (signed manifest verified, sha256 matched)", res.To, s.managed.DunPath(res.To))
	}
	s.RefreshAgents(ctx, LookAnswer)
	s.dmu.Lock()
	s.det.install = st
	s.dmu.Unlock()
}
