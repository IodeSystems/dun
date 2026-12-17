package acpgw

// The screencast: a window's page as JPEG frames (CDP's Page.startScreencast)
// for the desks that watch it without video (browservideo.go). Frames go
// to a desk as binary WebSocket messages (a small header and the JPEG's
// bytes, browserhttp.go), at the pace of the slowest desk. Their quality
// adapts: frames in motion are middling (lower while a desk falls behind),
// and once the page has been still for a moment a sharp frame replaces
// the last one. The size is the page's in device pixels, the tile's.

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"reflect"
	"time"
)

var castQuality = 60 // frames in motion (a var: the measurements set it)

const (
	castLowQuality = 35 // in motion while a desk falls behind
	sharpQuality   = 85 // the frame once the page is still
	lagDrops       = 3  // frames a desk missed within lagWindow: it falls behind
	lagWindow      = time.Second
)

// sharpAfter is how long the page must be still before its sharp frame.
var sharpAfter = 300 * time.Millisecond

// castState is a window's screencast quality.
type castState struct {
	q       int         // the quality it runs at now
	drops   []time.Time // frames replaced before the slowest desk sent them
	timer   *time.Timer // the sharp frame's
	gen     int64       // frames so far, to tell the timer whether the page moved
	echo    int         // screencast frames still to swallow: a screenshot makes the page paint once more
	echoBy  time.Time   // until when
	restore bool        // back to castQuality at the next motion
}

// castFrame is a screencast frame from the browser.
func (w *bwin) castFrame(params json.RawMessage) {
	var p struct {
		Data      string          `json:"data"`
		Metadata  json.RawMessage `json:"metadata"`
		SessionID int64           `json:"sessionId"`
	}
	_ = json.Unmarshal(params, &p)
	jpg, err := base64.StdEncoding.DecodeString(p.Data)
	if err != nil {
		return
	}
	now := time.Now()
	w.mu.Lock()
	// Taking the sharp frame paints the page once more, which the
	// screencast sends: that frame is the sharp one's echo, at a lower
	// quality, and not motion. Kept from the desks (they get the sharp
	// one), and from the timer, which would take another sharp frame.
	if w.cast.echo > 0 && now.Before(w.cast.echoBy) {
		w.cast.echo--
		w.ackIDs = append(w.ackIDs, p.SessionID)
		w.mu.Unlock()
		w.ackFrame()
		return
	}
	w.cast.echo = 0
	// The identity gate: a picture identical to the last accepted one —
	// every byte of its JPEG and every field of its metadata — is
	// dropped, so a still page costs the desks nothing and the picture
	// they hold stays the one they have. The drop is acked at once, so
	// the browser's pipe never waits on a desk with nothing to receive
	// (the slowest-desk rule stays for the frames actually sent). It
	// does not move frameSeq, which the desks' cursors and the lag
	// check read, and w.frame keeps the last accepted picture, so a
	// desk joining late still gets a real one. Exact identity, no pixel
	// tolerance and no coalescing timer: either could hide or hold
	// back a real change.
	if w.frame != nil && bytes.Equal(jpg, w.frame) && sameMeta(p.Metadata, w.meta) {
		w.stats.CastFrames++
		w.stats.CastDupes++
		w.ackIDs = append(w.ackIDs, p.SessionID)
		w.mu.Unlock()
		w.ackFrame()
		return
	}
	lag := false
	for v := range w.viewers {
		if !v.video && w.frame != nil && v.sentFrame < w.frameSeq {
			lag = true
		}
	}
	w.frame, w.meta = jpg, p.Metadata
	w.frameSeq++
	w.ackIDs = append(w.ackIDs, p.SessionID)
	w.stats.CastFrames++
	w.cast.gen++
	gen := w.cast.gen
	restart := false
	if lag {
		restart = w.lagLocked(now)
	} else if w.cast.restore {
		w.cast.restore = false
		if w.cast.q != castQuality {
			w.cast.q, restart = castQuality, true
		}
	}
	none := true
	vs := make([]*bviewer, 0, len(w.viewers))
	for v := range w.viewers {
		if !v.video {
			none = false
			vs = append(vs, v)
		}
	}
	if w.cast.timer != nil {
		w.cast.timer.Stop()
	}
	if !none {
		w.cast.timer = time.AfterFunc(sharpAfter, func() { w.sharpen(gen) })
	}
	w.mu.Unlock()
	if none {
		w.ackFrame()
	}
	for _, v := range vs {
		v.poke()
	}
	if restart {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = w.startCast(ctx)
		}()
	}
}

// sameMeta reports whether two screencast frames' CDP metadata are
// identical field for field; metadata that will not parse compares as
// its bytes.
func sameMeta(a, b json.RawMessage) bool {
	var ma, mb map[string]any
	if json.Unmarshal(a, &ma) != nil || json.Unmarshal(b, &mb) != nil {
		return bytes.Equal(a, b)
	}
	return reflect.DeepEqual(ma, mb)
}

// lagLocked counts a frame a desk missed, or was slow to take; past
// lagDrops within lagWindow the screencast goes on at castLowQuality, and
// reports that it must restart. w.mu held.
func (w *bwin) lagLocked(now time.Time) bool {
	w.stats.CastDrops++
	w.cast.drops = append(w.cast.drops, now)
	for len(w.cast.drops) > 0 && now.Sub(w.cast.drops[0]) > lagWindow {
		w.cast.drops = w.cast.drops[1:]
	}
	if len(w.cast.drops) >= lagDrops && w.cast.q != castLowQuality {
		w.cast.q = castLowQuality
		return true
	}
	return false
}

