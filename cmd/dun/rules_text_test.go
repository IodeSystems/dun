package main

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/dun/proto"
)

// recordingRunner answers every call with "ok", recording the messages it
// was sent.
type recordingRunner struct {
	mu    sync.Mutex
	calls [][]llm.Message
}

func (r *recordingRunner) ChatStream(ctx context.Context, msgs []llm.Message, _ []llm.ToolDef, _ *llm.ChatOpts) (<-chan llm.StreamChunk, error) {
	r.mu.Lock()
	cp := append([]llm.Message(nil), msgs...)
	r.calls = append(r.calls, cp)
	r.mu.Unlock()
	out := make(chan llm.StreamChunk)
	go func() {
		defer close(out)
		out <- llm.StreamChunk{Content: "ok"}
		out <- llm.StreamChunk{Done: true, Usage: &llm.Usage{}}
	}()
	return out, nil
}

func (r *recordingRunner) lastSystem() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.calls) == 0 {
		return ""
	}
	var b strings.Builder
	for _, m := range r.calls[len(r.calls)-1] {
		if m.Role == "system" {
			b.WriteString(m.Content)
		}
	}
	return b.String()
}

// TestRulesTextBridgeVerb: the bridge's rules-text control command (what
// internal/acp's open sends for an ACP systemPrompt) holds the text at
// session scope — the engine answers it, and the next request's system
// prompt renders the text — so the instructions ride every request rather
// than prefixing the first prompt.
func TestRulesTextBridgeVerb(t *testing.T) {
	r := &recordingRunner{}
	g := newEngineRig(t, r)
	g.waitFor("ready", isType("ready"))

	g.send(&proto.ControlCmd{ID: "rules-text", Action: "follow the session instructions"})
	ev := g.waitFor("the held answer", func(ev map[string]any) bool {
		return ev["type"] == "control" && ev["id"] == "rules-text"
	})
	if msg, _ := ev["message"].(string); !strings.Contains(msg, "session instructions held") {
		t.Errorf("rules-text answered %q, want the held note", msg)
	}

	g.send(&proto.User{Content: "do the thing"})
	g.waitFor("the turn's done", func(ev map[string]any) bool { return ev["type"] == "done" })

	if sys := r.lastSystem(); !strings.Contains(sys, "follow the session instructions") {
		t.Errorf("the request's system prompt lacks the session instructions:\n%s", sys)
	}
}
