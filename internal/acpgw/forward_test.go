package acpgw

import (
	"bufio"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/gorilla/websocket"

	"github.com/iodesystems/std/testwait"
)

// echoPort is a loopback port that answers each line with "echo: <line>".
func echoPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				sc := bufio.NewScanner(c)
				for sc.Scan() {
					if _, err := c.Write([]byte("echo: " + sc.Text() + "\n")); err != nil {
						return
					}
				}
			}()
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port
}

func forwardGW(t *testing.T) *httptest.Server {
	t.Helper()
	s := NewServer(Config{}, "tok", t.Logf)
	hs := httptest.NewServer(s)
	t.Cleanup(func() { hs.Close(); s.Close() })
	return hs
}

func wsDial(t *testing.T, hs *httptest.Server, path string) (*websocket.Conn, int) {
	t.Helper()
	ws, res, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(hs.URL, "http")+path, http.Header{"Authorization": {"Bearer tok"}})
	if err != nil {
		code := 0
		if res != nil {
			code = res.StatusCode
		}
		return nil, code
	}
	t.Cleanup(func() { ws.Close() })
	_ = ws.SetReadDeadline(testwait.Deadline(t))
	return ws, 101
}

func readBin(t *testing.T, ws *websocket.Conn) string {
	t.Helper()
	kind, b, err := ws.ReadMessage()
	if err != nil || kind != websocket.BinaryMessage {
		t.Fatalf("read: kind %d err %v", kind, err)
	}
	return string(b)
}

// The far end: /forward/dial is the host's own loopback port, its bytes.
func TestForwardDial(t *testing.T) {
	t.Parallel()
	hs := forwardGW(t)
	port := echoPort(t)
	ws, code := wsDial(t, hs, "/forward/dial?port="+strconv.Itoa(port))
	if ws == nil {
		t.Fatalf("dial: %d", code)
	}
	if err := ws.WriteMessage(websocket.BinaryMessage, []byte("hi\n")); err != nil {
		t.Fatal(err)
	}
	if got := readBin(t, ws); got != "echo: hi\n" {
		t.Errorf("got %q", got)
	}
	// Nothing listening: refused before the upgrade.
	dead, _ := net.Listen("tcp", "127.0.0.1:0")
	p := dead.Addr().(*net.TCPAddr).Port
	dead.Close()
	if ws, code := wsDial(t, hs, "/forward/dial?port="+strconv.Itoa(p)); ws != nil || code != http.StatusBadGateway {
		t.Errorf("a closed port: %d", code)
	}
}

// The near end: /forward/listen opens a loopback port here; each
// connection to it is claimed with /forward/conn; closing the listener's
// socket closes the port.
func TestForwardListen(t *testing.T) {
	t.Parallel()
	hs := forwardGW(t)
	lw, code := wsDial(t, hs, "/forward/listen?port=0")
	if lw == nil {
		t.Fatalf("listen: %d", code)
	}
	var hello struct{ Port int }
	if err := lw.ReadJSON(&hello); err != nil || hello.Port == 0 {
		t.Fatalf("hello: %+v %v", hello, err)
	}
	app, err := net.Dial("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(hello.Port)))
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	var note struct{ Conn string }
	if err := lw.ReadJSON(&note); err != nil || note.Conn == "" {
		t.Fatalf("conn note: %+v %v", note, err)
	}
	cw, code := wsDial(t, hs, "/forward/conn?id="+note.Conn)
	if cw == nil {
		t.Fatalf("conn: %d", code)
	}
	if _, err := app.Write([]byte("GET /\n")); err != nil {
		t.Fatal(err)
	}
	if got := readBin(t, cw); got != "GET /\n" {
		t.Errorf("to the desk: %q", got)
	}
	if err := cw.WriteMessage(websocket.BinaryMessage, []byte("200 ok\n")); err != nil {
		t.Fatal(err)
	}
	_ = app.SetReadDeadline(testwait.Deadline(t))
	line, err := bufio.NewReader(app).ReadString('\n')
	if err != nil || line != "200 ok\n" {
		t.Errorf("to the app: %q %v", line, err)
	}
	// A connection is claimed once.
	if ws, code := wsDial(t, hs, "/forward/conn?id="+note.Conn); ws != nil || code != http.StatusNotFound {
		t.Errorf("a second claim: %d", code)
	}
	// The same port again: taken; with any=1, another.
	if ws, code := wsDial(t, hs, "/forward/listen?port="+strconv.Itoa(hello.Port)); ws != nil || code != http.StatusConflict {
		t.Errorf("a taken port: %d", code)
	}
	l2, _ := wsDial(t, hs, "/forward/listen?any=1&port="+strconv.Itoa(hello.Port))
	var h2 struct{ Port int }
	if l2 == nil || l2.ReadJSON(&h2) != nil || h2.Port == 0 || h2.Port == hello.Port {
		t.Errorf("any=1: %+v", h2)
	}
	// Closing the listener's socket closes the port and its connections.
	lw.Close()
	_ = app.SetReadDeadline(testwait.Deadline(t))
	if _, err := app.Read(make([]byte, 1)); err == nil {
		t.Error("the app's connection outlived its forward")
	}
	if c, err := net.Dial("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(hello.Port))); err == nil {
		c.Close()
		t.Error("the port still listens")
	}
}

// Every route takes the token.
func TestForwardGated(t *testing.T) {
	t.Parallel()
	hs := forwardGW(t)
	_, res, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(hs.URL, "http")+"/forward/listen?port=0", nil)
	if err == nil || res == nil || res.StatusCode != http.StatusUnauthorized {
		t.Errorf("no token: %v %v", res, err)
	}
}
