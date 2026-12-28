package acpgw

// What a host's window says of the host that /agents does not
// (docs/dun-acp.md "A window per host"): since when this gateway runs,
// its MCP servers (the global scope, mcp.json, every session's on this
// host) with their health, and which of its agents are hidden. A hidden
// agent is still served (its sessions stay); the desk leaves it out of
// New session and the switcher. Hiding is kept in the gateway's home,
// agents-hidden.json, so every desk of the host sees it.
//
//	GET  /host          hostAnswer
//	POST /host/hide     {"id": agent, "hidden": bool}: hostAnswer
//	POST /host/model-check {"url", "key"}: whether the provider takes the key
//	GET  /host/local-models: model servers listening on this machine
//	POST /host/upgrade  dun-acp's own update once no turn is in flight:
//	                    running work finishes its turn, then the gateway
//	                    restarts into the new build (the sessions come
//	                    back from their logs); hostAnswer.upgrade says so
//
// A new file, so the systems wiring beside it in server.go and hosts.go is
// left alone: server.go has the two routes, AgentInfo its Hidden.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/iodesystems/dun/internal/datapolicy"
	"github.com/iodesystems/dun/internal/dunconfig"
	"github.com/iodesystems/dun/internal/fsutil"
	"github.com/iodesystems/dun/internal/mcpx/protocol"
)

// gwStarted is when this gateway's process started: its uptime.
var gwStarted = time.Now()

// hiddenFile is agents-hidden.json in the gateway's home: {"hidden": [id]}.
const hiddenFile = "agents-hidden.json"

type hiddenSettings struct {
	Hidden []string `json:"hidden"`
}

// HiddenAgents is the agents hidden on this host, by id.
func HiddenAgents(home string) map[string]bool {
	out := map[string]bool{}
	if home == "" {
		return out
	}
	var st hiddenSettings
	if b, err := os.ReadFile(filepath.Join(home, hiddenFile)); err == nil {
		_ = json.Unmarshal(b, &st)
	}
	for _, id := range st.Hidden {
		out[id] = true
	}
	return out
}

// ErrHideDefault refuses hiding the agent New session starts with.
var ErrHideDefault = errors.New("the default cannot be hidden: star another first")

// hideMu makes a hide's read and write one step.
var hideMu sync.Mutex

// SetHidden hides id (or shows it again). The default is refused: New
// session would start with an agent it does not offer.
func (s *Server) SetHidden(ctx context.Context, id string, hidden bool) error {
	if !ValidName(id) {
		return fmt.Errorf("%w: %q", ErrNoSuchAgent, id)
	}
	if s.Home == "" {
		return errors.New("the gateway has no home to keep it in")
	}
	if hidden {
		if _, def, on := s.detected(ctx); on && def == id {
			return ErrHideDefault
		}
	}
	hideMu.Lock()
	defer hideMu.Unlock()
	cur := HiddenAgents(s.Home)
	if hidden {
		cur[id] = true
	} else {
		delete(cur, id)
	}
	st := hiddenSettings{Hidden: []string{}}
	for k := range cur {
		st.Hidden = append(st.Hidden, k)
	}
	slices.Sort(st.Hidden)
	b, _ := json.MarshalIndent(st, "", "  ")
	return fsutil.WriteAtomic(filepath.Join(s.Home, hiddenFile), append(b, '\n'), 0o600)
}

// HostMCP is one of the host's MCP servers, as its window lists it.
type HostMCP struct {
	ID          string `json:"id"`
	Transport   string `json:"transport"`      // stdio, http, podman, dun (dun's own server of that id), host (another host's, shared: From)
	From        string `json:"from,omitempty"` // a host-provided server's host`
	Via         string `json:"via"`            // inline (in the agent's list) or mcpx (dunctl mcp)
	On          bool   `json:"on"`
	State       string `json:"state"`          // mcpx's: running, stopped, starting, failed, missing, off; "" not known (an inline one runs in each session)
	Auth        string `json:"auth,omitempty"` // needs_login when it must be signed in to again
	Error       string `json:"error,omitempty"`
	Tools       int    `json:"tools,omitempty"`
	Description string `json:"description,omitempty"`
}

