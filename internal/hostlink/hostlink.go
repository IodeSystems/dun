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
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/iodesystems/dun/internal/acpsys"
	"github.com/iodesystems/dun/internal/relay"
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
	// Version and Release are this dun-acp's, for /_sys/paths.
	Version string
	Release bool

	srv    *tunnel.Server
	direct *direct
	client *http.Client
	mu     sync.Mutex
	up     bool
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
}

// Run keeps the host on the relay until ctx ends, redialing with backoff.
func (l *Link) Run(ctx context.Context) error {
	if l.Logf == nil {
		l.Logf = func(string, ...any) {}
	}
	kp, err := tunnel.KeypairFromPrivate(l.Host.Keys.DH.Bytes())
	if err != nil {
		return err
	}
	l.client = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	l.srv = &tunnel.Server{
		Static: kp,
		Allow:  l.Host.IsDevice,
		Handle: l.handle,
		Logf:   l.Logf,
	}
	// A device removed from the system loses its sessions at once.
	l.Host.OnChange(func(*acpsys.State) {
		l.srv.CloseWhere(func(peer []byte) bool { return !l.Host.IsDevice(peer) }, errors.New("this device was removed from the system"))
	})
	defer l.srv.CloseAll()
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
	wait := time.Second
	for ctx.Err() == nil {
		hl, err := relay.DialHost(ctx, l.Relay, l.Host.Keys.Sign)
		if err != nil {
			l.Logf("dun-acp: relay %s: %v; again in %s", l.Relay, err, wait)
			select {
			case <-ctx.Done():
			case <-time.After(wait):
			}
			wait = min(wait*2, 30*time.Second)
			continue
		}
		wait = time.Second
		l.setUp(true)
		l.Logf("dun-acp: on the relay %s as mailbox %s", l.Relay, hl.Mailbox)
		if d := l.directPath(); d != nil {
			go d.learnPublic(ctx)
		}
		go func() {
			<-ctx.Done()
			_ = hl.Close()
		}()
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
		if ctx.Err() == nil {
			l.Logf("dun-acp: the relay link dropped (%v); redialing", hl.Err())
		}
	}
	return nil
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
	fail := func(status int, err error) { answer(st, status, map[string]string{"error": err.Error()}) }
	switch {
	case st.Open.Path == "/_sys/list" && st.Open.Method == http.MethodGet:
		s := l.Host.State()
		if s == nil {
			fail(http.StatusConflict, acpsys.ErrNotJoined)
			return
		}
		answer(st, http.StatusOK, map[string]any{"name": s.Name, "entries": l.Host.Entries()})
	case st.Open.Path == "/_sys/paths" && st.Open.Method == http.MethodGet:
		// The direct addresses, only ever inside the tunnel: the relay
		// learns no port and no nonce.
		p := Paths{V: 1, Version: l.Version, Release: l.Release}
		if d := l.directPath(); d != nil {
			p.Loopback = d.loopback()
		}
		answer(st, http.StatusOK, p)
	case st.Open.Path == "/_sys/change" && st.Open.Method == http.MethodPost:
		var req struct {
			Entry acpsys.Entry `json:"entry"`
			TOTP  string       `json:"totp"`
		}
		if err := json.Unmarshal(body, &req); err != nil {
			fail(http.StatusBadRequest, err)
			return
		}
		res, err := l.Host.Apply(req.Entry, req.TOTP, peer)
		if err != nil {
			fail(http.StatusForbidden, err)
			return
		}
		out := map[string]any{"entries": res.Entries}
		if res.TOTPSecret != nil {
			out["totp_secret"] = res.TOTPSecret
		}
		answer(st, http.StatusOK, out)
		clear(res.TOTPSecret)
	case st.Open.Path == "/_sys/sync" && st.Open.Method == http.MethodPost:
		var req struct {
			Entries []acpsys.Entry `json:"entries"`
		}
		if err := json.Unmarshal(body, &req); err != nil {
			fail(http.StatusBadRequest, err)
			return
		}
		entries, err := l.Host.Sync(req.Entries)
		if err != nil {
			fail(http.StatusConflict, err)
			return
		}
		answer(st, http.StatusOK, map[string]any{"entries": entries})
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
