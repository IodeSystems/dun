package harness

import (
	"context"
	"strconv"
	"strings"
	"testing"
)

// A start that panics holds no slot for good (Carl 2026-12-23: two starts
// hung before their child was on record, and every later spawn queued
// behind them for days). Each start is said to the parent when it fails.

func spawnCounts(h *Harness) (starting, inflight int) {
	h.spawnQ.mu.Lock()
	defer h.spawnQ.mu.Unlock()
	return h.spawnQ.starting, len(h.spawnQ.inflight)
}

// A start that panics frees its slot and fails the call, not the
// process; the next start runs.
func TestSpawnStart_PanicFreesSlot(t *testing.T) {
	parallel(t)
	h, _ := harness(t, func(c *Config) { c.Client = newGate(); c.NoPlanAdvance = true })
	start := func(ctx context.Context, _ bool) (string, error) {
		sa, err := h.spawnAgentFor(ctx, "x", "", "", "", "", "", "")
		if err != nil {
			return "", err
		}
		return "agent #" + strconv.Itoa(sa.num), nil
	}
	panicked := true
	h.spawnQ.mu.Lock()
	h.spawnQ.testHook = func(context.Context) {
		if panicked {
			panicked = false
			panic("a test's start")
		}
	}
	h.spawnQ.mu.Unlock()
	if _, err := h.spawnGated(&queuedSpawn{what: "artifact chat", start: start}); err == nil || !strings.Contains(err.Error(), "its start failed (a panic: a test's start)") {
		t.Fatalf("first: %v", err)
	}
	if !strings.Contains(queuedText(h), "[agents] the artifact chat did not start: its start failed (a panic") {
		t.Errorf("no notice:\n%s", queuedText(h))
	}
	if st, n := spawnCounts(h); st != 0 || n != 0 {
		t.Errorf("starting %d, in flight %d after the panic", st, n)
	}
	if out, err := h.spawnGated(&queuedSpawn{what: "artifact chat", start: start}); err != nil || !strings.Contains(out, "agent #") {
		t.Fatalf("second: %q %v", out, err)
	}
}
