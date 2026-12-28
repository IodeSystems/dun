// Package hostlink is a host's side of the relay (docs/relay.md): `dun-acp
// serve --relay` dials the relay, claims the host's mailbox, answers the
// Noise handshake of each device of its system (internal/tunnel), and
// serves the streams a device opens: the system's own calls (/_sys/…: its
// list, a TOTP-confirmed change) here, everything else by calling this
// host's own gateway on its local address with the gateway's token, so
// the desk's calls work through the tunnel unchanged.
package hostlink

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
	"github.com/iodesystems/dun/internal/acpsys"
	"github.com/iodesystems/dun/internal/relay"
	"github.com/iodesystems/dun/internal/rtcpath"
	"github.com/iodesystems/dun/internal/tunnel"
)

// Link is the host's relay link.
type Link struct {
	Host    *acpsys.Host
	Relay   string // the relay's URL
	Gateway string // the gateway's own base URL, e.g. http://127.0.0.1:7477
	Token   string // the gateway's token
	Logf    func(string, ...any)
	// DirectPort is the loopback port of the direct path (direct.go): 0
	// picks one, -1 turns the direct path off.
	DirectPort int
	// Origins are page origins, besides the relay's own and the public URL
	// it reports, that may open the direct path.
	Origins []string
	// NoWebRTC turns the direct path over WebRTC off (rtc.go); STUN are
	// its STUN servers (serve --stun), else the relay's (/relay/info).
	// RTCLoopback offers loopback candidates too (tests).
	NoWebRTC    bool
	STUN        []string
	RTCLoopback bool
	// Version and Release are this dun-acp's, for /_sys/paths.
	Version string
	Release bool
	// RemovedWait is how long a host its system removed waits between
	// looks (default an hour): it does not dial, and with the relay's
	// word only it asks the relay again that seldom (docs/relay.md
	// "Removing a host or a device").
	RemovedWait time.Duration
	// LeaveGrace is how long the relay link stays after the host applied
	// its own removal, so the answer reaches the device that sent it
	// (default 2 s).
	LeaveGrace time.Duration
	// After is the clock's timer (tests: to see the waits asked for);
	// time.After by default.
	After func(time.Duration) <-chan time.Time
	// GossipEvery is how often the host gossips with the system's other
	// hosts when nothing changed (default 5 minutes); it also does after
	// every change to its log.
	GossipEvery time.Duration
	// Record, when set, is given everything the system's calls receive and
	// answer, and the gossip this host sends and gets: the isolation
	// test's recorder.
	Record func(kind string, body []byte)
	// Keypart, set, serves the split key's ceremonies to the system's
	// devices at /_sys/keypart/… (keypart.go; internal/trustkp).
	Keypart Keypart
	// OnUp, set, is told each time the link comes up or drops: dun-acp
	// writes it to running.json, for an update's check (docs/relay.md
	// "Checking an update").
	OnUp func(up bool)

	srv       *tunnel.Server
	direct    *direct
	rtc       *rtcpath.Answerer
	relaySTUN []string // the relay's STUN servers, from /relay/info
	client    *http.Client
	mu        sync.Mutex
	up        bool
	cur       *relay.HostLink   // the link now, nil between dials
	changing  atomic.Int32      // /_sys/change calls in progress
	waits     []time.Duration   // the waits asked for, in order (tests)
	public    string            // the relay's public origin (/relay/info)
	lines     []string          // the log's recent lines ("Prove isolation" scans them)
	peers     map[string]*peer  // tunnels to the system's other hosts, by HostID
	said      map[string]string // the last gossip error logged, by HostID
	kick      chan struct{}
	rounds    atomic.Int64 // gossip rounds done (tests)
}

// Up reports whether the link to the relay is connected.
func (l *Link) Up() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.up
}

func (l *Link) setUp(v bool) {
	l.mu.Lock()
	l.up = v
	l.mu.Unlock()
	if l.OnUp != nil {
		l.OnUp(v)
	}
}

