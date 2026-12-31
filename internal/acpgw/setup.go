package acpgw

// Setup mode (docs/product.md "Phase 0, step by step", step 9: a gateway
// needs dund; docs/dun-acp.md "Setup mode: a gateway needs dund"). A host
// is useful only with a dund beside its gateway: dund holds the host's
// model, which every screen reads. A gateway that requires dund (serve:
// UseDund) and finds none it can use runs in setup mode only: /agents
// lists no agent and says why (its "dund" field), every other host-scoped
// route answers 503 with the same words, no session's process is started,
// and there is one action. "Unusable" is: no dund answers (dun missing, a
// start that failed, a socket that does not answer, not running), or the
// dund that answers is too old to keep the model (its model_subscribe is
// refused). The action is Set up (install the managed dun when the host
// has none or its dun is too old for this gateway, then start dund with
// it, or move an old dund onto it) or, for an old dund whose fix is the
// host's dun, Restart (ask it to move onto the host's dun at its next
// quiet moment). The host's dun is too old (dunOld) when its `dund wake`
// has no --start, or when it is the old dund's own version: Restart onto
// it cannot help. /updates, /updates/… and /term/ are served too, so a
// person who reached the host can always update the gateway or open a
// shell (Carl 2026-12-28: "we shouldn't have a connection, upgrade, and
// then lose the connection").
//
// With dun installed and dund not running (stopped, or a socket left that
// does not answer) the gateway starts dund itself, the start Set up runs
// (`dun dund wake --start`), without waiting for a click (Carl
// 2026-12-23): once per time dund is down. A start that fails is setup
// mode "failed" with Try again, and the gateway does not try again by
// itself until dund has been up. No dun (Set up installs it) and an old
// dund (Restart) and a host's dun too old to start it (Set up installs
// the managed dun) wait for the person.
//
// When dund is usable again the gateway leaves setup mode on its own: the
// model follower subscribes, the desks still connected are pushed the
// change (_dun/model with "setup"), and a desk drawing the setup screen
// holds GET /setup?wait=1 open, which answers when the status changes.
// Nothing polls dund: the follower looks again when dund's socket changes
// on disk (sockwatch.go), when an action ran, or when a desk looks at an
// old dund.
//
// Host-scoped routes:
//
//	GET  /setup          the host's dund: {up, host, problem, say, detail, error, action, state, install}
//	GET  /setup?wait=1   the same, once it differs from ?have=<its last answer's key> (or after ~50 s)
//	POST /setup          the action: Set up, or Restart; GET /setup follows it
//
// A gateway that does not require dund (a test's, unless it asks) never
// enters setup mode; its /agents carries no "dund" field.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/iodesystems/dun/internal/dundask"
	"github.com/iodesystems/dun/proto"
)

// DundStatus is the host's dund as the desk draws it.
type DundStatus struct {
	Up   bool   `json:"up"`
	Host string `json:"host"`
	// Problem, when it is not up: "missing" (no dun on the host), "olddun"
	// (the host's dun is too old for this gateway: Set up installs the
	// managed dun), "failed" (the action did not work: Error), "old" (dund
	// answers, too old to keep the model; Restart moves it onto the host's
	// dun), "unreachable" (its socket is there and does not answer),
	// "stopped" (it is not running).
	Problem string `json:"problem,omitempty"`
	Say     string `json:"say,omitempty"`    // the headline: "dund isn't running on hz"
	Detail  string `json:"detail,omitempty"` // what is wrong, in plain words
	Error   string `json:"error,omitempty"`  // the failure's own words
	// Action is "setup" or "restart" (an old dund) when POST /setup can fix
	// it; "" when the person must act on the host.
	Action string `json:"action,omitempty"`
	// State, while the action runs: "installing" (the managed dun),
	// "starting" (dund), "restarting" (an old dund, onto the host's dun).
	State   string         `json:"state,omitempty"`
	Install *InstallStatus `json:"install,omitempty"`
	// Key names this answer: GET /setup?wait=1&have=<key> waits for another.
	Key string `json:"key,omitempty"`
}

