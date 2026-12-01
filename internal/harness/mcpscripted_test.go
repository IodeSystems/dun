package harness

import (
	"context"
	"testing"

	"github.com/iodesystems/dun/internal/mcpserver"
)

// A remote server whose global switch is off and whose session switch is on,
// running direct, moves to scripted at global and at session scope, and
// keeps its connection.
func TestSetServerVia_RunningRemoteOffGlobalOnSession(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	ts := fakeMCP(t, "tok")
	defer ts.Close()
	h := newServerHarness(t)
	ctx := context.Background()
	off, on := false, true
	if _, err := h.AddServer(ctx, mcpserver.Spec{ID: "vay", URL: ts.URL, Bearer: "tok", Via: mcpserver.ViaDirect}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.SetServerOn(ctx, "vay", mcpserver.ScopeGlobal, &off); err != nil {
		t.Fatal(err)
	}
	if _, err := h.SetServerOn(ctx, "vay", mcpserver.ScopeSession, &on); err != nil {
		t.Fatal(err)
	}
	state := func() ServerState {
		for _, st := range h.Servers() {
			if st.ID == "vay" {
				return st
			}
		}
		t.Fatal("no vay")
		return ServerState{}
	}
	if st := state(); !h.mgr.ServerStarted("vay") || st.Via != mcpserver.ViaDirect {
		t.Fatalf("before: started %v %+v", h.mgr.ServerStarted("vay"), st)
	}
	for _, scope := range []string{mcpserver.ScopeGlobal, mcpserver.ScopeSession} {
		if _, err := h.SetServerVia(ctx, "vay", scope, mcpserver.ViaDirect); err != nil {
			t.Fatal(err)
		}
		if _, err := h.SetServerVia(ctx, "vay", scope, mcpserver.ViaScripted); err != nil {
			t.Fatalf("%s: %v", scope, err)
		}
		st := state()
		if st.LeanMode != mcpserver.LeanScripted || !h.mgr.ServerStarted("vay") {
			t.Errorf("%s: want scripted and still running: started %v %+v", scope, h.mgr.ServerStarted("vay"), st)
		}
	}
}
