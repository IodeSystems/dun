package tunnel

import (
	"errors"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// WSConn is a Conn over a WebSocket: one binary message per Noise message.
type WSConn struct {
	WS   *websocket.Conn
	wmu  sync.Mutex
	once sync.Once
}

// NewWSConn wraps ws, bounding what it reads to one Noise message.
func NewWSConn(ws *websocket.Conn) *WSConn {
	ws.SetReadLimit(MaxMessage)
	return &WSConn{WS: ws}
}

// ReadMessage reads the next binary message (text is a protocol error).
func (c *WSConn) ReadMessage() ([]byte, error) {
	typ, b, err := c.WS.ReadMessage()
	if err != nil {
		return nil, err
	}
	if typ != websocket.BinaryMessage {
		return nil, errors.New("tunnel: a text message on the tunnel")
	}
	return b, nil
}

// WriteMessage writes one binary message.
func (c *WSConn) WriteMessage(b []byte) error {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	_ = c.WS.SetWriteDeadline(time.Now().Add(30 * time.Second))
	return c.WS.WriteMessage(websocket.BinaryMessage, b)
}

// Close closes the WebSocket.
func (c *WSConn) Close() error {
	var err error
	c.once.Do(func() { err = c.WS.Close() })
	return err
}
