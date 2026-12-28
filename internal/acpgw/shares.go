package acpgw

// Sharing between hosts, for the desk (docs/dun-acp.md "Sharing between
// hosts"): what this host offers and is offered, with use and latency,
// read from dund's share listener (internal/hostshare's control API); and
// which scopes use a host-provided MCP server, and in which mode, from
// this gateway's own scope files. A provider shared with this host is
// used host-wide, in dun's config, which dund writes.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/iodesystems/dun/internal/shareroute"
)

// The scopes a use applies at, as the desk names them.
const (
	useHost    = "host"    // every session on this host: mcp.json
	useFolder  = "folder"  // one folder: mcp-projects/<hash>.json
	useSession = "session" // one session: its .mcp.json
)

// The modes, as the desk names them.
const (
	modeScripted = "scripted" // via mcpx: reached from bash (dunctl mcp)
	modeInline   = "inline"   // via inline: its tools in the tool list
)

// shareUse is one scope's use of a host-provided server or provider.
type shareUse struct {
	ID      string `json:"id"` // "<host>:<name>"
	Kind    string `json:"kind"`
	Host    string `json:"host"`
	Name    string `json:"name"`
	Scope   string `json:"scope"`
	Path    string `json:"path,omitempty"`
	Agent   string `json:"agent,omitempty"`
	Session string `json:"session,omitempty"`
	// Mode is scripted or inline; "" leaves it to the scope below.
	Mode string `json:"mode,omitempty"`
	On   bool   `json:"on"`
}

// sharesAnswer is GET /shares: dund's state, as its control API says it
// (host, offers, received), and the uses.
type sharesAnswer struct {
	Host string `json:"host"`
	// System: the host is in a system, so an offer is the system's change
	// (POST /shares/offers/check, then the desk's approval); false, PUT
	// /shares/offers records it on the host.
	System   bool            `json:"system"`
	Offers   json.RawMessage `json:"offers"`
	Received json.RawMessage `json:"received"`
	Uses     []shareUse      `json:"uses"`
	// Error is why dund's part is missing (it is not running).
	Error string `json:"error,omitempty"`
}

// shareCall is one call to dund's share control API.
func (s *Server) shareCall(ctx context.Context, method, path string, body []byte) (int, []byte, error) {
	f, err := shareroute.Load(s.mcpStore.dunHome())
	if err != nil {
		return 0, nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, f.ControlURL(path), bytes.NewReader(body))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Authorization", "Bearer "+f.Token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("dund's share listener: %w", err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	return resp.StatusCode, b, err
}

// relayShare answers with dund's answer to the same call.
func (s *Server) relayShare(w http.ResponseWriter, r *http.Request, path string) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	st, b, err := s.shareCall(r.Context(), r.Method, path, body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
		return
	}
	if st == http.StatusOK {
		w.Header().Set("Content-Type", "application/json")
	}
	w.WriteHeader(st)
	_, _ = w.Write(b)
}

func (s *Server) serveShares(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.gate(w, r); !ok {
		return
	}
	rest := strings.Trim(strings.TrimPrefix(r.URL.Path, "/shares"), "/")
	seg := strings.Split(rest, "/")
	switch {
	case rest == "" && r.Method == http.MethodGet:
		writeJSON(w, http.StatusOK, s.sharesState(r.Context()))
	case rest == "offers" && r.Method == http.MethodPut:
		s.relayShare(w, r, "offers")
	case rest == "offers/check" && r.Method == http.MethodPost:
		s.relayShare(w, r, "offers/check")
	case len(seg) == 3 && seg[0] == "offers" && r.Method == http.MethodDelete:
		s.relayShare(w, r, "offers/"+url.PathEscape(seg[1])+"/"+url.PathEscape(seg[2]))
	case rest == "use" && (r.Method == http.MethodPut || r.Method == http.MethodDelete):
		s.serveShareUse(w, r)
	default:
		http.Error(w, "GET /shares; PUT /shares/offers; POST /shares/offers/check; DELETE /shares/offers/<kind>/<name>; PUT or DELETE /shares/use", http.StatusNotFound)
	}
}