// setupHub is the gateway's setup mode.
type setupHub struct {
	mu      sync.Mutex
	require bool   // the gateway needs dund (UseDund; a test sets it)
	state   string // "", "installing", "starting", "restarting"
	err     string // the last action's failure, until dund is usable
	// old: the dund at oldSock refused model_subscribe (oldWhy), its
	// version oldVer ("" not known).
	old     bool
	oldSock string
	oldWhy  string
	oldVer  string
	// The last look at dund, kept for setupCache: every gated request
	// asks.
	at   time.Time
	up   bool
	sock string // dund's socket path as found ("" none)
	// noted is the last state pushed to the desks ("up", "down", "" none).
	noted string
	// tried: the gateway started dund by itself since dund was last up
	// (autoStart); the next is the person's. Any look that finds dund's
	// socket answering clears it (dundReach, setLive): a dund that dies
	// before the follower subscribes is started again.
	tried bool
	// live: the follower is subscribed to dund's model.
	live bool
	// changed is closed (and replaced) at each change a waiting GET
	// /setup answers; retry wakes the model follower (model.go).
	changed chan struct{}
	retry   chan struct{}
	// What the follower did, counted for the tests: its looks at dund,
	// the ones a socket event woke, and the starts of dund run.
	looks, sockWakes, starts int
	// probes: `dund wake --help`'s verdict per dun file (dunCanStart).
	probes map[string]bool
}

var (
	// setupCache is how long one look that found dund up answers the gate.
	setupCache = 500 * time.Millisecond
	// setupStartWait is how long Set up waits for the dund it started to
	// answer, and Restart for the old one to come back new.
	setupStartWait = 30 * time.Second
	restartWait    = 2 * time.Minute
	// setupLongPoll bounds a waiting GET /setup.
	setupLongPoll = 50 * time.Second
)

func (h *setupHub) init() {
	h.changed = make(chan struct{})
	h.retry = make(chan struct{}, 1)
}

// changedLocked wakes the waiting GET /setup's (h.mu held).
func (h *setupHub) changedLocked() {
	close(h.changed)
	h.changed = make(chan struct{})
}

// kick wakes the model follower to look at dund again.
func (h *setupHub) kick() {
	select {
	case h.retry <- struct{}{}:
	default:
	}
}

// looked counts one of the follower's looks at dund.
func (h *setupHub) looked() {
	h.mu.Lock()
	h.looks++
	h.mu.Unlock()
}

// sockWoke counts a look a change on dund's socket woke.
func (h *setupHub) sockWoke() {
	h.mu.Lock()
	h.sockWakes++
	h.mu.Unlock()
}

// setLive records whether the follower is subscribed, and says whether it
// was; dund up again ends the time it was down, so a later stop is
// started again by itself.
func (h *setupHub) setLive(live bool) (was bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if live {
		h.tried = false
	}
	was = h.live
	if h.live != live {
		h.live = live
		h.changedLocked()
	}
	return was
}

// requireDund makes the gateway need dund: with none usable it runs in
// setup mode.
func (s *Server) requireDund() {
	s.setup.mu.Lock()
	s.setup.require = true
	s.setup.mu.Unlock()
}

// dundReach looks at dund (fresh, or the look within setupCache): up when
// its socket answers; sock is its path when there is one.
func (s *Server) dundReach(fresh bool) (up bool, sock string) {
	h := &s.setup
	h.mu.Lock()
	// Only an up is kept: a gateway in setup mode looks again each time,
	// so dund coming up is seen at once.
	if !fresh && h.up && !h.at.IsZero() && time.Since(h.at) < setupCache {
		up, sock = h.up, h.sock
		h.mu.Unlock()
		return up, sock
	}
	h.mu.Unlock()
	sock = s.msg.dund()
	if sock != "" {
		if c, err := net.DialTimeout("unix", sock, time.Second); err == nil {
			c.Close()
			up = true
		}
	}
	h.mu.Lock()
	h.at, h.up, h.sock = time.Now(), up, sock
	if up {
		h.tried = false // dund was up: its next stop is a new time down
	}
	h.mu.Unlock()
	return up, sock
}

