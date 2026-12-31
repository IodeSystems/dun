package acpgw

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"sort"
	"strings"
	"testing"
	"time"
)

// TestBrowserTransportMeasure measures the screencast and the video for an
// idle page and a scrolling one: bytes a second to a desk, messages a
// second, and the latency from a click that repaints the page to the
// first message after it (encoding and the socket; the desk's decoding is
// not in it). Not part of the suite: DUN_ACP_MEASURE=1 runs it, and its
// numbers are in docs/dun-acp.md "The transport".
func TestBrowserTransportMeasure(t *testing.T) {
	if os.Getenv("DUN_ACP_MEASURE") == "" {
		t.Skip("DUN_ACP_MEASURE=1 measures the transports")
	}
	browserAlone(t) // video and the screencast, measured: alone
	needChrome(t)
	_, hs := homeGateway(t, t.TempDir())
	page := scrollPage(t)
	postJSON(t, hs.URL+"/browser/browsers", `{"name":"m"}`)

	type result struct {
		name                 string
		idleBps, idleMps     float64
		scrollBps, scrollMps float64
		latency              time.Duration
	}
	var results []result
	run := func(name, spec string, video []string) {
		info := openWin(t, hs.URL, spec)
		v := dialRaw(t, hs.URL, info.ID, video...)
		v.send(map[string]any{"t": "resize", "w": 1280, "h": 800, "dpr": 1})
		v.send(map[string]any{"t": "nav", "url": page.URL})
		want := byte(1)
		if len(video) > 0 && video[0] != "json" && info.Video {
			want = 2
		}
		isFrame := func(m rawMsg) bool {
			return m.kind() == 1 || m.kind() == 2 || (m.text && strings.HasPrefix(string(m.b), `{"data"`)) || (m.text && strings.Contains(string(m.b), `"t":"frame"`))
		}
		v.until("the first frame", func(m rawMsg) bool { return m.kind() == want || (want == 1 && isFrame(m)) })
		drain := func(d time.Duration) (bytes, msgs int) {
			end := time.Now().Add(d)
			for left := time.Until(end); left > 0; left = time.Until(end) {
				m, ok := v.next(left)
				if !ok {
					break
				}
				if isFrame(m) {
					bytes += len(m.b)
					msgs++
				}
			}
			return
		}
		drain(2 * time.Second) // settle (the sharp frame)
		const span = 4 * time.Second
		ib, im := drain(span)
		// Scrolling: a wheel step every 16 ms, as a trackpad sends them.
		stop := make(chan struct{})
		go func() {
			tk := time.NewTicker(16 * time.Millisecond)
			defer tk.Stop()
			dy := 40.0
			for i := 0; ; i++ {
				select {
				case <-stop:
					return
				case <-tk.C:
				}
				if i%150 == 0 && i > 0 {
					dy = -dy
				}
				_ = v.ws.WriteJSON(map[string]any{"t": "wheel", "x": 640, "y": 400, "dx": 0, "dy": dy})
			}
		}()
		sb, sm := drain(span)
		close(stop)
		drain(2 * time.Second)
		// Latency: a click repaints the page; the first message after it.
		var lats []time.Duration
		for i := 0; i < 7; i++ {
			drain(800 * time.Millisecond)
			start := time.Now()
			_ = v.ws.WriteJSON(map[string]any{"t": "mouse", "type": "mousePressed", "x": 640, "y": 400, "button": "left", "buttons": 1, "clickCount": 1})
			_ = v.ws.WriteJSON(map[string]any{"t": "mouse", "type": "mouseReleased", "x": 640, "y": 400, "button": "left", "buttons": 0, "clickCount": 1})
			for {
				m, ok := v.next(0)
				if !ok {
					t.Fatalf("%s: nothing after a click", name)
				}
				if isFrame(m) {
					lats = append(lats, m.at.Sub(start))
					break
				}
			}
		}
		sort.Slice(lats, func(i, j int) bool { return lats[i] < lats[j] })
		results = append(results, result{name, float64(ib) / span.Seconds(), float64(im) / span.Seconds(), float64(sb) / span.Seconds(), float64(sm) / span.Seconds(), lats[len(lats)/2]})
		doJSON(t, http.MethodDelete, hs.URL+"/browser/windows/"+info.ID, "")
	}
	// Before: JSON frames (base64) at quality 70, no sharp frames.
	q, sa := castQuality, sharpAfter
	castQuality, sharpAfter = 70, time.Hour
	run("before: JSON q70, shell", `{}`, []string{"json"})
	castQuality, sharpAfter = q, sa
	run("screencast, shell (throwaway)", `{}`, nil)
	run("screencast, chrome (profile)", `{"browser":"m"}`, nil)
	for _, c := range []string{"avc1", "vp8", "vp09"} {
		run("video "+c+", chrome (profile)", `{"browser":"m"}`, []string{c})
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "\n%-34s %12s %8s %12s %8s %9s\n", "1280x800", "idle B/s", "msg/s", "scroll B/s", "msg/s", "latency")
	for _, r := range results {
		fmt.Fprintf(&sb, "%-34s %12.0f %8.1f %12.0f %8.1f %9s\n", r.name, r.idleBps, r.idleMps, r.scrollBps, r.scrollMps, r.latency.Round(time.Millisecond))
	}
	t.Log(sb.String())
}

// scrollPage is a long page of text and boxes; a click flips its
// background.
func scrollPage(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		var b strings.Builder
		b.WriteString(`<!doctype html><title>Scroll</title><body style="font:16px/1.5 sans-serif;margin:24px" onclick="document.body.style.background=document.body.style.background?'':'#fde'">`)
		for i := 0; i < 200; i++ {
			fmt.Fprintf(&b, `<h2>Section %d</h2><p>Lorem ipsum dolor sit amet, consectetur adipiscing elit, sed do eiusmod tempor incididunt ut labore et dolore magna aliqua. Ut enim ad minim veniam, quis nostrud exercitation ullamco laboris nisi ut aliquip ex ea commodo consequat. <b>Item %d</b> <span style="background:hsl(%d,70%%,80%%)">a coloured span</span></p>`, i, i, i*37%360)
		}
		w.Write([]byte(b.String()))
	}))
	t.Cleanup(srv.Close)
	return srv
}