// Run keeps the host on the relay until ctx ends, redialing with backoff.
func (l *Link) Run(ctx context.Context) error {
	logf := l.Logf
	if logf == nil {
		logf = func(string, ...any) {}
	}
	l.Logf = func(f string, a ...any) {
		l.keepLog(fmt.Sprintf(f, a...))
		logf(f, a...)
	}
	if l.Host.Desk() == "" && l.Gateway != "" {
		l.Host.SetDesk(l.Gateway) // its own desk's port: the origin class "own"
	}
	l.Host.WebOrigin = l.webOrigin
	l.kick = make(chan struct{}, 1)
	kp, err := tunnel.KeypairFromPrivate(l.Host.Keys.DH.Bytes())
	if err != nil {
		return err
	}
	l.client = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	l.srv = &tunnel.Server{
		Static: kp,
		// Devices of the system, and its other hosts (for gossip only).
		Allow:  func(peer []byte) bool { return l.Host.IsDevice(peer) || l.Host.IsHostPeer(peer) },
		Handle: l.handle,
		Logf:   l.Logf,
	}
	// A device removed from the system loses its sessions at once; when
	// this host is the one removed, every session goes and the link with
	// them (after a change's answer, when this host applied it).
	l.Host.OnChange(func(*acpsys.State) {
		if !l.Host.Joined() {
			if l.changing.Load() == 0 {
				l.leave()
			}
			return
		}
		l.srv.CloseWhere(func(peer []byte) bool { return !l.Host.IsDevice(peer) && !l.Host.IsHostPeer(peer) }, errors.New("this device was removed from the system"))
	})
	l.Host.OnLogChange(l.gossipSoon)
	defer l.srv.CloseAll()
	go l.gossipLoop(ctx, kp)
	if !l.NoWebRTC {
		l.mu.Lock()
		l.rtc = l.newAnswerer()
		l.mu.Unlock()
	}
	if l.DirectPort >= 0 {
		d, err := l.startDirect(l.DirectPort)
		if err != nil {
			l.Logf("dun-acp: the direct path (loopback) is off: %v", err)
		} else {
			l.mu.Lock()
			l.direct = d
			l.mu.Unlock()
			defer d.close()
			l.Logf("dun-acp: the direct path for this machine's browsers on %s, port %d", strings.Join(d.hosts, " and "), d.port)
		}
	}
	removedWait := l.RemovedWait
	if removedWait <= 0 {
		removedWait = time.Hour
	}
	wait := time.Second
	said := ""
	for ctx.Err() == nil {
		// dun-acp pair may have run meanwhile (a new pairing).
		if _, err := l.Host.Reload(); err != nil {
			l.Logf("dun-acp: %v", err)
		}
		if r := l.Host.Removal(); r != nil && r.Relay == "" {
			// The list says so: nothing would reach this host. It looks
			// again for a new pairing (dun-acp pair, then a restart, or
			// this look) every RemovedWait.
			if said != "list" {
				said = "list"
				l.Logf("dun-acp: this host was removed from its system %q%s; it does not dial the relay. To rejoin: dun-acp pair <code> --relay %s (the code from the app's Add a host), then restart dun-acp", r.System, removedBy(r), l.Relay)
			}
			l.sleep(ctx, removedWait)
			continue
		}
		hl, err := relay.DialHost(ctx, l.Relay, l.Host.Keys.Sign)
		if err != nil {
			if errors.Is(err, relay.ErrRemoved) {
				if err := l.Host.MarkRemovedByRelay(l.Relay); err != nil {
					l.Logf("dun-acp: %v", err)
				}
				if said != "relay" {
					said = "relay"
					l.Logf("dun-acp: relay %s: %v; asking it again every %s, not every 30 s", l.Relay, err, removedWait)
				}
				wait = time.Second
				l.sleep(ctx, removedWait)
				continue
			}
			l.Logf("dun-acp: relay %s: %v; again in %s", l.Relay, err, wait)
			l.sleep(ctx, wait)
			wait = min(wait*2, 30*time.Second)
			continue
		}
		said = ""
		wait = time.Second
		l.setUp(true)
		l.mu.Lock()
		l.cur = hl
		l.mu.Unlock()
		l.Logf("dun-acp: on the relay %s as mailbox %s", l.Relay, hl.Mailbox)
		go l.learnInfo(ctx)
		go func() {
			select {
			case <-ctx.Done():
			case <-hl.Done():
			}
			_ = hl.Close()
		}()
		if !l.Host.Joined() {
			l.leave() // removed between the look above and now
		}
		for {
			ch, err := hl.Accept()
			if err != nil {
				break
			}
			go func() {
				if err := l.srv.Serve(ch); err != nil {
					l.Logf("dun-acp: a tunnel handshake failed: %v", err)
				}
			}()
		}
		l.setUp(false)
		l.mu.Lock()
		l.cur = nil
		l.mu.Unlock()
		if ctx.Err() == nil && !relay.IsRemoved(hl.Err()) && l.Host.Joined() {
			l.Logf("dun-acp: the relay link dropped (%v); redialing", hl.Err())
		}
	}
	return nil
}