// lagged is a desk slow to take a frame.
func (w *bwin) lagged() {
	w.mu.Lock()
	restart := w.casting && w.lagLocked(time.Now())
	w.mu.Unlock()
	if restart {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = w.startCast(ctx)
	}
}

// sharpen replaces the last frame with a sharp one, if the page has not
// moved since frame gen.
func (w *bwin) sharpen(gen int64) {
	w.mu.Lock()
	ok := w.cast.gen == gen && w.casting && w.gone == ""
	if ok {
		w.cast.echo, w.cast.echoBy = 1, time.Now().Add(time.Second)
	}
	w.mu.Unlock()
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var r struct {
		Data string `json:"data"`
	}
	if err := w.call(ctx, "Page.captureScreenshot", map[string]any{"format": "jpeg", "quality": sharpQuality, "optimizeForSpeed": true}, &r); err != nil {
		return
	}
	jpg, err := base64.StdEncoding.DecodeString(r.Data)
	if err != nil {
		return
	}
	w.mu.Lock()
	if w.cast.gen != gen || !w.casting {
		w.mu.Unlock()
		return
	}
	w.cast.restore = true
	w.frame = jpg
	w.frameSeq++
	w.stats.SharpFrames++
	vs := make([]*bviewer, 0, len(w.viewers))
	for v := range w.viewers {
		if !v.video {
			vs = append(vs, v)
		}
	}
	w.mu.Unlock()
	for _, v := range vs {
		v.poke()
	}
}

// startCast (re)starts the screencast at the page's size.
func (w *bwin) startCast(ctx context.Context) error {
	w.mu.Lock()
	mw, mh := int(float64(w.vw)*w.dpr), int(float64(w.vh)*w.dpr)
	was := w.casting
	w.casting = true
	if w.cast.q == 0 {
		w.cast.q = castQuality
	}
	q := w.cast.q
	w.mu.Unlock()
	if was {
		_ = w.call(ctx, "Page.stopScreencast", nil, nil) // a running one is not restarted
	}
	return w.call(ctx, "Page.startScreencast", map[string]any{"format": "jpeg", "quality": q, "maxWidth": mw, "maxHeight": mh, "everyNthFrame": 1}, nil)
}

func (w *bwin) stopCast() {
	w.mu.Lock()
	w.casting = false
	if w.cast.timer != nil {
		w.cast.timer.Stop()
	}
	w.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = w.call(ctx, "Page.stopScreencast", nil, nil)
}

// ackFrame acks the frame waiting for it, so the browser sends the next:
// the screencast goes at the pace of the slowest desk watching.
func (w *bwin) ackFrame() {
	w.mu.Lock()
	ids := w.ackIDs
	w.ackIDs = nil
	w.mu.Unlock()
	if len(ids) == 0 {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		for _, id := range ids {
			_ = w.call(ctx, "Page.screencastFrameAck", map[string]any{"sessionId": id}, nil)
		}
	}()
}

// frameSent notes that v has sent frame seq; once every desk on the
// screencast has, the browser gets its ack.
func (w *bwin) frameSent(v *bviewer, seq int64) {
	w.mu.Lock()
	if v != nil {
		v.sentFrame = seq
	}
	all := true
	for x := range w.viewers {
		if !x.video && x.sentFrame < w.frameSeq {
			all = false
		}
	}
	w.mu.Unlock()
	if all {
		w.ackFrame()
	}
}

// refreshScale reads the page's zoom, which a desk showing video needs to
// map its points (the screencast's frames carry it).
func (w *bwin) refreshScale() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var m struct {
		CSSVisualViewport struct {
			Scale float64 `json:"scale"`
		} `json:"cssVisualViewport"`
	}
	if w.call(ctx, "Page.getLayoutMetrics", nil, &m) != nil || m.CSSVisualViewport.Scale <= 0 {
		return
	}
	w.mu.Lock()
	same := w.pageScale == m.CSSVisualViewport.Scale
	w.pageScale = m.CSSVisualViewport.Scale
	w.mu.Unlock()
	if !same {
		w.changed()
	}
}

// winStats counts what a window sent its desks, for measuring the
// transports (GET /browser/windows/<id>/stats).
type winStats struct {
	CastFrames  int64 `json:"castFrames"`  // screencast frames from the browser, the sharp frame's echo apart
	CastDupes   int64 `json:"castDupes"`   // identical to the last accepted picture: dropped, acked at once
	CastDrops   int64 `json:"castDrops"`   // frames replaced before the slowest desk sent them
	SharpFrames int64 `json:"sharpFrames"` // sharp frames once the page was still
	CastSent    int64 `json:"castSent"`    // frames sent to desks
	CastBytes   int64 `json:"castBytes"`   // their bytes as sent
	VideoChunks int64 `json:"videoChunks"` // encoded video chunks from the capture
	VideoKeys   int64 `json:"videoKeys"`   // of which keyframes
	VideoSent   int64 `json:"videoSent"`   // chunks sent to desks
	VideoBytes  int64 `json:"videoBytes"`  // their bytes
	VideoDrops  int64 `json:"videoDrops"`  // chunks dropped for a desk that fell behind
	KeyAsks     int64 `json:"keyAsks"`     // keyframes asked for
}
