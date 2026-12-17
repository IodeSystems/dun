package acpgw

// Video: a window's page as encoded video, for desks that decode it
// (WebCodecs), instead of the screencast's JPEGs. Only in a named browser's
// browser running full Chrome: the gateway loads an extension of its own
// there (captureext/, embedded; over the CDP pipe, Extensions.loadUnpacked)
// and allowlists it (--allowlisted-extension-id), so chrome.tabCapture
// captures a page with no person's gesture. One page of that extension per
// browser captures its windows' pages and encodes them with VideoEncoder
// (H.264 where the encoder and every desk take it, else VP9 or VP8; in
// hardware where there is any), and sends the chunks to this gateway over
// a WebSocket of its own (/browser/capture, opened with a secret). The
// gateway relays them to the desks on each window's own socket as binary
// messages, dropping a desk's delta chunks when it falls behind and asking
// for a keyframe. No relay, no WebRTC: bytes on the sockets the desk
// already has. A desk with no decoder, a throwaway window, the headless
// shell, or a capture that fails gets the screencast (browsercast.go).
// Design: docs/dun-acp.md "The transport: screencast and video";
// docs/decisions.md.

import (
	"context"
	"embed"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

//go:embed captureext
var captureExt embed.FS

// captureExtID is the capture extension's id, fixed by the public key in
// its manifest (TestCaptureExtID checks they agree).
const captureExtID = "dpabbnpgekmdkmekemfoeeebjnlgcmgo"

// Video's limits per desk: past these, its queued delta chunks are dropped
// and it waits for a keyframe.
const (
	videoQueueChunks = 45
	videoQueueBytes  = 4 << 20
)

// videoState is a window's video.
type videoState struct {
	on      bool   // the capture runs
	stream  uint16 // its stream on the capturer
	codec   string // the encoder's, from the capture
	width   int
	height  int
	cfgMsg  []byte // the {"t":"video"} message for desks
	failed  string // why video is off for this window: the screencast instead
	keyAsk  time.Time
	pending bool // a start is on its way
}

// videoOKLocked reports whether w can be shown as video. w.mu held.
func (w *bwin) videoOKLocked() bool {
	return w.b.ext && w.vid.failed == "" && w.gone == ""
}

// vitem is a message queued for a desk on video.
type vitem struct {
	text bool
	b    []byte
	key  bool
}

// families are the codec families a desk said it decodes that this
// gateway knows, in its order.
func families(codecs []string) []string {
	var out []string
	for _, c := range codecs {
		if slices.Contains([]string{"avc1", "vp8", "vp09", "av01"}, c) && !slices.Contains(out, c) {
			out = append(out, c)
		}
	}
	return out
}

func familyOf(codec string) string {
	if strings.HasPrefix(codec, "vp8") {
		return "vp8"
	}
	if len(codec) >= 4 {
		return codec[:4]
	}
	return codec
}

// retune puts each desk watching w on video or the screencast, and runs
// the capture and the screencast as they are needed.
func (w *bwin) retune() {
	w.mu.Lock()
	ok := w.videoOKLocked()
	var fams []string
	first := true
	needVideo, needCast, askKey := false, false, false
	for v := range w.viewers {
		want := ok && v.binary && len(v.codecs) > 0 && (w.vid.codec == "" || slices.Contains(v.codecs, familyOf(w.vid.codec)))
		switch {
		case want && !v.video:
			v.video, v.waitKey, v.vq, v.vqBytes = true, true, nil, 0
			if w.vid.cfgMsg != nil {
				v.vq = append(v.vq, vitem{text: true, b: w.vid.cfgMsg})
			}
			askKey = true
		case !want && v.video:
			v.video, v.vq, v.vqBytes = false, nil, 0
			v.sentFrame = 0 // the screencast's newest frame, at once
		}
		if v.video {
			needVideo = true
			if first {
				fams, first = slices.Clone(v.codecs), false
			} else {
				fams = slices.DeleteFunc(fams, func(f string) bool { return !slices.Contains(v.codecs, f) })
			}
		} else {
			needCast = true
		}
	}
	startV := needVideo && !w.vid.on && !w.vid.pending && len(fams) > 0
	stopV := !needVideo && w.vid.on
	if startV {
		w.vid.pending = true
	}
	if stopV {
		w.vid.on = false
	}
	startC := needCast && !w.casting && w.gone == ""
	stopC := !needCast && w.casting
	stream := w.vid.stream
	w.mu.Unlock()
	if startC {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		_ = w.startCast(ctx)
		cancel()
	}
	if stopC {
		w.stopCast()
	}
	if stopV {
		w.sendCapture(map[string]any{"t": "stop", "stream": stream})
		w.mu.Lock()
		w.vid.codec, w.vid.cfgMsg = "", nil
		w.mu.Unlock()
	}
	if startV {
		go w.startVideo(fams)
	} else if askKey {
		w.askKey(true)
	}
	w.pokeAll()
}

func (w *bwin) pokeAll() {
	w.mu.Lock()
	vs := make([]*bviewer, 0, len(w.viewers))
	for v := range w.viewers {
		vs = append(vs, v)
	}
	w.mu.Unlock()
	for _, v := range vs {
		v.poke()
	}
}

// startVideo starts w's capture in families.
func (w *bwin) startVideo(fams []string) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	c, err := w.b.capturer(ctx, w.h)
	if err == nil {
		w.mu.Lock()
		if w.vid.stream == 0 {
			w.vid.stream = c.add(w)
		}
		stream := w.vid.stream
		width, height := evenPx(float64(w.vw)*w.dpr), evenPx(float64(w.vh)*w.dpr)
		w.vid.on, w.vid.pending = true, false
		w.mu.Unlock()
		err = c.send(map[string]any{"t": "start", "stream": stream, "target": w.targetID, "width": width, "height": height, "families": fams})
		if err == nil {
			w.mu.Lock()
			still := w.vid.on
			w.mu.Unlock()
			if !still { // every video desk left meanwhile
				_ = c.send(map[string]any{"t": "stop", "stream": stream})
			}
			return
		}
	}
	w.videoFailed(err)
}

