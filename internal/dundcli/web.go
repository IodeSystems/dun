package dundcli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/iodesystems/dun/internal/fsutil"
	"github.com/iodesystems/dun/proto"
)

// dund's HTTP listener, started and stopped while dund runs (USER
// 2026-11-17): `dun dund enable|disable web` reach the running dund over its
// socket (proto.WebSet), and the result is saved in <home>/dund/web.json. The
// saved state wins: once web.json exists it decides at every start, and
// --web-experimental (or --http) only seeds it while it does not. It serves
// /peer, other dunds' WebSocket (internal/dundpeer, docs/multi-host.md), and
// /healthz. The web client, /tui, sign-in and phone pairing it once served
// were removed on 2026-12-12 (docs/decisions.md): dun-acp's desk replaces them.

// defaultWebAddr is where the listener goes when nothing names an address.
const defaultWebAddr = "127.0.0.1:20003"

// webState is web.json.
type webState struct {
	Enabled bool   `json:"enabled"`
	Addr    string `json:"addr"`
}

// removedWebKeys are web.json's keys for what was removed on 2026-12-12 (the
// TUI in the browser, the proxies a browser came through, the URL a phone
// paired at). A web.json from before still loads; they are ignored, said once
// at start (ignoredWebKeys), and dropped at the next save.
var removedWebKeys = []string{"tui", "trusted_proxies", "public_url"}

func webStatePath(home string) string { return filepath.Join(home, "dund", "web.json") }

// loadWebState is web.json, and whether it exists.
func loadWebState(home string) (webState, bool, error) {
	b, err := os.ReadFile(webStatePath(home))
	if errors.Is(err, os.ErrNotExist) {
		return webState{Addr: defaultWebAddr}, false, nil
	}
	if err != nil {
		return webState{}, false, err
	}
	var st webState
	if err := json.Unmarshal(b, &st); err != nil {
		return webState{}, false, fmt.Errorf("%s: %w", webStatePath(home), err)
	}
	if st.Addr == "" {
		st.Addr = defaultWebAddr
	}
	return st, true, nil
}

// ignoredWebKeys is the notice for a web.json that still has removed keys
// set (removedWebKeys), "" when it has none.
func ignoredWebKeys(home string) string {
	b, err := os.ReadFile(webStatePath(home))
	if err != nil {
		return ""
	}
	var m map[string]json.RawMessage
	if json.Unmarshal(b, &m) != nil {
		return ""
	}
	var found []string
	for _, k := range removedWebKeys {
		if v, ok := m[k]; ok && string(v) != "false" && string(v) != "null" && string(v) != `""` && string(v) != "[]" {
			found = append(found, k)
		}
	}
	if len(found) == 0 {
		return ""
	}
	sort.Strings(found)
	return fmt.Sprintf("%s: %v ignored: the web client, /tui and phone pairing were removed (use dun-acp)", webStatePath(home), found)
}

func saveWebState(home string, st webState) error {
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return fsutil.WriteAtomic(webStatePath(home), append(b, '\n'), 0o600)
}

// effectiveWeb is the listener a start gets: web.json when it exists, else
// the flag's address (on), else off. seeded: it came from the flag, and is
// to be saved so that later starts follow web.json.
func effectiveWeb(home, flagAddr string) (st webState, seeded bool, err error) {
	st, ok, err := loadWebState(home)
	if err != nil || ok {
		return st, false, err
	}
	if flagAddr != "" {
		return webState{Enabled: true, Addr: flagAddr}, true, nil
	}
	return st, false, nil
}

// peerPath is another dund's WebSocket (dundpeer): its handshake is its
// authentication, so it needs no token.
const peerPath = "/peer"

// webHandler is the listener's surface: /peer (when peer is set) and
// /healthz; anything else is a 404.
func webHandler(peer http.Handler) http.Handler {
	mux := http.NewServeMux()
	if peer != nil {
		mux.Handle("GET "+peerPath, peer)
	}
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte("ok " + Version + "\n"))
	})
	return mux
}

// webCtl owns the listener: one handler, built at start, served by a new
// http.Server each time the listener starts.
type webCtl struct {
	home string
	h    http.Handler

	mu      sync.Mutex
	st      webState
	hs      *http.Server
	addr    string // where hs listens; "" when it does not
	stopped bool   // stop ran: dund is exiting, re-execing or handing over
	// onListen hears where the listener is now (none: off), for the peer
	// candidates (dundpeer.Manager.SetListen).
	onListen func(addrs ...string)
}

