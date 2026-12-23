package harness

import (
	"context"
	"testing"

	"github.com/iodesystems/dun/internal/mcpserver"
)

func costOf(t *testing.T, h *Harness, id string) ServerState {
	t.Helper()
	st, ok := serverState(h, id)
	if !ok {
		t.Fatalf("%s missing from Servers()", id)
	}
	return st
}

// A scripted server's Cost is its one prompt line, not its schemas; the
// schemas stay in DirectCost. Direct, the two are the same and Cost is what
// the tool list carries.
func TestServers_CostByMode(t *testing.T) {
	parallel(t)
	h, _ := mcpxHarness(t)
	st := costOf(t, h, "fake")
	if st.Mode != mcpserver.Scripted || st.DirectCost <= 0 {
		t.Fatalf("scripted: mode %q direct %d", st.Mode, st.DirectCost)
	}
	if st.Cost <= 0 || st.Cost >= st.DirectCost {
		t.Errorf("scripted cost %d is not under its schemas' %d", st.Cost, st.DirectCost)
	}
	if _, err := h.SetServerVia(context.Background(), "fake", mcpserver.ScopeSession, mcpserver.ViaDirect); err != nil {
		t.Fatal(err)
	}
	h.control.announcing.Wait()
	d := costOf(t, h, "fake")
	if d.Cost != d.DirectCost || d.Cost != st.DirectCost {
		t.Errorf("direct: cost %d, direct cost %d, schemas were %d", d.Cost, d.DirectCost, st.DirectCost)
	}
}
