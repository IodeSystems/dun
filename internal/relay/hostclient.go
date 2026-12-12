package relay

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"github.com/iodesystems/dun/internal/tunnel"
)

// HostLink is a host's connection to its relay: devices arrive as
// channels, each a tunnel.Conn.
type HostLink struct {
	Mailbox string

	ws   *websocket.Conn
	wmu  sync.Mutex
	done chan struct{}
	once sync.Once
	err  error

	mu    sync.Mutex
	chans map[uint32]*Channel
	acc   chan *Channel
}

// WSURL turns a relay's http(s) URL into its ws(s) URL for path.
func WSURL(relay, path string) (string, error) {
	u, err := url.Parse(relay)
	if err != nil {
		return "", err
	}
	switch u.Scheme {
	case "http":
		u.Scheme = "ws"
	case "https":
		u.Scheme = "wss"
	case "ws", "wss":
	default:
		return "", fmt.Errorf("relay %q: not an http(s) or ws(s) URL", relay)
	}
	u.Path = strings.TrimRight(u.Path, "/") + path
	u.RawQuery = ""
	return u.String(), nil
}

// ErrNotAdmitted: an invite-only relay refused the host, whose system is
// not admitted (docs/relay.md "Invite-only relays").
var ErrNotAdmitted = errors.New("relay: " + NotAdmitted + "; redeem an invite for it in the app's System dialog (the host retries)")

// ErrRemoved: the relay refused the host because a device of its system
// removed it (docs/relay.md "Removing a host or a device").
var ErrRemoved = errors.New("relay: " + Removed + "; to rejoin it, pair it again (dun-acp pair <code> --relay <url>, the code from the app's Add a host)")

// IsRemoved reports whether err is the relay refusing or dropping the host
// as removed from its system.
func IsRemoved(err error) bool {
	var ce *websocket.CloseError
	return errors.Is(err, ErrRemoved) || (errors.As(err, &ce) && ce.Code == CloseRemoved)
}

// DialHost connects to relay and claims the mailbox of key.
func DialHost(ctx context.Context, relay string, key ed25519.PrivateKey) (*HostLink, error) {
	u, err := WSURL(relay, "/relay/host")
	if err != nil {
		return nil, err
	}
	d := websocket.Dialer{HandshakeTimeout: 15 * time.Second, Proxy: http.ProxyFromEnvironment}
	ws, _, err := d.DialContext(ctx, u, nil)
	if err != nil {
		return nil, err
	}
	ws.SetReadLimit(MaxFrame + linkHeader)
	_ = ws.SetReadDeadline(time.Now().Add(15 * time.Second))
	var ch struct {
		T     string `json:"t"`
		Nonce string `json:"nonce"`
	}
	if err := ws.ReadJSON(&ch); err != nil || ch.T != "challenge" {
		_ = ws.Close()
		return nil, errors.New("relay: no challenge")
	}
	nonce, err := base64.StdEncoding.DecodeString(ch.Nonce)
	if err != nil || len(nonce) != 32 {
		_ = ws.Close()
		return nil, errors.New("relay: a bad challenge")
	}
	sig := ed25519.Sign(key, append([]byte(ClaimLabel), nonce...))
	pub := key.Public().(ed25519.PublicKey)
	if err := ws.WriteJSON(claim{T: "claim", Key: base64.StdEncoding.EncodeToString(pub), Sig: base64.StdEncoding.EncodeToString(sig)}); err != nil {
		_ = ws.Close()
		return nil, err
	}
	var ok struct {
		T       string `json:"t"`
		Mailbox string `json:"mailbox"`
	}
	if err := ws.ReadJSON(&ok); err != nil || ok.T != "ok" {
		_ = ws.Close()
		var ce *websocket.CloseError
		if errors.As(err, &ce) && ce.Code == CloseNotAdmitted {
			return nil, ErrNotAdmitted
		}
		if errors.As(err, &ce) && ce.Code == CloseRemoved {
			return nil, ErrRemoved
		}
		if errors.As(err, &ce) && ce.Text != "" {
			return nil, errors.New("relay: the claim was refused: " + ce.Text)
		}
		return nil, errors.New("relay: the claim was refused")
	}
	_ = ws.SetReadDeadline(time.Now().Add(readWait))
	h := &HostLink{Mailbox: ok.Mailbox, ws: ws, done: make(chan struct{}), chans: map[uint32]*Channel{}, acc: make(chan *Channel, 64)}
	ws.SetPingHandler(func(data string) error {
		_ = ws.SetReadDeadline(time.Now().Add(readWait))
		h.wmu.Lock()
		defer h.wmu.Unlock()
		return ws.WriteControl(websocket.PongMessage, []byte(data), time.Now().Add(10*time.Second))
	})
	go h.read()
	return h, nil
}

