package harness

import (
	"testing"

	"github.com/iodesystems/dun/internal/mcpserver"
)

// Under dund, a person's shared or tree server goes through the gateway,
// which keys a tree one by the coordinator's tree: a brief's children share
// one proxy. A built-in (raglit, structure) is the engine's own, never the
// gateway's. Without dund, every server is the engine's own.
func TestSharedInstance_SharedAndTreeNotBuiltins(t *testing.T) {
	testHome(t)
	g := newGateway(t)
	h := gatewayHarness(t, g, "s1", nil)
	for _, c := range []struct {
		s    mcpserver.Server
		want bool
	}{
		{mcpserver.Server{ID: "el", Instance: mcpserver.InstanceShared}, true},
		{mcpserver.Server{ID: mcpserver.ServerDocs, Instance: mcpserver.InstanceShared}, false},
		{mcpserver.Server{ID: mcpserver.ServerStructure, Instance: mcpserver.InstanceSession}, false},
		{mcpserver.Server{ID: "ctr", Instance: mcpserver.InstanceTree}, true},
		{mcpserver.Server{ID: "ctr", Instance: mcpserver.InstanceAgent}, false},
	} {
		if got := h.sharedInstance(c.s); got != c.want {
			t.Errorf("%s %s: shared %v, want %v", c.s.ID, c.s.Instance, got, c.want)
		}
	}
	h.cfg.Gateway = nil
	if h.sharedInstance(mcpserver.Server{ID: "ctr", Instance: mcpserver.InstanceTree}) {
		t.Error("shared without dund")
	}
}
