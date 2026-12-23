package harness

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/agent"
)

// triggerHarness is a root with notes and a fork runner that saves
// with dunctl memory add.
func triggerHarness(t *testing.T) (*Harness, *memoryForkRunner) {
	h, _, _ := memHarness(t)
	r := &memoryForkRunner{}
	h.Session.Runner = r
	return h, r
}

// at is a CreatedAt after everything the session holds.
func triggerAt(n int) int64 { return time.Now().Add(time.Hour).UnixNano() + int64(n) }

func TestMemoryTriggers_FireOnAnAskNotOnHistoryOrASave(t *testing.T) {
	parallel(t)
	h, r := triggerHarness(t)
	ctx := context.Background()
	sid := h.Session.SessionID
	_ = h.store.Append(ctx, sid, agent.Entry{ID: "old", Kind: agent.KindUser, Content: "Remember, old history.", CreatedAt: triggerAt(1)})
	h.markTriggerScan() // as Start does: a resumed session's history is not scanned
	if msg := h.checkMemoryTriggers(ctx); msg != "" {
		t.Fatalf("history fired: %q", msg)
	}

	_ = h.store.Append(ctx, sid, agent.Entry{ID: "u1", Kind: agent.KindUser, Content: "Remember, never push without asking.", CreatedAt: triggerAt(2)})
	msg := h.checkMemoryTriggers(ctx)
	if !strings.HasPrefix(msg, "memory (you said remember): ") || !strings.Contains(msg, "saved ") {
		t.Fatalf("got %q", msg)
	}
	if len(r.msgs) != 1 {
		t.Fatalf("fork calls: %d", len(r.msgs))
	}
	if last := r.msgs[0]; !strings.Contains(last[len(last)-1].Content, "never push without asking") {
		t.Error("the fork must be told what to remember")
	}
	if msg := h.checkMemoryTriggers(ctx); msg != "" {
		t.Errorf("a message is checked once, got %q", msg)
	}

	// The model saved it itself, with dunctl memory add: nothing to do.
	_ = h.store.Append(ctx, sid, agent.Entry{ID: "u2", Kind: agent.KindUser, Content: "Remember the port is 8080.", CreatedAt: triggerAt(10)})
	_ = h.store.Append(ctx, sid, agent.Entry{ID: "c2", Kind: agent.KindToolCall, ToolName: "bash", Content: `{"command":"dunctl memory add \"port 8080\""}`, CreatedAt: triggerAt(11)})
	if msg := h.checkMemoryTriggers(ctx); msg != "" {
		t.Errorf("a turn that called dunctl memory add fired %q", msg)
	}
}

func TestMemoryTriggers_OffWithoutTheIndexOrWhenDisabled(t *testing.T) {
	parallel(t)
	h, _ := triggerHarness(t)
	h.cfg.DisableMemoryTriggers = true
	_ = h.store.Append(context.Background(), h.Session.SessionID, agent.Entry{ID: "u", Kind: agent.KindUser, Content: "Remember x.", CreatedAt: triggerAt(5)})
	if msg := h.checkMemoryTriggers(context.Background()); msg != "" {
		t.Errorf("disabled fired %q", msg)
	}
	h.cfg.DisableMemoryTriggers = false
	if msg := h.checkMemoryTriggers(context.Background()); msg != "" {
		t.Errorf("a disabled pass still moves the mark; got %q", msg)
	}
}
