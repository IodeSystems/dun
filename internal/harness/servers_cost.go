package harness

import (
	"strings"

	"github.com/iodesystems/dun/internal/mcpserver"
)

// fillCost makes Cost what a request carries. A scripted server's tools are
// not in the model's list (leandirect.go): it costs its one prompt line
// (leanMCPSection), estimated as the other prompt text is. DirectCost keeps
// the schemas' sum, what direct would add. Outside srvMu: the line reads the
// manager and takes srvMu itself.
func (h *Harness) fillCost(out []ServerState, specs []mcpserver.Server) {
	for i := range out {
		st := &out[i]
		if st.LeanMode != mcpserver.LeanScripted || mcpserver.IsBuiltin(st.ID) {
			continue
		}
		st.Cost = 0
		if st.Auto || st.Running {
			st.Cost = h.meter.Estimate(strings.TrimSpace(h.mcpxLine(specs[i])))
		}
	}
}
