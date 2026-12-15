package acpgw

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/iodesystems/dun/internal/testwait"
)

// connPair is a desk's conn on the gateway's side and the desk's own end.
func connPair(t *testing.T) (*conn, *websocket.Conn) {
	t.Helper()
	got := make(chan *conn, 1)
	up := websocket.Upgrader{}
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		got <- newConn(ws, t.Logf)
	}))
	t.Cleanup(hs.Close)
	desk, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(hs.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = desk.Close() })
	c := testwait.Recv(t, "the gateway's conn", 5*time.Second, got)
	t.Cleanup(c.shut)
	return c, desk
}

// A session/load replays the whole log at once: far more messages than
// the desk reads meanwhile must all arrive, in order, and not drop it.
func TestALongReplayIsNotDropped(t *testing.T) {
	c, desk := connPair(t)
	const n = 20000 // > the 8192 messages that once dropped a desk
	for i := range n {
		c.send(notification("session/update", map[string]int{"i": i}))
	}
	go c.write()
	for i := range n {
		_ = desk.SetReadDeadline(time.Now().Add(10 * time.Second))
		_, b, err := desk.ReadMessage()
		if err != nil {
			t.Fatalf("message %d: %v", i, err)
		}
		var m struct {
			Params struct{ I int } `json:"params"`
		}
		if err := json.Unmarshal(b, &m); err != nil || m.Params.I != i {
			t.Fatalf("message %d: got %s", i, b)
		}
	}
	select {
	case <-c.done:
		t.Fatal("the desk was dropped")
	default:
	}
}

// A desk more than connQueueBytes behind is dropped.
func TestADeskTooFarBehindIsDropped(t *testing.T) {
	old := connQueueBytes
	connQueueBytes = 1 << 10
	t.Cleanup(func() { connQueueBytes = old })
	c, _ := connPair(t)
	for i := range 100 { // ~4 KiB, nobody writing
		c.send(notification("session/update", map[string]string{"pad": fmt.Sprint(i, strings.Repeat("x", 16))}))
	}
	testwait.Until(t, "the drop", 5*time.Second, func() bool {
		select {
		case <-c.done:
			return true
		default:
			return false
		}
	})
}
