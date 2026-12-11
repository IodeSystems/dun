package acpgw

// Agents' own sessions in the desk (docs/dun-acp.md "Claude's sessions in
// the desk"): an agent that offers ACP's session/list (claude-agent-acp
// lists Claude Code's transcripts, the CLI's and every editor's) has its
// sessions listed beside the gateway's in /sessions. There is no attaching
// to them: every ACP client runs its own adapter process, so opening a
// session another client has open runs a second Claude on one transcript,
// and the two diverge. A session that looks in use (Claude Code's live
// registry holds it, or it changed within inUseFor) is marked so, and the
// desk offers to fork it rather than resume it.

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

var (
	// listedTTL is how long an agent's list is reused.
	listedTTL = 10 * time.Second
	// listTimeout bounds one agent's listing: its start and every page.
	listTimeout = 20 * time.Second
	// inUseFor: a session changed this recently may be open elsewhere
	// although Claude Code's registry does not say so (an older Claude
	// Code writes none).
	inUseFor = 2 * time.Minute
)

// listedRow is one row of session/list.
type listedRow struct {
	SessionID string    `json:"sessionId"`
	Cwd       string    `json:"cwd"`
	Title     string    `json:"title"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// agentListing is one agent's list, cached.
type agentListing struct {
	rows []listedRow
	more bool // the agent has more than were asked for
	err  string
	n    int
	at   time.Time
}

type listedSessions struct {
	mu  sync.Mutex
	by  map[string]*agentListing // by agent
	run sync.Mutex
}

// listedInfo is what /sessions says of each agent's list.
type listedInfo struct {
	Shown int    `json:"shown"`
	Asked int    `json:"asked"`
	More  bool   `json:"more"`
	Error string `json:"error,omitempty"`
}

// sourceNames are the marks of the known kinds' sessions.
var sourceNames = map[string]string{"claude": "Claude", "codex": "Codex", "gemini": "Gemini"}

// listsSessions reports whether agent a offers session/list and
// session/load (its initialize, from its process or the detection's probe),
// and its kind.
func (s *Server) listsSessions(a *Agent) (bool, string) {
	if a.isGone() || s.isDunAgent(a) {
		return false, "" // dun's are dund's (dundsessions.go)
	}
	r, _ := s.describe(a.Name)
	caps, kind := r.Caps, r.Kind
	a.mu.Lock()
	var res struct {
		Caps json.RawMessage `json:"agentCapabilities"`
		Info struct {
			Name string `json:"name"`
		} `json:"agentInfo"`
	}
	_ = json.Unmarshal(a.initRes, &res)
	a.mu.Unlock()
	if len(caps) == 0 {
		caps = res.Caps
	}
	if kind == "" { // agents.json's: by the name it gives itself
		for _, k := range []string{"claude", "codex", "gemini"} {
			if strings.Contains(strings.ToLower(res.Info.Name), k) {
				kind = k
				break
			}
		}
	}
	var c struct {
		Load bool `json:"loadSession"`
		SC   struct {
			List json.RawMessage `json:"list"`
		} `json:"sessionCapabilities"`
	}
	_ = json.Unmarshal(caps, &c)
	return c.Load && len(c.SC.List) > 0 && string(c.SC.List) != "null", kind
}

// listAgent asks agent a for its sessions with a process of its own (an
// initialize and session/list pages until n rows or the end), or reuses a
// listing of at least n made within listedTTL.
func (s *Server) listAgent(ctx context.Context, a *Agent, n int) *agentListing {
	d := &s.listed
	fresh := func() *agentListing {
		d.mu.Lock()
		defer d.mu.Unlock()
		if l := d.by[a.Name]; l != nil && l.n >= n && time.Since(l.at) < listedTTL {
			return l
		}
		return nil
	}
	if l := fresh(); l != nil {
		return l
	}
	d.run.Lock()
	defer d.run.Unlock()
	if l := fresh(); l != nil {
		return l
	}
	a.mu.Lock()
	command, args := a.cfg.Command, append([]string(nil), a.cfg.Args...)
	env := cleanEnv(os.Environ())
	for k, v := range a.cfg.Env {
		env = append(env, k+"="+v)
	}
	a.mu.Unlock()
	l := &agentListing{n: n, at: time.Now()}
	ctx, cancel := context.WithTimeout(ctx, listTimeout)
	defer cancel()
	rows, more, err := acpList(ctx, command, args, env, n)
	l.rows, l.more = rows, more
	if err != nil {
		l.err = err.Error()
		s.Logf("dun-acp: %s: session/list: %v", a.Name, err)
	}
	d.mu.Lock()
	if d.by == nil {
		d.by = map[string]*agentListing{}
	}
	d.by[a.Name] = l
	d.mu.Unlock()
	return l
}

// acpList runs an agent, initializes it and asks session/list for pages
// until it has n rows or the agent has no more; the process is killed by
// its PID after.
func acpList(ctx context.Context, command string, args, env []string, n int) (rows []listedRow, more bool, err error) {
	cmd := exec.Command(command, args...)
	cmd.Env, cmd.Dir = env, os.TempDir()
	if h, e := os.UserHomeDir(); e == nil {
		cmd.Dir = h
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, false, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, false, err
	}
	if err := cmd.Start(); err != nil {
		return nil, false, fmt.Errorf("cannot run it: %w", err)
	}
	defer func() {
		_ = stdin.Close()
		_ = cmd.Process.Kill()
		go func() { _ = cmd.Wait() }()
	}()
	type answer struct {
		id     string
		result json.RawMessage
		err    json.RawMessage
	}
	answers := make(chan answer, 4)
	go func() {
		defer close(answers)
		br := bufio.NewReaderSize(stdout, 256<<10)
		for {
			line, err := br.ReadBytes('\n')
			var m struct {
				ID     json.RawMessage `json:"id"`
				Method string          `json:"method"`
				Result json.RawMessage `json:"result"`
				Error  json.RawMessage `json:"error"`
			}
			if json.Unmarshal(line, &m) == nil && len(m.ID) > 0 {
				if m.Method != "" { // a request of its own: nothing is offered
					_, _ = fmt.Fprintf(stdin, `{"jsonrpc":"2.0","id":%s,"error":{"code":-32601,"message":"not offered"}}`+"\n", m.ID)
				} else {
					answers <- answer{string(m.ID), m.Result, m.Error}
				}
			}
			if err != nil {
				return
			}
		}
	}()
	call := func(id int, method string, params any) (json.RawMessage, error) {
		b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
		if _, err := stdin.Write(append(b, '\n')); err != nil {
			return nil, err
		}
		for {
			select {
			case a, ok := <-answers:
				if !ok {
					return nil, errors.New("it exited")
				}
				if a.id != strconv.Itoa(id) {
					continue
				}
				if len(a.err) > 0 && string(a.err) != "null" {
					return nil, fmt.Errorf("%s: %s", method, clipTo(string(a.err), 200))
				}
				return a.result, nil
			case <-ctx.Done():
				return nil, fmt.Errorf("%s: no answer in time", method)
			}
		}
	}
	init := map[string]any{"protocolVersion": 1, "clientCapabilities": map[string]any{"fs": map[string]any{"readTextFile": false, "writeTextFile": false}, "terminal": false},
		"clientInfo": map[string]any{"name": "dun-acp", "title": "dun-acp session list", "version": ClientVersion}}
	if _, err := call(1, "initialize", init); err != nil {
		return nil, false, err
	}
	cursor := ""
	for id := 2; len(rows) < n; id++ {
		p := map[string]any{}
		if cursor != "" {
			p["cursor"] = cursor
		}
		res, err := call(id, "session/list", p)
		if err != nil {
			return rows, false, err
		}
		var page struct {
			Sessions   []listedRow `json:"sessions"`
			NextCursor *string     `json:"nextCursor"`
		}
		if err := json.Unmarshal(res, &page); err != nil {
			return rows, false, fmt.Errorf("session/list: %w", err)
		}
		rows = append(rows, page.Sessions...)
		if page.NextCursor == nil || *page.NextCursor == "" || len(page.Sessions) == 0 {
			return rows, false, nil
		}
		cursor = *page.NextCursor
	}
	if len(rows) > n {
		rows = rows[:n]
	}
	return rows, true, nil
}

// listedRows are the sessions every listing agent offers, as /sessions
// rows, less those the gateway lists already (it holds them or has a log
// of them: shown once, as the gateway's).
func (s *Server) listedRows(ctx context.Context, n int, logged []loggedSession) ([]loggedSession, map[string]*listedInfo) {
	var out []loggedSession
	infos := map[string]*listedInfo{}
	for _, a := range s.agentList() {
		ok, kind := s.listsSessions(a)
		if !ok {
			continue
		}
		l := s.listAgent(ctx, a, n)
		info := &listedInfo{Asked: n, More: l.more, Error: l.err}
		infos[a.Name] = info
		mine := map[string]bool{}
		a.mu.Lock()
		for id, ss := range a.sessions {
			mine[id] = true
			if ss.agentID != "" {
				mine[ss.agentID] = true
			}
		}
		a.mu.Unlock()
		for _, r := range logged {
			if r.Agent == a.Name {
				mine[r.SessionID] = true
				if r.AgentSessionID != "" {
					mine[r.AgentSessionID] = true
				}
			}
		}
		var live map[string]claudeLive
		if kind == "claude" {
			live = claudeLiveSessions(claudeConfigDir(a))
		}
		src := sourceNames[kind]
		if src == "" {
			src = a.Name
		}
		for _, r := range l.rows {
			if mine[r.SessionID] || r.SessionID == "" {
				continue
			}
			row := loggedSession{Agent: a.Name, SessionID: r.SessionID, Cwd: r.Cwd, Title: oneLine(r.Title, 200), Updated: r.UpdatedAt,
				Listed: true, Source: src, Status: "saved"}
			if lv, ok := live[r.SessionID]; ok {
				row.Status, row.State, row.InUse = "live", lv.Status, true
				if lv.Entrypoint != "" {
					row.Clients = []string{lv.Entrypoint}
				}
			} else if !r.UpdatedAt.IsZero() && time.Since(r.UpdatedAt) < inUseFor {
				row.Status, row.InUse = "recent", true
			}
			out = append(out, row)
		}
		info.Shown = len(out)
	}
	return out, infos
}

// ---- Claude Code's live registry

// claudeLive is a live Claude Code process's record of its session.
type claudeLive struct {
	Status     string // what the process says it does (busy, idle, ...)
	Entrypoint string // how it was started (cli, sdk-ts, ...)
}

// claudeConfigDir is Claude Code's config folder for agent a's processes:
// its CLAUDE_CONFIG_DIR, else the gateway's, else ~/.claude.
func claudeConfigDir(a *Agent) string {
	a.mu.Lock()
	dir := a.cfg.Env["CLAUDE_CONFIG_DIR"]
	a.mu.Unlock()
	if dir == "" {
		dir = os.Getenv("CLAUDE_CONFIG_DIR")
	}
	if dir == "" {
		h, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		dir = filepath.Join(h, ".claude")
	}
	return dir
}

var recordName = regexp.MustCompile(`^(\d+)\.json$`)

// claudeLiveSessions reads Claude Code's live registry, <config>/sessions/
// <pid>.json, by the rules claude-agent-acp's writer guard applies
// (session-index/live-registry.ts): only <pid>.json files, the pid the
// file's own, of this machine's pid domain, alive, its recorded start the
// process's, and a record past a day old only when that start matches. It
// reads, never writes. By session id, the newest status.
func claudeLiveSessions(config string) map[string]claudeLive {
	out := map[string]claudeLive{}
	if config == "" {
		return out
	}
	dir := filepath.Join(config, "sessions")
	ents, err := os.ReadDir(dir)
	if err != nil {
		return out
	}
	domain := pidDomain()
	newest := map[string]float64{}
	for _, e := range ents {
		m := recordName.FindStringSubmatch(e.Name())
		if m == nil || !e.Type().IsRegular() {
			continue
		}
		pid, _ := strconv.Atoi(m[1])
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil || len(b) > 64<<10 {
			continue
		}
		var r struct {
			PID             int      `json:"pid"`
			SessionID       string   `json:"sessionId"`
			PIDDomain       *string  `json:"pidDomain"`
			ProcStart       *string  `json:"procStart"`
			Status          string   `json:"status"`
			Entrypoint      string   `json:"entrypoint"`
			UpdatedAt       *float64 `json:"updatedAt"`
			StatusUpdatedAt *float64 `json:"statusUpdatedAt"`
			StartedAt       *float64 `json:"startedAt"`
		}
		if json.Unmarshal(b, &r) != nil || r.PID != pid || r.SessionID == "" {
			continue
		}
		if r.PIDDomain != nil && domain != "" && *r.PIDDomain != domain {
			continue
		}
		if !processAlive(pid) {
			continue
		}
		matches := false
		if r.ProcStart != nil {
			actual := procStart(pid)
			recorded := strings.Join(strings.Fields(*r.ProcStart), " ")
			if actual != "" && actual != recorded {
				continue // another process under a reused pid
			}
			matches = actual != "" && actual == recorded
		}
		last := 0.0
		for _, t := range []*float64{r.UpdatedAt, r.StatusUpdatedAt, r.StartedAt} {
			if t != nil && *t > last {
				last = *t
			}
		}
		if float64(time.Now().UnixMilli())-last > float64(24*time.Hour/time.Millisecond) && !matches {
			continue
		}
		at := 0.0
		if r.StatusUpdatedAt != nil {
			at = *r.StatusUpdatedAt
		}
		if prev, ok := newest[r.SessionID]; ok && prev >= at {
			continue
		}
		newest[r.SessionID] = at
		out[r.SessionID] = claudeLive{Status: r.Status, Entrypoint: r.Entrypoint}
	}
	return out
}

// processAlive: kill(pid, 0) succeeds, or is refused (another user's).
func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

// procStart is a process's start as Claude Code records it on Linux: field
// 22 of /proc/<pid>/stat. "" elsewhere (the start is then not compared).
func procStart(pid int) string {
	if runtime.GOOS != "linux" {
		return ""
	}
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return ""
	}
	s := string(b)
	i := strings.LastIndexByte(s, ')')
	if i < 0 || i+2 > len(s) {
		return ""
	}
	f := strings.Fields(s[i+2:])
	if len(f) < 20 {
		return ""
	}
	return f[19]
}

// pidDomain is the pid domain Claude Code records: on Linux the machine id
// and the pid namespace; the platform elsewhere.
func pidDomain() string {
	if runtime.GOOS != "linux" {
		return runtime.GOOS
	}
	id, _ := os.ReadFile("/etc/machine-id")
	ns, _ := os.Readlink("/proc/self/ns/pid")
	return "linux:" + strings.TrimSpace(string(id)) + ":" + ns
}
