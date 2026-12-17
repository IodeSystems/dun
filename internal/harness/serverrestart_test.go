package harness

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/dun/internal/mcpserver"
	"github.com/iodesystems/dun/internal/testwait"
)

// exiterHarness is a session running the fake "exiter" as server ex.
func exiterHarness(t *testing.T, instance string) (*Harness, string) {
	t.Helper()
	testHome(t)
	cmd, logPath := fakeBin(t, "exiter", "exiter")
	ctx := context.Background()
	h, err := Start(ctx, Config{Workspace: t.TempDir(), Client: &scriptRunner{},
		Servers: []mcpserver.Server{{ID: "ex", Command: cmd, Autostart: true, Instance: instance}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Close)
	h.WaitServers(ctx)
	if !h.mgr.ServerStarted("ex") {
		t.Fatalf("ex did not start: %v", h.lastErr)
	}
	return h, logPath
}

// callAs is one model tool call through h's dispatcher wiring.
func callAs(t *testing.T, h *Harness, caller toolCaller, tool string) string {
	t.Helper()
	call := mcpDispatcher(caller, h.mcpTools(), nil, h.regain)
	var tc llm.ToolCall
	tc.Function.Name, tc.Function.Arguments = tool, `{}`
	out, err := call(context.Background(), tc)
	if err != nil {
		t.Fatal(err)
	}
	return out.Text
}

// A server that exits during a call is restarted, the call is not
// repeated, and the model is told why with the server's last stderr; the
// next call reaches the new process. Past the limit, dun stops restarting.
func TestRestart_ExitedServer(t *testing.T) {
	defer func(n int) { restartLimit = n }(restartLimit)
	restartLimit = 2
	h, logPath := exiterHarness(t, "")
	stats := t.TempDir()
	h.rounds.ledger = NewStatsLedger(stats)
	pid := callAs(t, h, h.mgr, "ex__pid")
	out := callAs(t, h, h.mgr, "ex__crash")
	for _, want := range []string{"ERROR: the ex server exited during this call. dun restarted it; the call was not run again.",
		"state from earlier calls is gone", "Retry, in smaller pieces", "panic: boom"} {
		if !strings.Contains(out, want) {
			t.Errorf("the restart error lacks %q:\n%s", want, out)
		}
	}
	if n := countStarts(logPath); n != 2 {
		t.Errorf("starts: %d, want 2", n)
	}
	if c := strings.Count(strings.Join(fakeLog(logPath), "\n"), "call crash"); c != 1 {
		t.Errorf("the crashing call ran %d times; it must not be repeated", c)
	}
	if again := callAs(t, h, h.mgr, "ex__pid"); again == pid || strings.HasPrefix(again, "ERROR") {
		t.Errorf("after the restart: %q (first process %s)", again, pid)
	}
	logged := false
	for _, l := range h.ServerLog("ex") {
		logged = logged || strings.Contains(l.Text, "exited during a call: restarting it")
	}
	if !logged {
		t.Error("the restart is not in the server log")
	}
	callAs(t, h, h.mgr, "ex__crash") // the second restart: the limit
	out = callAs(t, h, h.mgr, "ex__crash")
	if !strings.Contains(out, "exited 3 times in 10m0s, so dun no longer restarts it") || !strings.Contains(out, "Binary: ") ||
		!strings.Contains(out, "version 1") {
		t.Errorf("past the limit:\n%s", out)
	}
	if n := countStarts(logPath); n != 3 {
		t.Errorf("starts past the limit: %d, want 3", n)
	}
	if h.mgr.ServerStarted("ex") {
		t.Error("still running past the limit")
	}
	// Each restart, and the give-up, is a server_restart line.
	var outcomes []string
	for _, e := range ledgerEvents(t, stats) {
		if e.Kind == "server_restart" && e.Server == "ex" {
			outcomes = append(outcomes, e.Outcome)
		}
	}
	if strings.Join(outcomes, ",") != "restarted,restarted,gave_up" {
		t.Errorf("ledger outcomes %v", outcomes)
	}
}

// A restart issued while the server's start is in flight cancels that start
// and starts it again with the new settings: the old start is stopped by
// the restart (not left to its timeout), the server is up with the new
// settings, exactly one fresh process ran, and the cancelled start's late
// bookkeeping did not clear the new start's marker (which would start it a
// second time). The trigger is the real one: SetIndexExclude through the
// wait path, a project-scope change a running session must follow.
//
// Nothing here races the clock. Every process lists its tools only once
// the test opens a gate, so each start is in flight for as long as the
// test needs: the old one when the restart comes, the new one while its
// marker is checked. That the old start was cancelled is read from the
// server log, and the one wall-clock bound is half the old start's
// timeout: a start left to that timeout cannot meet it, and a loaded
// machine does not come near it (a 3s bound did: 3.26s).
func TestRestart_DuringInFlightStart(t *testing.T) {
	parallel(t)
	testHome(t)
	ws := t.TempDir()
	gate, openGate := fakeToolsGate(t)
	lsp, log := fakeBin(t, "poly-lsp-mcp", "poly-lsp", gate, fakeIndexEnv+"=ready")
	// Last (cleanups run in reverse): the session closed, the gate open
	// (a failure before the goroutine below opens it), every fake gone.
	t.Cleanup(func() { fakesGone(t, log) })
	t.Cleanup(openGate)
	const timeout = 60 // the old start's, in seconds
	h, err := Start(context.Background(), Config{
		Workspace: ws, Client: &scriptRunner{},
		Waits:   Waits{ServerGrace: 1500 * time.Millisecond}, // Start returns inside the window (the legacy grace)
		Servers: []mcpserver.Server{{ID: mcpserver.ServerCode, Command: lsp, Args: []string{"mcp", "--root", ws}, Timeout: timeout, Autostart: true}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Close)
	ctx := context.Background()
	// The window: running, tools not listed (the in-flight start is in
	// waitServerTools, and stays there while the gate is shut).
	testwait.Until(t, "the server to come up", 30*time.Second, func() bool {
		return h.mgr.ServerStarted(mcpserver.ServerCode) && h.isStarting(mcpserver.ServerCode)
	})
	// The old start says why it stopped: the restart, not its timeout.
	cancelled := func() bool {
		for _, l := range h.ServerLog(mcpserver.ServerCode) {
			if strings.Contains(l.Text, "start stopped after") && strings.Contains(l.Text, errRestarted.Error()) {
				return true
			}
		}
		return false
	}
	// SetIndexExclude returns once the new start has ended, so the gate is
	// opened beside it: when the new process is spawned and the old start
	// is cancelled. Until then the new start is in flight, and its marker
	// is checked there.
	limit := timeout * time.Second / 2
	t0 := time.Now()
	type seen struct{ cancelled, marker bool }
	atGate := make(chan seen, 1)
	go func() {
		defer openGate()
		if !testwait.Within(limit-time.Since(t0), func() bool { return countStarts(log) >= 2 && cancelled() }) {
			atGate <- seen{}
			return
		}
		// The cancelled start clears its marker on its way out, just after
		// it logs: the new start's marker must outlast that moment (the new
		// start is held at the gate, so nothing else clears it).
		cleared := testwait.Within(100*time.Millisecond, func() bool { return !h.isStarting(mcpserver.ServerCode) })
		atGate <- seen{cancelled: true, marker: !cleared}
	}()
	if _, changed, err := h.SetIndexExclude(ctx, mcpserver.ServerCode, ".claude/worktrees/", true); err != nil || !changed {
		t.Fatalf("SetIndexExclude: changed=%v %v", changed, err)
	}
	d := time.Since(t0)
	at := <-atGate
	if !at.cancelled {
		var lines []string
		for _, l := range h.ServerLog(mcpserver.ServerCode) {
			lines = append(lines, l.Text)
		}
		t.Fatalf("no second spawn with the old start cancelled by the restart within %s (its timeout is %ds)\nserver log:\n%s\nfake:\n%s",
			limit, timeout, strings.Join(lines, "\n"), strings.Join(fakeLog(log), "\n"))
	}
	if !at.marker {
		t.Error("the marker of the new start was cleared: a further restart would start it again")
	}
	// Well before the old start's timeout could have ended it.
	if d > limit {
		t.Errorf("the restart took %s; the old start's timeout is %ds", d, timeout)
	}
	if st := codeState(h); !st.Running || !slices.Contains(st.Exclude, ".claude/worktrees") {
		t.Errorf("not running with the new settings: running %v exclude %v", st.Running, st.Exclude)
	}
	// One initial start, one restart: no duplicate from a cleared marker, no
	// leftover from the cancelled start.
	if n := countStarts(log); n != 2 {
		t.Fatalf("starts: %d, want 2\n%s", n, strings.Join(fakeLog(log), "\n"))
	}
	if a := argLines(log); len(a) != 2 || strings.Contains(a[0], "--exclude") || !strings.HasSuffix(a[1], "--exclude .claude/worktrees") {
		t.Errorf("spawns: %q", a)
	}
	if !h.mgr.ServerStarted(mcpserver.ServerCode) {
		t.Errorf("the restarted server is not running once its start ended: %v", h.lastErr)
	}
}

// A child's call to its parent's server restarts it in the parent; a
// child's own instance restarts in the child.
func TestRestart_ChildCall(t *testing.T) {
	parallel(t)
	for _, inst := range []string{"", mcpserver.InstanceAgent} {
		t.Run("instance="+inst, func(t *testing.T) {
			h, logPath := exiterHarness(t, inst)
			sa, err := h.spawnAgent(context.Background(), "look", "", "", "", "")
			if err != nil {
				t.Fatal(err)
			}
			waitIdle(t, sa)
			child := sa.h
			var caller toolCaller = child.mgr
			if child.ownMgr != nil {
				caller = childCaller{child}
			}
			if inst == mcpserver.InstanceAgent && !child.own["ex"] {
				t.Fatal("the child has no instance of its own")
			}
			before := countStarts(logPath)
			out := callAs(t, child, caller, "ex__crash")
			if !strings.Contains(out, "dun restarted it") {
				t.Fatalf("the child's restart error:\n%s", out)
			}
			if n := countStarts(logPath); n != before+1 {
				t.Errorf("starts: %d, want %d", n, before+1)
			}
			if again := callAs(t, child, caller, "ex__pid"); strings.HasPrefix(again, "ERROR") {
				t.Errorf("the child's next call: %q", again)
			}
			if inst == "" && strings.HasPrefix(callAs(t, h, h.mgr, "ex__pid"), "ERROR") {
				t.Error("the parent's call after the child's restart failed")
			}
		})
	}
}
