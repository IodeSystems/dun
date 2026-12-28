package acpgw

// The browser's routes, host-scoped (/browser/…, and /h/<host>/browser/…
// relayed to that host's gateway): the windows and their WebSockets for
// desks, gated like /fs; and /browser/mcp for agents, gated by a
// per-session secret instead (browsermcp.go).
//
//	GET    /browser/windows           the windows
//	POST   /browser/windows           a new one: {} a person's, or
//	                                  {"agent","sessionId"} that session's
//	                                  (made once, the same one after)
//	GET    /browser/windows/<id>      one
//	DELETE /browser/windows/<id>      close it (its page and context only)
//	GET    /browser/windows/<id>/ws   watch and use it (below)
//	GET    /browser/windows/<id>/stats what it has sent its desks
//	/browser/browsers[/<name>]        named browsers (browsernamed.go; /browser/profiles, deprecated)
//	POST   /browser/mcp               the agents' MCP server
//	GET    /browser/capture           the capture extension's WebSocket
//	                                  (browservideo.go), by its secret

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

func (s *Server) serveBrowser(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/browser/mcp" {
		s.serveMCP(w, r)
		return
	}
	if r.URL.Path == "/browser/capture" {
		s.serveCapture(w, r)
		return
	}
	proto, ok := s.gate(w, r)
	if !ok {
		return
	}
	h := s.browsers
	rest := strings.TrimPrefix(r.URL.Path, "/browser/")
	// browsers; profiles is its name before 2026-12-17 (deprecated).
	if seg, _, _ := strings.Cut(rest, "/"); seg == "browsers" || seg == "profiles" {
		name, _ := url.PathUnescape(strings.TrimPrefix(strings.TrimPrefix(rest, seg), "/"))
		h.serveNamed(w, r, name)
		return
	}
	if rest == "settings" {
		h.serveSettings(w, r) // browserscript.go
		return
	}
	if rest == "windows" {
		switch r.Method {
		case http.MethodGet:
			h.mu.Lock()
			out := make([]winInfo, 0, len(h.wins))
			for _, bw := range h.wins {
				out = append(out, bw.info())
			}
			h.mu.Unlock()
			sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
			writeJSON(w, http.StatusOK, out)
		case http.MethodPost:
			var req struct {
				Agent     string `json:"agent"`
				SessionID string `json:"sessionId"`
				// URL, when given, is loaded once the window is open (the
				// desk's "in the host's browser" for a localhost link).
				URL string `json:"url"`
				winSpec
			}
			b, _ := io.ReadAll(io.LimitReader(r.Body, 4096))
			if len(strings.TrimSpace(string(b))) > 0 && json.Unmarshal(b, &req) != nil {
				http.Error(w, "a JSON object: {} or {\"agent\", \"sessionId\"}", http.StatusBadRequest)
				return
			}
			if req.Agent != "" && (s.agent(req.Agent) == nil || req.SessionID == "") {
				http.Error(w, "no such agent, or no sessionId", http.StatusBadRequest)
				return
			}
			// Starting the browser may take browserStartTimeout on its
			// own (a snap's first start on a loaded machine); the window
			// gets its 30 s after that, not what is left of it.
			ctx, cancel := context.WithTimeout(r.Context(), browserStartTimeout+30*time.Second)
			defer cancel()
			bw, _, err := h.open(ctx, req.Agent, req.SessionID, req.winSpec.normal())
			if err != nil {
				s.Logf("dun-acp: browser: %v", err)
				http.Error(w, err.Error(), http.StatusServiceUnavailable)
				return
			}
			if req.URL != "" {
				u, err := normalizeURL(req.URL)
				if err == nil {
					err = bw.navigate(ctx, u)
				}
				if err != nil {
					s.Logf("dun-acp: browser: %s: %v", req.URL, err)
				}
			}
			writeJSON(w, http.StatusOK, bw.info())
		default:
			w.Header().Set("Allow", "GET, POST")
			http.Error(w, "GET or POST", http.StatusMethodNotAllowed)
		}
		return
	}
	id, tail, _ := strings.Cut(strings.TrimPrefix(rest, "windows/"), "/")
	if !strings.HasPrefix(rest, "windows/") || id == "" {
		http.NotFound(w, r)
		return
	}
	bw := h.window(id)
	if bw == nil {
		http.Error(w, "no such browser window (it closed, or the gateway restarted)", http.StatusNotFound)
		return
	}
	switch {
	case tail == "" && r.Method == http.MethodGet:
		writeJSON(w, http.StatusOK, bw.info())
	case tail == "" && r.Method == http.MethodDelete:
		h.close(bw)
		w.WriteHeader(http.StatusNoContent)
	case tail == "ws":
		s.serveViewer(w, r, bw, proto)
	case tail == "stats" && r.Method == http.MethodGet:
		bw.mu.Lock()
		st := bw.stats
		bw.mu.Unlock()
		writeJSON(w, http.StatusOK, st)
	default:
		http.NotFound(w, r)
	}
}

