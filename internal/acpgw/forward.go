package acpgw

// Port forwards through the desk (docs/dun-acp.md "Forwarding a port to
// this machine"; Carl 2026-12-15: "if we have a dun-acp agent at the local
// box, this enables us to tunnel to that and directly open links in the
// native browser"). A port on another host opens at localhost on the
// machine the browser runs on, as ssh -L would, so the app has its own
// origin. Host to host links are not built (docs/relay.md), so the desk
// carries the bytes: it holds a socket to each end per connection.
//
//	GET /forward/listen?port=P[&any=1]  this host listens on 127.0.0.1:P
//	                                    (any free port when P is taken and
//	                                    any=1); the WebSocket says
//	                                    {"port": bound}, then {"conn": id}
//	                                    for each connection. Closing it
//	                                    closes the listener and its
//	                                    connections.
//	GET /forward/conn?id=ID             a connection the listener took:
//	                                    its bytes, as binary messages
//	GET /forward/dial?port=P            this host's 127.0.0.1:P: its bytes
//
// All three are gated as every route (the desk's token or session). A
// listener binds loopback only: a process on this machine can reach it
// while it is open, as with ssh -L.

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

const (
	forwardMaxListeners = 32
	forwardClaimWait    = 30 * time.Second // a connection the desk does not claim in this time is closed
	forwardPing         = 20 * time.Second
	forwardBuf          = 32 << 10
)

type forwardHub struct {
	mu        sync.Mutex
	listeners int
	pending   map[string]net.Conn // accepted, waiting for /forward/conn
}

func newForwardHub() *forwardHub { return &forwardHub{pending: map[string]net.Conn{}} }

func (s *Server) serveForward(w http.ResponseWriter, r *http.Request) {
	proto, ok := s.gate(w, r)
	if !ok {
		return
	}
	if !websocket.IsWebSocketUpgrade(r) {
		http.Error(w, "GET with Upgrade: websocket", http.StatusMethodNotAllowed)
		return
	}
	switch strings.TrimPrefix(r.URL.Path, "/forward/") {
	case "dial":
		port, err := strconv.Atoi(r.URL.Query().Get("port"))
		if err != nil {
			http.Error(w, "port: a number", http.StatusBadRequest)
			return
		}
		c, err := dialLoopback(r.Context(), port)
		if err != nil {
			http.Error(w, fmt.Sprintf("nothing answers on port %d: %v", port, err), http.StatusBadGateway)
			return
		}
		ws, err := upgrade(w, r, proto)
		if err != nil {
			c.Close()
			return
		}
		forwardPipe(ws, c)
	case "listen":
		s.forwardListen(w, r, proto)
	case "conn":
		id := r.URL.Query().Get("id")
		s.forwards.mu.Lock()
		c := s.forwards.pending[id]
		delete(s.forwards.pending, id)
		s.forwards.mu.Unlock()
		if c == nil {
			http.Error(w, "no such connection (it was claimed, or closed after "+forwardClaimWait.String()+")", http.StatusNotFound)
			return
		}
		ws, err := upgrade(w, r, proto)
		if err != nil {
			c.Close()
			return
		}
		forwardPipe(ws, c)
	default:
		http.NotFound(w, r)
	}
}

// forwardListen is GET /forward/listen: the listener lives as long as its
// WebSocket.
func (s *Server) forwardListen(w http.ResponseWriter, r *http.Request, proto string) {
	h := s.forwards
	want, err := strconv.Atoi(r.URL.Query().Get("port"))
	if err != nil || want < 0 || want > 65535 {
		http.Error(w, "port: 0 to 65535", http.StatusBadRequest)
		return
	}
	h.mu.Lock()
	if h.listeners >= forwardMaxListeners {
		h.mu.Unlock()
		http.Error(w, fmt.Sprintf("%d forwards are open: close one first", forwardMaxListeners), http.StatusTooManyRequests)
		return
	}
	h.listeners++
	h.mu.Unlock()
	defer func() { h.mu.Lock(); h.listeners--; h.mu.Unlock() }()
	ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(want)))
	if err != nil && want != 0 && r.URL.Query().Get("any") == "1" {
		ln, err = net.Listen("tcp", "127.0.0.1:0")
	}
	if err != nil {
		http.Error(w, fmt.Sprintf("cannot listen on 127.0.0.1:%d: %v", want, err), http.StatusConflict)
		return
	}
	defer ln.Close()
	ws, err := upgrade(w, r, proto)
	if err != nil {
		return
	}
	defer ws.Close()
	var wmu sync.Mutex
	send := func(v any) error {
		wmu.Lock()
		defer wmu.Unlock()
		_ = ws.SetWriteDeadline(time.Now().Add(10 * time.Second))
		return ws.WriteJSON(v)
	}
	if err := send(map[string]int{"port": ln.Addr().(*net.TCPAddr).Port}); err != nil {
		return
	}
	// Its connections, closed with it.
	var cmu sync.Mutex
	conns := map[net.Conn]bool{}
	defer func() {
		ln.Close() // first: no connection comes in while the rest close
		cmu.Lock()
		for c := range conns {
			c.Close()
		}
		cmu.Unlock()
	}()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			var b [12]byte
			_, _ = rand.Read(b[:])
			id := hex.EncodeToString(b[:])
			cmu.Lock()
			conns[c] = true
			cmu.Unlock()
			h.mu.Lock()
			h.pending[id] = c
			h.mu.Unlock()
			time.AfterFunc(forwardClaimWait, func() {
				h.mu.Lock()
				left := h.pending[id] == c
				delete(h.pending, id)
				h.mu.Unlock()
				if left {
					c.Close()
				}
			})
			if send(map[string]string{"conn": id}) != nil {
				return
			}
		}
	}()
	stop := make(chan struct{})
	defer close(stop)
	go pinger(ws, stop)
	drain(ws) // until the desk closes it
}

// forwardPipe copies bytes between ws (binary messages) and c until either
// ends, then closes both.
func forwardPipe(ws *websocket.Conn, c net.Conn) {
	defer ws.Close()
	defer c.Close()
	stop := make(chan struct{})
	defer close(stop)
	go pinger(ws, stop)
	go func() {
		buf := make([]byte, forwardBuf)
		for {
			n, err := c.Read(buf)
			if n > 0 {
				_ = ws.SetWriteDeadline(time.Now().Add(30 * time.Second))
				if werr := ws.WriteMessage(websocket.BinaryMessage, buf[:n]); werr != nil {
					ws.Close()
					return
				}
			}
			if err != nil {
				_ = ws.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""), time.Now().Add(time.Second))
				ws.Close()
				return
			}
		}
	}()
	_ = ws.SetReadDeadline(time.Now().Add(readWait))
	ws.SetPongHandler(func(string) error { return ws.SetReadDeadline(time.Now().Add(readWait)) })
	for {
		_, data, err := ws.ReadMessage()
		if err != nil {
			return
		}
		_ = ws.SetReadDeadline(time.Now().Add(readWait))
		if _, err := c.Write(data); err != nil {
			return
		}
	}
}

// pinger pings ws until stop closes, so an idle forward outlives the read
// deadline at both ends and the relay's idle timeout.
func pinger(ws *websocket.Conn, stop <-chan struct{}) {
	t := time.NewTicker(forwardPing)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
			if err := ws.WriteControl(websocket.PingMessage, nil, time.Now().Add(5*time.Second)); err != nil && !errors.Is(err, websocket.ErrCloseSent) {
				return
			}
		}
	}
}
