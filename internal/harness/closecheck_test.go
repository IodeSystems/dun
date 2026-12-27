package harness

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/planfile"
)

func closeCheckStep(t *testing.T, h *Harness, doneWhen string) {
	t.Helper()
	if _, msg := planDo(t, h, "plan.add", map[string]any{"title": "a", "done_when": doneWhen}); msg != "" {
		t.Fatal(msg)
	}
}

// A check past its limit (DUN_CHECK_TIMEOUT) is killed; the answer names
// the command and the elapsed time, the step stays open, the hint says
// what to do.
func Test_CloseCheckTimeout(t *testing.T) {
	t.Setenv("DUN_CHECK_TIMEOUT", "1s")
	h, _ := harness(t, func(c *Config) { c.NoPlanAdvance = true })
	closeCheckStep(t, h, "`sleep 20` exits 0")
	start := time.Now()
	_, msg := planDo(t, h, "plan.close", map[string]any{"id": "1", "account": "x"})
	if time.Since(start) > 15*time.Second { // a bound well under sleep 20 it proves is skipped (busy boxes are slow: docs/notes/test-times.md)
		t.Errorf("took %s", time.Since(start))
	}
	for _, want := range []string{"`sleep 20`", "timed out after 1s", "stays open", "faster or narrower"} {
		if !strings.Contains(msg, want) {
			t.Errorf("missing %q in %q", want, msg)
		}
	}
	if s := h.currentPlan().Get("1"); s.Status == taskgraph.Done {
		t.Error("step closed")
	}
}

func pidAlive(pid int) bool { return syscall.Kill(pid, 0) == nil }

// The call that closed the step ending (its context) kills the check's
// process group.
func Test_CloseCheckClientGone(t *testing.T) {
	parallel(t)
	h, ws := harness(t, func(c *Config) { c.NoPlanAdvance = true })
	pidf := filepath.Join(ws, "pid")
	closeCheckStep(t, h, "`sh -c 'echo $$ > "+pidf+"; sleep 60'` exits 0")
	ctx, cancel := context.WithCancel(context.Background())
	g := h.currentPlan().Clone()
	g.Get("1").Status, g.Get("1").Account = taskgraph.Done, "x"
	text := planfile.MarkdownWith(&g, "")
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = h.planWriteCtx(ctx, text)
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
		h.control.mu.Lock()
		defer h.control.mu.Unlock()
		return h.control.checks.Len() == 0
	})
}

// A close while the step's check runs attaches to it: one check runs.
func Test_CloseCheckSingleFlight(t *testing.T) {
	parallel(t)
	h, ws := harness(t, func(c *Config) { c.NoPlanAdvance = true })
	count, gate := filepath.Join(ws, "count"), filepath.Join(ws, "gate")
	// The check runs until the test opens the gate, after the second close
	// has attached: a fixed sleep as the overlap let a loaded box finish the
	// first check before the second close came (CI: "check ran 2 times").
	closeCheckStep(t, h, "`echo x >> "+count+"; while [ ! -e "+gate+" ]; do sleep 0.01; done` exits 0")
	var wg sync.WaitGroup
	msgs := make([]string, 2)
	for i := range msgs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, msgs[i] = planDo(t, h, "plan.close", map[string]any{"id": "1", "account": "x"})
		}()
		if i == 0 {
			waitUntil(t, "first check start", func() bool { _, err := os.Stat(count); return err == nil })
		}
	}
	waitUntil(t, "the second close attached", func() bool { return h.control.checks.Waiters() == 2 })
	if err := os.WriteFile(gate, nil, 0o644); err != nil {
		t.Fatal(err)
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
	if s := h.currentPlan().Get("1"); s.Status != taskgraph.Done {
		t.Errorf("status %v", s.Status)
	}
}
