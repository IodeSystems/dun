package acpgw

// The desk's Background section (docs/desk-sections.md "Background";
// docs/dun-acp.md "The Background section"): every active agent and every
// running command on this host, each with its owner session and since
// when.
//
//	GET /background → {host, items: [bgItem], dund?: {up, error?}}
//
// Host-scoped (/h/<host>/background is another host's), so a desk asks
// each host it reaches and shows them together. The kinds:
//
//   - engine: a dun engine dund runs (`dun sessions --all --json`, the
//     listing /sessions reuses): its session, state (busy, asking, idle),
//     since its last activity. Stop engine is _dunacp/session/stop_engine.
//   - agent: a sub-agent: a session dund hosts for a parent session (its
//     row's parent), listed while it works (busy or asking), or a running tool call of a session the gateway holds
//     that starts one (rawInput.subagent_type: Claude Code's Task).
//   - job: a background job (dun's /jobs) of a session the gateway holds,
//     as its `dun acp` last listed them (_meta.dun.jobs): command, owner
//     (main or child N), step. Kill and the output are _dun/job/kill and
//     _dun/job/output, the session's agent's (internal/acp jobctl.go).
//   - call: a tool call of a held session running longer than bgCallMin.
//     End call is _dun/tool/end.
//   - task: an owner the gateway runs for a plan step (dun-acp's tasks,
//     tasks.go) that holds a running slot.
//
// A held session's jobs and calls are listed only while its agent's
// process runs (and the calls only while a turn runs): the agent's list
// is gone with it. Live: the desk asks again as it polls, and when a
// _dunacp/sessions push says a held session changed.

import (
	"context"
	"net/http"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/iodesystems/dun/internal/plansvc"
)

// bgCallMin is how long a tool call runs before Background lists it.
var bgCallMin atomic.Int64

func init() { bgCallMin.Store(int64(30 * time.Second)) }

// bgItem is one row of /background.
type bgItem struct {
	Kind      string     `json:"kind"` // engine, agent, job, call, task, review
	Key       string     `json:"key"`  // stable across polls: the pin's key
	Agent     string     `json:"agent"`
	SessionID string     `json:"sessionId"` // the owner session, as the desk opens it
	Cwd       string     `json:"cwd,omitempty"`
	Title     string     `json:"title"`           // what runs: the command, the call, the brief, the last request
	Owner     string     `json:"owner,omitempty"` // the owner session's name
	Parent    string     `json:"parent,omitempty"`
	Step      string     `json:"step,omitempty"`  // the plan step it works
	State     string     `json:"state,omitempty"` // an engine's: busy, asking, idle
	Started   time.Time  `json:"started,omitzero"`
	Dund      bool       `json:"dund,omitempty"` // dund's session, not one this gateway holds
	Job       *bgJobRef  `json:"job,omitempty"`
	Call      *bgRefCall `json:"call,omitempty"`
}

type bgJobRef struct {
	ID    int    `json:"id"`
	Owner string `json:"owner"` // main, child N
}

type bgRefCall struct {
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
	Kind string `json:"kind,omitempty"`
	Args string `json:"args,omitempty"`
}

type bgAnswer struct {
	Host  string   `json:"host"`
	Items []bgItem `json:"items"`
	Dund  *bgDund  `json:"dund,omitempty"`
}

type bgDund struct {
	Up    bool   `json:"up"`
	Error string `json:"error,omitempty"`
}

func (s *Server) serveBackground(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.gate(w, r); !ok {
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		http.Error(w, "GET", http.StatusMethodNotAllowed)
		return
	}
	writeJSON(w, http.StatusOK, s.background(r.Context(), time.Now()))
}

// sessName is a held session's name: its title, else its folder's.
func sessName(title, cwd string) string {
	if title != "" {
		return title
	}
	if cwd != "" {
		return filepath.Base(cwd)
	}
	return ""
}

// background is what runs on this host at now.
func (s *Server) background(ctx context.Context, now time.Time) bgAnswer {
	return s.backgroundMin(ctx, now, time.Duration(bgCallMin.Load()))
}