type hostAnswer struct {
	Host    string    `json:"host"`
	Started time.Time `json:"started"`
	Hidden  []string  `json:"hidden"`
	MCP     []HostMCP `json:"mcp"`
	// MCPError is why the servers could not be read (a broken mcp.json).
	MCPError string `json:"mcpError,omitempty"`
	// Turns is how many sessions have a turn in flight now.
	Turns int `json:"turns"`
	// Upgrade is a pending POST /host/upgrade, while it waits.
	Upgrade *hostUpgrade `json:"upgrade,omitempty"`
	// Providers are dun's on this host (its config's), for the window's
	// Providers rows and the Share… dialog. No URL and no key: where it
	// is and whether a key is saved.
	Providers []HostProvider `json:"providers"`
	// Isolation is which user the gateway runs as (trust.go): the host
	// window's line, the security overview's first.
	Isolation Isolation `json:"isolation"`
	// Outbox is the host's outbox default for a session that names none
	// (outboxtoggle.go): the picker's "host's default" says which.
	Outbox bool `json:"outbox"`
}

// HostProvider is one of dun's providers on this host, as its window
// lists it (docs/dun-acp.md "Sharing between hosts").
type HostProvider struct {
	Name string `json:"name"`
	// Kind is "" (an OpenAI-compatible endpoint) or "peer" (another host
	// shares it with this one: Name is "<host>:<provider>").
	Kind string `json:"kind,omitempty"`
	// At is the endpoint's host name ("" for a peer provider).
	At string `json:"at,omitempty"`
	// Local: the endpoint is on this machine's loopback.
	Local bool `json:"local,omitempty"`
	// Key: a key is saved for it (the key itself is never said).
	Key bool `json:"key,omitempty"`
	// Active: dun's main model is on it.
	Active bool `json:"active,omitempty"`
	// ZDR is how it honours zero data retention, by dun's rules on this
	// host (datapolicy.HowOf): "openrouter", "gateway", "local", "shared"
	// (a peer provider: its owner decides), or "none" it cannot.
	ZDR string `json:"zdr,omitempty"`
	// Blessed: the person blessed the whole provider; BlessedModels the
	// models blessed one by one (POST /providers/bless).
	Blessed       bool     `json:"blessed,omitempty"`
	BlessedModels []string `json:"blessedModels,omitempty"`
}

// hostProviders is dun's providers, from dun's own config ($DUN_HOME).
func hostProviders() []HostProvider {
	c := dunconfig.LoadConfig()
	out := []HostProvider{}
	for _, p := range c.ProviderList() {
		h := hostProvider(p, c.Provider)
		out = append(out, h)
	}
	return out
}

// hostProvider is p as the host window lists it.
func hostProvider(p dunconfig.ProviderConfig, active string) HostProvider {
	h := HostProvider{Name: p.Name, Active: p.Name == active, ZDR: dunconfig.FirstNonEmpty(datapolicy.HowOf(p), "none"),
		Blessed: p.Blessed, BlessedModels: p.BlessedModels}
	if p.Kind == dunconfig.ProviderPeer {
		h.Kind = dunconfig.ProviderPeer
	} else {
		h.At = dunconfig.HostName(p.URL)
		h.Local = isLoopbackHost(h.At)
		h.Key = p.Key != ""
	}
	return h
}

// hostUpgrade is an upgrade waiting for the turns in flight to end.
type hostUpgrade struct {
	State string    `json:"state"` // waiting, started, failed
	Since time.Time `json:"since"`
	Error string    `json:"error,omitempty"`
}

// upgradeTick is how often a waiting upgrade looks at the turns again.
var upgradeTick = 2 * time.Second

