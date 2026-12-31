package acpgw

import (
	"context"
	"net/http"
	"os"
	"sync"
	"testing"
)

// A detection moves an agent's start command (setEntry) while the paths
// that read it run: /agents, /sessions, the dun lookups, the ZDR check
// and a session's start. Under -race a read of the config not through
// Agent.config is a failure (agentsAnswer read it outside a.mu until
// 2026-12-31).
func TestAgentCommandMovesWhileRead(t *testing.T) {
	t.Parallel()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	s, hs := mcpServer(t, nil)
	a := s.agent("fake")
	d := dial(t, hs)
	d.init()
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() { // the detection, until the reads are done
		defer wg.Done()
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			args := []string{"x"}
			if i%2 == 0 {
				args = nil
			}
			a.setEntry(Detected{Source: SourceManaged, Command: exe, Args: args})
		}
	}()
	for range 20 {
		if code, _ := doJSON(t, http.MethodGet, hs.URL+"/agents", ""); code != 200 {
			t.Fatalf("/agents: %d", code)
		}
		getSessions(t, hs, "")
		s.dunAgent(context.Background())
		a.mu.Lock()
		_ = a.external()
		a.mu.Unlock()
	}
	d.newSessionIn(t.TempDir()) // a start: spawnExe reads the command
	close(stop)
	wg.Wait()
}
