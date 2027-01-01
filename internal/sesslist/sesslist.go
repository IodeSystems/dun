// Package sesslist is the one fast session listing: `dun sessions` and the
// TUI's /resume picker both build their rows with Collect.
//
// A status is running (dund holds an engine), stopped (dund knows it, no
// engine) or saved (a file only; every session when dund is down); a running
// session also has dund's live columns (Row.Live): what the engine does, its
// last event, the clients attached and the prompts they wait on. The last request is read
// from the end of the transcript, and only for the rows returned: the store
// is tens of megabytes.
package sesslist

import (
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/project"
	"github.com/iodesystems/dun/proto"
)

// Row is one session as `dun sessions --json` prints it.
type Row struct {
	ID         string    `json:"id"`
	Workspace  string    `json:"workspace"`
	Local      bool      `json:"local"`  // in the asked workspace's session directory
	Status     string    `json:"status"` // running, stopped, saved
	LastActive time.Time `json:"last_active"`
	Last       string    `json:"last_request,omitempty"`
	// LastLLM is when the model last answered, LastEdit the file the
	// newest write, edit, move or delete named (harness.SessionTail): read
	// from the transcript's end, so zero when the tail holds none.
	LastLLM  time.Time `json:"last_llm,omitzero"`
	LastEdit string    `json:"last_edit,omitempty"`
	Attached int       `json:"attached,omitempty"`
	// What dund says the session does now (proto.SessionSummary): the
	// engine's state (busy, asking, idle), its last event and when, the
	// clients attached, the prompts they wait on and since when, and
	// whether that looks like an editor spinning on a turn dun does not run
	// (proto.SessionSummary.Spinning).
	State        string              `json:"state,omitempty"`
	LastEvent    string              `json:"last_event,omitempty"`
	LastEventAt  string              `json:"last_event_at,omitempty"`
	Clients      []proto.ClientState `json:"clients,omitempty"`
	Pending      int                 `json:"pending,omitempty"`
	PendingSince string              `json:"pending_since,omitempty"`
	Spinning     bool                `json:"spinning,omitempty"`
	// Origin is the client the session started from, as dund keeps it
	// (proto.SessionSummary.Origin); nil when dund does not know.
	Origin *proto.ClientState `json:"origin,omitempty"`
	// SpawnedBy is the session's parent, its one link
	// (proto.SessionSummary.SpawnedBy): a session's id, or "you" for a
	// plan owner the person spawned. Agent is an in-process sub-agent's
	// number (its engine is its parent's), Title its brief's first line.
	SpawnedBy string `json:"spawned_by,omitempty"`
	Agent     int    `json:"agent,omitempty"`
	Title     string `json:"title,omitempty"`
	// ForkOf is the parent session a fork started from, ForkAt when it
	// was made, read from the <id>.fork.json sidecar; both zero when
	// the session is not a fork.
	ForkOf string    `json:"fork_of,omitempty"`
	ForkAt time.Time `json:"fork_at,omitzero"`
	// OldParent is "parent". Rollback (6g): written only on a row with
	// Agent set (an older engine's in-process child, S.n: LoadChildRow
	// fills it from the id, or a v0.26.x dund's row), for dun-acp v0.26.x, which
	// reads a hosted sub-agent's parent there (dundsessions.go
	// dunSessionRow). Nothing in this build reads it. Goes after v0.27.x.
	OldParent string `json:"parent,omitempty"`
}

// Live fills r's live columns from dund's summary of the session.
func (r *Row) Live(s proto.SessionSummary, now time.Time) {
	r.State, r.LastEvent, r.LastEventAt, r.Clients = s.State, s.LastEvent, s.LastEventAt, s.Clients
	n, since := s.Pending()
	r.Pending, r.PendingSince = n, ""
	if !since.IsZero() {
		r.PendingSince = since.UTC().Format(time.RFC3339)
	}
	r.Spinning = s.Spinning(now)
	r.Origin = s.Origin
	r.SpawnedBy, r.Agent, r.Title, r.OldParent = s.SpawnedBy, s.Agent, s.Title, ""
	if s.Agent > 0 {
		r.OldParent = s.SpawnedBy
	}
}

