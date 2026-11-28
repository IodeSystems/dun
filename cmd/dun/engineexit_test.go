package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/mcpserver"
	"github.com/iodesystems/dun/proto"
)

// refusingRunner fails every request as a provider's 400 does.
type refusingRunner struct{}

func (refusingRunner) ChatStream(context.Context, []llm.Message, []llm.ToolDef, *llm.ChatOpts) (<-chan llm.StreamChunk, error) {
	return nil, errors.New(`llm: status 400: {"error":{"code":400,"message":"bad request"}}`)
}

// okRunner answers every request "ok".
type okRunner struct{}

func (okRunner) ChatStream(context.Context, []llm.Message, []llm.ToolDef, *llm.ChatOpts) (<-chan llm.StreamChunk, error) {
	out := make(chan llm.StreamChunk, 2)
	out <- llm.StreamChunk{Content: "ok"}
	out <- llm.StreamChunk{Done: true, Usage: &llm.Usage{}}
	close(out)
	return out, nil
}

// runOneShot runs one message through runProgrammatic, input then closed,
// and returns the engine's exit status and the event types it emitted.
func runOneShot(t *testing.T, r interface {
	ChatStream(context.Context, []llm.Message, []llm.ToolDef, *llm.ChatOpts) (<-chan llm.StreamChunk, error)
}, nonInteractive bool) (int32, []string) {
	t.Helper()
	engineExit.Store(0)
	t.Cleanup(func() { engineExit.Store(0) })
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("DUN_HOME", filepath.Join(home, ".dun"))
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	evR, evW := io.Pipe()
	em := &emitter{w: evW}
	em.turn = newTurnTracker(em, func() *harness.Harness { return nil })
	h, err := harness.Start(ctx, harness.Config{Workspace: home, Servers: []mcpserver.Server{}, Client: r,
		SessionFile: filepath.Join(home, "s.jsonl"), NonInteractive: nonInteractive})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Close)
	em.turn.h = func() *harness.Harness { return h }
	var types []string
	read := make(chan struct{})
	go func() {
		defer close(read)
		sc := bufio.NewScanner(evR)
		sc.Buffer(nil, 1<<20)
		for sc.Scan() {
			var ev map[string]any
			if json.Unmarshal(sc.Bytes(), &ev) == nil {
				types = append(types, ev["type"].(string))
			}
		}
	}()
	inR, inW := io.Pipe()
	done := make(chan struct{})
	go func() {
		runProgrammatic(ctx, h, em, newInputStreamFrom(inR), nil, "", closeCtx{})
		close(done)
	}()
	b, _ := json.Marshal(proto.NewCommand("", &proto.User{Content: "do it"}))
	inW.Write(append(b, '\n'))
	inW.Close()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the engine did not end after its input closed")
	}
	evW.Close()
	<-read
	return engineExit.Load(), types
}

func hasType(types []string, want string) bool {
	for _, t := range types {
		if t == want {
			return true
		}
	}
	return false
}

// --non-interactive: a run whose last turn failed on a request exits 1,
// after its error event; one that succeeded exits 0; an interactive engine
// keeps exiting 0 (its client read the error event).
func TestEngineExitOnFailedLastTurn(t *testing.T) {
	code, types := runOneShot(t, refusingRunner{}, true)
	if code != 1 || !hasType(types, "error") || !hasType(types, "exit") {
		t.Errorf("non-interactive, failed: exit %d, events %v; want 1 with error and exit", code, types)
	}
	if code, types := runOneShot(t, okRunner{}, true); code != 0 || hasType(types, "error") {
		t.Errorf("non-interactive, ok: exit %d, events %v; want 0", code, types)
	}
	if code, types := runOneShot(t, refusingRunner{}, false); code != 0 || !hasType(types, "error") {
		t.Errorf("interactive, failed: exit %d, events %v; want 0 with an error event", code, types)
	}
}
