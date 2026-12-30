package harness

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/mcpserver"
	"github.com/iodesystems/std/testwait"
)

func TestServerLog_CommandLineHidesCredentials(t *testing.T) {
	parallel(t)
	got := commandLine("srv", []string{"--root", "/w", "--api-key", "sk-1", "--token=abc", "-v"})
	if want := "srv --root /w --api-key … --token=… -v"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := logURL("https://u:p@host/mcp?key=1#x"); got != "https://host/mcp" {
		t.Errorf("logURL: %q", got)
	}
}

func logText(st ServerState) string {
	var b strings.Builder
	for _, l := range st.Log {
		b.WriteString(l.Text + "\n")
	}
	return b.String()
}

// A start says each step as it takes it, and the activity hook hears it.
func TestServerLog_AStartSaysEachStep(t *testing.T) {
	parallel(t)
	testHome(t)
	ws := t.TempDir()
	srv, _ := fakeBin(t, "srv-mcp", "srv", fakeSlowEnv+"=300")
	var heard atomic.Int32
	h, err := Start(context.Background(), Config{
		Workspace: ws, Client: &scriptRunner{},
		OnServerActivity: func(string) { heard.Add(1) },
		Servers:          []mcpserver.Server{{ID: fakeSrvID, Command: srv, Args: []string{"mcp", "--root", ws, "--api-key", "sk-1"}, Timeout: 20, Autostart: true}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	ctx, cancel := context.WithDeadline(context.Background(), testwait.Deadline(t))
	defer cancel()
	h.WaitServers(ctx)
	st, _ := serverState(h, fakeSrvID)
	log := logText(st)
	for _, want := range []string{"running " + srv + " mcp --root " + ws + " --api-key …", "handshake done", "ready · "} {
		if !strings.Contains(log, want) {
			t.Errorf("log lacks %q:\n%s", want, log)
		}
	}
	if strings.Contains(log, "sk-1") {
		t.Errorf("the log shows the key:\n%s", log)
	}
	if heard.Load() == 0 {
		t.Error("OnServerActivity never called")
	}
}

// A start that fails says why, with what the server said on stderr (the
// manager has no stderr for a process that is gone: the error carries it).
func TestServerLog_AFailedStartSaysWhy(t *testing.T) {
	parallel(t)
	h, err := Start(context.Background(), Config{
		Workspace: t.TempDir(),
		Servers: []mcpserver.Server{{ID: mcpserver.ServerDocs, Command: "sh", Timeout: 5, Autostart: true,
			Args: []string{"-c", "echo 'no project name' >&2; exit 1"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	ctx, cancel := context.WithDeadline(context.Background(), testwait.Deadline(t))
	defer cancel()
	h.WaitServers(ctx)
	st, _ := serverState(h, mcpserver.ServerDocs)
	if log := logText(st); !strings.Contains(log, "(timeout 5s)") || !strings.Contains(log, "did not start after") ||
		!strings.Contains(log, "no project name") {
		t.Errorf("log:\n%s", log)
	}
}

// A server's stderr joins the log as it writes it, while its handshake is
// still pending: the start that hangs (USER 2026-10-25).
func TestServerLog_StderrAsItComes(t *testing.T) {
	parallel(t)
	h, err := Start(context.Background(), Config{
		Workspace: t.TempDir(),
		// The server never answers: its start is in flight until Close
		// ends it, not for a wall-clock while (a sleep 2 under a 3s
		// timeout failed on a loaded box, CI 52731307182).
		Servers: []mcpserver.Server{{ID: mcpserver.ServerDocs, Command: "sh", Timeout: 3600, Autostart: true,
			Args: []string{"-c", "echo 'warming up' >&2; exec tail -f /dev/null"}}},
		// Start returns at once, the start still in flight: the log is
		// read while it is.
		Waits: Waits{ServerGrace: time.Millisecond},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	// The line is in the log while the start is in flight: the marker is
	// read before the log, so a line seen then was there during the start.
	var during bool
	if testwait.Eventually(t, func() bool {
		starting := h.isStarting(mcpserver.ServerDocs)
		st, _ := serverState(h, mcpserver.ServerDocs)
		for _, l := range st.Log {
			if l.Stderr && l.Text == "warming up" {
				during = starting
				return true
			}
		}
		return false
	}) && during {
		return
	}
	st, _ := serverState(h, mcpserver.ServerDocs)
	t.Errorf("no stderr line while it starts:\n%s", logText(st))
}

// A slow step says it is still at it, with how long and the timeout.
func TestServerLog_ASlowStartSaysItIsStillAtIt(t *testing.T) {
	parallel(t)
	testHome(t)
	ws := t.TempDir()
	gate, openGate := fakeGate(t) // slow until the log says it is still at it
	srv, _ := fakeBin(t, "srv-mcp", "srv", gate)
	h, err := Start(context.Background(), Config{
		Workspace: ws, Client: &scriptRunner{}, Waits: Waits{StillEvery: 200 * time.Millisecond},
		Servers: []mcpserver.Server{{ID: fakeSrvID, Command: srv, Args: []string{"mcp", "--root", ws}, Timeout: 20, Autostart: true}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	ctx, cancel := context.WithDeadline(context.Background(), testwait.Deadline(t))
	defer cancel()
	var log string
	if !testwait.Eventually(t, func() bool {
		st, _ := serverState(h, fakeSrvID)
		log = logText(st)
		return strings.Contains(log, "still waiting for") && strings.Contains(log, "of the 20s timeout")
	}) {
		t.Errorf("log:\n%s", log)
	}
	openGate()
	h.WaitServers(ctx)
}

// Switched off while it starts, a server stops starting: the off does not
// wait out the start's timeout, and the log says why (USER 2026-10-25: a
// toggle waited behind a start).
func TestServerLog_OffWhileStartingStopsTheStart(t *testing.T) {
	testHome(t)
	ws := t.TempDir()
	h, err := Start(context.Background(), Config{Workspace: ws, Client: &scriptRunner{}})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	gate, _ := fakeGate(t) // never opened: it never answers
	slow, _ := fakeBin(t, "slow-mcp", "srv", gate)
	added := make(chan error, 1)
	go func() {
		_, err := h.AddServer(context.Background(), mcpserver.Spec{ID: "slow", Command: slow, Args: []string{"mcp", "--root", ws}, Timeout: 30})
		added <- err
	}()
	testwait.Until(t, "the start to begin", 0, func() bool { return h.isStarting("slow") })
	off := false
	t0 := time.Now()
	if _, err := h.SetServerOn(context.Background(), "slow", mcpserver.ScopeGlobal, &off); err != nil {
		t.Fatalf("off: %v", err)
	}
	if d := time.Since(t0); d > 20*time.Second { // a bound well under the gated start it proves is skipped (busy boxes are slow: docs/notes/test-times.md)
		t.Errorf("off took %s: it waited behind the start", d)
	}
	select {
	case err := <-added:
		if err == nil || !strings.Contains(err.Error(), "switched off while it started") {
			t.Errorf("the add's start: %v", err)
		}
	case <-testwait.After(t):
		t.Fatal("the start did not stop")
	}
	st, _ := serverState(h, "slow")
	if log := logText(st); !strings.Contains(log, "start stopped after") || !strings.Contains(log, "switched off while it started") {
		t.Errorf("log:\n%s", log)
	}
	if st.Starting || st.Running {
		t.Errorf("still starting or running: %+v", st)
	}
}
