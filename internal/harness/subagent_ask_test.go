package harness

import (
	"context"
	"testing"

	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/dun/internal/mcpserver"
)

// textRound is a model round that replies with text and calls nothing.
func textRound(text string) roundFn {
	return func(_ context.Context, _ []llm.Message, out chan<- llm.StreamChunk) {
		out <- llm.StreamChunk{Content: text}
		out <- llm.StreamChunk{Done: true, Usage: &llm.Usage{}}
	}
}

// startParentOf starts a root harness whose ClientFor (a named model's
// runner) answers child.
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
