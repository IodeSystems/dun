package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/mcpserver"
	"github.com/iodesystems/dun/proto"

	"github.com/iodesystems/dun/internal/testwait"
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
	if hr, ok := r.(interface{ setHarness(*harness.Harness) }); ok {
		hr.setHarness(h)
	}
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
	case <-testwait.After(t):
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

// failingRunner fails every request with err.
type failingRunner struct{ err error }

func (r failingRunner) ChatStream(context.Context, []llm.Message, []llm.ToolDef, *llm.ChatOpts) (<-chan llm.StreamChunk, error) {
	return nil, r.err
}

// --non-interactive: a run whose last turn ended on the model endpoint
// failing (the retries spent) exits exitEndpoint, not 1, so a benchmark
// harness tells "no model answered" from the model's own failure
// (i_1m92c4scr4r71hk0ags6cg, i_1m8cj3vaq7r446xt3ns8ax, 2026-12-07).
func TestEngineExitOnEndpointFailure(t *testing.T) {
	t.Setenv("DUN_TURN_RETRY_BUDGET", "0") // the client's give-up is the turn's
	for name, err := range map[string]error{
		"503":     errors.New("llm: retry budget 5m0s exhausted after 5m0s (last status 503)"),
		"refused": errors.New(`llm: retry budget 5m0s exhausted after 4m56s of transport failures (last: Post "http://192.0.2.1/v1/chat/completions": dial tcp 192.0.2.1:80: connect: connection refused)`),
		"timeout": errors.New(`llm: do: Post "http://192.0.2.1:5820/v1/chat/completions": dial tcp 192.0.2.1:5820: i/o timeout`),
		"401":     errors.New(`llm: status 401: {"error":{"message":"unknown key","code":"invalid_api_key"}}`),
		"403":     errors.New(`llm: status 403: {"error":{"message":"this key may not use the model","type":"permission_error"}}`),
		"404":     errors.New(`llm: status 404: {"error":{"message":"model not found"}}`),
	} {
		t.Run(name, func(t *testing.T) {
			code, types := runOneShot(t, failingRunner{err}, true)
			if code != exitEndpoint || !hasType(types, "error") {
				t.Errorf("exit %d, events %v; want %d with an error event", code, types, exitEndpoint)
			}
		})
	}
	// A 400 is about the request dun built, not the endpoint: still 1.
	if code, _ := runOneShot(t, failingRunner{errors.New(`llm: status 400: {"error":{"message":"bad tool schema; 404 tokens"}}`)}, true); code != 1 {
		t.Errorf("400: exit %d, want 1", code)
	}
	down := failingRunner{errors.New("llm: retry budget 5m0s exhausted after 5m0s (last status 503)")}
	if code, _ := runOneShot(t, down, false); code != 0 {
		t.Errorf("interactive, endpoint down: exit %d, want 0", code)
	}
}

// hangingRunner answers no request: each waits until its context ends.
type hangingRunner struct{}

func (hangingRunner) ChatStream(ctx context.Context, _ []llm.Message, _ []llm.ToolDef, _ *llm.ChatOpts) (<-chan llm.StreamChunk, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

// --non-interactive: a run whose last turn its own --timeout cut (the budget
// and its grace spent) exits 0: running out of time is the model's outcome,
// not dun failing (Carl 2026-12-07). The error event still says why.
func TestEngineExitOnBudgetCut(t *testing.T) {
	shortBudget(t, 50*time.Millisecond)
	code, types := runOneShot(t, hangingRunner{}, true)
	if code != 0 || !hasType(types, "error") {
		t.Errorf("exit %d, events %v; want 0 with an error event naming the cut", code, types)
	}
}

// downThenUpRunner fails its first request as an endpoint whose retries are
// spent, queueing a background job's report as it does; later requests
// answer "ok".
type downThenUpRunner struct {
	h     atomic.Pointer[harness.Harness]
	calls atomic.Int32
}

func (r *downThenUpRunner) setHarness(h *harness.Harness) { r.h.Store(h) }

func (r *downThenUpRunner) ChatStream(ctx context.Context, m []llm.Message, td []llm.ToolDef, o *llm.ChatOpts) (<-chan llm.StreamChunk, error) {
	if r.calls.Add(1) == 1 {
		r.h.Load().Notify("[job 1] done")
		return nil, errors.New("llm: retry budget 5m0s exhausted after 5m0s of 429 backpressure")
	}
	return okRunner{}.ChatStream(ctx, m, td, o)
}

// A run whose turn failed on the endpoint while background work was still
// due ends there, exiting 3: the drain after input closed must not run more
// turns, each of which clears the failure as it begins (2026-12-08,
// write-compressor: the last call spent its 429 retries, five empty drain
// turns followed, and dun exited 0).
func TestEngineExitFailedTurnEndsDrain(t *testing.T) {
	t.Setenv("DUN_TURN_RETRY_BUDGET", "0")
	r := &downThenUpRunner{}
	code, types := runOneShot(t, r, true)
	if code != exitEndpoint {
		t.Errorf("exit %d, events %v; want %d", code, types, exitEndpoint)
	}
	if n := r.calls.Load(); n != 1 {
		t.Errorf("%d model requests; want 1: the drain ran a turn after the failed one", n)
	}
}