// markOld records that the dund at sock is too old to keep the model (the
// follower's model_subscribe was refused with why); logged once per dund.
func (s *Server) markOld(sock, why string) {
	ver := ""
	if r, err := dundHello(sock); err == nil {
		ver = r.Version
	}
	h := &s.setup
	h.mu.Lock()
	again := h.old && h.oldSock == sock && h.oldVer == ver
	h.old, h.oldSock, h.oldWhy, h.oldVer = true, sock, why, ver
	if !again {
		h.changedLocked()
	}
	h.mu.Unlock()
	if !again {
		s.Logf("dun-acp: dund %s at %s is older than this gateway (%s): setup mode until it is restarted onto a newer dun", orUnknown(ver), sock, why)
	}
}

// clearOld: the dund that answers keeps the model.
func (s *Server) clearOld() {
	h := &s.setup
	h.mu.Lock()
	if h.old {
		h.old = false
		h.changedLocked()
	}
	h.mu.Unlock()
}

func orUnknown(v string) string {
	if v == "" {
		return "(version unknown)"
	}
	return v
}

// dundHello is dund's answer to Hello.
func dundHello(sock string) (*proto.HelloReply, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ev, err := dundAsk(ctx, sock, &proto.Hello{Version: "dun-acp"})
	if err != nil {
		return nil, err
	}
	r, ok := ev.Payload.(*proto.HelloReply)
	if !ok {
		return nil, errors.New("no hello")
	}
	return r, nil
}

// inSetup: the gateway needs dund and none it can use answers.
func (s *Server) inSetup() bool {
	s.setup.mu.Lock()
	req, old := s.setup.require, s.setup.old
	s.setup.mu.Unlock()
	if !req {
		return false
	}
	if old {
		return true
	}
	up, _ := s.dundReach(false)
	return !up
}

// setupErr is the refusal of what setup mode does not do (a session's
// process, a route), nil when the gateway is not in setup mode.
func (s *Server) setupErr() error {
	if !s.inSetup() {
		return nil
	}
	return fmt.Errorf("dund isn't usable on %s: the host is in setup mode, and its action on the desk fixes it", s.Name)
}

// setupStatus is the host's dund for the desk; nil when the gateway does
// not require dund.
func (s *Server) setupStatus(ctx context.Context) *DundStatus {
	st := s.setupStatusOf(ctx)
	if st != nil {
		b, _ := json.Marshal(st)
		sum := sha256.Sum256(b)
		st.Key = hex.EncodeToString(sum[:8])
	}
	return st
}

func (s *Server) setupStatusOf(ctx context.Context) *DundStatus {
	h := &s.setup
	h.mu.Lock()
	req, state, lastErr, old, oldVer := h.require, h.state, h.err, h.old, h.oldVer
	h.mu.Unlock()
	if !req {
		return nil
	}
	st := &DundStatus{Host: s.Name}
	up, sock := s.dundReach(false)
	if up && !old && state == "" {
		h.mu.Lock()
		h.err = "" // a failure before it came up is past
		h.mu.Unlock()
		st.Up = true
		return st
	}
	st.Say = "dund isn't running on " + s.Name
	st.Action = "setup"
	st.State = state
	dun, tooOld := s.setupDun(ctx, old && up)
	if old && up {
		st.Say = "dund is older than this gateway on " + s.Name
		if !tooOld {
			st.Action = "restart"
		}
	}
	switch {
	case state == "installing":
		st.Detail = "Installing dun from its signed release."
		st.Install = s.installStatus()
	case state == "starting":
		st.Detail = "Starting dund."
	case state == "restarting":
		st.Detail = "dund moves onto " + s.dunTarget(ctx) + " once nothing is busy."
	case tooOld:
		// Before a failure: what failed was the old dun, and Set up's
		// install is the fix. A failed install shows as its Error.
		st.Problem, st.Error = "olddun", lastErr
		st.Detail = "This host's dun (" + orUnknown(s.dunVersionOf(ctx, dun)) + ") is older than this gateway needs."
		if s.canInstallDun() {
			st.Detail += " Set up installs dun for this gateway from its signed release and starts it."
		} else {
			st.Action = ""
			st.Detail += " This gateway has no release to install one from: update dun on " + s.Name + ", then refresh."
		}
	case lastErr != "":
		st.Problem, st.Error = "failed", lastErr
		st.Detail = map[string]string{"setup": "dund did not start.", "restart": "dund did not restart."}[st.Action]
	case old && up:
		st.Problem = "old"
		st.Detail = "dund " + orUnknown(oldVer) + " does not keep the host's model: restart it onto " + s.dunTarget(ctx) + "."
	case dun == nil:
		st.Problem = "missing"
		if s.canInstallDun() {
			st.Detail = "dun isn't installed here. Set up installs it from its signed release, then starts dund."
		} else {
			st.Action = ""
			st.Detail = "dun isn't installed here, and this gateway has no release to install it from: install dun on " + s.Name + ", then refresh."
		}
	case sock != "":
		st.Problem = "unreachable"
		st.Detail = "dund's socket is there but does not answer (" + sock + ")."
	default:
		st.Problem = "stopped"
		st.Detail = "dun is installed; dund is not running."
	}
	return st
}

