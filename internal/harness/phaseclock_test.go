package harness

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/mcpserver"
	"github.com/iodesystems/dun/proto"
	"github.com/iodesystems/std/testwait"
)

// Start marks its phases on the clock it is given: a slow built-in server
// is the time of the "built-in servers" phase, up to the grace.
func TestStart_MarksItsPhases(t *testing.T) {
	parallel(t)
	testHome(t)
	ws := t.TempDir()
	gate, openGate := fakeGate(t) // shut for the test: the server is slow past the grace
	lsp, log := fakeBin(t, "poly-lsp-mcp", "poly-lsp", gate)
	// Last (cleanups run in reverse): the session is closed, the gate
	// opened so the fake is not held at it, and the fake must be gone.
	t.Cleanup(func() { fakesGone(t, log) })
	t.Cleanup(openGate)
	clk := NewPhaseClock(time.Now())
	h, err := Start(context.Background(), Config{
		Workspace: ws, Client: &scriptRunner{}, SessionFile: testSessionFile(t, ws), StartClock: clk,
		Waits:   Waits{ServerGrace: 300 * time.Millisecond},
		Servers: []mcpserver.Server{{ID: mcpserver.ServerCode, Command: lsp, Args: []string{"mcp", "--root", ws}, Timeout: 20, Autostart: true}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Close)
	tm := clk.Timing()
	i := slices.IndexFunc(tm.Phases, func(p proto.Phase) bool { return p.Name == "built-in servers" })
	if i < 0 || tm.Phases[i].MS < 250 {
		t.Fatalf("start phases %+v: want built-in servers ~300ms", tm.Phases)
	}
	for _, want := range []string{"config", "session", "tools", "sub-agents"} {
		if !slices.ContainsFunc(tm.Phases, func(p proto.Phase) bool { return p.Name == want }) {
			t.Errorf("start phases %+v lack %q", tm.Phases, want)
		}
	}
	// The provider's asks are spans beside the start, which does not wait
	// for them: each is in the ledger once it answers.
	for _, want := range []string{"model's context window", "reasoning replay"} {
		testwait.Until(t, "the span "+want, 0, func() bool {
			return slices.ContainsFunc(clk.Timing().Phases, func(p proto.Phase) bool { return p.Name == want && p.Bg })
		})
	}
}

// A clock adds up a phase marked twice, keeps the order phases ran in,
// and is nil-safe.
func TestPhaseClock(t *testing.T) {
	parallel(t)
	var nilClock *PhaseClock
	nilClock.Mark("x")
	if nilClock.Timing() != nil {
		t.Fatal("a nil clock has a timing")
	}
	c := NewPhaseClock(time.Now().Add(-time.Second))
	c.Mark("a")
	c.mu.Lock()
	c.last = c.last.Add(-20 * time.Millisecond) // phase b ran 20ms
	c.mu.Unlock()
	c.Mark("b")
	c.Mark("a")
	tm := c.Timing()
	if tm.TotalMS < 1000 || len(tm.Phases) != 2 || tm.Phases[0].Name != "a" || tm.Phases[1].Name != "b" || tm.Phases[1].MS < 15 {
		t.Fatalf("timing %+v", tm)
	}
}

// Begin names the phase running, End and the next Begin end it with its
// start and time, a Span runs beside them, and a listener hears each start
// and end: on an injected clock.
func TestPhaseClock_BeginSpanListener(t *testing.T) {
	parallel(t)
	t0 := time.Unix(1000, 0)
	now := t0
	c := NewPhaseClock(t0)
	c.SetNow(func() time.Time { return now })
	var heard []string
	c.OnPhase(func(n PhaseNote) {
		if n.Done {
			heard = append(heard, fmt.Sprintf("end %s %d+%d", n.Name, n.StartMS, n.MS))
		} else {
			heard = append(heard, "start "+n.Name)
		}
	})
	now = t0.Add(10 * time.Millisecond)
	c.Begin("a")
	if c.Timing().Running != "a" {
		t.Fatalf("running %q, want a", c.Timing().Running)
	}
	end := c.Span("bg")
	now = t0.Add(30 * time.Millisecond)
	c.Begin("b")
	now = t0.Add(60 * time.Millisecond)
	end()
	end() // once
	c.End()
	tm := c.Timing()
	want := []proto.Phase{{Name: "a", StartMS: 10, MS: 20}, {Name: "bg", StartMS: 10, MS: 50, Bg: true}, {Name: "b", StartMS: 30, MS: 30}}
	if tm.Running != "" || tm.TotalMS != 60 || !slices.Equal(tm.Phases, want) {
		t.Fatalf("timing %+v, want phases %+v", tm, want)
	}
	if got := strings.Join(heard, ", "); got != "start a, start bg, end a 10+20, start b, end bg 10+50, end b 30+30" {
		t.Fatalf("heard %s", got)
	}
	if s := tm.Summary(); s != "0.06s (a 0.02, b 0.03; background: bg 0.05)" {
		t.Fatalf("summary %q", s)
	}
}

// Close stops a built-in server still starting past the grace: it is not
// yet in the manager, so without startsClose its process outlived the
// harness (and the test binary, as an orphan holding the gate's pipe).
func TestClose_StopsAServerStillStarting(t *testing.T) {
	parallel(t)
	testHome(t)
	ws := t.TempDir()
	gate, _ := fakeGate(t) // never opened: the handshake never comes
	lsp, _ := fakeBin(t, "poly-lsp-mcp", "poly-lsp", gate)
	h, err := Start(context.Background(), Config{
		Workspace: ws, Client: &scriptRunner{}, SessionFile: testSessionFile(t, ws),
		Waits:   Waits{ServerGrace: 50 * time.Millisecond},
		Servers: []mcpserver.Server{{ID: mcpserver.ServerCode, Command: lsp, Args: []string{"mcp", "--root", ws}, Timeout: 60, Autostart: true}},
	})
	if err != nil {
		t.Fatal(err)
	}
	running := func() bool { return len(procsWithArg(ws)) > 0 }
	if !testwait.Eventually(t, running) {
		h.Close()
		t.Fatal("the slow server never ran")
	}
	h.Close()
	if !testwait.Eventually(t, func() bool { return !running() }) {
		t.Fatalf("after Close, the starting server still runs: pids %v", procsWithArg(ws))
	}
	// A start asked for after Close is refused, not spawned.
	if err := h.startServer(context.Background(), mcpserver.Server{ID: "late", Command: lsp, Args: []string{"mcp", "--root", ws}}); !errors.Is(err, errStartsClosed) {
		t.Fatalf("a start after Close: %v, want errStartsClosed", err)
	}
	if running() {
		t.Fatal("a start after Close spawned a process")
	}
}

// procsWithArg is the pids of this user's processes with arg in their argv
// (Linux /proc; none elsewhere).
func procsWithArg(arg string) []int {
	ents, _ := os.ReadDir("/proc")
	var pids []int
	for _, e := range ents {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid == os.Getpid() {
			continue
		}
		b, err := os.ReadFile(filepath.Join("/proc", e.Name(), "cmdline"))
		if err != nil {
			continue
		}
		if slices.Contains(strings.Split(string(b), "\x00"), arg) {
			pids = append(pids, pid)
		}
	}
	return pids
}
