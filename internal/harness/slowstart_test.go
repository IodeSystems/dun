package harness

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/mcpserver"

	"github.com/iodesystems/dun/internal/testwait"
)

// A server that takes its time to answer (poly-lsp indexing a big repo took
// a minute live) does not hold the session: Start returns within the grace,
// the server is reported starting, a turn runs without its tools, and the
// tools join once it answers — reported through OnServerStarted.
//
// The server answers when the test opens its gate, not after a time: it
// slept 3 s, and Start had to return within 2 s and the turn run before the
// 3 s were up, which a loaded box did not always do. Start returning at all
// while the gate is shut is the proof it did not wait for the server: had
// it waited, it would have waited out the server's timeout, and the server
// would not be starting.
func TestStart_SlowServerJoinsAfterReady(t *testing.T) {
	parallel(t)
	testHome(t)
	ws := t.TempDir()
	gate, openGate := fakeGate(t)
	lsp, lspLog := fakeBin(t, "poly-lsp-mcp", "poly-lsp", gate)
	reported := make(chan error, 1)
	h, err := Start(context.Background(), Config{
		Workspace: ws, Client: &scriptRunner{}, SessionFile: testSessionFile(t, ws),
		Waits:   Waits{ServerGrace: 200 * time.Millisecond},
		Servers: []mcpserver.Server{{ID: mcpserver.ServerCode, Command: lsp, Args: []string{"mcp", "--root", ws}, Timeout: 20, Autostart: true}},
		OnServerStarted: func(id string, err error) {
			if id == mcpserver.ServerCode {
				reported <- err
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	hasTool := func() bool {
		return slices.ContainsFunc(modelTools(h), func(n string) bool { return strings.Contains(n, "node_query") })
	}
	state := func() ServerState {
		for _, st := range h.Servers() {
			if st.ID == mcpserver.ServerCode {
				return st
			}
		}
		t.Fatalf("no %s in Servers()", mcpserver.ServerCode)
		return ServerState{}
	}
	if st := state(); !st.Starting || st.Err != "" {
		t.Fatalf("a server mid-start is not reported starting: %+v", st)
	}
	if hasTool() {
		t.Fatal("the slow server's tools are in before it answered")
	}
	// Asked to start while it starts: not a second process.
	if err := h.StartServer(context.Background(), mcpserver.ServerCode); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Ask(context.Background(), "hello"); err != nil {
		t.Fatalf("a turn while a server starts: %v", err)
	}
	if !state().Starting {
		t.Fatal("the turn waited for the slow server")
	}
	select {
	case err := <-reported:
		t.Fatalf("reported started before it answered: %v", err)
	default:
	}
	openGate()
	select {
	case err := <-reported:
		if err != nil {
			t.Fatalf("the slow server did not start: %v", err)
		}
	case <-testwait.After(t):
		t.Fatal("no report for the slow server")
	}
	if st := state(); st.Starting || !st.Running {
		t.Fatalf("after it answered: %+v", st)
	}
	if !hasTool() {
		t.Fatalf("its tools did not join: %v", modelTools(h))
	}
	starts := 0
	for _, l := range fakeLog(lspLog) {
		if strings.HasPrefix(l, "start ") {
			starts++
		}
	}
	if starts != 1 {
		t.Fatalf("the server was started %d times, want 1", starts)
	}
}

// A one-shot run's task waits for the servers still starting.
func TestWaitServers_WaitsForTheStartInFlight(t *testing.T) {
	parallel(t)
	testHome(t)
	ws := t.TempDir()
	lsp, _ := fakeBin(t, "poly-lsp-mcp", "poly-lsp", fakeSlowEnv+"=1500")
	h, err := Start(context.Background(), Config{
		Workspace: ws, Client: &scriptRunner{}, Waits: Waits{ServerGrace: 100 * time.Millisecond},
		Servers: []mcpserver.Server{{ID: mcpserver.ServerCode, Command: lsp, Args: []string{"mcp", "--root", ws}, Timeout: 20, Autostart: true}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	ctx, cancel := context.WithDeadline(context.Background(), testwait.Deadline(t))
	defer cancel()
	h.WaitServers(ctx)
	if ctx.Err() != nil {
		t.Fatal("WaitServers did not return")
	}
	if !slices.ContainsFunc(modelTools(h), func(n string) bool { return strings.Contains(n, "node_query") }) {
		t.Fatalf("after WaitServers the tools are not in: %v", modelTools(h))
	}
}