// dunTarget names the dun an old dund moves onto (setupDun): its version,
// else "the host's dun".
func (s *Server) dunTarget(ctx context.Context) string {
	if a, _ := s.setupDun(ctx, true); a != nil {
		if v := s.dunVersionOf(ctx, a); v != "" {
			return "dun " + v
		}
	}
	return "the host's dun"
}

// dunVersionOf is a's version, as the detection found it ("" not known).
func (s *Server) dunVersionOf(ctx context.Context, a *Agent) string {
	rows, _, _ := s.detected(ctx)
	for _, r := range rows {
		if r.ID == a.Name {
			return r.Version
		}
	}
	return ""
}

// setupDun is the dun Set up starts dund with (or moves an old dund onto,
// oldUp): the host's dun (dunAgent), or the managed dun when the host's
// is too old (dunOld) and the managed one is installed and is not. tooOld:
// a is too old, and Set up installs the managed dun. nil: no dun.
func (s *Server) setupDun(ctx context.Context, oldUp bool) (a *Agent, tooOld bool) {
	a = s.dunAgent(ctx)
	if a == nil || !s.dunOld(ctx, a, oldUp) {
		return a, false
	}
	if m := s.agent(ManagedDunID); m != nil && !m.isGone() && m != a && !s.dunOld(ctx, m, oldUp) {
		return m, false
	}
	return a, true
}

// dunOld: the host's dun a is too old for this gateway, so Set up installs
// the managed dun: its `dund wake` has no --start (every release before
// the gateway's setup mode), or the dund that answers is old (oldUp) and
// is a's own version, so Restart onto a would bring back the same dund.
// The managed dun too old is updated by Set up's install.
func (s *Server) dunOld(ctx context.Context, a *Agent, oldUp bool) bool {
	return (oldUp && s.oldDundIs(ctx, a)) || !s.dunCanStart(ctx, a)
}

// oldDundIs: the old dund that answers is a's version.
func (s *Server) oldDundIs(ctx context.Context, a *Agent) bool {
	s.setup.mu.Lock()
	ov := s.setup.oldVer
	s.setup.mu.Unlock()
	v := s.dunVersionOf(ctx, a)
	return v != "" && strings.TrimPrefix(v, "v") == strings.TrimPrefix(ov, "v")
}

// dunCanStart: a's `dund wake` takes --start, by its own help (`dun dund
// wake --help` names the flag), asked once per file. A dun that cannot be
// asked (it does not run, or its help hangs) is not judged old: the start
// says what is wrong.
func (s *Server) dunCanStart(ctx context.Context, a *Agent) bool {
	a.mu.Lock()
	command := a.cfg.Command
	env := cleanEnv(os.Environ())
	for k, v := range a.cfg.Env {
		env = append(env, k+"="+v)
	}
	a.mu.Unlock()
	path, err := exec.LookPath(command)
	if err != nil {
		return true
	}
	key := path + "\x00" + fileState(path)
	h := &s.setup
	h.mu.Lock()
	ok, seen := h.probes[key]
	h.mu.Unlock()
	if seen {
		return ok
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "dund", "wake", "--help")
	cmd.Env, cmd.Dir = env, "/"
	out, err := cmd.CombinedOutput()
	var ee *exec.ExitError
	if err != nil && !errors.As(err, &ee) {
		return true // not run: not a verdict
	}
	if ctx.Err() != nil {
		return true
	}
	ok = strings.Contains(string(out), "--start")
	h.mu.Lock()
	if h.probes == nil {
		h.probes = map[string]bool{}
	}
	h.probes[key] = ok
	h.mu.Unlock()
	if !ok {
		s.Logf("dun-acp: %s (%s) has no `dund wake --start`: older than this gateway; Set up installs the managed dun", a.Name, path)
	}
	return ok
}

