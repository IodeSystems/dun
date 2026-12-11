package harness

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/llm"

	"github.com/iodesystems/dun/internal/ctl"
)

// /clear drops the conditions with the conversation (Carl 2026-12-09).
func TestUntil_ClearDropsConditions(t *testing.T) {
	testHome(t)
	dir := t.TempDir()
	r := &untilRunner{act: func(k int) *llm.ToolCall { return untilExec(k, "true") }}
	h := startUntil(t, r, dir, nil)
	defer h.Close()
	untilSet(t, h, "turns 4")
	if _, err := h.Ask(context.Background(), "go now"); err != nil {
		t.Fatal(err)
	}
	if !h.Until().Running {
		t.Fatal("no run under way")
	}
	h.Reset()
	if s := h.Until(); s.Running || len(s.Conds) != 0 || s.Stopped != "" {
		t.Errorf("after /clear: %+v", s)
	}
	if st := h.UntilNext(context.Background()); st.Continue || st.Stopped != "" {
		t.Errorf("a step after /clear: %+v", st)
	}
	if _, err := os.Stat(filepath.Join(dir, "s.until.json")); !os.IsNotExist(err) {
		t.Errorf("/clear kept the sidecar: %v", err)
	}
}

// A stopped run, fully settled, with the session's plan done: the
// conditions are cleared, once, and said in one line. Not before a run, not
// while a settle is owed.
func TestUntil_SettledPlanDoneClears(t *testing.T) {
	testHome(t)
	testUserHome(t)
	ctx := context.Background()
	r := &untilRunner{}
	h := startUntil(t, r, t.TempDir(), func(c *Config) { c.NoPlanAdvance = true })
	defer h.Close()
	addSteps(t, h, "one", "two")
	for _, id := range []string{"1", "2"} {
		if _, msg := ctlCall(t, h, h.control.token, "plan.start", map[string]any{"id": id}); msg != "" {
			t.Fatal(msg)
		}
	}
	untilSet(t, h, "plan turns 5")
	if got := h.UntilSettled(ctx); got != "" {
		t.Fatalf("cleared before a run: %q", got)
	}
	r.act = func(k int) *llm.ToolCall {
		if k > 2 {
			return nil
		}
		raw, _ := json.Marshal(map[string]any{"id": string(rune('0' + k)), "account": "done it"})
		_, _ = ctl.Call(context.Background(), h.control.sock, ctl.Request{Method: "plan.close", Token: h.control.token, Params: raw})
		return untilExec(k, "true")
	}
	if got := drive(t, h); !strings.HasPrefix(got, "plan drained") {
		t.Fatalf("stopped %q", got)
	}
	h.settle.mu.Lock()
	h.settle.armed = true
	h.settle.mu.Unlock()
	if got := h.UntilSettled(ctx); got != "" {
		t.Fatalf("cleared with a settle owed: %q", got)
	}
	h.settle.mu.Lock()
	h.settle.armed = false
	h.settle.mu.Unlock()
	if got := h.UntilSettled(ctx); got != "until: cleared (plan turns 5) · the run settled with its plan done" {
		t.Fatalf("settled: %q", got)
	}
	if s := h.Until(); len(s.Conds) != 0 || s.Running {
		t.Errorf("after the clear: %+v", s)
	}
	if got := h.UntilSettled(ctx); got != "" {
		t.Errorf("cleared twice: %q", got)
	}
}

// A run that stopped with no plan keeps its conditions; so does one with a
// step open.
func TestUntil_SettledPlanOpenKeeps(t *testing.T) {
	testHome(t)
	testUserHome(t)
	ctx := context.Background()
	h := startUntil(t, &untilRunner{}, t.TempDir(), func(c *Config) { c.NoPlanAdvance = true })
	defer h.Close()
	untilSet(t, h, "turns 3")
	if got := drive(t, h); got == "" {
		t.Fatal("the run did not stop")
	}
	if got := h.UntilSettled(ctx); got != "" || len(h.Until().Conds) != 1 {
		t.Fatalf("no plan: cleared %q", got)
	}
	addSteps(t, h, "one")
	if got := h.UntilSettled(ctx); got != "" || len(h.Until().Conds) != 1 {
		t.Fatalf("a step open: cleared %q", got)
	}
}
