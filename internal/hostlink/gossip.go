package hostlink

// Gossip between the system's hosts (docs/relay.md "The log on hosts"):
// after every change to its log, and every GossipEvery, a host opens a
// tunnel to each other host of its system through the relay (the other
// host's mailbox, as a device would, with its own X25519 key; the other
// host lets a host of the system call /_sys/gossip and nothing else) and
// exchanges what each lacks.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/gorilla/websocket"
	"github.com/iodesystems/dun/internal/acpsys"
	"github.com/iodesystems/dun/internal/tunnel"
)

// DefaultGossipEvery is how often hosts gossip when nothing changed.
const DefaultGossipEvery = 5 * time.Minute

// peer is a tunnel to another host of the system.
type peer struct {
	dh []byte
	cl *tunnel.Client
	ws *websocket.Conn
}

// gossipSoon asks for a round now.
func (l *Link) gossipSoon() {
	select {
	case l.kick <- struct{}{}:
	default:
	}
}

// Rounds is how many gossip rounds the link has run (tests).
func (l *Link) Rounds() int64 { return l.rounds.Load() }

func (l *Link) gossipLoop(ctx context.Context, kp tunnel.Keypair) {
	t := time.NewTicker(l.gossipEvery())
	defer t.Stop()
	defer l.closePeers()
	l.gossipSoon()
	for {
		select {
		case <-ctx.Done():
			return
		case <-l.kick:
		case <-t.C:
		}
		if l.Host.Joined() {
			for _, m := range l.Host.HostPeers() {
				l.gossipWith(ctx, kp, m)
			}
		}
		l.rounds.Add(1)
	}
}

func (l *Link) closePeers() {
	l.mu.Lock()
	ps := l.peers
	l.peers = nil
	l.mu.Unlock()
	for _, p := range ps {
		_ = p.ws.Close()
	}
}

func (l *Link) gossipWith(ctx context.Context, kp tunnel.Keypair, m acpsys.Member) {
	id := acpsys.HostID(m.Key)
	err := l.exchange(ctx, kp, m)
	l.mu.Lock()
	if l.said == nil {
		l.said = map[string]string{}
	}
	before := l.said[id]
	if err == nil {
		delete(l.said, id)
	} else {
		l.said[id] = err.Error()
		if p := l.peers[id]; p != nil {
			_ = p.ws.Close()
			delete(l.peers, id)
		}
	}
	l.mu.Unlock()
	switch {
	case err != nil && err.Error() != before:
		l.Logf("dun-acp: gossip with host %q (%s): %v; again on the next change or within %s", m.Name, id[:12], err, l.gossipEvery())
	case err == nil && before != "":
		l.Logf("dun-acp: gossip with host %q (%s) works again", m.Name, id[:12])
	}
}

func (l *Link) gossipEvery() time.Duration {
	if l.GossipEvery > 0 {
		return l.GossipEvery
	}
	return DefaultGossipEvery
}

// conn is the tunnel to host m, dialled through the relay when there is
// none or it dropped.
func (l *Link) conn(ctx context.Context, kp tunnel.Keypair, m acpsys.Member) (*tunnel.Client, error) {
	id := acpsys.HostID(m.Key)
	l.mu.Lock()
	if l.peers == nil {
		l.peers = map[string]*peer{}
	}
	p := l.peers[id]
	l.mu.Unlock()
	if p != nil && p.cl != nil && p.cl.S != nil && p.cl.S.Attached() && string(p.dh) == string(m.DH) {
		if closed, _ := p.cl.S.Closed(); !closed {
			return p.cl, nil
		}
	}
	if p != nil && p.ws != nil {
		_ = p.ws.Close()
	}
	u := "ws" + strings.TrimPrefix(strings.TrimRight(l.Relay, "/"), "http") + "/relay/dev/" + acpsys.MailboxID(m.Key)
	dctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	ws, _, err := websocket.DefaultDialer.DialContext(dctx, u, nil)
	if err != nil {
		return nil, err
	}
	cl := &tunnel.Client{Static: kp, HostStatic: m.DH}
	if err := cl.Connect(tunnel.NewWSConn(ws)); err != nil {
		_ = ws.Close()
		return nil, err
	}
	l.mu.Lock()
	if l.peers == nil {
		l.peers = map[string]*peer{}
	}
	l.peers[id] = &peer{dh: m.DH, cl: cl, ws: ws}
	l.mu.Unlock()
	return cl, nil
}

// exchange is one round with m: this host's heads out, what it lacks in,
// then what m lacks out.
func (l *Link) exchange(ctx context.Context, kp tunnel.Keypair, m acpsys.Member) error {
	cl, err := l.conn(ctx, kp, m)
	if err != nil {
		return err
	}
	hello, err := l.Host.Hello()
	if err != nil {
		return err
	}
	ans, err := l.gossipCall(ctx, cl, hello)
	if err != nil {
		return err
	}
	if _, err := l.Host.GossipIn(ans); errors.Is(err, acpsys.ErrOtherSystem) || errors.Is(err, acpsys.ErrNotJoined) {
		return err
	}
	back, err := l.Host.GossipOut(ans.Heads, ans.Seq)
	if err != nil {
		return err
	}
	if len(back.Entries) == 0 && back.Checkpoint == nil {
		return nil
	}
	ans, err = l.gossipCall(ctx, cl, back)
	if err != nil {
		return err
	}
	_, _ = l.Host.GossipIn(ans)
	return nil
}

func (l *Link) gossipCall(ctx context.Context, cl *tunnel.Client, g acpsys.Gossip) (acpsys.Gossip, error) {
	b, _ := json.Marshal(g)
	l.record("gossip out", b)
	status, body, err := call(ctx, cl.M, http.MethodPost, "/_sys/gossip", b)
	if err != nil {
		return acpsys.Gossip{}, err
	}
	l.record("gossip in", body)
	if status != http.StatusOK {
		var e struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(body, &e)
		return acpsys.Gossip{}, fmt.Errorf("%d %s", status, e.Error)
	}
	var out acpsys.Gossip
	if err := json.Unmarshal(body, &out); err != nil {
		return acpsys.Gossip{}, err
	}
	return out, nil
}

// call is an HTTP request on a stream of m: its status and body.
func call(ctx context.Context, m *tunnel.Mux, method, path string, body []byte) (int, []byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	st, err := m.OpenStream(tunnel.OpenMsg{Kind: "http", Method: method, Path: path, Headers: map[string]string{"Content-Type": "application/json"}})
	if err != nil {
		return 0, nil, err
	}
	if len(body) > 0 {
		if err := st.Data(true, body); err != nil {
			return 0, nil, err
		}
	}
	if err := st.End(); err != nil {
		return 0, nil, err
	}
	status := 0
	var out []byte
	for {
		select {
		case <-ctx.Done():
			st.Reset(1001, "timed out")
			return 0, nil, ctx.Err()
		case in, ok := <-st.In:
			if !ok {
				return 0, nil, errors.New("the stream closed")
			}
			switch in.Op {
			case tunnel.OpHead:
				var h tunnel.HeadMsg
				_ = json.Unmarshal(in.Body, &h)
				status = h.Status
			case tunnel.OpData:
				if len(out)+len(in.Body) > maxSysBody {
					st.Reset(1009, "too large")
					return 0, nil, errors.New("the answer is too large")
				}
				out = append(out, in.Body...)
			case tunnel.OpEnd:
				st.Forget()
				return status, out, nil
			case tunnel.OpClose:
				return 0, nil, errors.New("the stream was reset")
			}
		}
	}
}