// Done is closed when the link is gone.
func (h *HostLink) Done() <-chan struct{} { return h.done }

// Err is why the link is gone.
func (h *HostLink) Err() error {
	<-h.done
	return h.err
}

// Close drops the link and every channel on it.
func (h *HostLink) Close() error {
	h.shut(errors.New("relay: closed"))
	return nil
}

func (h *HostLink) shut(err error) {
	h.once.Do(func() {
		h.err = err
		close(h.done)
		_ = h.ws.Close()
		h.mu.Lock()
		cs := h.chans
		h.chans = map[uint32]*Channel{}
		h.mu.Unlock()
		for _, c := range cs {
			c.gone()
		}
	})
}

// Accept waits for a device's channel.
func (h *HostLink) Accept() (*Channel, error) {
	select {
	case c := <-h.acc:
		return c, nil
	case <-h.done:
		return nil, h.err
	}
}

func (h *HostLink) write(b []byte) error {
	h.wmu.Lock()
	defer h.wmu.Unlock()
	_ = h.ws.SetWriteDeadline(time.Now().Add(30 * time.Second))
	return h.ws.WriteMessage(websocket.BinaryMessage, b)
}

func (h *HostLink) read() {
	for {
		typ, b, err := h.ws.ReadMessage()
		if err != nil {
			h.shut(err)
			return
		}
		_ = h.ws.SetReadDeadline(time.Now().Add(readWait))
		if typ != websocket.BinaryMessage || len(b) < linkHeader {
			h.shut(errors.New("relay: a bad frame"))
			return
		}
		id := binary.BigEndian.Uint32(b[1:])
		switch b[0] {
		case OpOpen:
			c := &Channel{h: h, id: id, in: make(chan []byte, deviceQueue), done: make(chan struct{})}
			h.mu.Lock()
			h.chans[id] = c
			h.mu.Unlock()
			select {
			case h.acc <- c:
			default:
				c.Close() // nobody is accepting
			}
		case OpData:
			h.mu.Lock()
			c := h.chans[id]
			h.mu.Unlock()
			if c != nil {
				c.push(append([]byte(nil), b[linkHeader:]...))
			}
		case OpClose:
			h.mu.Lock()
			c := h.chans[id]
			delete(h.chans, id)
			h.mu.Unlock()
			if c != nil {
				c.gone()
			}
		default:
			h.shut(errors.New("relay: a bad frame"))
			return
		}
	}
}

// Channel is one device's connection through the relay: a tunnel.Conn.
var _ tunnel.Conn = (*Channel)(nil)

type Channel struct {
	h    *HostLink
	id   uint32
	in   chan []byte
	done chan struct{}
	once sync.Once
}

func (c *Channel) push(b []byte) {
	select {
	case <-c.done:
	case c.in <- b:
	default:
		c.Close() // it fell behind; the device reconnects and resumes
	}
}

func (c *Channel) gone() { c.once.Do(func() { close(c.done) }) }

// ReadMessage waits for the device's next frame.
func (c *Channel) ReadMessage() ([]byte, error) {
	select {
	case b := <-c.in:
		return b, nil
	case <-c.done:
		// Frames that came before the close are still read.
		select {
		case b := <-c.in:
			return b, nil
		default:
		}
		return nil, errors.New("relay: the channel closed")
	}
}

// WriteMessage sends a frame to the device.
func (c *Channel) WriteMessage(b []byte) error {
	select {
	case <-c.done:
		return errors.New("relay: the channel closed")
	default:
	}
	if len(b) > MaxFrame {
		return errors.New("relay: frame too large")
	}
	return c.h.write(linkFrame(OpData, c.id, b))
}

// Close closes the channel, telling the relay.
func (c *Channel) Close() error {
	first := false
	c.once.Do(func() {
		close(c.done)
		first = true
	})
	c.h.mu.Lock()
	if c.h.chans[c.id] == c {
		delete(c.h.chans, c.id)
	}
	c.h.mu.Unlock()
	if first {
		_ = c.h.write(linkFrame(OpClose, c.id, nil))
	}
	return nil
}