// removedBy says who removed the host, and when, for the log.
func removedBy(r *acpsys.Removal) string {
	s := ""
	if r.By != "" {
		s = " by " + r.By
	}
	if !r.At.IsZero() {
		s += " on " + r.At.Local().Format("2006-01-02 15:04")
	}
	return s
}

// sleep waits d or until ctx ends.
func (l *Link) sleep(ctx context.Context, d time.Duration) {
	after := l.After
	if after == nil {
		after = time.After
	}
	l.mu.Lock()
	l.waits = append(l.waits, d)
	l.mu.Unlock()
	select {
	case <-ctx.Done():
	case <-after(d):
	}
}

// leave ends every session and, after LeaveGrace, the relay link: this
// host is no longer in its system.
func (l *Link) leave() {
	l.srv.CloseWhere(func([]byte) bool { return true }, errors.New(relay.Removed))
	l.mu.Lock()
	hl := l.cur
	l.mu.Unlock()
	if hl == nil {
		return
	}
	g := l.LeaveGrace
	if g <= 0 {
		g = 2 * time.Second
	}
	time.AfterFunc(g, func() { _ = hl.Close() })
}

// Waits are the waits Run asked for, in order (tests).
func (l *Link) Waits() []time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]time.Duration(nil), l.waits...)
}

func (l *Link) directPath() *direct {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.direct
}

// DirectAddr reports the direct path's address, nil when it is off.
func (l *Link) DirectAddr() *Loopback {
	if d := l.directPath(); d != nil {
		return d.loopback()
	}
	return nil
}

// maxSysBody bounds a /_sys/ request.
const maxSysBody = 4 << 20

func (l *Link) handle(st *tunnel.Stream, peer []byte) {
	l.Host.Saw(peer)
	if !l.Host.IsDevice(peer) {
		// Another host of the system: it gossips, nothing else.
		if st.Open.Kind != "http" || st.Open.Path != "/_sys/gossip" {
			l.refuse(st, http.StatusForbidden, errors.New("a host of the system may only gossip with another"))
			return
		}
		l.serveSys(st, peer)
		return
	}
	if l.Host.LockEnforced() && !l.Host.Unlocked(peer) && !(st.Open.Kind == "http" && lockedPaths[st.Open.Path]) {
		l.refuse(st, http.StatusLocked, errors.New("this system is locked on this device: unlock it with a passkey or the authenticator code"))
		return
	}
	switch st.Open.Kind {
	case "http":
		if strings.HasPrefix(st.Open.Path, "/_sys/") {
			l.serveSys(st, peer)
			return
		}
		l.proxyHTTP(st)
	case "ws":
		l.proxyWS(st)
	default:
		st.Reset(1002, "unknown stream kind")
	}
}

// readBody collects a stream's request body until its end.
func readBody(st *tunnel.Stream, limit int) ([]byte, bool) {
	var b bytes.Buffer
	for in := range st.In {
		switch in.Op {
		case tunnel.OpData:
			if b.Len()+len(in.Body) > limit {
				return nil, false
			}
			b.Write(in.Body)
		case tunnel.OpEnd:
			return b.Bytes(), true
		case tunnel.OpClose:
			return nil, false
		}
	}
	return nil, false
}

func answer(st *tunnel.Stream, status int, v any) {
	b, _ := json.Marshal(v)
	if st.Head(tunnel.HeadMsg{Status: status, Headers: map[string]string{"Content-Type": "application/json"}}) != nil {
		return
	}
	_ = st.Data(true, b)
	_ = st.End()
	st.Forget()
}