// upgradeLimit is how long it waits at most: past it, it upgrades anyway.
var upgradeLimit = 2 * time.Hour

var (
	upgradeMu sync.Mutex
	upgrades  = map[*Server]*hostUpgrade{}
)

// turnsInFlight is how many of the served sessions have a turn running.
func (s *Server) turnsInFlight() int {
	n := 0
	for _, a := range s.agentList() {
		a.mu.Lock()
		for _, ss := range a.sessions {
			if ss.prompting {
				n++
			}
		}
		a.mu.Unlock()
	}
	return n
}

// upgradeWhenIdle starts dun-acp's own update once no turn is in flight
// (or upgradeLimit passed): a turn is not cut by the restart.
func (s *Server) upgradeWhenIdle() error {
	g := s.updates()
	if g == nil || g.cfg.RunSelf == nil {
		return errNoSelfUpdate
	}
	upgradeMu.Lock()
	if u := upgrades[s]; u != nil && u.State == "waiting" {
		upgradeMu.Unlock()
		return nil
	}
	u := &hostUpgrade{State: "waiting", Since: time.Now().UTC()}
	upgrades[s] = u
	upgradeMu.Unlock()
	go func() {
		t := time.NewTicker(upgradeTick)
		defer t.Stop()
		for s.turnsInFlight() > 0 && time.Since(u.Since) < upgradeLimit {
			<-t.C
		}
		err := g.cfg.RunSelf()
		upgradeMu.Lock()
		defer upgradeMu.Unlock()
		if err != nil {
			u.State, u.Error = "failed", err.Error()
			s.Logf("dun-acp: the upgrade did not start: %v", err)
			return
		}
		u.State = "started"
	}()
	return nil
}

var errNoSelfUpdate = errors.New("no update timer to start here: run dun-acp update")

func (s *Server) hostAnswer() hostAnswer {
	ans := hostAnswer{Host: s.Name, Started: gwStarted, Hidden: []string{}, MCP: []HostMCP{}}
	for id := range HiddenAgents(s.Home) {
		ans.Hidden = append(ans.Hidden, id)
	}
	slices.Sort(ans.Hidden)
	ans.Turns = s.turnsInFlight()
	upgradeMu.Lock()
	if u := upgrades[s]; u != nil {
		c := *u
		ans.Upgrade = &c
	}
	upgradeMu.Unlock()
	ans.Providers = hostProviders()
	ans.Isolation = s.isolation()
	ans.Outbox = outboxDefaultOn()
	ms, err := s.hostMCP()
	if err != nil {
		ans.MCPError = err.Error()
	}
	if ms != nil {
		ans.MCP = ms
	}
	return ans
}

// hostMCP is the global scope's servers, each with what is known of it
// here: an mcpx one's state is the gateway's runner's (it runs them); an
// inline one is started by each session's agent, so its state is not
// known here, only whether its command is installed.
func (s *Server) hostMCP() ([]HostMCP, error) {
	if s.mcpx == nil {
		return nil, nil
	}
	g, err := s.mcpStore.global()
	if err != nil {
		return nil, err
	}
	var out []HostMCP
	for _, r := range s.mcpStore.hosted(resolveServers(g)) {
		if r.ID == sysServerName {
			continue // the built-in server's switch (sysmcp.go): not a server to offer
		}
		m := HostMCP{ID: r.ID, On: r.IsOn, Via: ViaMCPX, Description: r.Description}
		if r.Inline {
			m.Via = ViaInline
		}
		hostedOn, hosted := strings.CutPrefix(r.DefScope, scopeHosted)
		switch {
		case hosted:
			m.Transport, m.From = "host", hostedOn
		case r.DefScope == "":
			m.Transport = "dun"
		case r.URL != "":
			m.Transport = "http"
		case r.Image != "":
			m.Transport = "podman"
		default:
			m.Transport = "stdio"
		}
		switch {
		case !r.IsOn:
			m.State = protocol.StateOff
		case r.DefScope == "" || hosted:
			// dun's server (dund or dun's config has it), or another
			// host's (it runs there): not probed here.
		default:
			sp := s.mcpx.spec(r)
			if sp.URL == "" && sp.Command != "" {
				if _, err := exec.LookPath(sp.Command); err != nil {
					m.State, m.Error = protocol.StateMissing, redactSpec(sp, err.Error())
					break
				}
			}
			if r.Inline {
				break
			}
			var ps protocol.Server
			s.mcpx.runner.state(&ps, sp)
			m.State, m.Error, m.Tools = ps.State, ps.Error, ps.Tools
			if needsLogin(ps.Error) {
				m.Auth = protocol.AuthNeedsLogin
			}
		}
		out = append(out, m)
	}
	return out, nil
}