func evenPx(v float64) int { return max(2, int(v)&^1) }

// videoFailed turns w's video off: its desks go back to the screencast.
func (w *bwin) videoFailed(err error) {
	w.h.logf("dun-acp: browser window %s: no video (%v); the screencast instead", w.ID, err)
	w.mu.Lock()
	w.vid.failed = err.Error()
	w.vid.on, w.vid.pending, w.vid.codec, w.vid.cfgMsg = false, false, "", nil
	w.mu.Unlock()
	w.changed()
	w.retune()
}

// stopVideo ends w's capture, the window closing.
func (w *bwin) stopVideo() {
	w.mu.Lock()
	on, stream := w.vid.on, w.vid.stream
	w.vid.on = false
	w.mu.Unlock()
	if on {
		w.sendCapture(map[string]any{"t": "stop", "stream": stream})
	}
	if c := w.b.capNow(); c != nil && stream != 0 {
		c.remove(stream)
	}
}

// videoResize restarts the capture at the page's new size.
func (w *bwin) videoResize() {
	w.mu.Lock()
	on, stream := w.vid.on, w.vid.stream
	width, height := evenPx(float64(w.vw)*w.dpr), evenPx(float64(w.vh)*w.dpr)
	var fams []string
	for v := range w.viewers {
		if v.video {
			if fams == nil {
				fams = slices.Clone(v.codecs)
			} else {
				fams = slices.DeleteFunc(fams, func(f string) bool { return !slices.Contains(v.codecs, f) })
			}
		}
	}
	if on && w.vid.codec != "" {
		// The same codec, so no desk has to change decoders.
		fams = []string{familyOf(w.vid.codec)}
	}
	w.mu.Unlock()
	if on {
		w.sendCapture(map[string]any{"t": "start", "stream": stream, "target": w.targetID, "width": width, "height": height, "families": fams})
	}
}

// askKey asks the capture for a keyframe (at most every quarter second,
// unless now).
func (w *bwin) askKey(now bool) {
	w.mu.Lock()
	if !w.vid.on || (!now && time.Since(w.vid.keyAsk) < 250*time.Millisecond) {
		w.mu.Unlock()
		return
	}
	w.vid.keyAsk = time.Now()
	w.stats.KeyAsks++
	stream := w.vid.stream
	w.mu.Unlock()
	w.sendCapture(map[string]any{"t": "key", "stream": stream})
}

