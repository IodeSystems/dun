package harness

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/dun/internal/mcpserver"
	"github.com/iodesystems/std/testwait"
)

// Persist carries the sub-agents: a persisted root's resume restarts the
// children that were running or idle, idle, with their isolation; stopped
// ones stay stopped and dismissed ones stay dismissed. Without persist they
// come back stopped, as before.

// cancellableBlock blocks until ctx ends.
func cancellableBlock(ctx context.Context, _ []llm.Message, _ chan<- llm.StreamChunk) { <-ctx.Done() }

func startWith(t *testing.T, ws, sessionFile string, runners map[string]*scriptRunner, persist bool) *Harness {
	t.Helper()
	var mu sync.Mutex
	h, err := Start(context.Background(), Config{
		Workspace: ws, Servers: []mcpserver.Server{}, Client: &scriptRunner{}, Exec: &HostShell{Dir: ws},
		ClientFor: func(_, model string) (ChildClient, error) {
			mu.Lock()
			defer mu.Unlock()
			return ChildClient{Runner: runners[model]}, nil
		},
		SessionFile: sessionFile, Persist: persist,
	})
	if err != nil {
		t.Fatal(err)
	}
	return h
}

// waitRunning waits until r has been asked for a round.
func waitRunning(t *testing.T, r *scriptRunner) {
	t.Helper()
	testwait.Until(t, "the child to ask its model", 0, func() bool { return r.calls() > 0 })
}

func agentStates(h *Harness) map[int]string {
	out := map[int]string{}
	for _, a := range h.Agents() {
		out[a.ID] = a.State
	}
	return out
}

func llmText(msgs []llm.Message) string {
	var b strings.Builder
	for _, m := range msgs {
		b.WriteString(m.Content + "\n")
	}
	return b.String()
}
