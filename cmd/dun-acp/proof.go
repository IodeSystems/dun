package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/iodesystems/dun/internal/buildinfo"
	"github.com/iodesystems/dun/internal/fsutil"
	"github.com/iodesystems/dun/internal/update"
)

// An update's check, stage 1: observe and record only (docs/relay.md
// "Checking an update"; incident 2026-12-28: a remote Mac updated from
// the desk came back on the relay in setup mode, unusable). After an
// install, and at the start of a gateway whose binary is not its home's
// proved build, the check asks the gateway, on loopback with the home's
// token, for the routes a desk needs, and records in the home's
// update.json either proved (the build, the routes it served, its link)
// or failed: <reason>. It puts nothing back; the desk offers Roll back.

// runningFile is the gateway's own state for the check, in its home.
const runningFile = "running.json"

// running is running.json: which build the gateway in this home is, and
// its link. Whether it serves is the check's to ask.
type running struct {
	PID     int       `json:"pid"`
	Version string    `json:"version"`
	Started time.Time `json:"started"`
	File    string    `json:"file"`            // its binary's file id (fileID)
	URL     string    `json:"url"`             // its own address, where the relay's streams go
	Relay   string    `json:"relay,omitempty"` // the relay it dials; "" for none
	RelayUp bool      `json:"relay_up,omitempty"`
	// Hostless: the app and relay, no host routes (serve --hostless).
	Hostless bool `json:"hostless,omitempty"`
}

// liveState writes this gateway's running.json. nil writes nothing.
type liveState struct {
	dir string
	mu  sync.Mutex
	r   running
}

func newLive(dir string) *liveState {
	l := &liveState{dir: dir, r: running{PID: os.Getpid(), Version: version, Started: time.Now().UTC()}}
	if exe, err := buildinfo.SelfExe(); err == nil {
		l.r.File = fileID(exe)
	}
	return l
}

// listening: the gateway serves at url. The file is written from here on.
func (l *liveState) listening(url string) { l.set(func(r *running) { r.URL = url }) }

// linkTo: the gateway dials relay.
func (l *liveState) linkTo(relay string) { l.set(func(r *running) { r.Relay = relay }) }

// linkUp: the relay link came up, or dropped (hostlink.Link.OnUp).
func (l *liveState) linkUp(up bool) { l.set(func(r *running) { r.RelayUp = up }) }

func (l *liveState) set(f func(*running)) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	f(&l.r)
	if l.r.URL == "" {
		return
	}
	b, _ := json.Marshal(l.r)
	if err := fsutil.WriteAtomic(filepath.Join(l.dir, runningFile), append(b, '\n'), 0o600); err != nil {
		note(l.dir, "running.json: %v (an update cannot check this gateway)", err)
	}
}

func readRunning(dir string) (running, error) {
	var r running
	b, err := os.ReadFile(filepath.Join(dir, runningFile))
	if err != nil {
		return r, err
	}
	return r, json.Unmarshal(b, &r)
}

// The routes the check asks, in their cheapest form: /sessions with no
// dund rows and no listing agents run. A desk needs /agents and /setup
// (served in setup mode too): the floor; the proved build's routes raise
// it. The hostless app has no host routes: its /healthz, with no token.
var (
	checkRoutes    = []string{"/agents", "/setup", "/sessions"}
	floorRoutes    = []string{"/agents", "/setup"}
	hostlessRoutes = []string{"/healthz"}
	routeQuery     = map[string]string{"/sessions": "?dund=0&agents=0"}
)

// The check's clock: a pass must hold checkHold with no reset; it looks
// every checkEvery, for at most --check-within (defaultCheckWithin); a
// link down less than linkGrace is not a reset; one route's answer may
// take askTimeout before it is "no answer". Variables for tests.
var (
	checkHold  = time.Minute
	checkEvery = 2 * time.Second
	linkGrace  = time.Minute
	askTimeout = 15 * time.Second
)

const defaultCheckWithin = 10 * time.Minute

// checker checks the build at g.Exe in g.Home. Its fields are the world it
// acts on.
type checker struct {
	g      gateway
	within time.Duration
	alive  func(pid int) bool
	ask    func(ctx context.Context, url, token, route string) (int, error)
	now    func() time.Time
}

