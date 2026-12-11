package acpgw

// The desk's MCP & rules panel (docs/dun-acp.md "MCP, mcpx and rules (as
// built)"): host-scoped, gated.
//
//	GET    /mcp/config[?agent=A&session=S&cwd=DIR]  every scope, secrets masked;
//	       with a session (or a folder), its scopes and what they resolve to
//	PUT    /mcp/global                     {servers, rules}
//	PUT    /mcp/project?path=DIR           {servers, rules}
//	DELETE /mcp/project?path=DIR
//	PUT    /mcp/session?agent=A&session=S  {servers, rules}
//
// A value sent back as the mask keeps the stored one, so the desk never
// holds a secret it did not type. A change reloads the live sessions it
// changes (Agent.reloadIfChanged).

import (
	"encoding/json"
	"io"
	"net/http"
	"os/exec"
	"path/filepath"
	"strings"
)

// mcpConfigAnswer is GET /mcp/config's answer.
type mcpConfigAnswer struct {
	Host     string         `json:"host"`
	Global   *ScopeConfig   `json:"global"`
	Projects []*ScopeConfig `json:"projects"`
	// For the session or folder asked: its project (nil: none yet; its
	// folder is then where one would go), its session scope, and the
	// servers resolved.
	Project     *ScopeConfig `json:"project,omitempty"`
	ProjectPath string       `json:"projectPath,omitempty"`
	Session     *ScopeConfig `json:"session,omitempty"`
	Resolved    []Resolved   `json:"resolved,omitempty"`
	// What the host has: dunctl for mcpx, podman for images.
	Dunctl bool `json:"dunctl"`
	Podman bool `json:"podman"`
}

func (s *Server) serveMCPConfig(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.gate(w, r); !ok {
		return
	}
	what := strings.TrimPrefix(r.URL.Path, "/mcp/")
	q := r.URL.Query()
	st := s.mcpStore
	switch {
	case what == "config" && r.Method == http.MethodGet:
		g, err := st.global()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		ans := mcpConfigAnswer{Host: s.Name, Global: masked(g), Projects: []*ScopeConfig{}, Dunctl: s.tools.get() != ""}
		_, perr := exec.LookPath("podman")
		ans.Podman = perr == nil
		for _, p := range st.projects() {
			ans.Projects = append(ans.Projects, masked(p))
		}
		agent, sid, cwd := q.Get("agent"), q.Get("session"), q.Get("cwd")
		if agent != "" && sid != "" {
			if a := s.agents[agent]; a != nil {
				a.mu.Lock()
				if ss := a.sessions[sid]; ss != nil && cwd == "" {
					cwd = ss.cwd
				}
				a.mu.Unlock()
			}
			if cwd == "" {
				if saved, _ := scanLogHeader(s, agent, sid); saved != "" {
					cwd = saved
				}
			}
			sc, err := st.session(agent, sid)
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			ans.Session = masked(sc)
		}
		if cwd != "" {
			p, err := st.project(cwd)
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			ans.Project = masked(p)
			ans.ProjectPath = filepath.Clean(cwd)
			if p != nil {
				ans.ProjectPath = p.Path
			}
			var sc *ScopeConfig
			if agent != "" && sid != "" {
				sc, _ = st.session(agent, sid)
			}
			for _, r := range resolveServers(g, p, sc) {
				ans.Resolved = append(ans.Resolved, Resolved{ServerEntry: ServerEntry{ID: r.ID, Description: r.Description, On: r.On, Via: r.Via,
					Command: r.Command, URL: r.URL, Image: r.Image}, IsOn: r.IsOn, Inline: r.Inline, DefScope: r.DefScope, OnScope: r.OnScope, ViaScope: r.ViaScope})
			}
		}
		writeJSON(w, http.StatusOK, ans)
	case (what == "global" || what == "project" || what == "session") && r.Method == http.MethodPut:
		b, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		var next ScopeConfig
		if err := json.Unmarshal(b, &next); err != nil {
			http.Error(w, "the body is {servers: [...], rules: \"...\"}: "+err.Error(), http.StatusBadRequest)
			return
		}
		if err := next.check(what); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		var old *ScopeConfig
		var path, key string
		switch what {
		case "global":
			old, err = st.global()
			path, key = st.globalPath(), "global"
			next.Path = ""
		case "project":
			dir := q.Get("path")
			if !filepath.IsAbs(dir) {
				http.Error(w, "path: a project's absolute folder", http.StatusBadRequest)
				return
			}
			dir = filepath.Clean(dir)
			old, err = st.projectAt(dir)
			path, key = st.projectPath(dir), "project:"+dir
			next.Path = dir
		case "session":
			agent, sid := q.Get("agent"), q.Get("session")
			if s.agents[agent] == nil || sid == "" {
				http.Error(w, "agent and session: a session of one of this host's agents", http.StatusBadRequest)
				return
			}
			old, err = st.session(agent, sid)
			path, key = st.sessionPath(agent, sid), "session:"+agent+"/"+sid
			next.Path = ""
		}
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		unmask(&next, old)
		if what == "project" && len(next.Servers) == 0 && strings.TrimSpace(next.Rules) == "" {
			next.Path = ""
		}
		if err := st.write(path, key, &next); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		s.mcpChanged()
		w.WriteHeader(http.StatusNoContent)
	case what == "project" && r.Method == http.MethodDelete:
		dir := q.Get("path")
		if !filepath.IsAbs(dir) {
			http.Error(w, "path: a project's absolute folder", http.StatusBadRequest)
			return
		}
		dir = filepath.Clean(dir)
		if err := st.write(st.projectPath(dir), "project:"+dir, &ScopeConfig{}); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		s.mcpChanged()
		w.WriteHeader(http.StatusNoContent)
	default:
		http.Error(w, "GET /mcp/config; PUT /mcp/global, /mcp/project?path=, /mcp/session?agent=&session=; DELETE /mcp/project?path=", http.StatusNotFound)
	}
}

// mcpChanged reloads the live sessions whose servers or instructions a
// change touched.
func (s *Server) mcpChanged() {
	for _, n := range s.names {
		go s.agents[n].reloadIfChanged()
	}
}

// scanLogHeader is a logged session's folder, "" when it has no log.
func scanLogHeader(s *Server, agent, sid string) (string, error) {
	if s.Home == "" || s.agents[agent] == nil {
		return "", nil
	}
	row, ok := scanLog(s.agents[agent].logs.path(sid))
	if !ok {
		return "", nil
	}
	return row.Cwd, nil
}