func (s *Server) sharesState(ctx context.Context) sharesAnswer {
	ans := sharesAnswer{Host: s.Name, Offers: json.RawMessage("[]"), Received: json.RawMessage("[]"), Uses: s.mcpUses()}
	st, b, err := s.shareCall(ctx, http.MethodGet, "state", nil)
	if err == nil && st != http.StatusOK {
		err = fmt.Errorf("dund: %d %s", st, strings.TrimSpace(string(b)))
	}
	if err != nil {
		ans.Error = err.Error()
		return ans
	}
	var d struct {
		Host     string          `json:"host"`
		System   bool            `json:"system"`
		Offers   json.RawMessage `json:"offers"`
		Received json.RawMessage `json:"received"`
	}
	if err := json.Unmarshal(b, &d); err != nil {
		ans.Error = err.Error()
		return ans
	}
	ans.System, ans.Offers, ans.Received = d.System, d.Offers, d.Received
	// The providers this host uses: host-wide, in dun's config.
	var rs []struct {
		Offers []struct {
			ID   string `json:"id"`
			Kind string `json:"kind"`
			Name string `json:"name"`
			Used bool   `json:"used"`
		} `json:"offers"`
		Host string `json:"host"`
	}
	_ = json.Unmarshal(d.Received, &rs)
	for _, r := range rs {
		for _, o := range r.Offers {
			if o.Kind == "provider" && o.Used {
				ans.Uses = append(ans.Uses, shareUse{ID: o.ID, Kind: "provider", Host: r.Host, Name: o.Name, Scope: useHost, On: true})
			}
		}
	}
	return ans
}

// SystemChanged tells dund the system's log changed (POST /share/system):
// it takes its offers from the fold again, so an approved offer or
// withdrawal takes effect on this host as soon as the log here has it.
// dund not running is not an error: it reads the log when it starts.
func (s *Server) SystemChanged(ctx context.Context) {
	if st, b, err := s.shareCall(ctx, http.MethodPost, "system", nil); err == nil && st != http.StatusOK {
		log.Printf("dun-acp: dund did not take the system's offers: %d %s", st, strings.TrimSpace(string(b)))
	}
}

