package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/enginecmd"
	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/mcpserver"

	"github.com/iodesystems/dun/internal/testwait"
)

// --rag=false (force off for this run) must be distinguishable from not passing
// --rag at all (use whatever /rag auto saved). A plain bool cannot say that.
func TestTristate_UnsetIsNotFalse(t *testing.T) {
	var rag, lsp tristate
	if got := autostartOverrides(rag, lsp); got != nil {
		t.Fatalf("nothing passed should override nothing, got %v", got)
	}
	if err := rag.Set("false"); err != nil {
		t.Fatal(err)
	}
	got := autostartOverrides(rag, lsp)
	if v, ok := got[mcpserver.ServerDocs]; !ok || v {
		t.Fatalf("--rag=false should force docs off, got %v", got)
	}
	if _, ok := got[mcpserver.ServerCode]; ok {
		t.Error("an unset --lsp must not be overridden")
	}
	if rag.String() != "false" {
		t.Errorf("String() must round-trip for procArgs: %q", rag.String())
	}
}

// The hint says what did not start, and why. An optional extra that is only
// off is not in it: the splash says that (TestSplash_FreshSessionOnly), with
// the command, from the server's Slash.
func TestServerHint_NamesWhatFailedNotWhatIsOff(t *testing.T) {
	hint := enginecmd.ServerHint([]harness.ServerState{
		{ID: "probe", Running: true},
		{ID: mcpserver.ServerDocs},
		{ID: mcpserver.ServerCode, Err: "mcp: initialize code: transport closed\nsome-lsp: bad flag"},
	})
	if strings.Contains(hint, "probe") {
		t.Error("a running server should not be in the hint")
	}
	if strings.Contains(hint, "raglit") || strings.Contains(hint, "off:") {
		t.Errorf("an extra that is off is the splash's to say: %q", hint)
	}
	if ps := enginecmd.ServersProto([]harness.ServerState{{ID: mcpserver.ServerDocs}}); ps[0].Slash != "rag" {
		t.Errorf("the server state lacks its command: %+v", ps[0])
	}
	if !strings.Contains(hint, "bad flag") {
		t.Errorf("a failed start must say why: %q", hint)
	}
	if strings.Contains(hint, "\ncode did not start") && strings.Count(hint, "\n") > 1 {
		t.Errorf("failure detail should be flattened to one line: %q", hint)
	}
}

// An autostarted docs server says at ready what it indexed and what it
// skipped — a skipped node_modules is otherwise invisible.
func TestServerHint_CarriesIngestSummary(t *testing.T) {
	sum := `docs: indexing 12 files · skipped node_modules/ (dependencies) — to include one: "rag": {"include": ["node_modules/"]} in dun.json`
	hint := enginecmd.ServerHint([]harness.ServerState{
		{ID: "probe", Running: true},
		{ID: mcpserver.ServerDocs, Running: true, Ingest: sum},
	})
	if hint != sum {
		t.Errorf("hint = %q, want the ingest summary", hint)
	}
}

// A turn timeout must not be a session timeout. The old behaviour applied
// --timeout to the whole run, so at the deadline every following turn failed
// instantly on the same dead context and the engine exited — while the UI was
// still advising "send a message to retry".
func TestBeginTurn_BoundsTheTurnNotTheSession(t *testing.T) {
	sessionCtx, cancel := context.WithCancel(context.Background())
	defer cancel()

	shortBudget(t, 20*time.Millisecond)

	tctx, end := beginTurn(sessionCtx)
	defer end()
	select {
	case <-tctx.Done():
	case <-testwait.After(t):
		t.Fatal("turn context never expired")
	}
	if sessionCtx.Err() != nil {
		t.Fatal("the turn's deadline killed the session context")
	}
	// The next turn gets a live context, which is the whole point.
	next, nend := beginTurn(sessionCtx)
	defer nend()
	if next.Err() != nil {
		t.Fatalf("the turn after a timeout started dead: %v", next.Err())
	}
}

