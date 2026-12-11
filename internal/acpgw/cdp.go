package acpgw

// A minimal Chrome DevTools Protocol client: the few calls and events the
// browser windows need (browser.go), over the browser's pipe
// (--remote-debugging-pipe: NUL-terminated JSON on fds 3 and 4, so no TCP
// port another local user could reach) or over a WebSocket (a person's own
// Chrome at a CDP URL). Flat sessions: one connection, each page's
// messages carrying its sessionId. Written here rather than taken from
// chromedp: a dozen methods are all of it (docs/decisions.md).

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// cdpTransport carries whole CDP messages.
type cdpTransport interface {
	read() ([]byte, error)
	write([]byte) error
	close() error
}

// pipeTransport is --remote-debugging-pipe: the gateway writes to the
// browser's fd 3 and reads its fd 4, each message ending in a NUL.
type pipeTransport struct {
	r  *bufio.Reader
	w  io.WriteCloser
	rc io.Closer
}

func (p *pipeTransport) read() ([]byte, error) {
	b, err := p.r.ReadBytes(0)
	if err != nil {
		return nil, err
	}
	return b[:len(b)-1], nil
}

func (p *pipeTransport) write(b []byte) error {
	_, err := p.w.Write(append(b, 0))
	return err
}

func (p *pipeTransport) close() error {
	_ = p.w.Close()
	return p.rc.Close()
}

type wsTransport struct{ ws *websocket.Conn }

func (t wsTransport) read() ([]byte, error) {
	_, b, err := t.ws.ReadMessage()
	return b, err
}
func (t wsTransport) write(b []byte) error { return t.ws.WriteMessage(websocket.TextMessage, b) }
func (t wsTransport) close() error         { return t.ws.Close() }

// cdpError is the browser's error answer to a call.
type cdpError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    string `json:"data,omitempty"`
}

func (e *cdpError) Error() string {
	if e.Data != "" {
		return e.Message + ": " + e.Data
	}
	return e.Message
}

type cdpReply struct {
	result json.RawMessage
	err    error
}

// cdpConn is one connection to a browser. Events go to the handler of
// their session ("" for the browser's own); a handler runs on the read
// loop and must not call back into the connection synchronously.
type cdpConn struct {
	t    cdpTransport
	wmu  sync.Mutex
	mu   sync.Mutex
	next int64
	wait map[int64]chan cdpReply
	on   map[string]func(method string, params json.RawMessage)
	done chan struct{}
	err  error
}

func newCDPConn(t cdpTransport) *cdpConn {
	c := &cdpConn{t: t, wait: map[int64]chan cdpReply{}, on: map[string]func(string, json.RawMessage){}, done: make(chan struct{})}
	go c.loop()
	return c
}

// dialCDP connects to a browser at a CDP URL: ws://… as it is, or
// http://host:port, whose /json/version names the browser's WebSocket.
func dialCDP(ctx context.Context, raw string) (*cdpConn, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, err
	}
	wsURL := raw
	if u.Scheme == "http" || u.Scheme == "https" {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(raw, "/")+"/json/version", nil)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return nil, fmt.Errorf("browser at %s: %w", raw, err)
		}
		defer resp.Body.Close()
		var v struct {
			WS string `json:"webSocketDebuggerUrl"`
		}
		if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&v); err != nil || v.WS == "" {
			return nil, fmt.Errorf("browser at %s: no webSocketDebuggerUrl in /json/version", raw)
		}
		wsURL = v.WS
	}
	d := websocket.Dialer{HandshakeTimeout: 10 * time.Second}
	ws, _, err := d.DialContext(ctx, wsURL, nil)
	if err != nil {
		return nil, fmt.Errorf("browser at %s: %w", raw, err)
	}
	ws.SetReadLimit(256 << 20)
	return newCDPConn(wsTransport{ws}), nil
}

func (c *cdpConn) loop() {
	var err error
	for {
		var b []byte
		if b, err = c.t.read(); err != nil {
			break
		}
		var m struct {
			ID        int64           `json:"id"`
			Method    string          `json:"method"`
			Params    json.RawMessage `json:"params"`
			Result    json.RawMessage `json:"result"`
			Error     *cdpError       `json:"error"`
			SessionID string          `json:"sessionId"`
		}
		if json.Unmarshal(b, &m) != nil {
			continue
		}
		if m.Method != "" {
			c.mu.Lock()
			h := c.on[m.SessionID]
			c.mu.Unlock()
			if h != nil {
				h(m.Method, m.Params)
			}
			continue
		}
		c.mu.Lock()
		ch := c.wait[m.ID]
		delete(c.wait, m.ID)
		c.mu.Unlock()
		if ch != nil {
			r := cdpReply{result: m.Result}
			if m.Error != nil {
				r.err = m.Error
			}
			ch <- r
		}
	}
	c.mu.Lock()
	if c.err == nil {
		c.err = fmt.Errorf("the browser connection ended: %w", err)
	}
	for id, ch := range c.wait {
		ch <- cdpReply{err: c.err}
		delete(c.wait, id)
	}
	c.mu.Unlock()
	close(c.done)
}

// handle sets session's event handler (nil removes it).
func (c *cdpConn) handle(session string, h func(method string, params json.RawMessage)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if h == nil {
		delete(c.on, session)
	} else {
		c.on[session] = h
	}
}

// call sends method to session ("" for the browser) and decodes the result
// into out (nil to ignore it).
func (c *cdpConn) call(ctx context.Context, session, method string, params any, out any) error {
	c.mu.Lock()
	if c.err != nil {
		err := c.err
		c.mu.Unlock()
		return err
	}
	c.next++
	id := c.next
	ch := make(chan cdpReply, 1)
	c.wait[id] = ch
	c.mu.Unlock()
	msg := map[string]any{"id": id, "method": method}
	if params != nil {
		msg["params"] = params
	}
	if session != "" {
		msg["sessionId"] = session
	}
	b, _ := json.Marshal(msg)
	c.wmu.Lock()
	err := c.t.write(b)
	c.wmu.Unlock()
	if err != nil {
		c.mu.Lock()
		delete(c.wait, id)
		c.mu.Unlock()
		return fmt.Errorf("%s: %w", method, err)
	}
	select {
	case r := <-ch:
		if r.err != nil {
			return fmt.Errorf("%s: %w", method, r.err)
		}
		if out != nil && len(r.result) > 0 {
			return json.Unmarshal(r.result, out)
		}
		return nil
	case <-ctx.Done():
		c.mu.Lock()
		delete(c.wait, id)
		c.mu.Unlock()
		return fmt.Errorf("%s: %w", method, ctx.Err())
	}
}

// close ends the connection.
func (c *cdpConn) close() {
	c.mu.Lock()
	if c.err == nil {
		c.err = errors.New("the browser connection was closed")
	}
	c.mu.Unlock()
	_ = c.t.close()
}
