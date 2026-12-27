package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/mcpserver"
	"github.com/iodesystems/dun/proto"

	"github.com/iodesystems/dun/internal/testwait"
)

// failContinueRunner: call 1 hangs until interrupted; call 2 (the continue
// turn that delivers the message queued during call 1) waits for release,
// then fails; every later call answers "ok" and records its messages.
type failContinueRunner struct {
	mu      sync.Mutex
	n       int
	last    []llm.Message
	second  chan struct{} // closed when call 2 starts
	release chan struct{} // closed by the test: call 2 fails
}

func (r *failContinueRunner) ChatStream(ctx context.Context, msgs []llm.Message, _ []llm.ToolDef, _ *llm.ChatOpts) (<-chan llm.StreamChunk, error) {
	r.mu.Lock()
	r.n++
	n := r.n
	r.last = msgs
	r.mu.Unlock()
	if n == 2 {
		close(r.second)
		<-r.release
		return nil, errors.New("400 bad request: the provider refused it")
	}
	out := make(chan llm.StreamChunk)
	go func() {
		defer close(out)
		if n > 2 {
			out <- llm.StreamChunk{Content: "ok"}
			out <- llm.StreamChunk{Done: true, Usage: &llm.Usage{}}
			return
		}
		out <- llm.StreamChunk{Content: "Starting with"}
		<-ctx.Done()
		select {
		case out <- llm.StreamChunk{Error: ctx.Err().Error()}:
		case <-time.After(time.Second): // testlint:timer the fake stream stops offering its error; not a deadline
		}
	}()
	return out, nil
}

// A message queued while a continue turn runs is delivered when that turn
// fails: it is news, which re-arms the loop's retry (engine.go,
// autoContinue). It was stranded until yet another message arrived.
func TestFailedContinueDeliversQueued(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("DUN_HOME", filepath.Join(home, ".dun"))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	r := &failContinueRunner{second: make(chan struct{}), release: make(chan struct{})}
	evR, evW := io.Pipe()
	em := &emitter{w: evW}
	h, err := harness.Start(ctx, harness.Config{
		Workspace: home, Servers: []mcpserver.Server{}, Client: r,
		SessionFile: filepath.Join(home, "s.jsonl"),
		OnToken:     func(s string) { em.emit(&proto.Token{Text: s}) },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	inR, inW := io.Pipe()
	in := newInputStreamFrom(inR)
	go runProgrammatic(ctx, h, em, in, nil, "", closeCtx{})

	events := make(chan map[string]any, 256)
	go func() {
		sc := bufio.NewScanner(evR)
		sc.Buffer(nil, 1<<20)
		for sc.Scan() {
			var ev map[string]any
			if json.Unmarshal(sc.Bytes(), &ev) == nil {
				events <- ev
			}
		}
	}()
	waitFor := func(match func(map[string]any) bool, what string) {
		t.Helper()
		deadline := testwait.After(t)
		for {
			select {
			case ev := <-events:
				if match(ev) {
					return
				}
			case <-deadline:
				t.Fatalf("timed out waiting for %s", what)
			}
		}
	}
	send := func(payload any) {
		t.Helper()
		b, err := json.Marshal(proto.NewCommand("", payload))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := inW.Write(append(b, '\n')); err != nil {
			t.Fatal(err)
		}
	}
	isType := func(typ string) func(map[string]any) bool {
		return func(ev map[string]any) bool { return ev["type"] == typ }
	}

	waitFor(isType("ready"), "ready")
	send(&proto.User{Content: "do the thing"})
	waitFor(isType("token"), "the partial reply")
	send(&proto.User{Content: "first queued"})
	waitFor(isType("queued"), "the first queued message")
	send(&proto.Interrupt{})
	waitFor(func(ev map[string]any) bool { return ev["type"] == "done" && ev["reason"] == "interrupted" }, "done{interrupted}")
	select {
	case <-r.second:
	case <-testwait.After(t):
		t.Fatal("the continue turn never started")
	}
	send(&proto.User{Content: "queued behind the failing turn"})
	waitFor(isType("queued"), "the message queued during the continue turn")
	close(r.release)
	waitFor(isType("error"), "the continue turn's error")
	waitFor(func(ev map[string]any) bool { return ev["type"] == "turn" && ev["kind"] == "continue" }, "the turn that delivers the queued message")
	waitFor(func(ev map[string]any) bool { return ev["type"] == "done" && ev["reason"] == nil }, "its done")

	r.mu.Lock()
	var b strings.Builder
	for _, m := range r.last {
		b.WriteString(m.Role + ": " + m.Content + "\n")
	}
	r.mu.Unlock()
	if !strings.Contains(b.String(), "queued behind the failing turn") {
		t.Fatalf("the last request lacks the queued message:\n%s", b.String())
	}
}