// bviewer is a desk watching a window.
type bviewer struct {
	ws        *websocket.Conn
	wake      chan struct{}
	sentVer   int64 // the writer's own
	sentFrame int64 // under the window's mu
	mu        sync.Mutex
	errs      []string // to tell the desk

	// Under the window's mu: what the desk said it takes (its hello),
	// and its video.
	binary  bool     // binary frames (else JSON with base64, as desks before them)
	codecs  []string // the video codec families it decodes ("avc1", "vp8", "vp09")
	video   bool     // it is on video now (else the screencast)
	vq      []vitem  // video messages waiting to be sent to it
	vqBytes int
	waitKey bool // its next video chunk must be a keyframe
}

func (v *bviewer) poke() {
	select {
	case v.wake <- struct{}{}:
	default:
	}
}

func (v *bviewer) tell(err error) {
	v.mu.Lock()
	v.errs = append(v.errs, err.Error())
	v.mu.Unlock()
	v.poke()
}

// viewerMsg is a desk's message on a window's WebSocket.
type viewerMsg struct {
	T          string   `json:"t"` // hello, keyframe, resize, mouse, wheel, key, text, nav, back, forward, reload, stop, take, give, answer, assign
	Type       string   `json:"type"`
	X          float64  `json:"x"`
	Y          float64  `json:"y"`
	Button     string   `json:"button"`
	Buttons    int      `json:"buttons"`
	ClickCount int      `json:"clickCount"`
	Modifiers  int      `json:"modifiers"`
	DX         float64  `json:"dx"`
	DY         float64  `json:"dy"`
	Key        string   `json:"key"`
	Code       string   `json:"code"`
	Text       string   `json:"text"`
	KeyCode    int      `json:"keyCode"`
	URL        string   `json:"url"`
	ID         string   `json:"id"`
	Choice     string   `json:"choice"`
	W          int      `json:"w"`
	H          int      `json:"h"`
	DPR        float64  `json:"dpr"`
	Mobile     bool     `json:"mobile"`
	Agent      string   `json:"agent"`     // assign: the session to give the window to ("" releases it)
	SessionID  string   `json:"sessionId"` // assign
	Binary     bool     `json:"binary"`    // hello: binary frames
	Video      []string `json:"video"`     // hello: the video codec families it decodes
}