// With no per-turn budget, a turn is bounded only by the session (ctrl-C) —
// and must not shadow the run clock an ask needs to pause.
func TestBeginTurn_NoTimeoutFollowsTheSession(t *testing.T) {
	turnTimeout = 0
	run := newTurnClock(context.Background(), 0, 0)
	curClock.Store(run)
	defer curClock.Store(nil)

	tctx, end := beginTurn(run.ctx)
	defer end()
	if curClock.Load() != run {
		t.Error("an unbudgeted turn must leave the run clock installed")
	}
	run.Stop()
	select {
	case <-tctx.Done():
	case <-testwait.After(t):
		t.Fatal("ctrl-C did not reach the turn")
	}
}

// Time a human spends answering ask_user is not dun working. Under a plain
// deadline it was, so a question left open long enough killed the turn that
// asked it.
func TestTurnClock_PausedTimeIsNotCharged(t *testing.T) {
	k := useFakeTime(t)
	shortBudget(t, 120*time.Millisecond)

	tctx, end := beginTurn(context.Background())
	defer end()

	// A "human" takes far longer than the whole budget to answer.
	if _, err := withoutClock(func() (string, error) {
		k.advance(300 * time.Millisecond)
		return "an answer", nil
	}); err != nil {
		t.Fatal(err)
	}
	if tctx.Err() != nil {
		t.Fatalf("thinking time was charged to the turn: %v", tctx.Err())
	}
	// The budget resumes where it left off, so the turn is still bounded.
	k.advance(120 * time.Millisecond)
	if tctx.Err() == nil {
		t.Fatal("budget never resumed — the turn is now unbounded")
	}
}

// "the turn failed" and "the session is over" are different facts; the engine
// reports which, because the UI cannot tell from the error text.
func TestEmitTurnError_FatalOnlyWhenTheSessionIsGone(t *testing.T) {
	live, cancel := context.WithCancel(context.Background())
	defer cancel()
	var buf bytes.Buffer
	em := &emitter{w: &buf}

	emitTurnError(live, nil, em, errors.New("context deadline exceeded"))
	if got := decodeEvent(t, buf.String()); got["fatal"] != false {
		t.Errorf("a turn timeout is not fatal to the session: %v", got)
	}

	buf.Reset()
	dead, dcancel := context.WithCancel(context.Background())
	dcancel()
	emitTurnError(dead, nil, em, errors.New("context canceled"))
	if got := decodeEvent(t, buf.String()); got["fatal"] != true {
		t.Errorf("a dead session must be reported as fatal: %v", got)
	}
}

func decodeEvent(t *testing.T, line string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(line)), &m); err != nil {
		t.Fatalf("bad event %q: %v", line, err)
	}
	return m
}

// Bare /mcp answers the question no per-server command answers without typing
// all of them: which of these is even up. So a STOPPED server must still get a
// line — an absent one reads as "not configured", which is a different fact.
func TestServerListing_ShowsEveryServerNotJustRunningOnes(t *testing.T) {
	out := serverListing([]harness.ServerState{
		{ID: "probe", Running: true, Tools: 4},
		{ID: mcpserver.ServerDocs, Auto: true, Global: "off", Project: "on", From: mcpserver.ScopeProject},
		{ID: mcpserver.ServerCode, Err: "mcp: initialize code: transport closed\nsome-lsp: bad flag"},
	})
	for _, id := range []string{"probe", mcpserver.ServerDocs, mcpserver.ServerCode} {
		if !strings.Contains(out, id) {
			t.Errorf("%s missing from the listing: %q", id, out)
		}
	}
	if !strings.Contains(out, "4 tools") {
		t.Errorf("a running server should report its tool count: %q", out)
	}
	if !strings.Contains(out, "on (project)") {
		t.Errorf("the state and the switch that decided it: %q", out)
	}
	if !strings.Contains(out, "bad flag") {
		t.Errorf("a server that failed to start must say why: %q", out)
	}
	if strings.Contains(out, "transport closed\nsome-lsp") {
		t.Errorf("failure detail should be flattened to one line: %q", out)
	}
}