func (w *bwin) sendCapture(m map[string]any) {
	if c := w.b.capNow(); c != nil {
		_ = c.send(m)
	}
}

// videoConfig is the capture's configuration for w: desks on video
// configure their decoders from it before its first chunk.
func (w *bwin) videoConfig(codec string, width, height int) {
	msg, _ := json.Marshal(map[string]any{"t": "video", "codec": codec, "width": width, "height": height})
	w.mu.Lock()
	w.vid.codec, w.vid.width, w.vid.height, w.vid.cfgMsg = codec, width, height, msg
	drop := false
	for v := range w.viewers {
		if !v.video {
			continue
		}
		if !slices.Contains(v.codecs, familyOf(codec)) {
			drop = true // the encoder picked what this desk cannot decode
			continue
		}
		v.vq, v.vqBytes, v.waitKey = []vitem{{text: true, b: msg}}, 0, true
	}
	w.mu.Unlock()
	w.pokeAll()
	if drop {
		w.retune()
	}
}

// videoChunk is a chunk from the capture: [u8 flags][f64 timestamp][data]
// after its stream. Each desk on video gets it, as [2][flags][timestamp]
// [data]; a desk that has fallen behind loses its queue and waits for the
// next keyframe, which is asked for.
func (w *bwin) videoChunk(body []byte) {
	if len(body) < 9 {
		return
	}
	key := body[0]&1 == 1
	msg := make([]byte, 1+len(body))
	msg[0] = 2
	copy(msg[1:], body)
	ask := false
	w.mu.Lock()
	w.stats.VideoChunks++
	if key {
		w.stats.VideoKeys++
	}
	var vs []*bviewer
	for v := range w.viewers {
		if !v.video {
			continue
		}
		if v.waitKey && !key {
			ask = true
			continue
		}
		if len(v.vq) >= videoQueueChunks || v.vqBytes+len(msg) > videoQueueBytes {
			w.stats.VideoDrops += int64(len(v.vq))
			v.vq, v.vqBytes, v.waitKey = nil, 0, true
			ask = true
			if !key {
				continue
			}
		}
		if key {
			v.waitKey = false
		}
		v.vq = append(v.vq, vitem{b: msg, key: key})
		v.vqBytes += len(msg)
		vs = append(vs, v)
	}
	w.mu.Unlock()
	for _, v := range vs {
		v.poke()
	}
	if ask {
		w.askKey(false)
	}
}

// capturer is a named browser's capture page and its WebSocket to this
// gateway.
type capturer struct {
	h      *browserHub
	p      *browserProc
	secret string
	target string // the capture page's target
	ready  chan struct{}

	mu      sync.Mutex
	ws      *websocket.Conn
	dead    bool
	streams map[uint16]*bwin
	next    uint16
	wmu     sync.Mutex
}

func (c *capturer) add(w *bwin) uint16 {
	c.mu.Lock()
	defer c.mu.Unlock()
	for {
		c.next++
		if c.next != 0 && c.streams[c.next] == nil {
			break
		}
	}
	c.streams[c.next] = w
	return c.next
}

func (c *capturer) remove(stream uint16) {
	c.mu.Lock()
	delete(c.streams, stream)
	c.mu.Unlock()
}

func (c *capturer) window(stream uint16) *bwin {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.streams[stream]
}

func (c *capturer) send(m map[string]any) error {
	c.mu.Lock()
	ws, dead := c.ws, c.dead
	c.mu.Unlock()
	if ws == nil || dead {
		return errors.New("the capture page is not connected")
	}
	b, _ := json.Marshal(m)
	c.wmu.Lock()
	defer c.wmu.Unlock()
	_ = ws.SetWriteDeadline(time.Now().Add(10 * time.Second))
	return ws.WriteMessage(websocket.TextMessage, b)
}

// capNow is p's capturer if it runs.
func (p *browserProc) capNow() *capturer {
	p.capMu.Lock()
	defer p.capMu.Unlock()
	return p.cap
}

// stopCapture ends p's capture page's connection.
func (p *browserProc) stopCapture() {
	p.capMu.Lock()
	c := p.cap
	p.cap = nil
	p.capMu.Unlock()
	if c != nil {
		c.close()
	}
}