func (c *webCtl) listening() {
	if c.onListen == nil {
		return
	}
	if c.addr == "" {
		c.onListen()
	} else {
		c.onListen(c.addr)
	}
}

// newWebCtl builds the HTTP surface: /peer is peer (nil: none).
func newWebCtl(home string, peer http.Handler) *webCtl {
	return &webCtl{home: home, h: webHandler(peer)}
}

// start applies st at dund's start. A listener that cannot start is said, not
// fatal: the saved state is changed with `dun dund enable web --addr`, which
// needs this dund running.
func (c *webCtl) start(st webState) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.apply(st); err != nil {
		fmt.Fprintf(os.Stderr, "dund: web: %v\n", err)
	}
	c.st = st
}

// apply makes the listener match st; on an error it stays as it was. c.mu
// is held.
func (c *webCtl) apply(st webState) error {
	same := st.Enabled && c.hs != nil && st.Addr == c.addr
	var ln net.Listener
	if st.Enabled && !same { // the new one first: a port in use leaves everything as it was
		var err error
		if ln, err = net.Listen("tcp", st.Addr); err != nil {
			return fmt.Errorf("listen %s: %w", st.Addr, err)
		}
	}
	if same {
		return nil
	}
	var hs *http.Server
	if ln != nil {
		hs = &http.Server{Handler: c.h, ReadHeaderTimeout: 10 * time.Second}
		go func() {
			if err := hs.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
				fmt.Fprintf(os.Stderr, "dund: web: %v\n", err)
			}
		}()
	}
	if c.hs != nil {
		c.shutdown()
		fmt.Fprintf(os.Stderr, "dund: HTTP on %s stopped\n", c.addr)
	}
	c.hs, c.addr = hs, ""
	if hs != nil {
		c.addr = st.Addr
		fmt.Fprintf(os.Stderr, "dund: HTTP on %s\n", st.Addr)
	}
	c.listening()
	return nil
}

// shutdown stops c.hs. Shutdown does not close hijacked connections: the
// peer links on /peer are closed by their manager (dundpeer). c.mu is held.
func (c *webCtl) shutdown() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	_ = c.hs.Shutdown(ctx)
	cancel()
}

// stop ends the listener for good: before dund exits, re-execs or hands
// over.
func (c *webCtl) stop() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.stopped = true
	if c.hs != nil {
		c.shutdown()
		c.hs, c.addr = nil, ""
	}
	c.listening()
}

// set answers proto.WebSet: the change is applied, then saved.
func (c *webCtl) set(ws proto.WebSet) (proto.WebState, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if ws.Enable == nil && ws.Addr == "" { // a question: nothing changes, nothing is saved
		return c.state(), nil
	}
	if c.stopped { // a listener bound now would outlive the handover's exit
		return proto.WebState{}, errors.New("dund is stopping; change the web listener when it is back")
	}
	st, err := applyWebSet(c.st, ws)
	if err != nil {
		return proto.WebState{}, err
	}
	if err := c.apply(st); err != nil {
		return proto.WebState{}, err
	}
	c.st = st
	if err := saveWebState(c.home, st); err != nil {
		return proto.WebState{}, fmt.Errorf("applied, but not saved: %w", err)
	}
	return c.state(), nil
}

func (c *webCtl) state() proto.WebState {
	return wireState(c.st, c.hs != nil)
}

func wireState(st webState, listening bool) proto.WebState {
	return proto.WebState{Enabled: st.Enabled, Addr: st.Addr, Listening: listening}
}

// applyWebSet is st with ws's changes.
func applyWebSet(st webState, ws proto.WebSet) (webState, error) {
	if ws.Addr != "" {
		if _, _, err := net.SplitHostPort(ws.Addr); err != nil {
			return st, fmt.Errorf("address %q: want host:port (e.g. %s)", ws.Addr, defaultWebAddr)
		}
		st.Addr = ws.Addr
	}
	if ws.Enable != nil {
		st.Enabled = *ws.Enable
	}
	if st.Addr == "" {
		st.Addr = defaultWebAddr
	}
	return st, nil
}