func newChecker(g gateway, within time.Duration) *checker {
	return &checker{g: g, within: within, alive: pidAlive, ask: askRoute, now: time.Now}
}

// askRoute GETs route on url with token: its status, or an error for no
// answer (refused, or slower than askTimeout).
func askRoute(ctx context.Context, url, token, route string) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, askTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url+route+routeQuery[route], nil)
	if err != nil {
		return 0, err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, err
	}
	resp.Body.Close()
	return resp.StatusCode, nil
}

// errCantCheck: the gateway's home shows no gateway this process can
// check (another user's home, a gateway from before running.json).
var errCantCheck = errors.New("can't check here")

// canCheck says whether a gateway lives in this home: it wrote
// running.json.
func (c *checker) canCheck() error {
	if _, err := readRunning(c.g.Home); err != nil {
		return fmt.Errorf("%w: no gateway writes running.json in %s", errCantCheck, c.g.Home)
	}
	return nil
}

// run is one check: under the home's check.lock (one at a time; a second
// finds it held and leaves it), it records checking, then proved or
// failed. A build the home already proved is not checked again.
func (c *checker) run(ctx context.Context) error {
	if err := c.canCheck(); err != nil {
		note(c.g.Home, "%v", err)
		return nil
	}
	unlock, ok, err := fsutil.TryLockFile(filepath.Join(c.g.Home, "check.lock"))
	if err != nil {
		return err
	}
	if !ok {
		return nil // another check of this home runs
	}
	defer unlock()
	file := fileID(c.g.Exe)
	st := update.LoadState(update.StateFile(c.g.Home))
	if st.Proved != nil && st.Proved.File == file {
		return nil
	}
	floor, needLink := c.floor(st)
	_ = update.EditState(c.g.Home, func(s *update.State) {
		s.Check = &update.Check{File: file, At: c.now().UTC(), State: update.CheckRunning}
	})
	r, routes, err := c.watch(ctx, file, floor, needLink)
	if err != nil {
		reason := err.Error()
		_ = update.EditState(c.g.Home, func(s *update.State) {
			s.Check = &update.Check{File: file, Version: r.Version, At: c.now().UTC(), State: update.CheckFailed, Reason: reason}
		})
		note(c.g.Home, "dun-acp %s at %s failed its check: %s (nothing was put back: dun-acp update --rollback, or Roll back on the desk)", orUnknown(r.Version), c.g.Exe, reason)
		return nil
	}
	_ = update.EditState(c.g.Home, func(s *update.State) {
		s.Proved = &update.Proved{File: file, Version: r.Version, At: c.now().UTC(), Routes: routes, Link: r.RelayUp}
		s.Check = &update.Check{File: file, Version: r.Version, At: c.now().UTC(), State: update.CheckProved}
	})
	how := "serves " + strings.Join(routes, " ")
	if r.RelayUp {
		how = "on the relay " + r.Relay + ", " + how
	}
	note(c.g.Home, "dun-acp %s checked: works (pid %d, %s, held %s)", r.Version, r.PID, how, checkHold)
	return nil
}

func orUnknown(v string) string {
	if v == "" {
		return "(version not known)"
	}
	return v
}

// floor is what the build must show: the floor routes and every route the
// proved build served; its link when the proved build's was up.
func (c *checker) floor(st update.State) ([]string, bool) {
	out := append([]string(nil), floorRoutes...)
	if st.Proved == nil {
		return out, false
	}
	for _, rt := range st.Proved.Routes {
		if !contains(out, rt) {
			out = append(out, rt)
		}
	}
	return out, st.Proved.Link
}

func contains(xs []string, x string) bool {
	for _, y := range xs {
		if y == x {
			return true
		}
	}
	return false
}

// look is one look's verdict: pass, not yet (no answer: the hold runs
// on), or reset (a wrong answer: the hold starts again), with why.
type verdict int

const (
	pass verdict = iota
	notYet
	reset
)

