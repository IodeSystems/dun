package harness

import (
	"strings"
	"testing"
	"time"
)

// The heartbeat's step-less branches name the real CLI: a step-less
// in-process child (an artifact chat's, until 6e) is told and stopped with --child, not with the gone
// agent({id:…}) tool.
func TestBriefChild_HeartbeatNamesChildFlag(t *testing.T) {
	parallel(t)
	h, sa := testAgent(t, 4, "summarize the build log")
	sa.mu.Lock()
	sa.startRunLocked()
	sa.mu.Unlock()
	sa.settle(agentIdle)

	go sa.heartbeat()
	defer sa.settle(agentDismissed)

	var seen string
	waitFor(t, 3*time.Second, func() bool {
		for _, n := range h.notes() {
			if strings.Contains(n, "#4") && strings.Contains(n, "idle") {
				seen = n
				return true
			}
		}
		return false
	})
	for _, want := range []string{`dunctl msg ` + h.SessionID() + `.4`, `dunctl agent stop --child 4`} {
		if !strings.Contains(seen, want) {
			t.Errorf("heartbeat must name %q: %q", want, seen)
		}
	}
	if strings.Contains(seen, "agent({id:") {
		t.Errorf("heartbeat must not name the gone agent tool: %q", seen)
	}
}
