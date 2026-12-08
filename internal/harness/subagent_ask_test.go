package harness

import (
	"context"
	"testing"

	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/dun/internal/mcpserver"
)

// A child asks its parent by ENDING its turn with the question (USER
// 2026-10-27). These tests spawn a real child on a scripted model: the turn
// end is the only delivery path, so it has to be the real one.

// textRound is a model round that replies with text and calls nothing.
func textRound(text string) roundFn {
	return func(_ context.Context, _ []llm.Message, out chan<- llm.StreamChunk) {
		out <- llm.StreamChunk{Content: text}
		out <- llm.StreamChunk{Done: true, Usage: &llm.Usage{}}
	}
}

// startParentOf starts a root harness whose children run on child.
func startParentOf(t *testing.T, child *scriptRunner, opts ...func(*Config)) *Harness {
	t.Helper()
	testHome(t)
	dir := t.TempDir()
	cfg := Config{
		Workspace: dir, Servers: []mcpserver.Server{}, Client: &scriptRunner{},
		ClientFor:   func(string, string) (ChildClient, error) { return ChildClient{Runner: child}, nil },
		SessionFile: testSessionFile(t, dir), Exec: &HostShell{Dir: dir},
	}
	for _, o := range opts {
		o(&cfg)
	}
	h, err := Start(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Close)
	return h
}

func spawnKid(t *testing.T, h *Harness, prompt string) *subAgent {
	t.Helper()
	sa, err := h.spawnAgent(context.Background(), prompt, "", "kid", "", "")
	if err != nil {
		t.Fatal(err)
	}
	return sa
}