// canInstallDun: Set up can install the managed dun (detection is on and
// a signed release is known).
func (s *Server) canInstallDun() bool {
	s.dmu.Lock()
	defer s.dmu.Unlock()
	m := s.managed
	return s.det != nil && m != nil && len(m.Keys) > 0 && m.ManifestURL != ""
}

// serveSetup serves GET and POST /setup.
func (s *Server) serveSetup(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.gate(w, r); !ok {
		return
	}
	var st *DundStatus
	var e *opErr
	switch r.Method {
	case http.MethodGet:
		q := r.URL.Query()
		st, e = s.setupLook(r.Context(), q.Get("wait") == "1", q.Get("have"))
	case http.MethodPost:
		st, e = s.setupStart(r.Context())
	default:
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "GET or POST", http.StatusMethodNotAllowed)
		return
	}
	if e != nil {
		e.write(w)
		return
	}
	if st == nil {
		return // the desk went while it waited
	}
	writeJSON(w, http.StatusOK, st)
}

// setupLook is GET /setup's answer and the query setup's: setup mode's
// status, after a wait (up to setupLongPoll) for it to change from have
// when wait. nil, nil: ctx ended while it waited.
func (s *Server) setupLook(ctx context.Context, wait bool, have string) (*DundStatus, *opErr) {
	s.setup.mu.Lock()
	old := s.setup.old
	s.setup.mu.Unlock()
	if old {
		s.setup.kick() // a desk looks: is the old dund still there?
	}
	return s.setupAnswer(ctx, wait, have)
}

// setupStart is POST /setup's answer and the mutation startSetup's: Set
// up, then the status.
func (s *Server) setupStart(ctx context.Context) (*DundStatus, *opErr) {
	if err := s.startSetup(ctx); err != nil {
		return nil, &opErr{http.StatusConflict, err.Error()}
	}
	return s.setupAnswer(ctx, false, "")
}

func (s *Server) setupAnswer(ctx context.Context, wait bool, have string) (*DundStatus, *opErr) {
	// The change channel is taken before each look: a change between the
	// look and the wait wakes it.
	changed := func() <-chan struct{} {
		s.setup.mu.Lock()
		defer s.setup.mu.Unlock()
		return s.setup.changed
	}
	ch := changed()
	st := s.setupStatus(ctx)
	if st == nil {
		return nil, &opErr{http.StatusNotFound, "this gateway does not run with dund"}
	}
	if !wait {
		return st, nil
	}
	deadline := time.NewTimer(setupLongPoll)
	defer deadline.Stop()
	for st.Key == have {
		s.setup.mu.Lock()
		installing := s.setup.state == "installing"
		s.setup.mu.Unlock()
		var tick <-chan time.Time
		if installing {
			// The install's progress is not signalled: its bar moves
			// each second while the desk waits.
			tick = time.After(time.Second)
		}
		select {
		case <-ctx.Done():
			return nil, nil
		case <-deadline.C:
			return st, nil
		case <-ch:
		case <-tick:
		}
		ch = changed()
		st = s.setupStatus(ctx)
	}
	return st, nil
}