func (l *Link) serveSys(st *tunnel.Stream, peer []byte) {
	body, ok := readBody(st, maxSysBody)
	if !ok {
		st.Reset(1009, "request too large or cancelled")
		return
	}
	path := st.Open.Path
	if strings.HasPrefix(path, keypartPrefix) && l.Keypart != nil {
		l.serveKeypart(st, peer, body) // not recorded: a split's part 1, a wrap
		return
	}
	l.record("sys in "+path, body)
	reply := func(status int, v any) {
		b, _ := json.Marshal(v)
		l.record("sys out "+path, b)
		answer(st, status, v)
	}
	fail := func(status int, err error) { reply(status, map[string]string{"error": err.Error()}) }
	if l.serveLogSys(path, st.Open.Method, body, peer, reply, func(status int, v any) { answer(st, status, v) }) {
		return
	}
	switch {
	case st.Open.Path == "/_sys/list" && st.Open.Method == http.MethodGet:
		s := l.Host.State()
		if s == nil {
			fail(http.StatusConflict, acpsys.ErrNotJoined)
			return
		}
		reply(http.StatusOK, map[string]any{"name": s.Name, "entries": l.Host.Entries()})
	case st.Open.Path == "/_sys/paths" && st.Open.Method == http.MethodGet:
		// The direct addresses, only ever inside the tunnel: the relay
		// learns no port and no nonce.
		p := Paths{V: 1, Version: l.Version, Release: l.Release, OS: runtime.GOOS}
		if d := l.directPath(); d != nil {
			p.Loopback = d.loopback()
		}
		if l.rtcPath() != nil {
			p.WebRTC = &WebRTC{V: rtcpath.Version}
		}
		reply(http.StatusOK, p)
	case st.Open.Path == "/_sys/rtc" && st.Open.Method == http.MethodPost:
		l.serveRTC(st, peer, body)
	case st.Open.Path == "/_sys/change" && st.Open.Method == http.MethodPost:
		var req struct {
			Entry acpsys.Entry `json:"entry"`
			TOTP  string       `json:"totp"`
		}
		if err := json.Unmarshal(body, &req); err != nil {
			fail(http.StatusBadRequest, err)
			return
		}
		l.changing.Add(1)
		res, err := l.Host.Apply(req.Entry, req.TOTP, peer)
		if err != nil {
			l.changing.Add(-1)
			fail(http.StatusForbidden, err)
			return
		}
		out := map[string]any{"entries": res.Entries}
		if res.TOTPSecret != nil {
			out["totp_secret"] = res.TOTPSecret
		}
		answer(st, http.StatusOK, out) // not recorded: it carries the TOTP secret
		clear(res.TOTPSecret)
		l.changing.Add(-1)
		if !l.Host.Joined() {
			l.leave() // this host applied its own removal: answered first
		}
	case st.Open.Path == "/_sys/sync" && st.Open.Method == http.MethodPost:
		var req struct {
			Entries []acpsys.Entry `json:"entries"`
		}
		if err := json.Unmarshal(body, &req); err != nil {
			fail(http.StatusBadRequest, err)
			return
		}
		l.changing.Add(1)
		entries, err := l.Host.Sync(req.Entries)
		if err != nil {
			l.changing.Add(-1)
			fail(http.StatusConflict, err)
			return
		}
		reply(http.StatusOK, map[string]any{"entries": entries})
		l.changing.Add(-1)
		if !l.Host.Joined() {
			l.leave() // the list it took removes this host
		}
	default:
		fail(http.StatusNotFound, errors.New("no such system call"))
	}
}

// target is the gateway's URL for a stream's path: a path and query only.
func (l *Link) target(path string, ws bool) (string, error) {
	u, err := url.ParseRequestURI(path)
	if err != nil || u.Scheme != "" || u.Host != "" || !strings.HasPrefix(u.Path, "/") || strings.HasPrefix(u.Path, "//") {
		return "", errors.New("not a path")
	}
	base, err := url.Parse(l.Gateway)
	if err != nil {
		return "", err
	}
	if ws {
		base.Scheme = strings.Replace(base.Scheme, "http", "ws", 1)
	}
	return base.Scheme + "://" + base.Host + u.RequestURI(), nil
}

// Headers a device's request may carry to the gateway, and an answer's
// headers it gets back; never cookies or credentials.
var (
	requestHeaders  = []string{"Content-Type", "Accept", "Range", "If-None-Match", "If-Modified-Since", "Cache-Control"}
	responseHeaders = []string{"Content-Type", "Cache-Control", "Content-Disposition", "Content-Range", "Accept-Ranges", "Etag", "Last-Modified", "Location", "Allow"}
)