// Chat is one chat recorded under a session: a sub-agent's session
// (Parent is the session that spawned it, Agent its number), or an
// artifact chat — a chat with a linked file, hosted by the sub-agent
// whose session it shares (Parent is that sub-agent's session, File
// the linked file, Artifact true). The sub-agent and the artifact chat
// it hosts are recorded as two entries in order, parent -> sub-agent
// -> artifact chat, because they are two roles of one session: the
// hosting and the chat with the file.
type Chat struct {
	ID       string `json:"id"`
	Parent   string `json:"parent,omitempty"`
	Agent    int    `json:"agent,omitempty"`
	Title    string `json:"title,omitempty"`
	File     string `json:"file,omitempty"`
	Artifact bool   `json:"artifact,omitempty"`
}

// SessionChats is a session with its chats (session, chat[]): the
// parent session and, in order, the sub-agent sessions it spawned and
// the artifact chats those sub-agents host. A session with no
// sub-agents has no chats; a chat with no parent records no chain.
type SessionChats struct {
	Session Row    `json:"session"`
	Chat    []Chat `json:"chat,omitempty"`
}

// SessionsWithChats records rows as sessions with their chats: every
// row that is no in-process sub-agent (Agent 0) is a session, every
// sub-agent's row a chat under its parent's (SpawnedBy) session, in the
// order the rows are given. A
// child row whose brief is an artifact chat (harness.ArtifactBriefPrefix,
// its Title) records both roles: the sub-agent, then the artifact chat
// it hosts, bound to the file the brief names. A row with no parent —
// however it started — records no chain: it is a session of its own,
// with no chats under it.
func SessionsWithChats(rows []Row) []SessionChats {
	var out []SessionChats
	at := map[string]int{} // session id -> index in out
	for _, r := range rows {
		if r.Agent == 0 {
			if i, ok := at[r.ID]; ok {
				out[i].Session = r // fill a placeholder made for its children
				continue
			}
			at[r.ID] = len(out)
			out = append(out, SessionChats{Session: r})
			continue
		}
		i, ok := at[r.SpawnedBy]
		if !ok {
			i = len(out)
			at[r.SpawnedBy] = i
			out = append(out, SessionChats{Session: Row{ID: r.SpawnedBy}})
		}
		c := Chat{ID: r.ID, Parent: r.SpawnedBy, Agent: r.Agent, Title: r.Title}
		if file, ok := artifactFile(r.Title); ok {
			out[i].Chat = append(out[i].Chat, c)
			out[i].Chat = append(out[i].Chat, Chat{ID: r.ID, Parent: r.ID, Agent: r.Agent, Title: r.Title, File: file, Artifact: true})
			continue
		}
		out[i].Chat = append(out[i].Chat, c)
	}
	return out
}

// artifactFile extracts the file an artifact chat's brief (its Title,
// the brief's first line) binds: the path after
// harness.ArtifactBriefPrefix, up to the sentence's end.
func artifactFile(title string) (string, bool) {
	f, ok := strings.CutPrefix(title, harness.ArtifactBriefPrefix)
	if !ok {
		return "", false
	}
	if i := strings.Index(f, ". "); i >= 0 {
		f = f[:i]
	}
	if f == "" {
		return "", false
	}
	return f, true
}

// StatusText is the status shown: busy (a turn runs) or asking (it waits
// for you) while its engine runs, running for an engine that runs idle,
// else saved (no engine). Stopped (dund keeps a record of it) and saved (a
// file only) are one to a person: neither has an engine. --json keeps
// Status and State apart.
func (r Row) StatusText() string {
	if r.Status != "running" {
		return "saved"
	}
	switch r.State {
	case proto.SessionBusy, proto.SessionAsking:
		return r.State
	}
	return "running"
}