// backgroundMin is background with the calls that have run least or
// more (downstream, stopall.go, lists every running call).
func (s *Server) backgroundMin(ctx context.Context, now time.Time, least time.Duration) bgAnswer {
	ans := bgAnswer{Host: s.Name, Items: []bgItem{}}
	held := map[string][2]string{} // a dun session's dund id -> the gateway's (agent, sid)
	names := map[string]string{}   // a dun session's dund id -> its name as the desk shows it (sessName)
	for _, a := range s.agentList() {
		if a == nil {
			continue
		}
		a.mu.Lock()
		for sid, ss := range a.sessions {
			if ss.agentID != "" {
				held[ss.agentID] = [2]string{a.Name, sid}
				names[ss.agentID] = sessName(ss.title, ss.cwd)
			}
			held[sid] = [2]string{a.Name, sid}
			names[sid] = sessName(ss.title, ss.cwd)
			if ss.proc == nil {
				continue
			}
			owner := sessName(ss.title, ss.cwd)
			base := bgItem{Agent: a.Name, SessionID: sid, Cwd: ss.cwd, Owner: owner}
			for _, j := range ss.bg.jobs {
				if j.State != "running" {
					continue
				}
				it := base
				it.Kind, it.Title, it.Step = "job", j.Cmd, j.Step
				it.Key = "job:" + a.Name + ":" + sid + ":" + j.Owner + ":" + strconv.Itoa(j.ID)
				it.Started, _ = time.Parse(time.RFC3339, j.Started)
				it.Job = &bgJobRef{ID: j.ID, Owner: j.Owner}
				ans.Items = append(ans.Items, it)
			}
			if !ss.prompting {
				continue
			}
			for _, c := range ss.bg.calls {
				if !c.Sub && now.Sub(c.Started) < least {
					continue
				}
				it := base
				it.Kind, it.Title, it.Started = "call", c.Title, c.Started
				if c.Sub {
					it.Kind, it.Parent = "agent", sid
					if c.Args != "" {
						it.Title = c.Args
					}
				}
				if it.Title == "" {
					it.Title = c.Name
				}
				it.Key = it.Kind + ":" + a.Name + ":" + sid + ":" + c.ID
				it.Call = &bgRefCall{ID: c.ID, Name: c.Name, Kind: c.Kind, Args: c.Args}
				ans.Items = append(ans.Items, it)
			}
		}
		a.mu.Unlock()
	}
	ans.Items = append(ans.Items, s.tasks.background()...)
	ans.Items = append(ans.Items, s.reviews.background()...) // reviews.go
	if a := s.dunAgent(ctx); a != nil {
		l := s.listDund(ctx, a, dundListN)
		ans.Dund = &bgDund{Up: l.up, Error: l.err}
		for _, r := range l.rows {
			if r.Status != "running" {
				continue
			}
			// A sub-agent's row runs as long as its parent's engine does:
			// it is in Background while it works (busy, or asking the
			// person), not once it has ended (idle).
			if r.Agent > 0 && r.State != "busy" && r.State != "asking" {
				continue
			}
			it := bgItem{Kind: "engine", Agent: a.Name, SessionID: r.ID, Cwd: r.Workspace, State: r.State,
				Title: oneLine(engineTitle(r.Last, names[r.ID]), 200), Owner: sessName("", r.Workspace), Dund: true}
			if h, ok := held[r.ID]; ok {
				it.Agent, it.SessionID, it.Dund = h[0], h[1], false
			}
			it.Started = r.LastActive
			if t, err := time.Parse(time.RFC3339, r.LastEventAt); err == nil {
				it.Started = t
			}
			if r.Agent > 0 { // an in-process sub-agent, under its parent (SpawnedBy)
				it.Kind, it.Parent = "agent", r.SpawnedBy
				if h, ok := held[r.SpawnedBy]; ok && h[0] == it.Agent {
					it.Parent = h[1] // the parent as the desk holds it: its window
				}
				if r.Title != "" {
					it.Title = oneLine(r.Title, 200)
				}
			}
			it.Key = it.Kind + ":" + a.Name + ":" + r.ID
			ans.Items = append(ans.Items, it)
		}
	}
	sort.SliceStable(ans.Items, func(i, j int) bool {
		if ans.Items[i].Started.Equal(ans.Items[j].Started) {
			return ans.Items[i].Key < ans.Items[j].Key
		}
		return ans.Items[i].Started.Before(ans.Items[j].Started)
	})
	return ans
}

// background is the owners holding a running slot, as Background rows.
func (h *taskHub) background() []bgItem {
	if h == nil {
		return nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []bgItem
	for _, o := range h.owners {
		if !o.running || o.SID == "" {
			continue
		}
		out = append(out, taskItem(*o))
	}
	return out
}

// taskItem is owner o as a Background row.
func taskItem(o gwOwner) bgItem {
	it := bgItem{Kind: "task", Key: "task:" + o.ID, Agent: o.Agent, SessionID: o.SID, Cwd: o.Folder,
		Title: oneLine(o.Title, 200), Owner: sessName("", o.Folder), Step: o.Root}
	it.Started, _ = time.Parse(time.RFC3339, o.Created)
	return it
}

// engineTitle is an engine's row's title: its last request, unless dun-acp
// or dund sent that in the person's place (the rename nudge, a [dun]
// notice), which is the agent's business and read as a question for the
// person in the side bar (Carl's first desk round, 2026-12-19: the rename
// nudge, "[dun-acp] Not from the person: …", under Background): then the
// session's name.
func engineTitle(last, name string) string {
	t := strings.TrimSpace(last)
	if strings.HasPrefix(t, nudgeText[:strings.Index(nudgeText, "]")+1]) || plansvc.IsNotice(t) {
		return name
	}
	return last
}
