package harness

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/ctl"
)

func closeCheckStep(t *testing.T, h *Harness, doneWhen string) {
	t.Helper()
	if _, msg := ctlCall(t, h, h.lean.token, "plan.add", map[string]any{"title": "a", "done_when": doneWhen}); msg != "" {
		t.Fatal(msg)
	}
}

// A check past its limit is killed; the answer names the command and the
// elapsed time, the step stays open, the hint says what to do.
func TestLean_CloseCheckTimeout(t *testing.T) {
	parallel(t)
	h, _ := leanHarness(t, func(c *Config) { c.NoPlanAdvance = true })
	closeCheckStep(t, h, "`sleep 20` exits 0")
	start := time.Now()
	_, msg := ctlCall(t, h, h.lean.token, "plan.close", map[string]any{"id": "1", "account": "x", "check_timeout": "1s"})
	if time.Since(start) > 10*time.Second {
		t.Errorf("took %s", time.Since(start))
	}
	for _, want := range []string{"`sleep 20`", "timed out after 1s", "stays open", "--check-timeout 10m"} {
		if !strings.Contains(msg, want) {
			t.Errorf("missing %q in %q", want, msg)
		}
	}
	if s := h.leanPlanNow().Get("1"); s.Status == taskgraph.Done {
		t.Error("step closed")
	}
	if _, msg := ctlCall(t, h, h.lean.token, "plan.close", map[string]any{"id": "1", "account": "x", "check_timeout": "nope"}); !strings.Contains(msg, "check-timeout") {
		t.Errorf("bad duration: %q", msg)
	}
}

func pidAlive(pid int) bool { return syscall.Kill(pid, 0) == nil }

// The client going away kills the check's process group, and a retry runs
// a fresh check.
func TestLean_CloseCheckClientGone(t *testing.T) {
	h, ws := leanHarness(t, func(c *Config) { c.NoPlanAdvance = true })
	pidf := filepath.Join(ws, "pid")
	closeCheckStep(t, h, "`sh -c 'echo $$ > "+pidf+"; sleep 60'` exits 0")
	ctx, cancel := context.WithCancel(context.Background())
	raw, _ := json.Marshal(map[string]any{"id": "1", "account": "x"})
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = ctl.Call(ctx, h.lean.sock, ctl.Request{Method: "plan.close", Token: h.lean.token, Params: raw})
	}()
	var pid int
	waitUntil(t, "the check's pid", func() bool {
		b, err := os.ReadFile(pidf)
		pid, _ = strconv.Atoi(strings.TrimSpace(string(b)))
		return err == nil && pid > 0
	})
	cancel()
	<-done
	waitUntil(t, "the check killed", func() bool { return !pidAlive(pid) })
	waitUntil(t, "the flight gone", func() bool {
		h.lean.mu.Lock()
		defer h.lean.mu.Unlock()
		return len(h.lean.checks) == 0
	})
}

// A close while the step's check runs attaches to it: one check runs.
func TestLean_CloseCheckSingleFlight(t *testing.T) {
	parallel(t)
	h, ws := leanHarness(t, func(c *Config) { c.NoPlanAdvance = true })
	count := filepath.Join(ws, "count")
	closeCheckStep(t, h, "`echo x >> "+count+"; sleep 2` exits 0")
	var wg sync.WaitGroup
	msgs := make([]string, 2)
	for i := range msgs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, msgs[i] = ctlCall(t, h, h.lean.token, "plan.close", map[string]any{"id": "1", "account": "x"})
		}()
		if i == 0 {
			waitUntil(t, "first check start", func() bool { _, err := os.Stat(count); return err == nil })
		}
	}
	wg.Wait()
	b, _ := os.ReadFile(count)
	if n := strings.Count(string(b), "x"); n != 1 {
		t.Errorf("check ran %d times", n)
	}
	for i, m := range msgs {
		if m != "" {
			t.Errorf("close %d: %q", i, m)
		}
	}
	if s := h.leanPlanNow().Get("1"); s.Status != taskgraph.Done {
		t.Errorf("status %v", s.Status)
	}
}

// What a close is about to run, said before it (dunctl's Announce): the
// command and its bound; nothing for a step whose done when names none.
func TestLean_CloseCheckCommand(t *testing.T) {
	parallel(t)
	h, _ := leanHarness(t, func(c *Config) { c.NoPlanAdvance = true })
	closeCheckStep(t, h, "`go test ./parser` passes")
	closeCheckStep(t, h, "the parser is fixed")
	out, msg := ctlCall(t, h, h.lean.token, "plan.check_command", map[string]any{"id": "1", "check_timeout": "2m"})
	if msg != "" || !strings.Contains(out, "running step 1's done-when: `go test ./parser`") || !strings.Contains(out, "up to 2m0s") ||
		!strings.Contains(out, "do not run it yourself") {
		t.Errorf("step 1: %q %q", out, msg)
	}
	if out, msg := ctlCall(t, h, h.lean.token, "plan.check_command", map[string]any{"id": "2"}); msg != "" || out != "" {
		t.Errorf("step 2: %q %q", out, msg)
	}
}

// The plan board is not queued again when it says what the last one said:
// a turn got nine identical boards, one per plan write (2026-12-10).
func TestPlanBoard_SaysAChangeOnce(t *testing.T) {
	parallel(t)
	h, _ := leanHarness(t, func(c *Config) { c.NoPlanAdvance = true })
	closeCheckStep(t, h, "`true` exits 0")
	h.liftQueued("")
	h.planBoard()
	if got := h.liftQueued(""); !strings.Contains(got, "[plan] ") {
		t.Fatalf("first board: %q", got)
	}
	h.planBoard()
	if got := h.liftQueued(""); strings.Contains(got, "[plan] ") {
		t.Errorf("the same board again: %q", got)
	}
	closeCheckStep(t, h, "`true` exits 0")
	h.liftQueued("")
	h.planBoard()
	h.planBoard()
	if got := h.liftQueued(""); strings.Count(got, "[plan] ") > 1 {
		t.Errorf("after a change: %q", got)
	}
}