// ClientsText names the attached clients: "acp IntelliJ IDEA 2026.3, tui";
// "-" with none.
func ClientsText(cs []proto.ClientState) string {
	if len(cs) == 0 {
		return "-"
	}
	parts := make([]string, 0, len(cs))
	for _, c := range cs {
		parts = append(parts, strings.TrimSpace(c.Kind+" "+c.Name))
	}
	return strings.Join(parts, ", ")
}

// PendingText is the prompts waiting and the oldest one's age: "2 (45s)";
// "-" with none.
func PendingText(n int, since string, now time.Time) string {
	if n == 0 {
		return "-"
	}
	t, err := time.Parse(time.RFC3339, since)
	if err != nil {
		return strconv.Itoa(n)
	}
	return strconv.Itoa(n) + " (" + Dur(now.Sub(t)) + ")"
}

// EventText is the last event and its age: "turn_state 12s"; "-" unknown.
func EventText(kind, at string, now time.Time) string {
	if kind == "" {
		return "-"
	}
	t, err := time.Parse(time.RFC3339, at)
	if err != nil {
		return kind
	}
	return kind + " " + Dur(now.Sub(t))
}

// Dur is a short duration: 45s, 3m, 2h, 4d.
func Dur(d time.Duration) string {
	d = max(d, 0)
	switch {
	case d < time.Minute:
		return strconv.Itoa(int(d.Seconds())) + "s"
	case d < time.Hour:
		return strconv.Itoa(int(d.Minutes())) + "m"
	case d < 48*time.Hour:
		return strconv.Itoa(int(d.Hours())) + "h"
	}
	return strconv.Itoa(int(d.Hours()/24)) + "d"
}

// Opts says what to list.
type Opts struct {
	WS  string // the workspace, absolute
	All bool   // every workspace, not just WS
	N   int    // rows; 0 = all
	// Dund lists dund's sessions; an error means dund is down.
	Dund func() ([]proto.SessionSummary, error)
	// Now is the time the live columns are measured at; zero: time.Now().
	Now time.Time
}

