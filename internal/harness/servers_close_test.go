package harness

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/mcpserver"
)

// TestClose_KillsServersStillStarting: the session closes while its
// built-in server is still starting — past its grace, gated at the
// handshake, so it never answered. Close must cancel that start: the
// handshake fails, mcpmgr kills the child the spawn produced and reaps it,
// and no server child outlives the session (the leak it guards: 40
// harness.test mcp children held test-changed's output pipe open, because
// a server mid-handshake is invisible to the manager's Close). The server
// never answered, so its pid is the only handle on it: read it from the
// fake's log, and after Close assert /proc no longer holds it — neither
// running nor zombie. No sleeps: the waits are for the fake's own progress
// (its log line, its reported state), each bounded by a deadline.
func TestClose_KillsServersStillStarting(t *testing.T) {
	testHome(t)
	ws := t.TempDir()
	gate, _ := fakeGate(t) // never opened: the server is still starting
	lsp, lspLog := fakeBin(t, "poly-lsp-mcp", "poly-lsp", gate)
	h, err := Start(context.Background(), Config{
		Workspace: ws, Client: &scriptRunner{}, SessionFile: testSessionFile(t, ws),
		Waits:   Waits{ServerGrace: 150 * time.Millisecond},
		Servers: []mcpserver.Server{{ID: mcpserver.ServerCode, Command: lsp, Args: []string{"mcp", "--root", ws}, Timeout: 20, Autostart: true}},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Start returned past the grace with the child spawned and the server
	// still starting: the start is in flight at Close.
	pid := waitForStartPid(t, lspLog)
	starting := false
	for _, st := range h.Servers() {
		if st.ID == mcpserver.ServerCode {
			starting = st.Starting
		}
	}
	if !starting {
		t.Fatal("the server is not starting at Close")
	}
	h.Close()
	if _, err := os.Stat(fmt.Sprintf("/proc/%d", pid)); err == nil {
		stat, _ := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
		t.Fatalf("the server child %d outlived the session: %s", pid, strings.TrimSpace(string(stat)))
	}
}

// waitForStartPid waits (bounded, no fixed sleep) for the fake's
// "start <pid>" log line and returns the pid.
func waitForStartPid(t *testing.T, logPath string) int {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		for _, l := range fakeLog(logPath) {
			if v, ok := strings.CutPrefix(l, "start "); ok {
				pid, err := strconv.Atoi(strings.TrimSpace(v))
				if err != nil {
					t.Fatalf("the fake's start line is not a pid: %q", l)
				}
				return pid
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the server child never logged a start")
	return 0
}
