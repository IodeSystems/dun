package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"syscall"
	"testing"

	"github.com/iodesystems/std/testwait"
)

// A load between a turn's echo and its message's write (the engine held
// after CompleteAsk) shows the message once: the record received it first,
// and the history shows a received message as the person's message
// (docs/dun-acp.md "The incremental load", the person's message is
// received first). The load is the full path (the session is in a turn). The message shows once again after the entry
// lands and the turn ends, and once on a reload after that, by record seq.
func TestEchoGap_LoadBeforeTheEntry(t *testing.T) {
	if testing.Short() {
		t.Skip("runs dund, a bridge and gateways")
	}
	t.Parallel()
	llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	t.Cleanup(llm.Close)
	exe := testDun(t)
	home, err := os.MkdirTemp("", "dx") // short: socket paths
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	gate := newClockGate(t) // a FIFO
	d := startCrossDundEnv(t, home, exe, llm.URL, []string{echoGateEnv + "=" + gate}, "--dun", exe)
	t.Cleanup(func() { // before dund's stop (cleanups run last first): a held turn goes on, so the stop is quick
		if f, err := os.OpenFile(gate, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
			f.Close()
		}
	})
	g := startGateway(t, d, exe, t.TempDir())
	cwd := t.TempDir()
	sid := g.newSession(cwd)
	const msg = `"text":"look at the gap please"`
	g.k.request("session/prompt", map[string]any{"sessionId": sid, "prompt": []any{map[string]any{"type": "text", "text": "look at the gap please"}}})
	testwait.Until(t, "the turn held after its CompleteAsk", 0, func() bool {
		_, err := os.Stat(gate + ".at")
		return err == nil
	})
	g.close()
	g = startGateway(t, d, exe, g.home)
	g.load(sid, cwd)
	var joined string
	if !testwait.Eventually(t, func() bool {
		joined = strings.Join(g.logLines(sid, false), "\n")
		return strings.Contains(joined, msg)
	}) {
		t.Fatalf("the message is not in the log loaded in the gap:\n%s", joined)
	}
	if n := strings.Count(joined, msg); n != 1 || strings.Contains(joined, "dun/afterSeq") {
		t.Fatalf("loaded in the gap: the message %d times (want 1, the full path):\n%s", n, joined)
	}
	openClockGate(t, gate) // the entry is written, the turn runs
	if !testwait.Eventually(t, func() bool {
		joined = strings.Join(g.logLines(sid, false), "\n")
		return strings.Contains(joined, `"text":"ok"`) && strings.Contains(joined, "dun/recordSeq")
	}) {
		t.Fatalf("the turn never ended in the log:\n%s", joined)
	}
	if n := strings.Count(joined, msg); n != 1 {
		t.Fatalf("after the entry landed: the message %d times:\n%s", n, joined)
	}
	g.close()
	g = startGateway(t, d, exe, g.home)
	g.load(sid, cwd)
	joined = strings.Join(g.logLines(sid, false), "\n")
	if n, r := strings.Count(joined, msg), strings.Count(joined, `"text":"ok"`); n != 1 || r != 1 {
		t.Fatalf("reloaded after the turn: the message %d times, the reply %d (want 1, 1):\n%s", n, r, joined)
	}
}
