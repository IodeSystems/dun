package harness

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/dun/internal/mcpserver"
	"github.com/iodesystems/std/testwait"
)

// Start does not wait for the context window: it returns while the
// endpoint's /props is held, no window is in force meanwhile, and the first
// request goes out once the startup ask has answered, with its window in
// force. Before 2026-12-27 Start waited on the ask (4.8 s on one start).
func TestStart_WindowOffTheStartPath(t *testing.T) {
	parallel(t)
	testHome(t)
	ws := t.TempDir()
	hold := make(chan struct{})
	var once sync.Once
	let := func() { once.Do(func() { close(hold) }) }
	asked := make(chan struct{}, 8)
	var hp atomic.Pointer[Harness]
	atChat := make(chan int, 8) // the window in force at each chat request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/props":
			select {
			case asked <- struct{}{}:
			default:
			}
			select {
			case <-hold:
			case <-r.Context().Done():
				return
			}
			io.WriteString(w, `{"n_ctx":65536,"chat_template":"x"}`)
		case strings.HasSuffix(r.URL.Path, "/chat/completions"):
			atChat <- hp.Load().windowTokens()
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	defer let() // before Close, which waits for the held request
	e := Endpoint{URL: srv.URL + "/v1", Model: "m"}
	h, err := Start(context.Background(), Config{
		Workspace: ws, Client: llm.NewClient(e.URL, "", e.Model), Endpoint: e,
		SessionFile: testSessionFile(t, ws), Servers: []mcpserver.Server{},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	hp.Store(h)
	// Start returned with /props held: it did not wait for the window.
	testwait.Recv(t, "the startup ask", 0, asked)
	if n, src := h.WindowStatus(); n != 0 || src != "" {
		t.Fatalf("a window in force while the ask is out: %d %q", n, src)
	}
	done := make(chan error, 1)
	go func() {
		_, err := h.Ask(context.Background(), "hi")
		done <- err
	}()
	let()
	if n := testwait.Recv(t, "the first request", 0, atChat); n != 65536 {
		t.Fatalf("the first request went out with window %d, want 65536", n)
	}
	if err := testwait.Recv(t, "the turn's end", 0, done); err != nil {
		t.Fatal(err)
	}
	if n, src := h.WindowStatus(); n != 65536 || src != "the server's /props" {
		t.Fatalf("after the answer: %d %q", n, src)
	}
}