// needsLogin reads a failed start as an expired or refused credential.
func needsLogin(why string) bool {
	w := strings.ToLower(why)
	return strings.Contains(w, "401") || strings.Contains(w, "unauthorized") || strings.Contains(w, "403") || strings.Contains(w, "token expired")
}

func (s *Server) serveHostInfo(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.gate(w, r); !ok {
		return
	}
	if r.URL.Path == "/host/sandboxes" || r.URL.Path == "/host/profiles" { // profiles: deprecated, its name before 2026-12-17
		s.serveSandboxes(w, r) // sandbox.go
		return
	}
	if strings.HasPrefix(r.URL.Path, "/host/trust") {
		s.serveTrust(w, r)
		return
	}
	switch r.URL.Path {
	case "/host":
		writeJSON(w, http.StatusOK, s.hostAnswer())
		return
	case "/host/local-models":
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		writeJSON(w, http.StatusOK, map[string]any{"servers": localModels(ctx, localModelPorts)})
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "POST", http.StatusMethodNotAllowed)
		return
	}
	b, _ := io.ReadAll(io.LimitReader(r.Body, 8192))
	switch r.URL.Path {
	case "/host/upgrade":
		ans, e := s.upgradeHost()
		if e != nil {
			e.write(w)
			return
		}
		writeJSON(w, http.StatusOK, ans)
	case "/host/hide":
		var body hideArgs
		if json.Unmarshal(b, &body) != nil {
			http.Error(w, `{"id": agent, "hidden": bool}`, http.StatusBadRequest)
			return
		}
		ans, e := s.hideAgent(r.Context(), body)
		if e != nil {
			e.write(w)
			return
		}
		writeJSON(w, http.StatusOK, ans)
	case "/host/model-check":
		var body modelCheckArgs
		if json.Unmarshal(b, &body) != nil {
			http.Error(w, `{"url", "key"}`, http.StatusBadRequest)
			return
		}
		writeJSON(w, http.StatusOK, modelCheckFor(r.Context(), body))
	default:
		http.NotFound(w, r)
	}
}

// upgradeHost is POST /host/upgrade and the mutation upgradeHost: an
// upgrade once the turns in flight end, then the host's answer.
func (s *Server) upgradeHost() (hostAnswer, *opErr) {
	if err := s.upgradeWhenIdle(); err != nil {
		return hostAnswer{}, &opErr{http.StatusConflict, err.Error()}
	}
	return s.hostAnswer(), nil
}

// hideArgs is POST /host/hide's body and the mutation hideAgent's.
type hideArgs struct {
	ID     string `json:"id"`
	Hidden bool   `json:"hidden"`
}

// hideAgent hides or shows agent id in New session's list, then the
// host's answer.
func (s *Server) hideAgent(ctx context.Context, b hideArgs) (hostAnswer, *opErr) {
	if err := s.SetHidden(ctx, b.ID, b.Hidden); err != nil {
		code := http.StatusBadRequest
		if errors.Is(err, ErrHideDefault) {
			code = http.StatusConflict
		}
		return hostAnswer{}, &opErr{code, err.Error()}
	}
	return s.hostAnswer(), nil
}

