package harness

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/iodesystems/agentkit/llm"

	"github.com/iodesystems/dun/internal/mcpserver"
)

// startDiscussHost starts a hosted root session on runner (its
// discussions run on the session's own client) in a workspace with
// home.html at v1.
func startDiscussHost(t *testing.T, runner *scriptRunner, opts ...func(*Config)) (*Harness, *fakeHost) {
	t.Helper()
	testHome(t)
	ws := t.TempDir()
	if err := os.WriteFile(filepath.Join(ws, "home.html"), []byte("<p>v1</p>\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	host := &fakeHost{}
	cfg := Config{
		Workspace: ws, Servers: []mcpserver.Server{}, Client: runner, Exec: &HostShell{Dir: ws},
		SessionFile: testSessionFile(t, t.TempDir()), Host: host, NonInteractive: true,
	}
	for _, o := range opts {
		o(&cfg)
	}
	h, err := Start(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Close)
	return h, host
}

// sentAt is the messages of runner's request i.
func sentAt(r *scriptRunner, i int) []llm.Message {
	r.mu.Lock()
	defer r.mu.Unlock()
	if i >= len(r.sent) {
		return nil
	}
	return r.sent[i]
}