func (c *capturer) close() {
	c.mu.Lock()
	c.dead = true
	ws := c.ws
	c.mu.Unlock()
	if ws != nil {
		_ = ws.Close()
	}
	c.h.mu.Lock()
	delete(c.h.caps, c.secret)
	c.h.mu.Unlock()
}

// loadCapture loads the capture extension into a named browser's browser: full
// Chrome (a headless shell has no extensions), on a gateway that knows its
// own URL (the extension's page connects back to it).
func (h *browserHub) loadCapture(ctx context.Context, p *browserProc) {
	h.mu.Lock()
	self := h.selfURL
	h.mu.Unlock()
	if p.shell() || self == "" || h.s.Home == "" {
		return
	}
	dir := filepath.Join(h.s.Home, "browser", "capture-ext")
	if err := writeCaptureExt(dir); err != nil {
		h.logf("dun-acp: the capture extension: %v", err)
		return
	}
	var r struct {
		ID string `json:"id"`
	}
	if err := p.conn.call(ctx, "", "Extensions.loadUnpacked", map[string]any{"path": dir}, &r); err != nil {
		h.logf("dun-acp: browser %s: no video (the capture extension did not load: %v)", p.named, err)
		return
	}
	if r.ID != captureExtID {
		h.logf("dun-acp: browser %s: no video (the capture extension loaded as %s, not %s)", p.named, r.ID, captureExtID)
		return
	}
	p.ext = true
}

// writeCaptureExt writes the embedded extension to dir, as this binary has
// it.
func writeCaptureExt(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return fs.WalkDir(captureExt, "captureext", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := captureExt.ReadFile(path)
		if err != nil {
			return err
		}
		dest := filepath.Join(dir, strings.TrimPrefix(path, "captureext/"))
		if old, err := os.ReadFile(dest); err == nil && string(old) == string(b) {
			return nil
		}
		return os.WriteFile(dest, b, 0o600)
	})
}

// capturer is p's capture page, opened and connected on first use.
func (p *browserProc) capturer(ctx context.Context, h *browserHub) (*capturer, error) {
	if !p.ext {
		return nil, errors.New("this browser has no capture extension")
	}
	p.capMu.Lock()
	defer p.capMu.Unlock()
	if c := p.cap; c != nil {
		c.mu.Lock()
		dead := c.dead
		c.mu.Unlock()
		if !dead {
			return c, nil
		}
		p.cap = nil
	}
	h.mu.Lock()
	self := h.selfURL
	h.mu.Unlock()
	c := &capturer{h: h, p: p, secret: newSecret(), ready: make(chan struct{}), streams: map[uint16]*bwin{}}
	h.mu.Lock()
	h.caps[c.secret] = c
	h.mu.Unlock()
	fail := func(err error) (*capturer, error) {
		c.close()
		if c.target != "" {
			cctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			_ = p.conn.call(cctx, "", "Target.closeTarget", map[string]any{"targetId": c.target}, nil)
			cancel()
		}
		return nil, fmt.Errorf("the capture page: %w", err)
	}
	var t struct {
		TargetID string `json:"targetId"`
	}
	if err := p.conn.call(ctx, "", "Target.createTarget", map[string]any{"url": "chrome-extension://" + captureExtID + "/capture.html", "newWindow": true, "background": true}, &t); err != nil {
		return fail(err)
	}
	c.target = t.TargetID
	var a struct {
		SessionID string `json:"sessionId"`
	}
	if err := p.conn.call(ctx, "", "Target.attachToTarget", map[string]any{"targetId": t.TargetID, "flatten": true}, &a); err != nil {
		return fail(err)
	}
	wsURL := "ws" + strings.TrimPrefix(self, "http") + "/browser/capture"
	urlJSON, _ := json.Marshal(wsURL)
	secretJSON, _ := json.Marshal(c.secret)
	var lastErr error
	for i := 0; ; i++ { // until its script has run
		var r struct {
			Result struct {
				Value string `json:"value"`
			} `json:"result"`
			Exception *struct {
				Text string `json:"text"`
			} `json:"exceptionDetails"`
		}
		err := p.conn.call(ctx, a.SessionID, "Runtime.evaluate", map[string]any{
			"expression":   fmt.Sprintf("typeof dunCapture === 'undefined' ? 'not yet' : dunCapture.connect(%s, %s)", urlJSON, secretJSON),
			"awaitPromise": true, "returnByValue": true}, &r)
		switch {
		case err != nil:
			lastErr = err
		case r.Exception != nil:
			return fail(errors.New(r.Exception.Text))
		case r.Result.Value == "connected":
			lastErr = nil
		default:
			lastErr = errors.New("its script did not load")
		}
		if lastErr == nil {
			break
		}
		if i >= 50 {
			return fail(lastErr)
		}
		select {
		case <-ctx.Done():
			return fail(ctx.Err())
		case <-time.After(100 * time.Millisecond):
		}
	}
	_ = p.conn.call(ctx, "", "Target.detachFromTarget", map[string]any{"sessionId": a.SessionID}, nil)
	select {
	case <-c.ready:
	case <-ctx.Done():
		return fail(errors.New("it did not connect to the gateway"))
	}
	p.cap = c
	return c, nil
}