// modelCheckArgs is POST /host/model-check's body and the mutation
// checkModel's: a provider's URL and a key to try.
type modelCheckArgs struct {
	URL string `json:"url"`
	Key string `json:"key"`
}

// modelCheckFor asks the provider, up to 10 s.
func modelCheckFor(ctx context.Context, b modelCheckArgs) ModelCheck {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return checkModel(ctx, b.URL, b.Key)
}

// ModelCheck is what a provider said to its models list with a key.
type ModelCheck struct {
	OK bool `json:"ok"`
	// Refused: the provider answered and turned the key down (401, 403).
	Refused bool     `json:"refused,omitempty"`
	Models  []string `json:"models,omitempty"`
	Error   string   `json:"error,omitempty"`
}

// checkModel asks an OpenAI-style provider at base for its models with
// key (none: no Authorization). The key goes only to that URL; it is not
// kept or logged.
func checkModel(ctx context.Context, base, key string) ModelCheck {
	u, err := url.Parse(strings.TrimSpace(base))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return ModelCheck{Error: "the URL must be an http(s) endpoint"}
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(u.String(), "/")+"/models", nil)
	if key = strings.TrimSpace(key); key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return ModelCheck{Error: "no answer from " + u.Host + ": " + shortErr(err)}
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return ModelCheck{Refused: true, Error: fmt.Sprintf("the provider refused the key (%d)", resp.StatusCode)}
	}
	if resp.StatusCode != http.StatusOK {
		return ModelCheck{Error: fmt.Sprintf("%s/models answered %d", u.Host, resp.StatusCode)}
	}
	return ModelCheck{OK: true, Models: modelIDs(resp.Body)}
}

func shortErr(err error) string {
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	return err.Error()
}

// modelIDs reads {"data": [{"id"}]} (OpenAI) or {"models": [{"name"}]} (Ollama's /api/tags), at most 50.
func modelIDs(r io.Reader) []string {
	var j struct {
		Data   []struct{ ID string }   `json:"data"`
		Models []struct{ Name string } `json:"models"`
	}
	_ = json.NewDecoder(io.LimitReader(r, 1<<20)).Decode(&j)
	var out []string
	for _, d := range j.Data {
		if d.ID != "" {
			out = append(out, d.ID)
		}
	}
	for _, m := range j.Models {
		if m.Name != "" {
			out = append(out, m.Name)
		}
	}
	if len(out) > 50 {
		out = out[:50]
	}
	return out
}

// LocalModel is a model server listening on this machine's loopback.
type LocalModel struct {
	Name   string   `json:"name"` // what it usually is on that port
	URL    string   `json:"url"`  // its OpenAI-style base, for dun's provider URL
	Models []string `json:"models"`
}

// localModelPorts are the usual local servers' ports, with their names.
var localModelPorts = []struct {
	Port int
	Name string
}{{11434, "Ollama"}, {1234, "LM Studio"}, {8080, "llama.cpp"}, {8000, "vLLM"}}

// localModels asks each port's /v1/models on 127.0.0.1, at once; those
// that answer with a list are found.
func localModels(ctx context.Context, ports []struct {
	Port int
	Name string
}) []LocalModel {
	found := make([]*LocalModel, len(ports))
	var wg sync.WaitGroup
	for i, p := range ports {
		wg.Add(1)
		go func() {
			defer wg.Done()
			base := fmt.Sprintf("http://127.0.0.1:%d/v1", p.Port)
			c, cancel := context.WithTimeout(ctx, 700*time.Millisecond)
			defer cancel()
			if mc := checkModel(c, base, ""); mc.OK && len(mc.Models) > 0 {
				found[i] = &LocalModel{Name: p.Name, URL: base, Models: mc.Models}
			}
		}()
	}
	wg.Wait()
	out := []LocalModel{}
	for _, f := range found {
		if f != nil {
			out = append(out, *f)
		}
	}
	return out
}