// Collect merges dund's list with the session files. Rows of WS come first,
// then the others; each group newest first. total counts every session
// found, the ones past N unchecked.
func Collect(o Opts) (rows []Row, total int, dundUp bool) {
	// A session is keyed by its directory on disk: a linked worktree and its
	// main checkout share one. harness.RootDir finds it by asking the VCS, so
	// it runs once per workspace; the registry's entries need none.
	dirs := map[string]string{} // workspace -> session directory
	dirOf := func(ws string) string {
		if d, ok := dirs[ws]; ok {
			return d
		}
		d := harness.RootDir(ws)
		dirs[ws] = d
		return d
	}
	local := dirOf(o.WS)
	type key struct{ dir, id string }
	known := map[key]*Row{}
	asked := map[key]bool{}       // dund lists asked-in sessions: no file to open
	var scan []string             // session directories to list
	scanWS := map[string]string{} // directory -> the workspace shown
	add := func(ws, dir string) {
		if _, ok := scanWS[dir]; !ok {
			scanWS[dir] = ws
			scan = append(scan, dir)
		}
	}
	add(o.WS, local)
	if o.All {
		if es, err := project.List(); err == nil {
			for _, e := range es {
				if _, ok := dirs[e.Source]; !ok {
					dirs[e.Source] = project.SessionDir(e.ID)
				}
				add(e.Source, dirs[e.Source])
			}
		}
	}
	now := o.Now
	if now.IsZero() {
		now = time.Now()
	}
	list, err := o.Dund()
	dundUp = err == nil
	for _, s := range list {
		d := dirOf(s.Workspace)
		if !o.All && d != local {
			continue
		}
		k := key{d, s.ID}
		r := &Row{ID: s.ID, Workspace: s.Workspace, Status: "stopped", Attached: s.Attached}
		if s.Running {
			r.Status = "running"
		}
		r.Live(s, now)
		if t, err := time.Parse(time.RFC3339, s.LastActive); err == nil {
			r.LastActive = t
		}
		known[k], asked[k] = r, true
		add(s.Workspace, d)
	}
	for _, dir := range scan {
		for _, id := range harness.SessionIDsIn(dir) {
			if k := (key{dir, id}); known[k] == nil {
				known[k] = &Row{ID: id, Workspace: scanWS[dir], Status: "saved"}
			}
		}
	}
	order := make([]key, 0, len(known))
	for k, r := range known {
		r.Local = k.dir == local
		if r.LastActive.IsZero() {
			if st, err := os.Stat(filepath.Join(k.dir, k.id+".jsonl")); err == nil {
				r.LastActive = st.ModTime()
			}
		}
		order = append(order, k)
	}
	sort.Slice(order, func(i, j int) bool {
		a, b := known[order[i]], known[order[j]]
		if a.Local != b.Local {
			return a.Local
		}
		if !a.LastActive.Equal(b.LastActive) {
			return a.LastActive.After(b.LastActive)
		}
		return a.ID > b.ID
	})
	// Only the rows returned are read: the tail gives the last request, and a
	// session with none there is opened whole (SessionAskedIn) to tell whether
	// it was ever asked in. The rest are counted, unchecked.
	for i, k := range order {
		if o.N > 0 && len(rows) >= o.N {
			return rows, len(rows) + len(order) - i, dundUp
		}
		r := known[k]
		tail := harness.ReadSessionTail(k.dir, k.id)
		r.Last, r.LastLLM, r.LastEdit = tail.Ask, tail.LLMAt, tail.Edited
		if r.Last == "" && !asked[k] && !harness.SessionAskedIn(k.dir, k.id) {
			continue // never asked in: not worth listing
		}
		if link := harness.LoadForkLink(r.Workspace, k.id); link.ForkOf != "" {
			r.ForkOf, r.ForkAt = link.ForkOf, link.At
		}
		rows = append(rows, *r)
	}
	return rows, len(rows), dundUp
}

// LLMText is when the model last answered, labelled for a row with no
// header: "llm 3m"; "llm -" when unknown.
func LLMText(t, now time.Time) string {
	if t.IsZero() {
		return "llm -"
	}
	return "llm " + Dur(now.Sub(t))
}

// EditText is the last file edited for display: relative to the
// workspace when under it, else with $HOME as ~; "-" with none.
func EditText(path, ws string) string {
	if path == "" {
		return "-"
	}
	if ws != "" && filepath.IsAbs(path) {
		if rel, err := filepath.Rel(ws, path); err == nil && !strings.HasPrefix(rel, "..") {
			return rel
		}
	}
	return TildeDir(path)
}

// TildeDir is dir with $HOME as ~.
func TildeDir(dir string) string {
	if h, err := os.UserHomeDir(); err == nil && h != "" {
		if dir == h {
			return "~"
		}
		if rest, ok := strings.CutPrefix(dir, h+string(filepath.Separator)); ok {
			return "~/" + rest
		}
	}
	return dir
}

// ClipLeft keeps the tail of s within n runes: a path's end says more.
func ClipLeft(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return "…" + string(r[len(r)-n+1:])
}

// Age is the time since t as "3m ago"; "-" when unknown.
func Age(t, now time.Time) string {
	if t.IsZero() {
		return "-"
	}
	d := now.Sub(t)
	switch {
	case d < time.Minute:
		return "now"
	case d < time.Hour:
		return strconv.Itoa(int(d.Minutes())) + "m ago"
	case d < 48*time.Hour:
		return strconv.Itoa(int(d.Hours())) + "h ago"
	}
	return strconv.Itoa(int(d.Hours()/24)) + "d ago"
}