// serveCapture is /browser/capture: the capture page's WebSocket. Its
// first message is its secret; then chunks (binary) and its notes (text)
// come, and the gateway's orders go.
func (s *Server) serveCapture(w http.ResponseWriter, r *http.Request) {
	if o := r.Header.Get("Origin"); o != "chrome-extension://"+captureExtID {
		http.Error(w, "origin not allowed", http.StatusForbidden)
		return
	}
	if !websocket.IsWebSocketUpgrade(r) {
		http.Error(w, "a WebSocket", http.StatusBadRequest)
		return
	}
	up := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }} // checked above
	ws, err := up.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer ws.Close()
	ws.SetReadLimit(32 << 20)
	_ = ws.SetReadDeadline(time.Now().Add(10 * time.Second))
	typ, b, err := ws.ReadMessage()
	if err != nil || typ != websocket.TextMessage {
		return
	}
	h := s.browsers
	h.mu.Lock()
	var c *capturer
	for k, x := range h.caps {
		if len(k) == len(b) && k == string(b) {
			c = x
		}
	}
	h.mu.Unlock()
	if c == nil {
		return
	}
	c.mu.Lock()
	if c.ws != nil || c.dead {
		c.mu.Unlock()
		return
	}
	c.ws = ws
	c.mu.Unlock()
	close(c.ready)
	_ = ws.SetReadDeadline(time.Time{})
	defer func() {
		c.mu.Lock()
		c.dead = true
		ws := make([]*bwin, 0, len(c.streams))
		for _, w := range c.streams {
			ws = append(ws, w)
		}
		c.mu.Unlock()
		for _, w := range ws {
			w.mu.Lock()
			on := w.vid.on
			w.vid.stream = 0
			w.mu.Unlock()
			if on {
				w.videoFailed(errors.New("the capture page went away"))
			}
		}
	}()
	for {
		typ, b, err := ws.ReadMessage()
		if err != nil {
			return
		}
		if typ == websocket.BinaryMessage {
			if len(b) < 2 {
				continue
			}
			if w := c.window(binary.BigEndian.Uint16(b)); w != nil {
				w.videoChunk(b[2:])
			}
			continue
		}
		var m struct {
			T       string `json:"t"`
			Stream  uint16 `json:"stream"`
			Codec   string `json:"codec"`
			Width   int    `json:"width"`
			Height  int    `json:"height"`
			Message string `json:"message"`
			Quant   bool   `json:"quantizer"`
		}
		if json.Unmarshal(b, &m) != nil {
			continue
		}
		w := c.window(m.Stream)
		if w == nil {
			continue
		}
		switch m.T {
		case "config":
			s.Logf("dun-acp: browser window %s: video %s %dx%d (per-frame quantizer: %v)", w.ID, m.Codec, m.Width, m.Height, m.Quant)
			w.videoConfig(m.Codec, m.Width, m.Height)
		case "error":
			c.remove(m.Stream)
			w.mu.Lock()
			w.vid.stream = 0
			w.mu.Unlock()
			w.videoFailed(errors.New(m.Message))
		}
	}
}