// mcpUses is every scope's naming of a host-provided MCP server.
func (s *Server) mcpUses() []shareUse {
	st := s.mcpStore
	out := []shareUse{}
	add := func(c *ScopeConfig, scope, path, agent, sid string) {
		if c == nil {
			return
		}
		for _, e := range c.Servers {
			host, name, ok := shareroute.Split(e.ID)
			if !ok {
				continue
			}
			u := shareUse{ID: e.ID, Kind: "mcp", Host: host, Name: name, Scope: scope, Path: path, Agent: agent, Session: sid,
				On: e.On == nil || *e.On}
			switch e.Via {
			case ViaInline:
				u.Mode = modeInline
			case ViaMCPX:
				u.Mode = modeScripted
			}
			out = append(out, u)
		}
	}
	if g, err := st.global(); err == nil {
		add(g, useHost, "", "", "")
	}
	for _, p := range st.projects() {
		add(p, useFolder, p.Path, "", "")
	}
	if h := st.home(); h != "" {
		files, _ := filepath.Glob(filepath.Join(h, "logs", "*", "*.mcp.json"))
		for _, f := range files {
			sid, err := url.PathUnescape(strings.TrimSuffix(filepath.Base(f), ".mcp.json"))
			if err != nil {
				continue
			}
			agent := filepath.Base(filepath.Dir(f))
			if c, err := st.read(f, ""); err == nil {
				add(c, useSession, "", agent, sid)
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// shareUseReq is PUT (use) or DELETE (stop using) /shares/use.
type shareUseReq struct {
	Kind    string `json:"kind"`                   // "mcp" or "provider"
	ID      string `json:"id"`                     // "<host>:<name>"
	Scope   string `json:"scope" required:"false"` // none for a provider
	Path    string `json:"path,omitempty"`
	Agent   string `json:"agent,omitempty"`
	Session string `json:"session,omitempty"`
	Mode    string `json:"mode,omitempty"` // scripted (the default) or inline
}

func (s *Server) serveShareUse(w http.ResponseWriter, r *http.Request) {
	var q shareUseReq
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&q); err != nil {
		http.Error(w, "the body is {kind, id, scope, path, agent, session, mode}: "+err.Error(), http.StatusBadRequest)
		return
	}
	u, e := s.shareUseDo(r.Context(), r.Method == http.MethodPut, q)
	if e != nil {
		e.write(w)
		return
	}
	writeJSON(w, http.StatusOK, u)
}

// shareUseDo is PUT (on) or DELETE /shares/use and the mutations useShare
// and stopShare: a paired host's provider or MCP server used here, or no
// more.
func (s *Server) shareUseDo(ctx context.Context, on bool, q shareUseReq) (shareUse, *opErr) {
	host, name, ok := shareroute.Split(q.ID)
	if !ok {
		return shareUse{}, &opErr{http.StatusBadRequest, fmt.Sprintf("id %q: <host>:<name>, a paired host's name and what it shares", q.ID)}
	}
	switch q.Kind {
	case "provider":
		if q.Scope != "" && q.Scope != useHost {
			return shareUse{}, &opErr{http.StatusBadRequest, "a provider is used host-wide (dun's config), not per folder or session"}
		}
		method := http.MethodDelete
		if on {
			method = http.MethodPut
		}
		st, b, err := s.shareCall(ctx, method, "providers/"+url.PathEscape(host)+"/"+url.PathEscape(name), nil)
		if err != nil {
			return shareUse{}, &opErr{http.StatusServiceUnavailable, err.Error()}
		}
		if st != http.StatusOK {
			return shareUse{}, &opErr{st, strings.TrimSpace(string(b))}
		}
		return shareUse{ID: q.ID, Kind: "provider", Host: host, Name: name, Scope: useHost, On: on}, nil
	case "mcp":
	default:
		return shareUse{}, &opErr{http.StatusBadRequest, "kind: mcp or provider"}
	}
	via := ""
	switch q.Mode {
	case "", modeScripted:
		via = ViaMCPX
	case modeInline:
		via = ViaInline
	default:
		return shareUse{}, &opErr{http.StatusBadRequest, "mode: scripted or inline"}
	}
	st := s.mcpStore
	var c *ScopeConfig
	var path, key string
	var err error
	switch q.Scope {
	case useHost:
		c, err = st.global()
		path, key = st.globalPath(), "global"
	case useFolder:
		if !filepath.IsAbs(q.Path) {
			return shareUse{}, &opErr{http.StatusBadRequest, "path: the folder's absolute path"}
		}
		dir := filepath.Clean(q.Path)
		c, err = st.projectAt(dir)
		path, key = st.projectPath(dir), "project:"+dir
	case useSession:
		if s.agent(q.Agent) == nil || q.Session == "" {
			return shareUse{}, &opErr{http.StatusBadRequest, "agent and session: a session of one of this host's agents"}
		}
		c, err = st.session(q.Agent, q.Session)
		path, key = st.sessionPath(q.Agent, q.Session), "session:"+q.Agent+"/"+q.Session
	default:
		return shareUse{}, &opErr{http.StatusBadRequest, "scope: host, folder or session"}
	}
	if err != nil {
		return shareUse{}, &opErr{http.StatusInternalServerError, err.Error()}
	}
	next := cloneScope(*c)
	var kept []ServerEntry
	for _, e := range next.Servers {
		if e.ID != q.ID {
			kept = append(kept, e)
		}
	}
	if on {
		t := true
		kept = append(kept, ServerEntry{ID: q.ID, On: &t, Via: via})
	}
	next.Servers = kept
	if q.Scope == useFolder && len(next.Servers) == 0 && strings.TrimSpace(next.Rules) == "" {
		next.Path = ""
	} else if q.Scope == useFolder {
		next.Path = filepath.Clean(q.Path)
	}
	if err := next.check(q.Scope); err != nil {
		return shareUse{}, &opErr{http.StatusBadRequest, err.Error()}
	}
	if err := st.write(path, key, &next); err != nil {
		return shareUse{}, &opErr{http.StatusInternalServerError, err.Error()}
	}
	s.mcpChanged()
	u := shareUse{ID: q.ID, Kind: "mcp", Host: host, Name: name, Scope: q.Scope, Path: q.Path, Agent: q.Agent, Session: q.Session, On: on}
	if on {
		u.Mode = q.Mode
		if u.Mode == "" {
			u.Mode = modeScripted
		}
	}
	return u, nil
}
