package tui

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/iodesystems/dun/internal/dunconfig"
	"github.com/iodesystems/dun/internal/dund"
	"github.com/iodesystems/dun/internal/dundcli"
	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/textfmt"
	"github.com/iodesystems/dun/proto"
)

// The TUI is a client of dund, the session service: it never runs an engine
// itself. It attaches to a session over dund's socket — starting dund if none
// is running — and reads the session's events from there, so the session
// outlives the TUI and any number of clients can follow it.

const (
	dundStartWait = 10 * time.Second
	// dundStopWait is how long a dund that still holds its pidfile but no
	// longer answers (it is stopping its engines) is given to exit.
	dundStopWait = 30 * time.Second
	ackWait      = 4 * time.Minute // a create waits for a new engine to name its session
)

// dialDund connects to the service, starting it when nothing listens. key is
// the provider key (o.Key) to hand the service it starts, via DUN_LLM_KEY; it
// is off the engine's argv, so it must reach the engine through the service's
// environment, which the engine inherits.
func dialDund(key string) (net.Conn, error) {
	sock := dundcli.Socket(dunconfig.DunHome())
	if c, err := net.Dial("unix", sock); err == nil {
		return c, nil
	}
	if err := waitDundStopped(); err != nil {
		return nil, err
	}
	if err := startDund(key); err != nil {
		return nil, err
	}
	deadline := time.Now().Add(dundStartWait)
	for {
		c, err := net.Dial("unix", sock)
		if err == nil {
			return c, nil
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("dund did not come up at %s (see %s): %w", sock, dunconfig.DundLog(), err)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// waitDundStopped waits for a dund that is alive but not answering — one
// stopping its engines — to exit, so the one started next is not refused as
// "already running".
func waitDundStopped() error {
	pid, alive := dundcli.Running(dunconfig.DunHome())
	if !alive {
		return nil
	}
	// Nothing printed: this runs behind the TUI's first frame (runTUI),
	// whose status line says it is starting the session.
	deadline := time.Now().Add(dundStopWait)
	for time.Now().Before(deadline) {
		if _, alive := dundcli.Running(dunconfig.DunHome()); !alive {
			return nil
		}
		if c, err := net.Dial("unix", dundcli.Socket(dunconfig.DunHome())); err == nil {
			c.Close() // it came back (a re-exec): use it
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return fmt.Errorf("dund (pid %d) holds %s but has not answered for %s — it is stuck stopping: kill -9 %d, then start dun again (see %s)",
		pid, filepath.Join(dunconfig.DunHome(), "dund.pid"), dundStopWait, pid, dunconfig.DundLog())
}

// startDund starts the service: the installed one (a systemd unit, or a
// launchd agent on macOS) when there is one for this DUN_HOME, so its flags
// apply; else `dun dund serve` from this binary, in its own session so it
// outlives the TUI, output to dund.log. Either way the web listener is what
// <home>/dund/web.json says (`dun dund enable web`).
func startDund(key string) error {
	if dundcli.ServiceServes(dundcli.ServiceUnit, dunconfig.DunHome()) {
		return dundcli.StartService(dundcli.ServiceUnit)
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dunconfig.DunHome(), 0o700); err != nil {
		return err
	}
	logf, err := os.OpenFile(dunconfig.DundLog(), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer logf.Close()
	// Through sh, in the background: dund is sh's child, and sh exits at
	// once, so dund is not this process's. As this process's child a dund
	// that died stayed a zombie until this process reaped it, and a TUI
	// that re-exec'd itself (/reload, a new build) never did: its pid
	// stayed "alive" and every later start refused (Carl's Mac,
	// 2026-12-11; the pidfile's lock, dundcli/pidlock.go, is the other
	// half).
	argv := append([]string{"/bin/sh", "-c", `"$@" </dev/null & exit 0`, "sh"}, dundServeArgv(exe)...)
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Stdout, cmd.Stderr = logf, logf
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Env = dundServeEnv(key)
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("start dund: %w", err)
	}
	return nil
}

// dundServeArgv is the command a self-started dund runs: `dun dund serve`,
// in a transient systemd scope of its own when this process is in a
// service's cgroup (the gateway's `dun acp`, Carl 2026-12-18). Without
// the scope dund is in that cgroup, and the service's restart (dun-acp's
// update: KillMode=control-group) stopped dund with it: every turn cut,
// and nothing started dund again until the next session was opened. A
// new session (Setsid) leaves a process group, never a cgroup. Elsewhere
// (a terminal, a test run in its own capped scope) it starts plainly, as
// before. On a Mac launchd ends a job's process group, not its session's
// strays: Setsid already keeps dund out of it.
func dundServeArgv(exe string) []string {
	argv := []string{exe, "dund", "serve", "--dun", exe}
	if !inServiceCgroup() {
		return argv
	}
	if pre := dundScopePrefix(); pre != nil {
		return append(slices.Clone(pre), argv...)
	}
	return argv
}

// dundScopePrefix and inServiceCgroup are variables for the tests.
var (
	dundScopePrefix = dund.ScopePrefix
	inServiceCgroup = func() bool { return serviceCgroup(readSelfCgroup()) }
)

func readSelfCgroup() string {
	b, _ := os.ReadFile("/proc/self/cgroup")
	return string(b)
}

// serviceCgroup reports whether /proc/self/cgroup's text puts this process
// in a systemd service's cgroup (cgroup v2's "0::/…/x.service", or v1's
// name=systemd line): a unit whose stop or restart ends everything in it.
// INVOCATION_ID is not the test: a terminal's tmux can carry it from the
// session that started it.
func serviceCgroup(text string) bool {
	for _, line := range strings.Split(text, "\n") {
		parts := strings.SplitN(line, ":", 3)
		if len(parts) != 3 || (parts[1] != "" && parts[1] != "name=systemd") {
			continue
		}
		if strings.HasSuffix(filepath.Base(strings.TrimSpace(parts[2])), ".service") {
			return true
		}
	}
	return false
}

// dundServeEnv is the environment a self-started dund runs in: this process's,
// with the provider key as DUN_LLM_KEY when it is not already carried: a key
// in the environment wins over one passed on the CLI, and a present-but-empty
// value is not a key, so the passed one fills it. The engine dund spawns
// inherits it, which is how the key reaches the engine off its argv.
func dundServeEnv(key string) []string {
	if key != "" && getenv("DUN_LLM_KEY", os.Environ()) == "" {
		// Replace an existing empty entry rather than appending a second
		// DUN_LLM_KEY that would read as the empty one; when the env has
		// none at all, append it.
		env := make([]string, 0, len(os.Environ())+1)
		set := false
		for _, kv := range os.Environ() {
			if k, _, ok := strings.Cut(kv, "="); ok && k == "DUN_LLM_KEY" {
				env = append(env, "DUN_LLM_KEY="+key)
				set = true
				continue
			}
			env = append(env, kv)
		}
		if !set {
			env = append(env, "DUN_LLM_KEY="+key)
		}
		return append(env, "DUN_CHILD=1")
	}
	return append(os.Environ(), "DUN_CHILD=1")
}

// getenv reads name from env ("K=V" pairs), the empty string when absent.
func getenv(name string, env []string) string {
	for _, kv := range env {
		if k, v, ok := strings.Cut(kv, "="); ok && k == name {
			return v
		}
	}
	return ""
}

// engineArgs are the engine flags a session is created with: procArgs less
// what the service sets itself (workspace, resume, continue). The key was
// never forwarded: dund's allowedFlags rejects it, and the engine reads the
// saved one (DUN_LLM_KEY env or config).
func engineArgs(o TuiOpts) []string {
	all := ProcArgs(o, "--engine")[3:] // drop --engine --workspace <ws>
	var out []string
	for i := 0; i < len(all); i++ {
		switch all[i] {
		case "--resume":
			i++
		case "--continue", "--disable-exit", "--new":
		default:
			out = append(out, all[i])
		}
	}
	return out
}

// resumeAt is where a client is in a session's events: the last seq it saw
// and the epoch that numbered it (see proto.Event). After dund restarts its
// seqs start again from 1 under a new epoch, so a seq alone could land a
// reattach in the middle of the new numbering.
type resumeAt struct {
	epoch string
	seq   uint64
}

// attachSession attaches to the session o names, or creates one, and follows
// it from after after (the zero value: from the start).
func attachSession(o TuiOpts, after resumeAt) (*dunProc, error) {
	attachNow.Store(&attachWait{}) // dund first (checkDundBuild says the rest)
	defer attachNow.Store(nil)
	c, err := dialDund(o.Key)
	if err != nil {
		return nil, err
	}
	sc := bufio.NewScanner(c)
	sc.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	// The hello is answered at once by a dund that serves: one that took
	// the connection and says nothing is said in HelloWait, not waited on
	// for a create's minutes (2026-12-11).
	since := time.Now()
	ac := &attachConn{c: c, wait: dundcli.HelloWait}
	notes, reexec := checkDundBuild(ac, sc)
	ac.wait = 0
	if ac.noHello {
		c.Close()
		return nil, dundcli.NotAnswering(dunconfig.DunHome(), since)
	}
	id := o.Resume
	if id == "" && o.Cont {
		id = harness.LatestSession(o.Workspace)
	}
	reused := false
	if id == "" {
		// A plain dun takes the workspace's newest session nobody is
		// attached to, so sessions opened and left do not pile up; dund
		// picks, so two TUIs starting at once do not share one.
		ack, err := ac.call(sc, "", &proto.Create{Workspace: o.Workspace, Args: engineArgs(o), ReuseIdle: !o.Fresh})
		if err != nil {
			c.Close()
			return nil, err
		}
		id, after = ack.Session, resumeAt{}
		if a, ok := ack.Payload.(*proto.Ack); ok {
			reused = a.Reused
		}
	}
	ac.session = id
	if _, err := ac.call(sc, id, &proto.Subscribe{After: after.seq, Epoch: after.epoch}); err != nil {
		if !strings.Contains(err.Error(), "no such session") {
			c.Close()
			return nil, err
		}
		// A conversation from before the service, or one it forgot: adopt it.
		if _, err := ac.call(sc, "", &proto.Create{Workspace: o.Workspace, Args: engineArgs(o), Resume: id}); err != nil {
			c.Close()
			return nil, err
		}
		if _, err := ac.call(sc, id, &proto.Subscribe{After: 0}); err != nil {
			c.Close()
			return nil, err
		}
		after = resumeAt{}
	}
	// What this client is, for dund's session list (/sessions, dun sessions).
	_ = json.NewEncoder(ac).Encode(proto.NewCommand("", &proto.ClientState{Kind: proto.ClientTUI}))

	ch := make(chan tea.Msg, 256)
	tw := newTraceWriter() // DUN_TRACE=path — see replay.go
	p := &dunProc{stdin: ac, ch: ch, trace: tw, session: id}
	p.at.Store(&after)
	for _, n := range notes {
		ch <- evMsg{"type": "notification", "text": n}
	}
	if reexec != "" {
		// This binary on disk is dund's build now: the model quits and
		// re-execs into it, on this session (runTUI, as /reload).
		ch <- evMsg{"type": "self_reexec", "version": reexec}
	}
	if reused {
		ch <- evMsg{"type": "reused", "text": reusedLine(o.Workspace, id)}
	}
	// What arrived while waiting for the acks is the start of the stream.
	early := ac.early
	ac.early = nil
	go func() {
		defer tw.close()
		deliver := func(line []byte) bool {
			var ev map[string]any
			if json.Unmarshal(line, &ev) != nil {
				return true
			}
			if ev["type"] == "ack" {
				if e := str(ev["error"]); e != "" {
					if strings.HasPrefix(e, "dropped:") {
						return false // resubscribe from the last seq (engineGone)
					}
					ch <- evMsg{"type": "notification", "text": "dund: " + e}
				}
				return true
			}
			if s, _ := ev["session"].(string); s != "" && s != id {
				return true
			}
			// A snapshot's after is the seq it brings this client up to.
			if seq, ok := ev["seq"].(float64); ok {
				p.at.Store(&resumeAt{epoch: str(ev["epoch"]), seq: uint64(seq)})
			} else if a, ok := ev["after"].(float64); ok && ev["type"] == "snapshot" {
				p.at.Store(&resumeAt{epoch: str(ev["epoch"]), seq: uint64(a)})
			}
			tw.write(line)
			ch <- evMsg(ev)
			return true
		}
		for _, line := range early {
			if !deliver(line) {
				c.Close()
				ch <- eofMsg{proc: p}
				return
			}
		}
		for sc.Scan() {
			if !deliver(sc.Bytes()) {
				break
			}
		}
		c.Close()
		ch <- eofMsg{proc: p}
	}()
	return p, nil
}

// reusedLine says which session a plain dun resumed, and how to get a new
// one instead.
func reusedLine(workspace, id string) string {
	n := 0
	for _, it := range harness.SessionHistory(harness.SessionFile(workspace, id)) {
		if it.Kind == "user" || it.Kind == "assistant" {
			n++
		}
	}
	age := "nothing saved yet"
	if st, err := os.Stat(harness.SessionFile(workspace, id)); err == nil {
		age = textfmt.RelTime(st.ModTime())
	}
	unit := "messages"
	if n == 1 {
		unit = "message"
	}
	return fmt.Sprintf("resumed %s (%s, %d %s) — /new for a fresh session", id, age, n, unit)
}

// upgradeAsked records the build pairs this TUI already asked dund to move
// between, so a failed upgrade is reported instead of retried forever.
var upgradeAsked = map[string]bool{}

// attachConn is the TUI's writer to the service. The TUI writes engine
// commands as JSON lines; each is sent with the session named.
type attachConn struct {
	c       net.Conn
	session string
	mu      sync.Mutex
	n       int
	early   [][]byte      // events read while waiting for an answer
	wait    time.Duration // how long call waits; 0 = ackWait
	noHello bool          // the hello's wait passed with no reply (checkDundBuild)
}

// Write takes one JSON command per call (json.Encoder writes one per
// Encode) and sends it framed for the session.
func (a *attachConn) Write(b []byte) (int, error) {
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		return 0, err
	}
	m["v"], m["session"] = proto.Version, a.session
	out, err := json.Marshal(m)
	if err != nil {
		return 0, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, err := a.c.Write(append(out, '\n')); err != nil {
		return 0, err
	}
	return len(b), nil
}

func (a *attachConn) Close() error { return a.c.Close() }

// call sends a command and reads until the event that answers it (an ack,
// or a reply such as a session list), keeping the events read on the way for
// the stream.
func (a *attachConn) call(sc *bufio.Scanner, session string, payload any) (proto.Event, error) {
	a.mu.Lock()
	a.n++
	cid := fmt.Sprintf("tui%d", a.n)
	cmd := proto.NewCommand(cid, payload)
	cmd.Session = session
	err := json.NewEncoder(a.c).Encode(cmd)
	a.mu.Unlock()
	if err != nil {
		return proto.Event{}, err
	}
	wait := a.wait
	if wait == 0 {
		wait = ackWait
	}
	_ = a.c.SetReadDeadline(time.Now().Add(wait))
	defer a.c.SetReadDeadline(time.Time{})
	for sc.Scan() {
		var ev proto.Event
		if json.Unmarshal(sc.Bytes(), &ev) != nil {
			continue
		}
		if ev.Re == cid {
			if ack, ok := ev.Payload.(*proto.Ack); ok && ack.Error != "" {
				return ev, errors.New(ack.Error)
			}
			return ev, nil
		}
		// An error answering no command is dund saying why it is about to
		// hang up (e.g. it cannot tell who is connecting).
		if ack, ok := ev.Payload.(*proto.Ack); ok && ev.Re == "" && ack.Error != "" {
			return ev, errors.New(ack.Error)
		}
		a.early = append(a.early, append([]byte(nil), sc.Bytes()...))
	}
	if err := sc.Err(); err != nil {
		return proto.Event{}, err
	}
	return proto.Event{}, errors.New("dund closed the connection (if it crashed, the reason is in " + dunconfig.DundLog() + ")")
}

// restartWith asks the service to restart this session's engine with new
// flags (a model switch).
func (p *dunProc) restartWith(o TuiOpts) bool {
	if p == nil {
		return false
	}
	return json.NewEncoder(p.stdin).Encode(map[string]any{"type": "restart", "args": engineArgs(o)}) == nil
}

// moveEngine asks the service to restart this session's engine, same
// flags, on dund's build (proto.MoveEngine): when nothing holds it, or with
// force, now. A held engine's ack names what holds it (a notification).
func (p *dunProc) moveEngine(force bool) bool {
	if p == nil {
		return false
	}
	return json.NewEncoder(p.stdin).Encode(map[string]any{"type": "move_engine", "force": force}) == nil
}

// leave tells the service this client is exiting (/exit): it stops the
// engine unless the session persists or another client is attached.
func (p *dunProc) leave() bool {
	if p == nil {
		return false
	}
	return json.NewEncoder(p.stdin).Encode(map[string]any{"type": "leave"}) == nil
}

// persist sets or asks the session's persist setting ("on", "off",
// "status", or "" — on if off, else status); a persist event answers.
func (p *dunProc) persist(mode string) bool {
	if p == nil {
		return false
	}
	return json.NewEncoder(p.stdin).Encode(map[string]any{"type": "persist", "mode": mode}) == nil
}

// forget asks the service to drop this session (after /close deleted it).
func (p *dunProc) forget() bool {
	if p == nil {
		return false
	}
	return json.NewEncoder(p.stdin).Encode(map[string]any{"type": "forget"}) == nil
}

// UI state: what this user's clients share in a session, kept by dund per
// member — the sent-input history (ctrl+↑/↓) and an unsent draft. Other
// members never see it.

const uiHistoryMax = 200

// uiGet asks for this user's UI state; it comes back as a ui_state event.
func (p *dunProc) uiGet() {
	if p == nil {
		return
	}
	_ = json.NewEncoder(p.stdin).Encode(map[string]any{"type": "ui_get"})
}

// saveUI stores the draft and the sent history.
func (m tuiModel) saveUI() {
	if m.proc == nil || m.replaying {
		return
	}
	hist := m.history
	if len(hist) > uiHistoryMax {
		hist = hist[len(hist)-uiHistoryMax:]
	}
	draft := m.input.Value()
	if m.askDraftSet { // the composer holds an answer being typed, not the draft
		draft = m.askDraft.Value()
	}
	_ = json.NewEncoder(m.proc.stdin).Encode(map[string]any{"type": "ui_put",
		"state": map[string]any{"history": hist, "draft": draft}})
}

// applyUI takes in UI state another of this user's clients saved: the
// history replaces ours when ours is empty or shorter, and the draft fills
// an empty input — never what is being typed.
func (m tuiModel) applyUI(v any) tuiModel {
	st, _ := v.(map[string]any)
	if hs, ok := st["history"].([]any); ok && len(hs) >= len(m.history) {
		m.history = make([]string, 0, len(hs)) // not [:0]: model copies share the array
		for _, h := range hs {
			if s, ok := h.(string); ok {
				m.history = append(m.history, s)
			}
		}
		m.histIdx = len(m.history)
	}
	if d, _ := st["draft"].(string); d != "" && strings.TrimSpace(m.input.Value()) == "" {
		m.input.SetValue(d)
	}
	return m
}

// DundSessions is dundSessions for the other clients in this binary
// (dun sessions).
func DundSessions() ([]proto.SessionSummary, error) { return dundSessions() }

// dundSessions lists this user's sessions in dund, every workspace. It does
// not start dund: no service means no sessions beyond the files.
func dundSessions() ([]proto.SessionSummary, error) {
	c, err := net.DialTimeout("unix", dundcli.Socket(dunconfig.DunHome()), time.Second)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	sc := bufio.NewScanner(c)
	sc.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	ac := &attachConn{c: c, wait: 3 * time.Second}
	ev, err := ac.call(sc, "", &proto.ListSessions{})
	if err != nil {
		return nil, err
	}
	l, ok := ev.Payload.(*proto.SessionList)
	if !ok {
		return nil, fmt.Errorf("dund answered sessions with %s", ev.Type)
	}
	return l.Items, nil
}

// jobUsage asks what background job id's processes are doing; dund answers
// with a job_usage event (jobview.go).
func (p *dunProc) jobUsage(id int) bool {
	if p == nil {
		return false
	}
	return json.NewEncoder(p.stdin).Encode(map[string]any{"type": "job_usage", "job": id}) == nil
}

// DialDund is dialDund for the other clients in this binary (dun msg): they
// carry no provider key of their own, so the service they start gets only the
// environment's.
func DialDund() (net.Conn, error) { return dialDund("") }