// startSetup starts the action in the background, unless dund is usable or
// one runs.
func (s *Server) startSetup(ctx context.Context) error {
	h := &s.setup
	h.mu.Lock()
	if !h.require {
		h.mu.Unlock()
		return errors.New("this gateway does not run with dund")
	}
	if h.state != "" {
		h.mu.Unlock()
		return nil // under way: GET /setup follows it
	}
	old := h.old
	h.mu.Unlock()
	up, sock := s.dundReach(true)
	if up && !old {
		return nil
	}
	restart := false
	if up && old {
		// Restart onto the host's dun, unless it is too old (dunOld):
		// then Set up installs the managed dun and moves dund onto it.
		a, tooOld := s.setupDun(ctx, true)
		restart = a != nil && !tooOld
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.state != "" {
		return nil
	}
	h.err = ""
	if restart {
		h.state = "restarting"
		go s.runSetup(func(ctx context.Context) error { return s.restartOld(ctx, sock) })
	} else {
		h.state = "starting"
		h.starts++
		oldSock := ""
		if up && old {
			oldSock = sock
		}
		go s.runSetup(func(ctx context.Context) error { return s.setupOnce(ctx, oldSock) })
	}
	h.changedLocked()
	return nil
}

// autoStart starts dund when dun is installed and dund is not running
// (stopped, or its socket there and not answering: `dund wake --start`
// leaves a dund whose pidfile is alive alone, and a new dund removes a
// stale socket before it listens): once per time dund is down, and not
// after an action failed. The follower runs it each time it finds dund
// away (model.go); desks see "starting" in the setup status pushed then.
func (s *Server) autoStart() {
	h := &s.setup
	h.mu.Lock()
	skip := !h.require || h.state != "" || h.tried || h.old || h.err != ""
	h.mu.Unlock()
	if skip {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	a, tooOld := s.setupDun(ctx, false)
	cancel()
	if a == nil || tooOld {
		// No dun, or one too old to start dund: Set up installs the
		// managed dun, at the person's word.
		return
	}
	h.mu.Lock()
	if h.state != "" || h.tried || h.old || h.err != "" {
		h.mu.Unlock()
		return
	}
	h.tried = true
	h.state = "starting"
	h.starts++
	h.changedLocked()
	h.mu.Unlock()
	s.Logf("dun-acp: dund is not running: starting it")
	go s.runSetup(func(ctx context.Context) error { return s.startDund(ctx, a) })
}

// runSetup runs the action, then records how it went.
func (s *Server) runSetup(do func(context.Context) error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	err := do(ctx)
	h := &s.setup
	h.mu.Lock()
	h.state = ""
	if err != nil {
		h.err = err.Error()
	}
	h.at = time.Time{} // look again
	h.changedLocked()
	h.mu.Unlock()
	if err != nil {
		s.Logf("dun-acp: dund: %v", err)
		return
	}
	s.Logf("dun-acp: dund is running")
	s.setup.kick()
}

// setupOnce is Set up: install the managed dun when the host has none or
// its dun is too old for this gateway (dunOld), then start dund with it
// and wait for it to answer; with an old dund at oldSock, ask that dund to
// move onto it instead.
func (s *Server) setupOnce(ctx context.Context, oldSock string) error {
	a, tooOld := s.setupDun(ctx, oldSock != "")
	if a == nil || tooOld {
		v := ""
		if a != nil {
			v = orUnknown(s.dunVersionOf(ctx, a))
		}
		if !s.canInstallDun() {
			if a != nil {
				return fmt.Errorf("this host's dun (%s) is older than this gateway needs, and this gateway has no release to install one from", v)
			}
			return fmt.Errorf("dun isn't installed on %s, and this gateway has no release to install it from", s.Name)
		}
		if a != nil {
			s.Logf("dun-acp: this host's dun %s is older than this gateway needs: installing the managed dun", v)
		}
		s.setState("installing")
		if err := s.installNow(); err != nil {
			return err
		}
		if a = s.agent(ManagedDunID); a == nil || a.isGone() {
			return errors.New("dun was installed, and the gateway does not find it")
		}
		if !s.dunCanStart(ctx, a) {
			return fmt.Errorf("the managed dun %s has no `dund wake --start` either: this gateway is newer than its channel's dun", orUnknown(s.dunVersionOf(ctx, a)))
		}
		if oldSock != "" && s.oldDundIs(ctx, a) {
			return fmt.Errorf("the managed dun %s is the old dund's own version: this gateway is newer than its channel's dun", orUnknown(s.dunVersionOf(ctx, a)))
		}
	}
	if oldSock != "" {
		s.setState("restarting")
		return s.restartOld(ctx, oldSock)
	}
	return s.startDund(ctx, a)
}

// startDund starts dund with the host's dun a, and waits for it to answer.
func (s *Server) startDund(ctx context.Context, a *Agent) error {
	s.setState("starting")
	line, err := s.dunDund(ctx, a, "wake", "--start")
	if err != nil {
		return err
	}
	return s.waitUsable(ctx, setupStartWait, func(up bool) bool { return up }, "dund did not answer after it was started ("+line+")")
}

// restartOld is Restart: ask the old dund at sock to move onto the dun
// Set up uses (setupDun) at its next quiet moment, then wait for the
// follower to find it new.
func (s *Server) restartOld(ctx context.Context, sock string) error {
	a, _ := s.setupDun(ctx, true)
	if a == nil {
		return fmt.Errorf("no dun on %s to restart dund onto", s.Name)
	}
	a.mu.Lock()
	exe := a.cfg.Command
	a.mu.Unlock()
	ver := s.dunVersionOf(ctx, a)
	if !dundask.Upgrade(sock, exe, ver, "dun-acp "+s.Version) {
		return fmt.Errorf("dund did not take the restart (a service manager may run it): restart it on %s with `dun dund service restart`", s.Name)
	}
	return s.waitUsable(ctx, restartWait, func(bool) bool {
		s.setup.mu.Lock()
		defer s.setup.mu.Unlock()
		return !s.setup.old
	}, "dund has not restarted yet: it moves once nothing is busy; Restart again to ask again")
}

// waitUsable waits up to limit for ok (given whether dund answers): it
// wakes the follower, and looks again at each change it records (it
// subscribed, or found the dund old), not on a timer.
func (s *Server) waitUsable(ctx context.Context, limit time.Duration, ok func(up bool) bool, why string) error {
	deadline := time.NewTimer(limit)
	defer deadline.Stop()
	for {
		s.setup.mu.Lock()
		ch := s.setup.changed // before the look: a change after it wakes this
		s.setup.mu.Unlock()
		up, _ := s.dundReach(true)
		if ok(up) {
			return nil
		}
		s.setup.kick()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-deadline.C:
			return errors.New(why)
		case <-ch:
		}
	}
}

func (s *Server) setState(state string) {
	s.setup.mu.Lock()
	s.setup.state = state
	s.setup.changedLocked()
	s.setup.mu.Unlock()
}

// installNow installs the managed dun and waits for it: the install /agents
// shows (agents.go startInstall), run here.
func (s *Server) installNow() error {
	s.dmu.Lock()
	if s.det.install.State == "running" {
		s.dmu.Unlock()
		return errors.New("an install of dun is already running: Set up again when it is done")
	}
	s.det.install = InstallStatus{Kind: "dun", State: "running"}
	s.dmu.Unlock()
	s.runInstall()
	if in := s.installStatus(); in != nil && in.State == "failed" {
		return errors.New("could not install dun: " + in.Error)
	}
	return nil
}

// noteSetup pushes the host's setup state to the desks connected, once per
// change: up false is setup mode (with the status the desk draws), up true
// is dund usable again (the desk reads the model and the host's agents).
func (s *Server) noteSetup(up bool) {
	h := &s.setup
	h.mu.Lock()
	if !h.require {
		h.mu.Unlock()
		return
	}
	n := map[bool]string{true: "up", false: "down"}[up]
	if h.noted == n || (h.noted == "" && up) {
		h.noted = n
		h.mu.Unlock()
		return // no change (the first look up is no news)
	}
	h.noted = n
	h.at = time.Time{}
	h.changedLocked()
	h.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	st := s.setupStatus(ctx)
	if st == nil {
		return
	}
	if up {
		st = &DundStatus{Up: true, Host: s.Name}
	}
	s.pushModel(modelPush{ModelAnswer: ModelAnswer{Host: s.Name}, Setup: st})
}

// unlessSetup is h, refused in setup mode.
func (s *Server) unlessSetup(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := s.setupErr(); err != nil {
			if _, ok := s.gate(w, r); !ok {
				return
			}
			w.Header().Set("X-Dun-Setup", "1")
			http.Error(w, err.Error(), http.StatusServiceUnavailable)
			return
		}
		h(w, r)
	}
}

// oldDundErr is a dund that refused model_subscribe before its first
// reply: one older than the model (it takes the command for a session's).
type oldDundErr struct{ msg string }

func (e *oldDundErr) Error() string { return "an older dund: " + e.msg }