// serveViewer is a window's WebSocket. The desk's first message is its
// hello, {"t":"hello","binary":true,"video":["avc1","vp8",…]}: binary
// frames, and the video codec families it decodes. The gateway sends JSON
// text messages {"t":"state", …winInfo} when anything changes,
// {"t":"error","message"}, and {"t":"video", codec, width, height} before
// video of a new configuration; and binary messages, each a type byte and
// its body:
//
//	1, u32 n, n bytes of the frame's metadata (JSON), a JPEG: a screencast
//	   frame, at the pace the slowest desk on the screencast takes them;
//	2, u8 flags (1: a keyframe), f64 timestamp (µs), an encoded chunk:
//	   video (browservideo.go).
//
// A desk that sends no hello (one from before binary frames: another
// host's gateway may be older or newer than this one) gets each frame as
// JSON, {"t":"frame","data": base64 JPEG,"meta"}, and no video. The desk
// sends viewerMsg; its input reaches the page only while the person
// drives.
func (s *Server) serveViewer(w http.ResponseWriter, r *http.Request, bw *bwin, proto string) {
	if !websocket.IsWebSocketUpgrade(r) {
		http.Error(w, "a WebSocket", http.StatusBadRequest)
		return
	}
	up := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }} // checked in gate
	if proto != "" {
		up.Subprotocols = []string{proto}
	}
	ws, err := up.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	ws.SetReadLimit(1 << 20)
	v := &bviewer{ws: ws, wake: make(chan struct{}, 1), sentVer: -1} // the state first, whatever its version
	bw.mu.Lock()
	bw.viewers[v] = true
	bw.mu.Unlock()
	bw.retune()
	done := make(chan struct{})
	go s.viewerWrite(bw, v, done)
	v.poke()
	defer func() {
		close(done)
		_ = ws.Close()
		bw.mu.Lock()
		delete(bw.viewers, v)
		gone := bw.gone != ""
		bw.mu.Unlock()
		if !gone {
			bw.retune()
			bw.frameSent(nil, 0) // the others may have sent it already
		}
	}()
	_ = ws.SetReadDeadline(time.Now().Add(readWait))
	ws.SetPongHandler(func(string) error { return ws.SetReadDeadline(time.Now().Add(readWait)) })
	for {
		var m viewerMsg
		if err := ws.ReadJSON(&m); err != nil {
			return
		}
		_ = ws.SetReadDeadline(time.Now().Add(readWait))
		switch m.T {
		case "hello":
			bw.mu.Lock()
			v.binary, v.codecs = m.Binary, families(m.Video)
			bw.mu.Unlock()
			bw.retune()
			continue
		case "keyframe": // its decoder needs one
			bw.mu.Lock()
			if v.video {
				v.waitKey = true
			}
			bw.mu.Unlock()
			bw.askKey(true)
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		err := bw.personInput(ctx, m)
		cancel()
		if err != nil {
			v.tell(err)
		}
		select {
		case <-bw.goneCh:
			return
		default:
		}
	}
}

// castHeader is a binary screencast frame's header: its type and its
// metadata's length.
func castHeader(meta []byte) []byte {
	h := make([]byte, 5, 5+len(meta))
	h[0] = 1
	binary.BigEndian.PutUint32(h[1:], uint32(len(meta)))
	return append(h, meta...)
}

func (s *Server) viewerWrite(bw *bwin, v *bviewer, done chan struct{}) {
	t := time.NewTicker(pingEvery)
	defer t.Stop()
	fail := func() {
		_ = v.ws.Close()
	}
	write := func(x any) bool {
		_ = v.ws.SetWriteDeadline(time.Now().Add(20 * time.Second))
		return v.ws.WriteJSON(x) == nil
	}
	writeMsg := func(typ int, parts ...[]byte) (int, bool) {
		_ = v.ws.SetWriteDeadline(time.Now().Add(20 * time.Second))
		wr, err := v.ws.NextWriter(typ)
		if err != nil {
			return 0, false
		}
		n := 0
		for _, p := range parts {
			k, err := wr.Write(p)
			n += k
			if err != nil {
				return n, false
			}
		}
		return n, wr.Close() == nil
	}
	for {
		select {
		case <-done:
			return
		case <-t.C:
			if v.ws.WriteControl(websocket.PingMessage, nil, time.Now().Add(10*time.Second)) != nil {
				fail()
				return
			}
			continue
		case <-v.wake:
		}
		bw.mu.Lock()
		info, ver := bw.infoLocked(), bw.ver
		seq := bw.frameSeq
		var frame []byte
		var meta json.RawMessage
		if !v.video && seq > v.sentFrame && bw.frame != nil {
			frame, meta = bw.frame, bw.meta
		}
		vq := v.vq
		v.vq, v.vqBytes = nil, 0
		bin := v.binary
		bw.mu.Unlock()
		v.mu.Lock()
		errs := v.errs
		v.errs = nil
		v.mu.Unlock()
		for _, e := range errs {
			if !write(map[string]any{"t": "error", "message": e}) {
				fail()
				return
			}
		}
		if ver != v.sentVer {
			v.sentVer = ver
			if !write(struct {
				T string `json:"t"`
				winInfo
			}{"state", info}) {
				fail()
				return
			}
		}
		if len(vq) > 0 {
			var sent, bytes int64
			for _, it := range vq {
				typ := websocket.BinaryMessage
				if it.text {
					typ = websocket.TextMessage
				}
				n, ok := writeMsg(typ, it.b)
				if !ok {
					fail()
					return
				}
				if !it.text {
					sent++
					bytes += int64(n)
				}
			}
			bw.mu.Lock()
			bw.stats.VideoSent += sent
			bw.stats.VideoBytes += bytes
			bw.mu.Unlock()
		}
		if frame != nil {
			start := time.Now()
			var n int
			ok := false
			if bin {
				n, ok = writeMsg(websocket.BinaryMessage, castHeader(meta), frame)
			} else {
				m, _ := json.Marshal(map[string]any{"t": "frame", "data": base64.StdEncoding.EncodeToString(frame), "meta": meta})
				n, ok = writeMsg(websocket.TextMessage, m)
			}
			if !ok {
				fail()
				return
			}
			bw.mu.Lock()
			bw.stats.CastSent++
			bw.stats.CastBytes += int64(n)
			bw.mu.Unlock()
			if time.Since(start) > slowFrame {
				bw.lagged() // the desk's link is not keeping up
			}
			bw.frameSent(v, seq)
		}
		if info.Gone != "" {
			_ = v.ws.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, "the window closed"), time.Now().Add(time.Second))
			fail()
			return
		}
	}
}