// watch looks every checkEvery until a pass has held checkHold with no
// reset, or within ends: the gateway, the routes it served, or the last
// reason it did not pass.
func (c *checker) watch(ctx context.Context, file string, floor []string, needLink bool) (running, []string, error) {
	ctx, cancel := context.WithTimeout(ctx, c.within)
	defer cancel()
	var since, downSince time.Time
	heldPID := 0
	last := errors.New("no look yet")
	var lastReset error // the last wrong answer: the reason, when one came
	var lastR running
	for {
		r, routes, v, why := c.look(ctx, file, floor)
		if r.File == file {
			lastR = r
		}
		if v != pass && why != nil {
			last = why
		}
		if v == pass && needLink && !r.RelayUp {
			if downSince.IsZero() {
				downSince = c.now()
			}
			last = fmt.Errorf("dun-acp %s is not on the relay %s", r.Version, r.Relay)
			if c.now().Sub(downSince) >= linkGrace {
				v = reset
			} else {
				v = notYet
			}
		} else if v == pass {
			downSince = time.Time{}
		}
		switch {
		case v == reset:
			since, heldPID, lastReset = time.Time{}, 0, last
		case v == pass && (since.IsZero() || r.PID != heldPID):
			since, heldPID = c.now(), r.PID
		}
		if v == pass && c.now().Sub(since) >= checkHold {
			return r, routes, nil
		}
		select {
		case <-ctx.Done():
			switch {
			case lastReset != nil:
				last = lastReset
			case v == pass:
				last = fmt.Errorf("dun-acp %s served, but not for %s in a row", r.Version, checkHold)
			}
			return lastR, nil, fmt.Errorf("%w (within %s)", last, c.within)
		case <-time.After(checkEvery):
		}
	}
}

// look asks the gateway once.
func (c *checker) look(ctx context.Context, file string, floor []string) (running, []string, verdict, error) {
	r, err := readRunning(c.g.Home)
	switch {
	case err != nil || r.File != file:
		return r, nil, notYet, errors.New("no gateway of the installed build has started")
	case !c.alive(r.PID):
		return r, nil, notYet, fmt.Errorf("dun-acp %s (pid %d) is not running", r.Version, r.PID)
	}
	tok := ""
	routes := checkRoutes
	if r.Hostless {
		routes, floor = hostlessRoutes, hostlessRoutes
	} else {
		b, err := os.ReadFile(filepath.Join(c.g.Home, "token"))
		if err != nil {
			return r, nil, notYet, fmt.Errorf("the home's token: %v", err)
		}
		tok = strings.TrimSpace(string(b))
	}
	var served, bad []string
	noAnswer := ""
	for _, rt := range routes {
		code, err := c.ask(ctx, r.URL, tok, rt)
		switch {
		case err != nil:
			if contains(floor, rt) {
				noAnswer = rt
			}
		case code >= 200 && code < 300:
			served = append(served, rt)
		case contains(floor, rt) && (code >= 500 || code == http.StatusUnauthorized || code == http.StatusForbidden):
			bad = append(bad, fmt.Sprintf("%s (%d)", rt, code))
		case contains(floor, rt):
			noAnswer = fmt.Sprintf("%s (%d)", rt, code)
		}
	}
	if len(bad) > 0 {
		return r, nil, reset, fmt.Errorf("dun-acp %s does not serve %s", r.Version, strings.Join(bad, ", "))
	}
	if noAnswer != "" {
		return r, nil, notYet, fmt.Errorf("dun-acp %s has not served %s", r.Version, noAnswer)
	}
	return r, served, pass, nil
}

// startCheck is a gateway's start as a trigger: when its binary is not
// the home's proved build, it starts dun-acp update --prove for this
// gateway, handed its home and unit: in a user unit of its own when the
// gateway is a user unit (systemd-run --user, so the gateway's restart
// does not end it), else in its own session.
func startCheck(g gateway, rs *restarter) {
	st := update.LoadState(update.StateFile(g.Home))
	if st.Proved != nil && st.Proved.File == fileID(g.Exe) {
		return
	}
	args := []string{"update", "--prove", "--home", g.Home, "--unit", g.Unit}
	if g.Scope == scopeUser {
		sr := append([]string{"--user", "--collect", "--quiet", "-E", "DUN_ACP_HOME=" + g.Home, "--", g.Exe}, args...)
		if err := rs.run("systemd-run", sr...); err == nil {
			return
		}
	}
	if err := rs.spawn(g.Exe, args...); err != nil {
		note(g.Home, "this gateway's build is not checked yet, and its check did not start: %v", err)
	}
}