func (l *Link) proxyHTTP(st *tunnel.Stream) {
	target, err := l.target(st.Open.Path, false)
	if err != nil {
		answer(st, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	pr, pw := io.Pipe()
	go func() {
		ended := false
		for in := range st.In {
			switch in.Op {
			case tunnel.OpData:
				if !ended {
					if _, err := pw.Write(in.Body); err != nil {
						ended = true
					}
				}
			case tunnel.OpEnd:
				ended = true
				_ = pw.Close()
			case tunnel.OpClose:
				_ = pw.CloseWithError(errors.New("cancelled"))
				cancel()
			}
		}
		_ = pw.CloseWithError(errors.New("cancelled"))
		cancel()
	}()
	method := st.Open.Method
	if method == "" {
		method = http.MethodGet
	}
	var body io.Reader = pr
	if method == http.MethodGet || method == http.MethodHead {
		body = http.NoBody
	}
	req, err := http.NewRequestWithContext(ctx, method, target, body)
	if err != nil {
		answer(st, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	for _, h := range requestHeaders {
		if v, ok := st.Open.Headers[h]; ok {
			req.Header.Set(h, v)
		} else if v, ok := st.Open.Headers[strings.ToLower(h)]; ok {
			req.Header.Set(h, v)
		}
	}
	req.Header.Set("Authorization", "Bearer "+l.Token)
	resp, err := l.client.Do(req)
	if err != nil {
		if ctx.Err() == nil {
			answer(st, http.StatusBadGateway, map[string]string{"error": "the gateway: " + err.Error()})
		}
		return
	}
	defer resp.Body.Close()
	hs := map[string]string{}
	for _, h := range responseHeaders {
		if v := resp.Header.Get(h); v != "" {
			hs[h] = v
		}
	}
	if st.Head(tunnel.HeadMsg{Status: resp.StatusCode, Headers: hs}) != nil {
		return
	}
	buf := make([]byte, 32<<10)
	for {
		n, err := resp.Body.Read(buf)
		if n > 0 {
			if st.Data(true, buf[:n]) != nil {
				return
			}
		}
		if err == io.EOF {
			_ = st.End()
			st.Forget()
			return
		}
		if err != nil {
			st.Reset(1011, "the gateway's answer broke off")
			return
		}
	}
}

func (l *Link) proxyWS(st *tunnel.Stream) {
	target, err := l.target(st.Open.Path, true)
	if err != nil {
		_ = st.Head(tunnel.HeadMsg{Status: http.StatusBadRequest})
		st.Reset(1002, err.Error())
		return
	}
	var protos []string
	for _, p := range st.Open.Protocols {
		if !strings.HasPrefix(p, "dun-acp.token.") {
			protos = append(protos, p)
		}
	}
	d := websocket.Dialer{HandshakeTimeout: 15 * time.Second, Subprotocols: protos}
	ws, resp, err := d.Dial(target, http.Header{"Authorization": {"Bearer " + l.Token}})
	if err != nil {
		status := http.StatusBadGateway
		if resp != nil {
			status = resp.StatusCode
		}
		_ = st.Head(tunnel.HeadMsg{Status: status})
		st.Reset(1011, "the gateway refused the WebSocket")
		return
	}
	defer ws.Close()
	ws.SetReadLimit(tunnel.MaxWSMessage)
	if st.Head(tunnel.HeadMsg{Status: http.StatusSwitchingProtocols, Protocol: ws.Subprotocol()}) != nil {
		return
	}
	done := make(chan struct{})
	go func() { // device → gateway
		defer close(done)
		for in := range st.In {
			switch in.Op {
			case tunnel.OpData:
				typ := websocket.TextMessage
				if in.Binary {
					typ = websocket.BinaryMessage
				}
				_ = ws.SetWriteDeadline(time.Now().Add(30 * time.Second))
				if ws.WriteMessage(typ, in.Body) != nil {
					st.Reset(1011, "the gateway's WebSocket closed")
					return
				}
			case tunnel.OpClose:
				var c tunnel.CloseMsg
				_ = json.Unmarshal(in.Body, &c)
				code := c.Code
				if code < 1000 || code == 1005 || code == 1006 || code > 4999 {
					code = websocket.CloseNormalClosure
				}
				_ = ws.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(code, ""), time.Now().Add(time.Second))
				_ = ws.Close()
				return
			}
		}
		_ = ws.Close()
	}()
	for { // gateway → device
		typ, b, err := ws.ReadMessage()
		if err != nil {
			code, reason := websocket.CloseAbnormalClosure, ""
			var ce *websocket.CloseError
			if errors.As(err, &ce) {
				code, reason = ce.Code, ce.Text
			}
			st.Reset(code, reason)
			break
		}
		if st.Data(typ == websocket.BinaryMessage, b) != nil {
			break
		}
	}
	<-done
}