// slowFrame is how long a frame may take to write before its desk counts
// as falling behind.
const slowFrame = 150 * time.Millisecond

var errAgentDriving = errors.New("the agent is driving: Take over to use the page")

// personInput is a desk's message: the page's size, a question's answer
// and taking over or giving back always; input and navigation only while
// the person drives (always, in a person's own window).
func (w *bwin) personInput(ctx context.Context, m viewerMsg) error {
	switch m.T {
	case "resize":
		return w.resize(ctx, m.W, m.H, m.DPR, m.Mobile)
	case "answer":
		w.answer(m.ID, m.Choice)
		return nil
	case "assign":
		return w.h.assign(w, m.Agent, m.SessionID)
	case "take", "give":
		w.mu.Lock()
		if w.agent != "" {
			w.driver = map[string]string{"take": "person", "give": "agent"}[m.T]
		}
		w.mu.Unlock()
		w.changed()
		return nil
	}
	w.mu.Lock()
	driving := w.agent == "" || w.driver == "person"
	w.mu.Unlock()
	if !driving {
		return errAgentDriving
	}
	switch m.T {
	case "mouse":
		if m.Type != "mousePressed" && m.Type != "mouseReleased" && m.Type != "mouseMoved" {
			return nil
		}
		p := map[string]any{"type": m.Type, "x": m.X, "y": m.Y, "modifiers": m.Modifiers, "buttons": m.Buttons}
		if m.Button != "" {
			p["button"] = m.Button
		}
		if m.ClickCount > 0 {
			p["clickCount"] = m.ClickCount
		}
		return w.call(ctx, "Input.dispatchMouseEvent", p, nil)
	case "wheel":
		return w.call(ctx, "Input.dispatchMouseEvent", map[string]any{"type": "mouseWheel", "x": m.X, "y": m.Y, "deltaX": m.DX, "deltaY": m.DY, "modifiers": m.Modifiers}, nil)
	case "key":
		if m.Type != "keyDown" && m.Type != "keyUp" && m.Type != "rawKeyDown" && m.Type != "char" {
			return nil
		}
		p := map[string]any{"type": m.Type, "key": m.Key, "code": m.Code, "modifiers": m.Modifiers,
			"windowsVirtualKeyCode": m.KeyCode, "nativeVirtualKeyCode": m.KeyCode}
		if m.Text != "" {
			p["text"], p["unmodifiedText"] = m.Text, m.Text
		}
		return w.call(ctx, "Input.dispatchKeyEvent", p, nil)
	case "text":
		if m.Text == "" {
			return nil
		}
		return w.call(ctx, "Input.insertText", map[string]any{"text": m.Text}, nil)
	case "nav":
		u, err := normalizeURL(m.URL)
		if err != nil {
			return err
		}
		return w.navigate(ctx, u)
	case "back":
		return w.goHistory(ctx, -1)
	case "forward":
		return w.goHistory(ctx, 1)
	case "reload":
		return w.call(ctx, "Page.reload", nil, nil)
	case "stop":
		return w.call(ctx, "Page.stopLoading", nil, nil)
	}
	return nil
}