// /mcp restart bounces what is RUNNING and leaves the rest alone. Both servers
// are opt-in by design (see harness.DefaultServers), so silently starting one that
// this session left off would cost a spawn and an index build nobody asked for.
func TestRunAllServersCmd_RestartsRunningOnesAndSkipsTheRest(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	h, err := harness.Start(ctx, harness.Config{
		Workspace: dir,
		Servers: []mcpserver.Server{
			probeServer(),
			{ID: mcpserver.ServerDocs, Command: "definitely-not-a-real-binary-xyz", Timeout: 5},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	if err := h.StartServer(ctx, "probe"); err != nil {
		t.Fatal(err)
	}
	before, _ := stateOf(h, "probe")
	if !before.Running || before.Tools == 0 {
		t.Fatalf("probe should be up with tools before the restart: %+v", before)
	}

	out := runServerCmd(ctx, h, enginecmd.AllServers, "restart")

	if !strings.Contains(out, "restarted") {
		t.Errorf("the running server should report a restart: %q", out)
	}
	if !strings.Contains(out, "skipped (not running)") || !strings.Contains(out, mcpserver.ServerDocs) {
		t.Errorf("the stopped server should be named as skipped, not silently ignored: %q", out)
	}
	// The point of a restart is a WORKING server on the other side, not just a
	// dead one: the tools have to come back.
	after, _ := stateOf(h, "probe")
	if !after.Running || after.Tools != before.Tools {
		t.Errorf("probe should be back with its tools: before=%+v after=%+v", before, after)
	}
}

// Naming a server is explicit intent, so a stopped one is STARTED rather than
// refused — and the message has to say which happened, because "restarted" and
// "started" mean different things about what you were just looking at.
func TestRunServerCmd_RestartNamedStartsAStoppedServer(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	h, err := harness.Start(ctx, harness.Config{
		Workspace: dir,
		Servers:   []mcpserver.Server{probeServer()},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	if st, _ := stateOf(h, "probe"); st.Running {
		t.Fatal("nothing autostarts, so probe should be down")
	}
	out := runServerCmd(ctx, h, "probe", "restart")
	if !strings.Contains(out, "started") || strings.Contains(out, "restarted") {
		t.Errorf("a stopped server that was NAMED should report a start, not a restart: %q", out)
	}
	if st, _ := stateOf(h, "probe"); !st.Running {
		t.Error("naming a stopped server should start it")
	}
}

// An unknown action must not silently do nothing — and now has to advertise
// restart alongside the rest.
func TestRunServerCmd_UnknownActionListsRestart(t *testing.T) {
	if out := runServerCmd(context.Background(), nil, "lsp", "bounce"); !strings.Contains(out, "restart") {
		t.Errorf("the usage line should offer restart: %q", out)
	}
}

// toolFromPath points dun at the PATH's copy of one of its own tools
// ($DUN_<TOOL>: dun does not look on PATH for them), or skips the test.
// probeServer is the fake stdio MCP server in this test binary
// (fakeStdioMCP), as a server spec.
func probeServer() mcpserver.Server {
	return mcpserver.Server{ID: "probe", Command: os.Args[0], Env: []string{fakeMCPEnv + "=1"}, Timeout: 30}
}

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Stdout = &bytes.Buffer{}
	cmd.Stderr = &bytes.Buffer{}
	if err := cmd.Run(); err != nil {
		t.Fatalf("git %v: %v", args, err)
	}
}

// Budget expiry and ctrl-C are the same two words at the error site, so the
// clock has to say which one happened. Reporting "context canceled" for an
// exhausted budget is what sent a debugging session looking for a crash.
func TestTurnErr_BudgetExpiryNamesItself(t *testing.T) {
	shortBudget(t, 20*time.Millisecond)

	tctx, end := beginTurn(context.Background())
	defer end()
	<-tctx.Done()

	// What the agent loop actually returns from a cancelled request: the bare
	// cancellation, wrapped the way an HTTP client wraps it.
	got := turnErr(tctx, fmt.Errorf("post %q: %w", "/v1/chat", context.Canceled))
	var budget harness.BudgetCut
	if !errors.As(got, &budget) {
		t.Fatalf("budget expiry did not name itself: %v", got)
	}
	if !strings.Contains(got.Error(), "--timeout") {
		t.Errorf("the message must point at the knob that caused it: %q", got)
	}
}

// Ctrl-C has no reason beyond itself; inventing one would be worse than the
// two words.
func TestTurnErr_CtrlCStaysCancelled(t *testing.T) {
	turnTimeout = time.Hour
	defer func() { turnTimeout = 0 }()

	sessionCtx, cancel := context.WithCancel(context.Background())
	tctx, end := beginTurn(sessionCtx)
	defer end()
	cancel()
	<-tctx.Done()

	got := turnErr(tctx, context.Canceled)
	if !errors.Is(got, context.Canceled) {
		t.Fatalf("ctrl-C should stay a plain cancellation, got %v", got)
	}
	var budget harness.BudgetCut
	if errors.As(got, &budget) {
		t.Error("ctrl-C was blamed on the turn budget")
	}
}

// A turn that failed for its own reasons keeps that reason, even when the
// clock ran out underneath it while the error was on its way up.
func TestTurnErr_RealFailureKeepsItsMessage(t *testing.T) {
	shortBudget(t, 20*time.Millisecond)

	tctx, end := beginTurn(context.Background())
	defer end()
	<-tctx.Done()

	got := turnErr(tctx, errors.New("upstream returned 500"))
	if got.Error() != "upstream returned 500" {
		t.Fatalf("a real failure was overwritten by the cancellation cause: %v", got)
	}
}

// A live turn's errors are never rewritten.
func TestTurnErr_LiveTurnIsUntouched(t *testing.T) {
	turnTimeout = time.Hour
	defer func() { turnTimeout = 0 }()

	tctx, end := beginTurn(context.Background())
	defer end()

	if got := turnErr(tctx, nil); got != nil {
		t.Errorf("nil error became %v", got)
	}
	boom := errors.New("boom")
	if got := turnErr(tctx, boom); !errors.Is(got, boom) {
		t.Errorf("a live turn's error was rewritten to %v", got)
	}
}

// A scripted server costs its prompt line, not its schemas: the row, the
// total and the heavy hint say so.
func TestServerListing_ScriptedCostIsItsLine(t *testing.T) {
	out := serverListing([]harness.ServerState{
		{ID: "gdrive", Running: true, Via: mcpserver.ViaDirect, Mode: mcpserver.Scripted, Tools: 15, Cost: 25, DirectCost: 6800},
		{ID: "dir", Running: true, Via: mcpserver.ViaDirect, Mode: mcpserver.Direct, Tools: 15, Cost: 6800, DirectCost: 6800},
	})
	for _, want := range []string{"15 tools · scripted: ~25 tokens per request (direct would add ~6.8k)",
		"15 tools · direct: ~6.8k tokens in every request", "added to every request: ~6.8k tokens, from 2 running servers",
		"dir: heavy: /mcp tools dir to hide some, or /mcp mode dir scripted"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "gdrive: heavy") {
		t.Errorf("a scripted server sends no schemas to hide:\n%s", out)
	}
}

// /mcp says what the tool definitions cost per request in total.
func TestServerListing_ShowsDefinitionCost(t *testing.T) {
	out := serverListing([]harness.ServerState{
		{ID: "a", Running: true, Via: mcpserver.ViaDirect, Tools: 10, Cost: 3000},
		{ID: "b", Running: true, Via: mcpserver.ViaDirect, Tools: 2, Cost: 1200},
		{ID: "d"},
	})
	for _, want := range []string{"~3.0k tokens", "~1.2k tokens", "added to every request: ~4.2k tokens, from 2 running servers"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}
